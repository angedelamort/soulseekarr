package api

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"soulseekarr/internal/config"
	"soulseekarr/internal/engine"
)

type shareDiagnosticFixture struct {
	soulseekFixture
	portOpen    bool
	publication engine.SharePublication
}

func (f *shareDiagnosticFixture) CheckPeerPort(context.Context) (bool, error) {
	return f.portOpen, nil
}

func (f *shareDiagnosticFixture) CheckSharePublication(context.Context) (engine.SharePublication, error) {
	return f.publication, nil
}

func TestShareDiagnostics(t *testing.T) {
	shared := t.TempDir()
	if err := os.WriteFile(filepath.Join(shared, "fixture.txt"), []byte("shared fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	connected := time.Now().UTC()
	counts := engine.ShareCounts{Files: 1, Folders: 1}
	fixture := &shareDiagnosticFixture{
		soulseekFixture: soulseekFixture{status: engine.Status{State: "connected", Username: "fixture", Listener: "listening", Port: 50300, Distributed: true, LastSuccess: &connected}},
		portOpen:        true,
		publication:     engine.SharePublication{Indexed: counts, Reported: counts},
	}
	h, a := testServerWithNetwork(t, true, func(d engine.Demo) engine.Network {
		fixture.Demo = d
		return fixture
	}, func(c *config.Config) {
		c.Sharing.Roots = []config.Share{{Name: "fixture", Path: shared}}
	})
	eventually(t, func() bool {
		scanning, roots, _ := a.Shares()
		return !scanning && len(roots) == 1 && roots[0].Count == 1
	})
	admin := map[string]string{"Authorization": "Bearer fixture-admin-key"}
	lookup := func(s snapshot, name string) check {
		t.Helper()
		index := slices.IndexFunc(s.Checks, func(c check) bool { return c.Name == name })
		if index == -1 {
			t.Fatalf("missing check %s", name)
		}
		return s.Checks[index]
	}
	get := func() snapshot {
		return result[snapshot](t, call(t, h, "GET", "/api/v1/diagnostics", nil, 200, admin))
	}
	before := get()
	for _, name := range []string{"peer_reachability", "share_publication", "share_discoverability"} {
		if c := lookup(before, name); c.Status != "unknown" {
			t.Fatalf("unverified %s should be unknown: %+v", name, c)
		}
	}
	run := result[checkRun](t, call(t, h, "POST", "/api/v1/diagnostics/checks", nil, 202, admin))
	eventually(t, func() bool {
		return result[checkRun](t, call(t, h, "GET", "/api/v1/diagnostics/checks/"+run.ID, nil, 200, admin)).Status == "completed"
	})
	checked := get()
	for _, name := range []string{"peer_reachability", "share_publication"} {
		if c := lookup(checked, name); c.Status != "passed" || c.Checked == nil {
			t.Fatalf("expected verified cached check %s: %+v", name, c)
		}
	}
	searchTime := time.Now().UTC()
	fixture.mu.Lock()
	fixture.status.LastShareSearch = &searchTime
	fixture.mu.Unlock()
	if c := lookup(get(), "share_discoverability"); c.Status != "passed" || c.Success == nil || !c.Success.Equal(searchTime) {
		t.Fatalf("successful peer search was not shown: %+v", c)
	}
	_, rootsBefore, _ := a.Shares()
	a.Rescan()
	eventually(t, func() bool {
		scanning, roots, _ := a.Shares()
		return !scanning && len(roots) == 1 && roots[0].Checked.After(*rootsBefore[0].Checked)
	})
	if c := lookup(get(), "share_publication"); c.Status != "unknown" {
		t.Fatalf("stale publication check after rescan: %+v", c)
	}
	reconnected := connected.Add(time.Second)
	fixture.mu.Lock()
	fixture.status.LastSuccess = &reconnected
	fixture.status.LastShareSearch = nil
	fixture.mu.Unlock()
	for _, name := range []string{"peer_reachability", "share_publication", "share_discoverability"} {
		if c := lookup(get(), name); c.Status != "unknown" {
			t.Fatalf("stale check after reconnect: %+v", c)
		}
	}
}
