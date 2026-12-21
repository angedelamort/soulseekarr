package api

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"soulseekarr/internal/app"
	"soulseekarr/internal/engine"
)

type check struct {
	Name    string     `json:"name"`
	Status  string     `json:"status"`
	Checked *time.Time `json:"checked_at"`
	Success *time.Time `json:"last_success_at,omitempty"`
	Code    string     `json:"code"`
	Message string     `json:"message"`
	Action  string     `json:"action,omitempty"`
	Port    int        `json:"port,omitempty"`
	Free    *uint64    `json:"free_bytes,omitempty"`
	Reserve *uint64    `json:"reserve_bytes,omitempty"`
}
type snapshot struct {
	downloadFolder string
	soulseek       engine.Status
	shareCount     int
	shareScanning  bool
	shareScanAt    time.Time
	Observed       time.Time `json:"observed_at"`
	Version        string    `json:"version"`
	Platform       string    `json:"platform"`
	Checks         []check   `json:"checks"`
	Transfers      counts    `json:"transfers"`
	Issues         []issue   `json:"recent_issues"`
}
type issue struct {
	Code     string    `json:"code"`
	Message  string    `json:"message"`
	Transfer string    `json:"transfer_id"`
	Observed time.Time `json:"observed_at"`
}
type counts struct {
	Active    int   `json:"active"`
	Queued    int   `json:"queued"`
	Attention int   `json:"needs_attention"`
	Rate      int64 `json:"bytes_per_second"`
}
type checkRun struct {
	ID        string     `json:"id"`
	Status    string     `json:"status"`
	Requested time.Time  `json:"requested_at"`
	Finished  *time.Time `json:"finished_at,omitempty"`
	Result    *snapshot  `json:"result,omitempty"`
}

func transferGroup(j app.Job) string {
	switch j.Status {
	case "negotiating", "file_connecting", "transferring", "verifying":
		return "active"
	case "remote_queued":
		if slices.ContainsFunc(j.Files, func(f app.JobFile) bool { return f.Status == "completed" }) {
			return "active"
		}
	case "failed":
		return "needs_attention"
	case "completed":
		if j.Archived {
			return "history"
		}
		return "completed"
	case "canceled":
		return "history"
	}
	return "queued"
}

