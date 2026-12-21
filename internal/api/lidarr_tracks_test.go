package api

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"soulseekarr/internal/app"
	"soulseekarr/internal/config"
	"soulseekarr/internal/engine"
)

type lidarrTrackFixture struct {
	engine.Demo
	listings map[string][]engine.File
}

type broadSearchFixture struct {
	engine.Demo
}

const broadSearchFolder = `Music\aespa\aespa - LEMONADE - The 2nd Album - Album (2026) (320)`

func (f broadSearchFixture) Search(token uint32, query string) error {
	if query == "aespa" {
		files, _ := f.Browse(context.Background(), "fixture")
		f.Hooks.Result(engine.Reply{Peer: "fixture", Token: token, Free: true, Files: append(files,
			engine.File{Path: `Music\aespa\Armageddon\01. First.mp3`, Size: 16},
			files[0])})
	}
	return nil
}

func (f broadSearchFixture) Browse(context.Context, string) ([]engine.File, error) {
	return []engine.File{{Path: broadSearchFolder + `\01. First.mp3`, Size: 16},
		{Path: broadSearchFolder + `\02. Second.mp3`, Size: 16}}, nil
}

func (f broadSearchFixture) BrowseFolder(ctx context.Context, peer, folder string) ([]engine.File, error) {
	return f.Browse(ctx, peer)
}

func TestSearchAndLidarrRecoverFromEmptyMultiwordSearch(t *testing.T) {
	h, a := testServerWithNetwork(t, true, func(demo engine.Demo) engine.Network {
		return broadSearchFixture{Demo: demo}
	}, func(c *config.Config) {
		c.LidarrBridge = config.LidarrBridge{Enabled: true, SearchTimeout: 2 * time.Second,
			IndexerKey: "indexer-fixture-key", DownloadKey: "sabnzbd-fixture-key"}
	})
	admin := map[string]string{"Authorization": "Bearer fixture-admin-key"}
	search := result[app.SearchInfo](t, call(t, h, "POST", "/api/v1/searches", app.SearchRequest{Query: "aespa LEMONADE", Timeout: 2}, 202, admin))
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		info, err := a.Search(search.ID, false)
		if err != nil {
			t.Fatal(err)
		}
		if info.Status == "finished" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	page := result[app.Page](t, call(t, h, "GET", "/api/v1/searches/"+search.ID+"/results", nil, 200, admin))
	if page.Search.Query != "aespa LEMONADE" || page.Total != 2 {
		t.Fatalf("expected the two matching files, got %+v", page)
	}
	response := call(t, h, "GET", newznabPath+"?apikey=indexer-fixture-key&t=music&artist=aespa&album=LEMONADE", nil, 200, nil)
	var feed struct {
		Titles []string `xml:"channel>item>title"`
	}
	if err := xml.Unmarshal(response.Body.Bytes(), &feed); err != nil {
		t.Fatal(err)
	}
	if len(feed.Titles) != 1 || !strings.HasPrefix(feed.Titles[0], "aespa - LEMONADE [MP3]") {
		t.Fatalf("expected matching album release, got %v", feed.Titles)
	}
}

func (f lidarrTrackFixture) Search(token uint32, _ string) error {
	for peer, files := range f.listings {
		f.Hooks.Result(engine.Reply{Peer: peer, Token: token, Files: files[:1], Free: true})
	}
	return nil
}

func (f lidarrTrackFixture) Browse(_ context.Context, peer string) ([]engine.File, error) {
	if peer == "complete" || peer == "partial" {
		return f.listings[peer], engine.ErrBrowsePartial
	}
	return f.listings[peer], nil
}

func (f lidarrTrackFixture) BrowseFolder(_ context.Context, peer, folder string) ([]engine.File, error) {
	if peer == "complete" && folder == `Music/Juniper Static/Night Atlas [2019] [FLAC 24-bit 96kHz]/FLAC` {
		return f.listings[peer], nil
	}
	return nil, engine.ErrBrowseUnreachable
}

