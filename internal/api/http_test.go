package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"soulseekarr/internal/app"
	"soulseekarr/internal/config"
	"soulseekarr/internal/engine"
)

func testServer(t *testing.T, required bool, configure ...func(*config.Config)) (http.Handler, *app.Service) {
	t.Helper()
	return testServerWithNetwork(t, required, func(d engine.Demo) engine.Network { return d }, configure...)
}

func testServerWithNetwork(t *testing.T, required bool, network func(engine.Demo) engine.Network, configure ...func(*config.Config)) (http.Handler, *app.Service) {
	t.Helper()
	for _, k := range []string{config.AdminUsernameEnv, config.AdminPasswordEnv, config.PeerPortEnv, config.ShareRootsEnv, config.DownloadDirEnv} {
		t.Setenv(k, "")
	}
	c, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	c.Storage.Database = filepath.Join(dir, "data", "state.db")
	c.Transfers.IncompleteDir = filepath.Join(dir, "incoming")
	c.Transfers.CompletedDir = filepath.Join(dir, "complete")
	c.Transfers.ReserveBytes = 0
	c.APIKey = "fixture-admin-key"
	c.HTTP.WebLoginRequired = required
	for _, apply := range configure {
		apply(&c)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	a, err := app.Open(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	a.Start(network(engine.Demo{Ctx: ctx, Hooks: a.Hooks()}))
	h, err := New(a, "test", http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	return h, a
}

func TestOperatorCanConfigureStorageAndChat(t *testing.T) {
	shared := t.TempDir()
	configFile := filepath.Join(shared, "instance.yaml")
	if err := os.WriteFile(configFile, []byte("http:\n  admin_password: fixture-password\n"), 0600); err != nil {
		t.Fatal(err)
	}
	h, a := testServer(t, true, func(c *config.Config) { c.SourceFile = configFile })
	admin := map[string]string{"Authorization": "Bearer fixture-admin-key"}
	key := func(scope string) map[string]string {
		k := result[map[string]any](t, call(t, h, "POST", "/api/v1/api-keys", map[string]string{"name": scope, "scope": scope}, 201, admin))
		return map[string]string{"Authorization": "Bearer " + k["key"].(string)}
	}
	operator, diagnostics := key("operator"), key("diagnostics")
	traffic := result[app.TrafficSettings](t, call(t, h, "GET", "/api/v1/settings/traffic", nil, 200, operator))
	traffic.Limits.MaxUploadKiB = 450
	traffic.Limits.MaxConnections = 24
	traffic.Schedule = app.WeeklySchedule{Enabled: true, TimeZone: "America/Toronto", Hours: []int{}}
	call(t, h, "PUT", "/api/v1/settings/traffic", traffic, 403, diagnostics)
	call(t, h, "PUT", "/api/v1/settings/traffic", traffic, 200, operator)
	if v := a.TransferWindow(); !v.Scheduled || v.Allowed || a.TrafficSettings().Limits.MaxConnections != 24 {
		t.Fatalf("traffic settings not applied: %+v", v)
	}
	traffic.Schedule.Hours = []int{168}
	call(t, h, "PUT", "/api/v1/settings/traffic", traffic, 400, operator)
	completed := t.TempDir()
	if err := os.WriteFile(filepath.Join(shared, "example.flac"), []byte("demo"), 0600); err != nil {
		t.Fatal(err)
	}
	download := map[string]string{"download_folder": completed}
	call(t, h, "PUT", "/api/v1/settings/download-folder", download, 403, diagnostics)
	call(t, h, "PUT", "/api/v1/settings/download-folder", map[string]string{"download_folder": "relative"}, 400, operator)
	call(t, h, "PUT", "/api/v1/settings/download-folder", download, 200, operator)
	if got := a.DownloadFolder(); got != completed {
		t.Fatalf("download folder = %q, want %q", got, completed)
	}
	call(t, h, "PUT", "/api/v1/settings/share-folders", map[string]any{"share_folders": []config.Share{{Name: "Fixture", Path: shared}}}, 200, operator)
	eventually(t, func() bool {
		busy, _, _ := a.Shares()
		return !busy
	})
	if _, roots, files := a.Shares(); len(files) != 1 || files[0].Path != `Fixture\example.flac` {
		t.Fatalf("share not indexed: roots=%+v files=%+v", roots, files)
	}
	call(t, h, "PUT", "/api/v1/settings/share-folders", map[string]any{"share_folders": []config.Share{}}, 200, operator)
	eventually(t, func() bool {
		busy, _, files := a.Shares()
		return !busy && len(files) == 0
	})
	call(t, h, "POST", "/api/v1/chat", map[string]string{"peer": "needlecraft", "text": "Hello"}, 204, operator)
	call(t, h, "GET", "/api/v1/chat", nil, 403, diagnostics)
	messages := result[[]app.ChatMessage](t, call(t, h, "GET", "/api/v1/chat/messages?peer=needlecraft", nil, 200, operator))
	if len(messages) != 2 || !messages[0].Outgoing || messages[0].Text != "Hello" || !messages[1].Unread {
		t.Fatalf("unexpected messages: %+v", messages)
	}
	call(t, h, "PUT", "/api/v1/chat/read", map[string]any{"peer": "needlecraft", "through": messages[1].ID}, 204, operator)
	conversations := result[[]app.Conversation](t, call(t, h, "GET", "/api/v1/chat", nil, 200, operator))
	if len(conversations) != 1 || conversations[0].Unread != 0 {
		t.Fatalf("unexpected conversations: %+v", conversations)
	}
}
func call(t *testing.T, h http.Handler, method, path string, body any, expected int, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(b))
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != expected {
		t.Fatalf("%s %s: status %d expected %d, body %s", method, path, w.Code, expected, w.Body.String())
	}
	return w
}
func result[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}
func TestAccessDiagnosticsAndRevocation(t *testing.T) {
	h, _ := testServer(t, true)
	admin := map[string]string{"Authorization": "Bearer fixture-admin-key"}
	call(t, h, "GET", "/readyz", nil, 200, nil)
	call(t, h, "GET", "/api/v1/diagnostics", nil, 401, nil)
	call(t, h, "PUT", "/api/v1/access", map[string]any{"required": true, "username": "adlm_test", "password": "fixture-password"}, 200, admin)
	w := call(t, h, "POST", "/api/v1/session", map[string]string{"username": "adlm_test", "password": "fixture-password"}, 200, nil)
	body := result[map[string]any](t, w)
	sessionHeader := "soulseekarr_session=" + w.Result().Cookies()[0].Value
	call(t, h, "POST", "/api/v1/api-keys", map[string]string{"name": "fixture", "scope": "diagnostics"}, 403, map[string]string{"Cookie": sessionHeader})
	session := map[string]string{"Cookie": sessionHeader, "X-CSRF-Token": body["csrf_token"].(string)}
	k := result[map[string]any](t, call(t, h, "POST", "/api/v1/api-keys", map[string]string{"name": "fixture", "scope": "diagnostics"}, 201, session))
	diag := map[string]string{"Authorization": "Bearer " + k["key"].(string)}
	call(t, h, "GET", "/api/v1/diagnostics", nil, 200, diag)
	call(t, h, "POST", "/api/v1/transfers", nil, 403, diag)
	run := result[checkRun](t, call(t, h, "POST", "/api/v1/diagnostics/checks", nil, 202, diag))
	eventually(t, func() bool {
		return result[checkRun](t, call(t, h, "GET", "/api/v1/diagnostics/checks/"+run.ID, nil, 200, diag)).Status == "completed"
	})
	call(t, h, "PUT", "/api/v1/access", map[string]any{"required": false}, 200, session)
	call(t, h, "GET", "/api/v1/status", nil, 401, session)
	call(t, h, "GET", "/api/v1/diagnostics", nil, 200, diag)
	call(t, h, "DELETE", "/api/v1/api-keys/"+k["id"].(string), nil, 204, admin)
	call(t, h, "GET", "/api/v1/diagnostics", nil, 401, diag)
}

func TestConfiguredAdminInitializesBrowserAccess(t *testing.T) {
	h, a := testServer(t, true, func(c *config.Config) {
		c.APIKey = ""
		c.HTTP.AdminUsername = "first-admin"
		c.HTTP.AdminPassword = "initial-fixture-password"
	})
	session := result[map[string]any](t, call(t, h, "GET", "/api/v1/session", nil, 200, nil))
	if session["required"] != true || session["bootstrap"] != false || session["setup_with_key"] != false {
		t.Fatalf("expected the regular browser login screen, got %+v", session)
	}
	var saved access
	if err := a.GetSetting("access", &saved); err != nil || saved.Username != "first-admin" || len(saved.Hash) == 0 || len(saved.Salt) == 0 {
		t.Fatalf("initial browser credentials were not saved: %v", err)
	}
	initial := map[string]string{"username": "first-admin", "password": "initial-fixture-password"}
	login := call(t, h, "POST", "/api/v1/session", initial, 200, nil)
	loginBody := result[map[string]any](t, login)
	operator := map[string]string{
		"Cookie":       "soulseekarr_session=" + login.Result().Cookies()[0].Value,
		"X-CSRF-Token": loginBody["csrf_token"].(string),
	}
	updated := map[string]any{"required": true, "username": "updated-admin", "password": "updated-fixture-password"}
	call(t, h, "PUT", "/api/v1/access", updated, 200, operator)

	h, err := New(a, "test", http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	call(t, h, "POST", "/api/v1/session", initial, 401, nil)
	call(t, h, "POST", "/api/v1/session", map[string]string{"username": "updated-admin", "password": "updated-fixture-password"}, 200, nil)
}
func eventually(t *testing.T, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(7 * time.Second)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("application state did not converge")
}

func TestSearchQueueAndLidarrHandoff(t *testing.T) {
	h, a := testServer(t, false)
	admin := map[string]string{"Authorization": "Bearer fixture-admin-key"}
	var imports atomic.Int32
	var importedPath atomic.Value
	l := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "fixture-lidarr-key" {
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/lidarr/api/v1/system/status":
			fmt.Fprint(w, `{"version":"fixture-3.0"}`)
		case r.URL.Path == "/lidarr/api/v1/rootfolder":
			fmt.Fprint(w, `[{"id":1,"name":"Music","path":"/library"}]`)
		case r.URL.Path == "/lidarr/api/v1/manualimport":
			folder := r.URL.Query().Get("folder")
			importedPath.Store(folder)
			if !strings.HasPrefix(folder, "/remote/complete/") {
				http.NotFound(w, r)
				return
			}
			fmt.Fprint(w, `[{"path":"/remote/complete/fixture.flac"}]`)
		case r.URL.Path == "/lidarr/api/v1/command" && r.Method == "POST":
			var b map[string]string
			if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b["name"] != "DownloadedAlbumsScan" || b["path"] != importedPath.Load() || b["importMode"] != "copy" {
				http.Error(w, "invalid command", 400)
				return
			}
			imports.Add(1)
			fmt.Fprint(w, `{"id":849,"status":"queued"}`)
		case r.URL.Path == "/lidarr/api/v1/command/849":
			fmt.Fprint(w, `{"id":849,"status":"completed"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer l.Close()
	lidarr := map[string]string{"url": l.URL + "/lidarr", "api_key": "fixture-lidarr-key", "download_path": "/remote/complete", "library_root": "/library"}
	path := "/api/v1/integrations/lidarr"
	if w := call(t, h, "POST", path+"/test", lidarr, 200, admin); strings.Contains(w.Body.String(), "fixture-lidarr-key") {
		t.Fatal("test exposed key")
	}
	call(t, h, "PUT", path, lidarr, 200, admin)
	rebuilt, err := New(a, "test", http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	v := result[lidarrView](t, call(t, rebuilt, "GET", path, nil, 200, admin))
	if !v.Saved || v.URL != lidarr["url"] {
		t.Fatalf("connection not restored: %+v", v)
	}
	search := result[app.SearchInfo](t, call(t, h, "POST", "/api/v1/searches", app.SearchRequest{Query: "Meridian"}, 202, admin))
	queryPath := "/api/v1/searches/" + search.ID + "/results?limit=1"
	var response app.Page
	eventually(t, func() bool {
		response = result[app.Page](t, call(t, h, "GET", queryPath, nil, 200, admin))
		return response.Total >= 2
	})
	first := response.Items[0]
	cursor := response.Cursor
	eventually(t, func() bool { return result[app.Page](t, call(t, h, "GET", queryPath, nil, 200, admin)).Total >= 3 })
	next := result[app.Page](t, call(t, h, "GET", queryPath+"&cursor="+cursor, nil, 200, admin))
	if next.Revision != response.Revision || next.Items[0].ID == first.ID {
		t.Fatal("unstable result view")
	}
	call(t, h, "GET", queryPath+"&cursor="+cursor+"&sort=name", nil, 400, admin)
	queue := app.QueueRequest{SearchID: search.ID, ResultIDs: []string{first.ID}, Destination: "music"}
	admin["Idempotency-Key"] = "fixture-transfer"
	job := result[app.Job](t, call(t, h, "POST", "/api/v1/transfers", queue, 202, admin))
	replay := result[app.Job](t, call(t, h, "POST", "/api/v1/transfers", queue, 202, admin))
	if replay.ID != job.ID {
		t.Fatal("idempotency replay created another transfer")
	}
	transfer := "/api/v1/transfers/" + job.ID
	eventually(t, func() bool {
		return result[app.Job](t, call(t, h, "GET", transfer, nil, 200, admin)).Status == "completed"
	})
	for range 2 {
		call(t, h, "POST", transfer+"/lidarr", nil, 202, admin)
	}
	if imports.Load() != 1 {
		t.Fatalf("Lidarr commands %d", imports.Load())
	}
	update := result[lidarrCommand](t, call(t, h, "GET", transfer+"/lidarr?refresh=1", nil, 200, admin))
	if update.Status != "completed" {
		t.Fatalf("unexpected command status %+v", update)
	}
}

func TestLidarrDoesNotForwardCredentialsOnRedirect(t *testing.T) {
	h, _ := testServer(t, true)
	var received atomic.Int32
	to := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { received.Add(1) }))
	defer to.Close()
	from := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, to.URL, 302) }))
	defer from.Close()
	call(t, h, "POST", "/api/v1/integrations/lidarr/test", map[string]string{"url": from.URL, "api_key": "fixture-key"}, 502, map[string]string{"Authorization": "Bearer fixture-admin-key"})
	if received.Load() != 0 {
		t.Fatal("followed a redirect with a credential")
	}
}
