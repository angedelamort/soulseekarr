package api

import (
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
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

func TestBridgeSetup(t *testing.T) {
	off := bridgeSetup(config.LidarrBridge{BaseURL: "http://soulseekarr:8842/", IndexerKey: "indexer-fixture-key", DownloadKey: "sabnzbd-fixture-key"})
	if off.Enabled || off.Newznab.URL != "http://soulseekarr:8842" || off.Newznab.APIPath != newznabPath || off.Newznab.APIKey != "indexer-fixture-key" || off.Newznab.Categories != "3000, 3010, 3040" {
		t.Fatalf("newznab setup: %+v", off.Newznab)
	}
	if off.SABnzbd.Host != "soulseekarr" || off.SABnzbd.Port != 8842 || off.SABnzbd.URLBase != sabnzbdRoot || off.SABnzbd.APIKey != "sabnzbd-fixture-key" || off.SABnzbd.Category != app.LidarrCategory {
		t.Fatalf("sabnzbd setup: %+v", off.SABnzbd)
	}
	plain := bridgeSetup(config.LidarrBridge{Enabled: true, BaseURL: "https://music.example/soulseekarr/"})
	if plain.SABnzbd.Host != "music.example" || plain.SABnzbd.Port != 443 || plain.Newznab.URL != "https://music.example/soulseekarr" ||
		plain.SABnzbd.URLBase != "/soulseekarr"+sabnzbdRoot {
		t.Fatalf("default port: %+v", plain)
	}
	if bridgeSetup(config.LidarrBridge{BaseURL: "not a url"}).Newznab.URL != "" {
		t.Fatal("accepted an unusable base URL")
	}
}

func TestLidarrBridgeSettingsApplyAndPersist(t *testing.T) {
	h, a := testServer(t, true)
	admin := map[string]string{"Authorization": "Bearer fixture-admin-key"}
	const path = "/api/v1/integrations/lidarr"
	type settingsView struct {
		Bridge lidarrBridgeView `json:"bridge"`
	}
	initial := result[settingsView](t, call(t, h, "GET", path, nil, 200, admin)).Bridge
	caps := newznabPath + "?t=caps&apikey=" + initial.Newznab.APIKey
	version := sabnzbdPath + "?mode=version&apikey=" + initial.SABnzbd.APIKey
	call(t, h, "GET", caps, nil, 404, nil)
	call(t, h, "GET", version, nil, 404, nil)

	settings := map[string]any{"enabled": true, "base_url": "http://soulseekarr:8842/", "setup_artist": "Juniper Static", "setup_album": "Night Atlas"}
	call(t, h, "PUT", path+"/bridge", settings, 401, nil)
	call(t, h, "PUT", path+"/bridge", map[string]any{"enabled": true, "base_url": "not-a-url"}, 400, admin)
	call(t, h, "GET", caps, nil, 404, nil)
	withoutURL := result[lidarrBridgeView](t, call(t, h, "PUT", path+"/bridge", map[string]any{"enabled": true}, 200, admin))
	if !withoutURL.Enabled || withoutURL.Newznab.URL != "" || withoutURL.SABnzbd.Host != "" {
		t.Fatal("expected bridge to enable without a configured URL")
	}
	call(t, h, "GET", caps, nil, 200, nil)
	view := result[lidarrBridgeView](t, call(t, h, "PUT", path+"/bridge", settings, 200, admin))
	if !view.Enabled || view.Newznab.URL != "http://soulseekarr:8842" || view.SetupAlbum != "Night Atlas" ||
		view.Newznab.APIKey != initial.Newznab.APIKey || view.SABnzbd.APIKey != initial.SABnzbd.APIKey {
		t.Fatal("the bridge settings or existing API keys were lost")
	}
	delete(settings, "base_url")
	settings["setup_album"] = "Morning Atlas"
	updated := result[lidarrBridgeView](t, call(t, h, "PUT", path+"/bridge", settings, 200, admin))
	if updated.Newznab.URL != view.Newznab.URL || updated.SetupAlbum != "Morning Atlas" {
		t.Fatal("saving the test album changed the existing URL override")
	}
	call(t, h, "GET", caps, nil, 200, nil)
	call(t, h, "GET", version, nil, 200, nil)
	call(t, h, "GET", newznabPath+"?t=caps", nil, 401, nil)

	h, err := New(a, "test", http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	restored := result[settingsView](t, call(t, h, "GET", path, nil, 200, admin)).Bridge
	if restored.Newznab.URL != view.Newznab.URL || restored.SetupAlbum != "Morning Atlas" {
		t.Fatal("the updated bridge settings were lost after restart")
	}
	call(t, h, "GET", caps, nil, 200, nil)
	settings["enabled"] = false
	call(t, h, "PUT", path+"/bridge", settings, 200, admin)
	call(t, h, "GET", caps, nil, 404, nil)
	call(t, h, "GET", version, nil, 404, nil)
	call(t, h, "POST", sabnzbdPath+"?mode=addfile", nil, 404, nil)
	settings["base_url"] = ""
	cleared := result[lidarrBridgeView](t, call(t, h, "PUT", path+"/bridge", settings, 200, admin))
	if cleared.Newznab.URL != "" || cleared.SABnzbd.Host != "" {
		t.Fatal("an explicit empty URL should restore the default download links")
	}
}

type lidarrPeerFixture struct {
	engine.Demo
	searches *atomic.Int32
	denyMP3  *atomic.Bool
	start    <-chan struct{}
}

func (f lidarrPeerFixture) Search(token uint32, query string) error {
	f.searches.Add(1)
	for _, peer := range []string{"lossless", "lossless-alt", "mp3", "incomplete"} {
		files, _ := f.Browse(context.Background(), peer)
		f.Hooks.Result(engine.Reply{Peer: peer, Token: token, Files: files[:1], Free: true})
	}
	return nil
}

func (f lidarrPeerFixture) Browse(_ context.Context, peer string) ([]engine.File, error) {
	ext, track := ".flac", "02"
	if peer == "mp3" {
		ext = ".mp3"
	}
	if peer == "incomplete" {
		track = "03"
	}
	return []engine.File{{Path: `Fixture\Juniper Static\Night Atlas\01. First Light` + ext, Size: 16},
		{Path: `Fixture\Juniper Static\Night Atlas\` + track + `. Meridian` + ext, Size: 16}}, nil
}

func (f lidarrPeerFixture) Download(ctx context.Context, peer string, file engine.File, offset int64, writer io.Writer, state func(string)) error {
	state("remote_queued")
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-f.start:
	}
	if peer == "mp3" && f.denyMP3.Load() {
		return engine.ErrDenied
	}
	state("transferring")
	_, err := writer.Write(bytes.Repeat([]byte{31}, int(file.Size-offset)))
	return err
}

func TestLidarrBridgeSearchGrabAndRestart(t *testing.T) {
	t.Setenv(config.DownloadDirEnv, "")
	t.Setenv(config.ShareRootsEnv, "")
	t.Setenv(config.AdminUsernameEnv, "")
	t.Setenv(config.AdminPasswordEnv, "")
	t.Setenv(config.PeerPortEnv, "")
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cfg.Storage.Database = filepath.Join(dir, "state.db")
	cfg.Transfers.IncompleteDir = filepath.Join(dir, "parts")
	cfg.Transfers.CompletedDir = filepath.Join(dir, "complete")
	cfg.Transfers.ReserveBytes = 0
	cfg.LidarrBridge = config.LidarrBridge{Enabled: true, SearchTimeout: time.Second,
		SetupArtist: "Juniper Static", SetupAlbum: "Night Atlas", IndexerKey: "indexer-fixture-key", DownloadKey: "sabnzbd-fixture-key"}
	var searches atomic.Int32
	var denyMP3 atomic.Bool
	start := make(chan struct{})
	open := func() (http.Handler, *app.Service, func()) {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		a, err := app.Open(ctx, cfg)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		a.Start(lidarrPeerFixture{Demo: engine.Demo{Ctx: ctx, Hooks: a.Hooks()}, searches: &searches, denyMP3: &denyMP3, start: start})
		h, err := New(a, "test", http.NotFoundHandler())
		if err != nil {
			cancel()
			_ = a.Close()
			t.Fatal(err)
		}
		return h, a, func() { cancel(); _ = a.Close() }
	}
	h, a, stop := open()
	defer func() { stop() }()
	call(t, h, "GET", newznabPath+"?t=caps&apikey="+cfg.LidarrBridge.DownloadKey, nil, 401, nil)
	call(t, h, "GET", sabnzbdPath+"?mode=version&apikey="+cfg.LidarrBridge.IndexerKey, nil, 401, nil)
	call(t, h, "GET", newznabPath+"?t=caps&apikey="+cfg.LidarrBridge.IndexerKey, nil, 200, nil)
	call(t, h, "GET", sabnzbdPath+"?mode=get_config&apikey="+cfg.LidarrBridge.DownloadKey, nil, 200, nil)
	feedURL := newznabPath + "?apikey=" + cfg.LidarrBridge.IndexerKey + "&t=music"
	type item struct {
		Title     string `xml:"title"`
		Enclosure struct {
			URL string `xml:"url,attr"`
		} `xml:"enclosure"`
	}
	readFeed := func(target string) []item {
		t.Helper()
		var feed struct {
			Items []item `xml:"channel>item"`
		}
		response := call(t, h, "GET", target, nil, 200, nil)
		if err := xml.Unmarshal(response.Body.Bytes(), &feed); err != nil {
			t.Fatal(err)
		}
		return feed.Items
	}
	if items := readFeed(feedURL); len(items) != 3 {
		t.Fatalf("expected only the complete FLAC and MP3 results, got %+v", items)
	}
	flac := readFeed(feedURL + "&artist=Juniper+Static&album=Night+Atlas&cat=3040&limit=1")
	if len(flac) != 1 || !strings.HasPrefix(flac[0].Title, "Juniper Static - Night Atlas [FLAC] [SSK") || searches.Load() != 1 {
		t.Fatalf("incorrect FLAC results or search cache: %+v, searches=%d", flac, searches.Load())
	}
	if items := readFeed(feedURL + "&artist=Juniper+Static&album=Night+Atlas&cat=3040&limit=1&offset=1"); len(items) != 1 || items[0].Title == flac[0].Title {
		t.Fatalf("the alternative FLAC source should have its own release title: %+v", items)
	}
	if items := readFeed(feedURL + "&artist=Juniper+Static&album=Night+Atlas&cat=3040&limit=1&offset=2"); len(items) != 0 {
		t.Fatalf("unexpected second page: %+v", items)
	}
	indexerURL, err := url.Parse("https://music.example/soulseekarr" + feedURL)
	if err != nil {
		t.Fatal(err)
	}
	link, err := indexerURL.Parse(flac[0].Enclosure.URL)
	if err != nil || link.Host != indexerURL.Host || link.Scheme != indexerURL.Scheme || link.Path != indexerURL.Path || link.Query().Get("t") != "get" {
		t.Fatalf("enclosure did not resolve to the indexer download URL: %v, %v", link, err)
	}
	downloadPath := newznabPath + "?" + link.RawQuery
	stop()
	h, a, stop = open()
	nzb := call(t, h, "GET", downloadPath, nil, 200, nil).Body.Bytes()
	if len(a.Jobs()) != 0 {
		t.Fatal("fetching the NZB queued a job")
	}
	add := func(data []byte) *httptest.ResponseRecorder {
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		part, _ := writer.CreateFormFile("name", "release.nzb")
		_, _ = part.Write(data)
		_ = writer.Close()
		req := httptest.NewRequest("POST", sabnzbdPath+"?mode=addfile&cat="+app.LidarrCategory+"&apikey="+cfg.LidarrBridge.DownloadKey, &body)
		req.Header.Set("Content-Type", writer.FormDataContentType())
		response := httptest.NewRecorder()
		h.ServeHTTP(response, req)
		return response
	}
	if invalid := add(append(bytes.Clone(nzb), []byte("<extra/>")...)); invalid.Code != 400 {
		t.Fatalf("malformed NZB returned %d", invalid.Code)
	}
	type submission struct {
		IDs []string `json:"nzo_ids"`
	}
	accepted := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() { accepted <- add(nzb) }()
	}
	firstRaw, secondRaw := <-accepted, <-accepted
	if firstRaw.Code != 200 || secondRaw.Code != 200 {
		t.Fatalf("submissions failed: %s / %s", firstRaw.Body, secondRaw.Body)
	}
	first, second := result[submission](t, firstRaw), result[submission](t, secondRaw)
	if len(first.IDs) != 1 || len(second.IDs) != 1 || first.IDs[0] != second.IDs[0] || len(a.Jobs()) != 1 {
		t.Fatalf("duplicate or missing job: %+v / %+v", first, second)
	}
	id := first.IDs[0]
	sabURL := sabnzbdPath + "?apikey=" + cfg.LidarrBridge.DownloadKey + "&mode="
	type queue struct {
		Queue struct{ Slots []sabQueueSlot }
	}
	queued := result[queue](t, call(t, h, "GET", sabURL+"queue", nil, 200, nil))
	if len(queued.Queue.Slots) != 1 || queued.Queue.Slots[0].ID != id || queued.Queue.Slots[0].RemainingMiB <= 0 {
		t.Fatalf("unexpected queue: %+v", queued)
	}
	if _, err := a.DB.Exec("UPDATE lidarr_releases SET expires=0"); err != nil {
		t.Fatal(err)
	}
	stop()
	h, a, stop = open()
	call(t, h, "GET", downloadPath, nil, 410, nil)
	replayed := add(nzb)
	if replayed.Code != 200 || !strings.Contains(replayed.Body.String(), id) {
		t.Fatalf("could not replay after expiry and restart: %s", replayed.Body)
	}
	close(start)
	type history struct {
		History struct{ Slots []sabHistorySlot }
	}
	var completed []sabHistorySlot
	eventually(t, func() bool {
		completed = result[history](t, call(t, h, "GET", sabURL+"history", nil, 200, nil)).History.Slots
		return len(completed) != 0
	})
	if len(completed) != 1 || completed[0].ID != id || completed[0].Status != "Completed" || completed[0].Bytes != 32 ||
		!strings.HasPrefix(completed[0].Storage, filepath.Join(cfg.Transfers.CompletedDir, app.LidarrDirectory)+string(filepath.Separator)) {
		t.Fatalf("unexpected history: %+v", completed)
	}
	files, err := os.ReadDir(completed[0].Storage)
	if err != nil || len(files) != 2 {
		t.Fatalf("selected tracks were not finalized: %v, %v", files, err)
	}
	remove := sabURL + "history&name=delete&value=" + id
	call(t, h, "GET", remove+"&del_files=1", nil, 200, nil)
	call(t, h, "GET", remove+"&del_files=0", nil, 200, nil)
	call(t, h, "GET", remove+"&del_files=0", nil, 200, nil)
	stop()
	h, a, stop = open()
	if slots := result[history](t, call(t, h, "GET", sabURL+"history", nil, 200, nil)).History.Slots; len(slots) != 0 {
		t.Fatalf("removed history returned after restart: %+v", slots)
	}
	if _, err := os.Stat(completed[0].Storage); err != nil {
		t.Fatal("metadata removal changed the download folder:", err)
	}

	mp3 := readFeed(feedURL + "&artist=Juniper+Static&album=Night+Atlas&cat=3010")
	if len(mp3) != 1 {
		t.Fatalf("expected the refreshed MP3 result, got %+v", mp3)
	}
	mp3Link, err := url.Parse(mp3[0].Enclosure.URL)
	if err != nil {
		t.Fatal(err)
	}
	denyMP3.Store(true)
	response := add(call(t, h, "GET", newznabPath+"?"+mp3Link.RawQuery, nil, 200, nil).Body.Bytes())
	if response.Code != 200 {
		t.Fatalf("MP3 submission failed: %s", response.Body)
	}
	mp3ID := result[submission](t, response).IDs[0]
	eventually(t, func() bool {
		queued := result[queue](t, call(t, h, "GET", sabURL+"queue", nil, 200, nil)).Queue.Slots
		historySlots := result[history](t, call(t, h, "GET", sabURL+"history", nil, 200, nil)).History.Slots
		jobID, _ := strings.CutPrefix(mp3ID, sabIDPrefix)
		job, err := a.Job(jobID)
		return err == nil && job.Status == "retry_wait" && len(queued) == 1 && queued[0].ID == mp3ID && len(historySlots) == 0
	})
	denyMP3.Store(false)
	eventually(t, func() bool {
		slots := result[history](t, call(t, h, "GET", sabURL+"history", nil, 200, nil)).History.Slots
		return len(slots) == 1 && slots[0].ID == mp3ID && slots[0].Status == "Completed"
	})

	if _, err := a.DB.Exec("UPDATE lidarr_releases SET expires=0"); err != nil {
		t.Fatal(err)
	}
	stop()
	h, a, stop = open()
	denyMP3.Store(true)
	retryFeed := readFeed(feedURL + "&artist=Juniper+Static&album=Night+Atlas&cat=3010")
	if len(retryFeed) != 1 {
		t.Fatalf("expected the MP3 result for the cancel check, got %+v", retryFeed)
	}
	retryLink, err := url.Parse(retryFeed[0].Enclosure.URL)
	if err != nil {
		t.Fatal(err)
	}
	canceled := add(call(t, h, "GET", newznabPath+"?"+retryLink.RawQuery, nil, 200, nil).Body.Bytes())
	if canceled.Code != 200 {
		t.Fatalf("cancel-check submission failed: %s", canceled.Body)
	}
	cancelID := result[submission](t, canceled).IDs[0]
	if cancelID == mp3ID {
		t.Fatal("cancel check reused the completed MP3 grab")
	}
	jobID, _ := strings.CutPrefix(cancelID, sabIDPrefix)
	eventually(t, func() bool {
		job, err := a.Job(jobID)
		return err == nil && job.Status == "retry_wait"
	})
	if _, err := a.Action(jobID, "cancel"); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool {
		slots := result[history](t, call(t, h, "GET", sabURL+"history", nil, 200, nil)).History.Slots
		for _, slot := range slots {
			if slot.ID == cancelID {
				return slot.Status == "Failed" && slot.Error == "Canceled in Soulseekarr."
			}
		}
		return false
	})
}