func TestLidarrSearchChecksAlbumTracks(t *testing.T) {
	files := func(names ...string) []engine.File {
		var listing []engine.File
		for _, name := range names {
			listing = append(listing, engine.File{Path: `Music\Juniper Static\Night Atlas [2019] [FLAC 24-bit 96kHz]\FLAC\` + name + ".flac", Size: 16})
		}
		return listing
	}
	h, _ := testServerWithNetwork(t, true, func(demo engine.Demo) engine.Network {
		return lidarrTrackFixture{Demo: demo, listings: map[string][]engine.File{
			"complete":  files("01) Juniper Static - First Light", "Juniper Static - 02 - 99 Problems", "Juniper Static - Last Light!"),
			"partial":   files("01 - First Light", "02 - 99 Problems", "03 - Last Light"),
			"truncated": files("01. First Light", "02. 99 Problems"),
			"wrong":     files("01. First Light", "02. 99 Problems", "03. First Light"),
			"gaps":      files("01. First Light", "02. 99 Problems", "04. Meridian", "05. Sun", "08. Moon"),
		}}
	}, func(c *config.Config) {
		c.LidarrBridge = config.LidarrBridge{Enabled: true, SearchTimeout: time.Second,
			IndexerKey: "indexer-fixture-key", DownloadKey: "sabnzbd-fixture-key"}
	})
	var lookups atomic.Int32
	var unavailable atomic.Bool
	lidarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "catalog-api-key" {
			t.Error("the catalog request must use the saved Lidarr API key")
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/lidarr/api/v1/system/status":
			fmt.Fprint(w, `{"version":"3.1.6.5079"}`)
		case "/lidarr/api/v1/rootfolder":
			fmt.Fprint(w, `[]`)
		case "/lidarr/api/v1/parse":
			lookups.Add(1)
			if got := r.URL.Query().Get("title"); got != "Juniper Static - Night Atlas (2019) [FLAC]" {
				t.Errorf("unexpected release title %q", got)
			}
			fmt.Fprint(w, `{"artist":{"artistName":"Juniper Static"},"albums":[{"id":21,"title":"Night Atlas","releases":[{"id":30,"trackCount":2,"monitored":false},{"id":31,"trackCount":3,"monitored":true}]}]}`)
		case "/lidarr/api/v1/track":
			if got := r.URL.Query().Get("albumReleaseId"); got != "31" {
				t.Errorf("unexpected selected release ID %q", got)
			}
			if unavailable.Load() {
				http.Error(w, "Offline", http.StatusServiceUnavailable)
				return
			}
			fmt.Fprint(w, `[{"albumId":21,"mediumNumber":1,"trackNumber":"1","title":"First Light"},
				{"albumId":21,"mediumNumber":1,"trackNumber":"2","title":"99 Problems"},
				{"albumId":21,"mediumNumber":1,"trackNumber":"3","title":"Last Light"}]`)
		default:
			t.Errorf("unexpected catalog request %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer lidarr.Close()
	readFeed := func(query string) []string {
		t.Helper()
		response := call(t, h, "GET", newznabPath+"?apikey=indexer-fixture-key&"+query, nil, 200, nil)
		var feed struct {
			Titles []string `xml:"channel>item>title"`
		}
		if err := xml.Unmarshal(response.Body.Bytes(), &feed); err != nil {
			t.Fatal(err)
		}
		return feed.Titles
	}
	const albumQuery = "t=music&artist=Juniper+Static&album=Night+Atlas"
	if items := readFeed(albumQuery); len(items) != 3 {
		t.Fatalf("expected fallback to reject the folder with gaps, got %v", items)
	}
	admin := map[string]string{"Authorization": "Bearer fixture-admin-key"}
	call(t, h, "PUT", "/api/v1/integrations/lidarr", lidarrConfig{URL: lidarr.URL + "/lidarr", Key: "catalog-api-key"}, 200, admin)
	if items := readFeed(albumQuery); len(items) != 2 || lookups.Load() != 1 {
		t.Fatalf("expected two complete albums and one catalog lookup, got %v and %d lookups", items, lookups.Load())
	}
	if items := readFeed("t=search&q=Juniper+Static+Night+Atlas"); len(items) != 2 {
		t.Fatalf("the text search should also use the catalog, got %v", items)
	}
	unavailable.Store(true)
	if items := readFeed("t=music&artist=Juniper+Static"); len(items) != 3 {
		t.Fatalf("expected the folder checks to run when Lidarr's track list is unavailable, got %v", items)
	}
}