func transferCounts(jobs []app.Job) counts {
	var c counts
	for _, j := range jobs {
		switch transferGroup(j) {
		case "active":
			c.Active++
		case "queued":
			c.Queued++
		case "needs_attention":
			c.Attention++
		}
		for _, f := range j.Files {
			c.Rate += f.Rate
		}
	}
	return c
}
func (s *Server) checkSnapshot(probe bool) snapshot {
	now := time.Now().UTC()
	jobs := s.app.Jobs()
	ss := s.app.Network.Status()
	o := snapshot{Observed: now, Version: s.version, Platform: runtime.GOOS + "/" + runtime.GOARCH, Transfers: transferCounts(jobs), Issues: []issue{}, downloadFolder: s.app.DownloadFolder(), soulseek: ss}
	add := func(n, state, code, msg string) *check {
		c := check{Name: n, Status: state, Code: code, Message: msg, Checked: &now}
		o.Checks = append(o.Checks, c)
		return &o.Checks[len(o.Checks)-1]
	}
	add("service_ready", "passed", "ready", "The daemon and its database are available.")
	switch ss.State {
	case "connected":
		add("soulseek_session", "passed", "connected", "Signed in to Soulseek.").Success = ss.LastSuccess
	case "demo":
		add("soulseek_session", "not_configured", "demo", "Demo files are served locally.")
	case "not_configured":
		add("soulseek_session", "not_configured", "missing_credentials", "Configure a Soulseek username and password.").Action = "Open Settings → General and connect the Soulseek account."
	case "login_rejected":
		add("soulseek_session", "failed", "login_rejected", "Soulseek rejected the sign-in.").Action = "Check the Soulseek username and password in Settings → General."
	default:
		add("soulseek_session", "warning", ss.State, "Soulseek is currently offline.").Success = ss.LastSuccess
	}
	if ss.Port > 0 {
		add("peer_listener", "passed", "listening", "The inbound peer socket is listening.").Port = ss.Port
	} else if ss.Listener == "failed" {
		add("peer_listener", "failed", "bind_failed", "The configured peer port could not be opened.").Action = "Check for a conflicting service or configure another peer port."
	} else {
		add("peer_listener", "not_configured", "inactive", "No peer socket is listening.")
	}
	o.Checks = append(o.Checks, s.peerReachability(ss, probe))
	if probe {
		for _, role := range []struct{ name, path string }{{"database_storage", filepath.Dir(s.app.Config.Storage.Database)}, {"download_storage", o.downloadFolder}, {"partial_storage", s.app.IncompleteFolder()}} {
			f, err := os.CreateTemp(role.path, ".soulseekarr-check-*")
			if err != nil {
				add(role.name, "failed", "permission_denied", "The configured folder could not be written.").Action = "Check the mount and service account permissions."
				continue
			}
			name := f.Name()
			closeErr := f.Close()
			removeErr := os.Remove(name)
			if closeErr != nil || removeErr != nil {
				add(role.name, "failed", "write_failed", "The storage write probe did not finish.")
				continue
			}
			if free, e := app.FreeBytes(role.path); e == nil {
				state, code, msg := "passed", "writable", "The configured folder is writable."
				reserve := s.app.Config.Transfers.ReserveBytes
				if role.name != "database_storage" && free < reserve {
					state, code, msg = "warning", "low_space", "Available space is below the download reserve."
				}
				c := add(role.name, state, code, msg)
				c.Free = &free
				if role.name != "database_storage" {
					c.Reserve = &reserve
				}
			} else {
				add(role.name, "warning", "space_unknown", "The folder is writable. Free space could not be measured.")
			}
		}
	} else {
		add("download_storage", "unknown", "unchecked", "Run setup checks to verify storage access.").Checked = nil
	}
	scanning, roots, _ := s.app.Shares()
	o.shareScanning = scanning
	for _, root := range roots {
		o.shareCount += root.Count
		if root.Checked != nil && root.Checked.After(o.shareScanAt) {
			o.shareScanAt = *root.Checked
		}
	}
	switch {
	case scanning:
		add("share_index", "warning", "scanning", "The share scan is running.")
	case len(roots) == 0:
		add("share_index", "not_configured", "no_shares", "No folders are shared.")
	default:
		state, code, msg := "passed", "indexed", "Share folders have been indexed."
		for _, root := range roots {
			if root.Status == "failed" || root.Status == "partial" {
				state, code, msg = "warning", "share_incomplete", "One or more share roots could not be fully indexed."
				break
			}
		}
		add("share_index", state, code, msg)
	}
	o.Checks = append(o.Checks, s.sharePublication(ss, scanning, o.shareCount, probe),
		s.shareDiscoverability(s.app.Network.Status(), scanning, o.shareCount, time.Now().UTC()))
	lidarr := s.lidarr.current()
	if lidarr.URL == "" || lidarr.Key == "" {
		add("lidarr_path", "not_configured", "not_configured", "No Lidarr integration is configured.")
	} else if probe {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		_, err := s.lidarr.check(ctx, lidarr)
		cancel()
		if err == nil {
			add("lidarr_connection", "passed", "connected", "Lidarr accepted the API key and returned its library roots.")
		} else {
			add("lidarr_connection", "failed", "connection_failed", "Lidarr could not be checked. Verify the URL, key, and library root.")
		}
		add("lidarr_path", "unknown", "unverified", "Lidarr checks the completed folder when an import is requested.").Checked = nil
	} else {
		add("lidarr_connection", "unknown", "unchecked", "Run setup checks to verify the configured Lidarr connection.").Checked = nil
	}
	for _, j := range jobs {
		if j.Status == "failed" && len(o.Issues) < 20 {
			o.Issues = append(o.Issues, issue{"download_failed", j.Error, j.ID, j.Updated})
		}
	}
	return o
}
func (s *Server) snapshot(w http.ResponseWriter, r *http.Request) {
	s.checks.mu.Lock()
	x := s.checks.snapshot
	s.checks.mu.Unlock()
	now := s.checkSnapshot(false)
	now.Checks = append([]check(nil), now.Checks...)
	sameSession := sameSoulseekSession(now.soulseek, x.soulseek)
	for i := 0; i < len(now.Checks); i++ {
		name := now.Checks[i].Name
		if (name == "download_storage" && now.downloadFolder == x.downloadFolder) || name == "lidarr_connection" ||
			(name == "peer_reachability" && sameSession) ||
			(name == "share_publication" && sameSession && !now.shareScanning && !x.shareScanning && now.shareCount == x.shareCount && now.shareScanAt.Equal(x.shareScanAt)) {
			for _, old := range x.Checks {
				if old.Name == now.Checks[i].Name && old.Checked != nil {
					now.Checks[i] = old
				}
			}
		}
	}
	for _, old := range x.Checks {
		if old.Name == "database_storage" || old.Name == "partial_storage" {
			now.Checks = append(now.Checks, old)
		}
	}
	jsonOut(w, 200, now)
}
func (s *Server) startChecks(w http.ResponseWriter, r *http.Request) {
	d := &s.checks
	d.mu.Lock()
	if d.running != "" {
		x := *d.runs[d.running]
		d.mu.Unlock()
		w.Header().Set("Location", "/api/v1/diagnostics/checks/"+x.ID)
		jsonOut(w, 202, x)
		return
	}
	now := time.Now().UTC()
	if now.Sub(d.last) < 3*time.Second {
		d.mu.Unlock()
		w.Header().Set("Retry-After", "3")
		problem(w, r, 429, "rate_limited", "Wait before running another check.")
		return
	}
	for id, run := range d.runs {
		if now.Sub(run.Requested) > 2*time.Minute {
			delete(d.runs, id)
		}
	}
	if len(d.runs) >= 16 {
		var oldest *checkRun
		for _, run := range d.runs {
			if oldest == nil || run.Requested.Before(oldest.Requested) {
				oldest = run
			}
		}
		delete(d.runs, oldest.ID)
	}
	x := checkRun{ID: app.ID(), Status: "running", Requested: now}
	d.runs[x.ID] = &x
	d.running, d.last = x.ID, now
	initial := x
	d.mu.Unlock()
	go func() {
		result := s.checkSnapshot(true)
		finished := time.Now().UTC()
		d.mu.Lock()
		x.Status, x.Finished, x.Result = "completed", &finished, &result
		d.snapshot, d.running = result, ""
		d.mu.Unlock()
		s.app.Events.Publish("diagnostics.completed", initial.ID, nil)
	}()
	w.Header().Set("Location", "/api/v1/diagnostics/checks/"+initial.ID)
	jsonOut(w, 202, initial)
}
func (s *Server) getChecks(w http.ResponseWriter, r *http.Request) {
	s.checks.mu.Lock()
	x := s.checks.runs[r.PathValue("id")]
	if x == nil || time.Since(x.Requested) > 2*time.Minute {
		s.checks.mu.Unlock()
		fail(w, r, app.ErrMissing)
		return
	}
	v := *x
	s.checks.mu.Unlock()
	jsonOut(w, 200, v)
}
