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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"soulseekarr/internal/app"
	"soulseekarr/internal/config"
	"soulseekarr/internal/engine"
)

func TestTransferCountsKeepAlbumActiveBetweenFiles(t *testing.T) {
	jobs := []app.Job{
		{Status: "remote_queued", Files: []app.JobFile{{Status: "remote_queued"}}},
		{Status: "remote_queued", Files: []app.JobFile{{Status: "completed"}, {Status: "remote_queued"}}},
		{Status: "negotiating", Files: []app.JobFile{{Status: "completed"}, {Status: "queued"}}},
		{Status: "file_connecting", Files: []app.JobFile{{Status: "file_connecting"}}},
		{Status: "queued", Files: []app.JobFile{{Status: "completed"}, {Status: "queued"}}},
	}
	if got := transferCounts(jobs); got.Active != 3 || got.Queued != 2 {
		t.Fatalf("expected three active and two queued jobs, got %+v", got)
	}
}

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
	incomplete := filepath.Join(t.TempDir(), "partials")
	call(t, h, "PUT", "/api/v1/settings/incomplete-folder", map[string]string{"incomplete_folder": incomplete}, 403, diagnostics)
	call(t, h, "PUT", "/api/v1/settings/incomplete-folder", map[string]string{"incomplete_folder": "relative"}, 400, operator)
	call(t, h, "PUT", "/api/v1/settings/incomplete-folder", map[string]string{"incomplete_folder": incomplete}, 200, operator)
	if got := a.IncompleteFolder(); got != incomplete {
		t.Fatalf("incomplete folder = %q, want %q", got, incomplete)
	}
	if _, err := os.Stat(incomplete); err != nil {
		t.Fatalf("incomplete folder was not created: %v", err)
	}
	movedCompleted := filepath.Join(t.TempDir(), "finished")
	movedIncomplete := filepath.Join(filepath.Dir(movedCompleted), "partials")
	call(t, h, "PUT", "/api/v1/settings/storage", map[string]string{"download_folder": movedCompleted, "incomplete_folder": movedIncomplete}, 200, operator)
	if got := a.StorageSettings(); got.DownloadFolder != movedCompleted || got.IncompleteFolder != movedIncomplete {
		t.Fatalf("storage folders = %+v", got)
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

func TestSearchQueueAndLidarrConnection(t *testing.T) {
	h, a := testServer(t, false)
	admin := map[string]string{"Authorization": "Bearer fixture-admin-key"}
	l := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "fixture-lidarr-key" {
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/lidarr/api/v1/system/status" {
			fmt.Fprint(w, `{"version":"fixture-3.0"}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer l.Close()
	lidarr := map[string]string{"url": l.URL + "/lidarr", "api_key": "fixture-lidarr-key"}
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
	type transferPage struct {
		Items  []app.Job      `json:"items"`
		Counts map[string]int `json:"counts"`
	}
	current := result[transferPage](t, call(t, h, "GET", "/api/v1/transfers?group=all", nil, 200, admin))
	if len(current.Items) != 1 || current.Counts["completed"] != 1 {
		t.Fatalf("completed transfer missing from current list: %+v", current)
	}
	cleared := result[map[string]int](t, call(t, h, "POST", "/api/v1/transfers/clear-completed", nil, 200, admin))
	if cleared["cleared"] != 1 {
		t.Fatalf("clear completed: %+v", cleared)
	}
	current = result[transferPage](t, call(t, h, "GET", "/api/v1/transfers?group=all", nil, 200, admin))
	history := result[transferPage](t, call(t, h, "GET", "/api/v1/transfers?group=history", nil, 200, admin))
	if len(current.Items) != 0 || len(history.Items) != 1 || !history.Items[0].Archived || history.Items[0].Status != "completed" {
		t.Fatalf("transfer history: current=%+v history=%+v", current, history)
	}
	call(t, h, "GET", "/api/v1/transfers/uploads", nil, 200, admin)
	call(t, h, "GET", transfer+"/lidarr", nil, 404, admin)
	send := transfer + "/send-to-lidarr"
	call(t, h, "POST", send, nil, 409, admin)
	bridge := result[lidarrBridgeView](t, call(t, h, "PUT", path+"/bridge", map[string]any{"enabled": true}, 200, admin))
	historyURL := sabnzbdPath + "?mode=history&apikey=" + bridge.SABnzbd.APIKey + "&category=" + app.LidarrCategory
	type sabResponse struct {
		History struct{ Slots []sabHistorySlot }
	}
	slots := func() []sabHistorySlot {
		return result[sabResponse](t, call(t, h, "GET", historyURL, nil, 200, nil)).History.Slots
	}
	if len(slots()) != 0 {
		t.Fatal("manual download appeared before sending")
	}
	for range 2 {
		sent := result[app.Job](t, call(t, h, "POST", send, nil, 200, admin))
		if !sent.Lidarr || !sent.Archived || sent.Status != "completed" {
			t.Fatalf("unexpected sent transfer: %+v", sent)
		}
	}
	items := slots()
	if len(items) != 1 || items[0].ID != sabIDPrefix+job.ID || items[0].Status != "Completed" ||
		items[0].Category != app.LidarrCategory || items[0].Title != job.Title || filepath.Base(items[0].Storage) != job.Directory {
		t.Fatalf("unexpected Lidarr history: %+v", items)
	}
}

type soulseekFixture struct {
	engine.Demo
	mu     sync.Mutex
	status engine.Status
}

func (f *soulseekFixture) Status() engine.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status
}
func (f *soulseekFixture) Connect(username, password string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status = engine.Status{State: "connected", Username: username, Port: 50300, Listener: "listening"}
	if password != "fixture-password" {
		f.status.State = "login_rejected"
	}
	if f.Demo.Hooks.Changed != nil {
		f.Demo.Hooks.Changed()
	}
	return nil
}
func (f *soulseekFixture) Disconnect() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status = engine.Status{State: "not_configured", Listener: "disabled"}
	if f.Demo.Hooks.Changed != nil {
		f.Demo.Hooks.Changed()
	}
}

func TestSoulseekAccountConnectsFromSettings(t *testing.T) {
	fixture := &soulseekFixture{status: engine.Status{State: "not_configured", Listener: "disabled"}}
	h, a := testServerWithNetwork(t, true, func(d engine.Demo) engine.Network {
		fixture.Demo = d
		return fixture
	})
	admin := map[string]string{"Authorization": "Bearer fixture-admin-key"}
	key := result[map[string]any](t, call(t, h, "POST", "/api/v1/api-keys", map[string]string{"name": "diag", "scope": "diagnostics"}, 201, admin))
	diag := map[string]string{"Authorization": "Bearer " + key["key"].(string)}
	empty := result[app.SoulseekSettings](t, call(t, h, "GET", "/api/v1/settings/soulseek", nil, 200, admin))
	if empty.Username != "" || empty.PasswordSaved || empty.State != "not_configured" {
		t.Fatalf("unexpected empty settings: %+v", empty)
	}
	call(t, h, "PUT", "/api/v1/settings/soulseek", map[string]string{"username": "adlm_test", "password": "fixture-password"}, 403, diag)
	connected := result[map[string]any](t, call(t, h, "PUT", "/api/v1/settings/soulseek", map[string]string{"username": "adlm_test", "password": "fixture-password"}, 200, admin))
	if connected["username"] != "adlm_test" || connected["password_saved"] != true || connected["state"] != "connected" || strings.Contains(fmt.Sprint(connected), "fixture-password") {
		t.Fatalf("connect response: %+v", connected)
	}
	reused := result[app.SoulseekSettings](t, call(t, h, "PUT", "/api/v1/settings/soulseek", map[string]string{"username": "adlm_test"}, 200, admin))
	if reused.State != "connected" || !reused.PasswordSaved {
		t.Fatalf("password reuse: %+v", reused)
	}
	saved, err := os.ReadFile(filepath.Join(filepath.Dir(a.Config.Storage.Database), ".soulseek-connection.json"))
	if err != nil || !strings.Contains(string(saved), `"username":"adlm_test"`) {
		t.Fatalf("saved account: %s %v", saved, err)
	}
	reopened, err := app.Open(context.Background(), a.Config)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if user, pass := reopened.SoulseekCredentials(); user != "adlm_test" || pass != "fixture-password" {
		t.Fatalf("reloaded credentials user=%q", user)
	}
	call(t, h, "DELETE", "/api/v1/settings/soulseek", nil, 204, admin)
	cleared := result[app.SoulseekSettings](t, call(t, h, "GET", "/api/v1/settings/soulseek", nil, 200, admin))
	if cleared.Username != "" || cleared.PasswordSaved || cleared.State != "not_configured" {
		t.Fatalf("disconnect: %+v", cleared)
	}
}

func TestDemoRejectsSoulseekConnect(t *testing.T) {
	h, _ := testServer(t, true)
	admin := map[string]string{"Authorization": "Bearer fixture-admin-key"}
	call(t, h, "PUT", "/api/v1/settings/soulseek", map[string]string{"username": "adlm_test", "password": "fixture-password"}, 400, admin)
}

func TestUserSearchReturnsOnlyNamedPeer(t *testing.T) {
	h, _ := testServer(t, true)
	admin := map[string]string{"Authorization": "Bearer fixture-admin-key"}
	search := result[app.SearchInfo](t, call(t, h, "POST", "/api/v1/searches", app.SearchRequest{Query: "Meridian", Peer: "needlecraft"}, 202, admin))
	if search.Peer != "needlecraft" {
		t.Fatalf("search peer = %q", search.Peer)
	}
	var page app.Page
	eventually(t, func() bool {
		page = result[app.Page](t, call(t, h, "GET", "/api/v1/searches/"+search.ID+"/results?limit=20", nil, 200, admin))
		return page.Total > 0
	})
	if page.Total == 0 {
		t.Fatal("expected results from the named peer")
	}
	for _, item := range page.Items {
		if item.Peer != "needlecraft" {
			t.Fatalf("unexpected peer %q", item.Peer)
		}
	}
	filtered := result[app.Page](t, call(t, h, "GET", "/api/v1/searches/"+search.ID+"/results?limit=20&filters=%7B%22peer%22%3A%22archivist%22%7D", nil, 200, admin))
	if filtered.Total != 0 {
		t.Fatalf("peer filter kept %d results", filtered.Total)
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
