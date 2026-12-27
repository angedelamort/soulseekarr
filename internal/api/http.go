package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"soulseekarr/internal/app"
	"soulseekarr/internal/engine"
)

type Server struct {
	app     *app.Service
	version string
	auth    auth
	checks  diagnostics
	lidarr  lidarrState
	bridge  *lidarrBridge
	streams chan struct{}
}

func New(a *app.Service, version string, frontend http.Handler) (http.Handler, error) {
	s := &Server{app: a, version: version, streams: make(chan struct{}, 24)}
	if err := s.loadAuth(); err != nil {
		return nil, err
	}
	if err := s.loadLidarr(); err != nil {
		return nil, err
	}
	bridge, err := newLidarrBridge(a, &s.lidarr)
	if err != nil {
		return nil, err
	}
	s.bridge = bridge
	s.checks.runs = make(map[string]*checkRun)
	s.checks.snapshot = s.checkSnapshot(false)
	m := http.NewServeMux()
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { jsonOut(w, 200, map[string]bool{"ok": true}) })
	m.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		status := 200
		if s.app.DB.PingContext(r.Context()) != nil {
			status = 503
		}
		jsonOut(w, status, map[string]bool{"ready": status == 200})
	})
	m.HandleFunc("GET /api/v1/session", s.sessionInfo)
	m.HandleFunc("POST /api/v1/session", s.login)
	op := func(pattern string, h http.HandlerFunc) { m.HandleFunc(pattern, s.authorize("operator", h)) }
	diag := func(pattern string, h http.HandlerFunc) { m.HandleFunc(pattern, s.authorize("diagnostics", h)) }
	op("DELETE /api/v1/session", s.logout)
	op("GET /api/v1/access", s.getAccess)
	op("PUT /api/v1/access", s.changeAccess)
	op("GET /api/v1/api-keys", s.listKeys)
	op("POST /api/v1/api-keys", s.newKey)
	op("DELETE /api/v1/api-keys/{id}", s.deleteKey)
	op("GET /api/v1/status", s.status)
	op("GET /api/v1/settings/soulseek", s.getSoulseek)
	op("PUT /api/v1/settings/soulseek", s.connectSoulseek)
	op("DELETE /api/v1/settings/soulseek", s.disconnectSoulseek)
	op("GET /api/v1/settings/storage", s.getStorage)
	op("GET /api/v1/settings/traffic", s.getTraffic)
	op("PUT /api/v1/settings/traffic", s.setTraffic)
	op("PUT /api/v1/settings/storage", s.setStorageFolders)
	op("PUT /api/v1/settings/download-folder", s.setDownloadFolder)
	op("PUT /api/v1/settings/incomplete-folder", s.setIncompleteFolder)
	op("PUT /api/v1/settings/share-folders", s.setShareFolders)
	op("GET /api/v1/filesystem", s.listFilesystem)
	op("GET /api/v1/statistics", s.status)
	op("POST /api/v1/searches", s.newSearch)
	op("GET /api/v1/searches", func(w http.ResponseWriter, r *http.Request) { jsonOut(w, 200, s.app.Searches()) })
	op("GET /api/v1/searches/{id}", s.search)
	op("DELETE /api/v1/searches/{id}", s.search)
	op("GET /api/v1/searches/{id}/results", s.results)
	op("POST /api/v1/browse", s.newBrowse)
	op("GET /api/v1/browse/{id}", func(w http.ResponseWriter, r *http.Request) {
		v, e := s.app.Browse(r.PathValue("id"))
		respond(w, r, 200, v, e)
	})
	op("POST /api/v1/browse/{id}/folder", s.expandBrowse)
	op("POST /api/v1/transfers", s.queue)
	op("GET /api/v1/transfers", s.transfers)
	op("GET /api/v1/transfers/sources", func(w http.ResponseWriter, r *http.Request) {
		jsonOut(w, 200, s.app.QueuedSources(r.URL.Query().Get("peer")))
	})
	op("GET /api/v1/transfers/uploads", s.uploads)
	op("POST /api/v1/transfers/clear-completed", func(w http.ResponseWriter, r *http.Request) {
		n, err := s.app.ClearCompleted()
		respond(w, r, 200, map[string]int{"cleared": n}, err)
	})
	op("GET /api/v1/transfers/{id}", func(w http.ResponseWriter, r *http.Request) {
		v, e := s.app.Job(r.PathValue("id"))
		respond(w, r, 200, v, e)
	})
	op("POST /api/v1/transfers/{id}/{action}", s.action)
	op("POST /api/v1/transfers/{id}/files/{file}/retry", func(w http.ResponseWriter, r *http.Request) {
		v, err := s.app.RetryFile(r.PathValue("id"), r.PathValue("file"))
		respond(w, r, 200, v, err)
	})
	op("POST /api/v1/transfers/{id}/files/{file}/do-not-download", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Skip *bool `json:"do_not_download"`
		}
		if !read(w, r, &in) {
			return
		}
		if in.Skip == nil {
			fail(w, r, app.ErrInvalid)
			return
		}
		v, err := s.app.SetDoNotDownload(r.PathValue("id"), r.PathValue("file"), *in.Skip)
		respond(w, r, 200, v, err)
	})
	op("POST /api/v1/transfers/{id}/replace-release", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			SearchID string           `json:"search_id"`
			Matches  []app.TrackMatch `json:"matches"`
		}
		if !read(w, r, &in) {
			return
		}
		v, err := s.app.ReplaceRelease(r.PathValue("id"), in.SearchID, in.Matches)
		respond(w, r, 200, v, err)
	})
	op("POST /api/v1/transfers/{id}/files/{file}/replace-source", func(w http.ResponseWriter, r *http.Request) {
		var in app.ReplacementRequest
		if !read(w, r, &in) {
			return
		}
		v, err := s.app.ReplaceSource(r.PathValue("id"), r.PathValue("file"), in)
		respond(w, r, 200, v, err)
	})
	op("POST /api/v1/transfers/{id}/files/{file}/local-matches", func(w http.ResponseWriter, r *http.Request) {
		var in app.LocalMatchRequest
		if !read(w, r, &in) {
			return
		}
		v, err := s.app.LocalMatches(r.PathValue("id"), r.PathValue("file"), in)
		respond(w, r, 200, v, err)
	})
	op("GET /api/v1/shares", s.shares)
	op("GET /api/v1/chat", s.listChat)
	op("POST /api/v1/chat", s.sendChat)
	op("GET /api/v1/chat/messages", s.getChat)
	op("PUT /api/v1/chat/read", s.readChat)
	op("POST /api/v1/shares/rescan", func(w http.ResponseWriter, r *http.Request) {
		s.app.Rescan()
		jsonOut(w, 202, map[string]string{"status": "scanning"})
	})
	op("GET /api/v1/events", s.events)
	op("GET /api/v1/presets", s.presets)
	op("POST /api/v1/presets", s.savePreset)
	op("DELETE /api/v1/presets/{id}", s.removePreset)
	op("GET /api/v1/integrations/lidarr", s.getLidarr)
	op("PUT /api/v1/integrations/lidarr", s.changeLidarr)
	op("DELETE /api/v1/integrations/lidarr", s.removeLidarr)
	op("POST /api/v1/integrations/lidarr/test", s.changeLidarr)
	op("PUT /api/v1/integrations/lidarr/bridge", s.bridge.change)
	op("GET /api/v1/transfers/{id}/files/{file}/content", s.transferFile)
	diag("GET /api/v1/diagnostics", s.snapshot)
	diag("POST /api/v1/diagnostics/checks", s.startChecks)
	diag("GET /api/v1/diagnostics/checks/{id}", s.getChecks)
	m.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { fail(w, r, app.ErrMissing) })
	s.bridge.register(m)
	if s.app.Config.MCP.Enabled {
		m.Handle("/mcp", s.mcpHandler())
	}
	m.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			problem(w, r, 405, "method_not_allowed", "This endpoint serves the web interface.")
			return
		}
		frontend.ServeHTTP(w, r)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("X-Request-Id", app.ID())
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
			r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		}
		m.ServeHTTP(w, r)
	}), nil
}
func jsonOut(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func problem(w http.ResponseWriter, _ *http.Request, status int, code, message string) {
	jsonOut(w, status, map[string]string{"code": code, "message": message, "request_id": w.Header().Get("X-Request-Id")})
}
func fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, app.ErrInvalid):
		problem(w, r, 400, "invalid_request", err.Error())
	case errors.Is(err, app.ErrMissing):
		problem(w, r, 404, "not_found", "This item does not exist or has expired.")
	case errors.Is(err, app.ErrConflict):
		problem(w, r, 409, "conflict", err.Error())
	case errors.Is(err, app.ErrLimit), errors.Is(err, engine.ErrBusy):
		w.Header().Set("Retry-After", "2")
		problem(w, r, 429, "capacity_reached", "Capacity reached. Try again shortly.")
	case errors.Is(err, engine.ErrOffline):
		problem(w, r, 503, "soulseek_offline", "Soulseek is offline. Check connection settings.")
	default:
		problem(w, r, 500, "operation_failed", "The operation could not be completed.")
	}
}
func read(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	var trailing any
	if d.Decode(v) != nil || !errors.Is(d.Decode(&trailing), io.EOF) {
		fail(w, r, app.ErrInvalid)
		return false
	}
	return true
}
func respond(w http.ResponseWriter, r *http.Request, code int, v any, err error) {
	if err != nil {
		fail(w, r, err)
		return
	}
	jsonOut(w, code, v)
}

func (s *Server) transferFile(w http.ResponseWriter, r *http.Request) {
	path, name, err := s.app.CompletedFilePath(r.PathValue("id"), r.PathValue("file"))
	if err != nil {
		fail(w, r, err)
		return
	}
	file, err := os.Open(path)
	if err != nil {
		fail(w, r, fmt.Errorf("%w: the completed file cannot be opened", app.ErrInvalid))
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		fail(w, r, fmt.Errorf("%w: the completed file cannot be opened", app.ErrInvalid))
		return
	}
	w.Header().Set("Content-Type", app.AudioContentType(name))
	w.Header().Set("Content-Disposition", `inline; filename="`+strings.ReplaceAll(filepath.Base(name), `"`, "")+`"`)
	w.Header().Del("Cache-Control")
	http.ServeContent(w, r, name, info.ModTime(), file)
}
func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	capabilities := []string{"search", "browse", "download", "share", "chat", "diagnostics", "lidarr"}
	if s.app.Config.MCP.Enabled {
		capabilities = append(capabilities, "mcp")
	}
	jsonOut(w, 200, map[string]any{"version": s.version, "session": s.app.Network.Status(), "destinations": s.app.Destinations(),
		"started_at": s.app.StartTime, "uptime_seconds": int(time.Since(s.app.StartTime).Seconds()), "heap_bytes": mem.Alloc,
		"transfers": transferCounts(s.app.Jobs()), "transfer_window": s.app.TransferWindow(), "capabilities": capabilities})
}
func (s *Server) newSearch(w http.ResponseWriter, r *http.Request) {
	var in app.SearchRequest
	if !read(w, r, &in) {
		return
	}
	v, e := s.app.NewSearch(in)
	if e == nil {
		w.Header().Set("Location", "/api/v1/searches/"+v.ID)
	}
	respond(w, r, 202, v, e)
}
func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	v, e := s.app.Search(r.PathValue("id"), r.Method == "DELETE")
	respond(w, r, 200, v, e)
}
func (s *Server) results(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var f *app.Filters
	if q.Has("filters") {
		f = &app.Filters{}
		d := json.NewDecoder(strings.NewReader(q.Get("filters")))
		d.DisallowUnknownFields()
		var trailing any
		if d.Decode(f) != nil || !errors.Is(d.Decode(&trailing), io.EOF) {
			fail(w, r, app.ErrInvalid)
			return
		}
	}
	limit := 100
	if q.Has("limit") {
		var err error
		limit, err = strconv.Atoi(q.Get("limit"))
		if err != nil {
			fail(w, r, app.ErrInvalid)
			return
		}
	}
	v, e := s.app.Results(r.PathValue("id"), f, q.Get("sort"), q.Get("cursor"), limit)
	respond(w, r, 200, v, e)
}
func (s *Server) newBrowse(w http.ResponseWriter, r *http.Request) {
	var in struct{ Peer string }
	if !read(w, r, &in) {
		return
	}
	v, e := s.app.NewBrowse(in.Peer)
	if e == nil {
		w.Header().Set("Location", "/api/v1/browse/"+v.ID)
	}
	respond(w, r, 202, v, e)
}
func (s *Server) expandBrowse(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Folder string `json:"folder"`
	}
	if !read(w, r, &in) {
		return
	}
	v, e := s.app.ExpandBrowse(r.PathValue("id"), in.Folder)
	respond(w, r, 200, v, e)
}
func (s *Server) queue(w http.ResponseWriter, r *http.Request) {
	var in app.QueueRequest
	if !read(w, r, &in) {
		return
	}
	v, e := s.app.Queue(in, r.Header.Get("Idempotency-Key"))
	if e == nil {
		w.Header().Set("Location", "/api/v1/transfers/"+v.ID)
	}
	respond(w, r, 202, v, e)
}
func (s *Server) action(w http.ResponseWriter, r *http.Request) {
	id, action := r.PathValue("id"), r.PathValue("action")
	if action == "send-to-lidarr" && !s.bridge.current().Enabled {
		problem(w, r, 409, "bridge_disabled", "Enable the Lidarr bridge in Settings before sending downloads.")
		return
	}
	if action == "discard-partials" {
		v, e := s.app.Discard(id)
		respond(w, r, 200, v, e)
		return
	}
	v, e := s.app.Action(id, action)
	respond(w, r, 200, v, e)
}
func (s *Server) transfers(w http.ResponseWriter, r *http.Request) {
	jobs := s.app.Jobs()
	q := r.URL.Query()
	group := q.Get("group")
	counts := transferGroupCounts(jobs, len(s.outgoingTransfers()))
	if _, ok := counts[group]; group != "" && (!ok || group == "outgoing") {
		fail(w, r, app.ErrInvalid)
		return
	}
	cursor := q.Get("cursor")
	start := 0
	found := cursor == ""
	filtered := jobs[:0]
	for _, j := range jobs {
		g := transferGroup(j)
		if group == "" || group == g || (group == "all" && g != "history") {
			filtered = append(filtered, j)
		}
		if j.ID == cursor {
			start = len(filtered)
			found = true
		}
	}
	if !found {
		fail(w, r, app.ErrMissing)
		return
	}
	jobs = filtered
	limit := 100
	if q.Has("limit") {
		n, e := strconv.Atoi(q.Get("limit"))
		if e != nil || n < 1 || n > 250 {
			fail(w, r, app.ErrInvalid)
			return
		}
		limit = n
	}
	end := min(start+limit, len(jobs))
	next := ""
	if end < len(jobs) {
		next = jobs[end-1].ID
	}
	jsonOut(w, 200, map[string]any{"items": jobs[start:end], "next_cursor": next, "total": len(jobs), "counts": counts})
}

func transferGroupCounts(jobs []app.Job, outgoing int) map[string]int {
	counts := map[string]int{"all": 0, "active": 0, "queued": 0, "completed": 0, "needs_attention": 0, "history": 0, "outgoing": outgoing}
	for _, j := range jobs {
		group := transferGroup(j)
		counts[group]++
		if group != "history" {
			counts["all"]++
		}
	}
	return counts
}

func (s *Server) outgoingTransfers() []engine.UploadTransfer {
	if network, ok := s.app.Network.(interface {
		Uploads() []engine.UploadTransfer
	}); ok {
		if uploads := network.Uploads(); uploads != nil {
			return uploads
		}
	}
	return []engine.UploadTransfer{}
}

func (s *Server) uploads(w http.ResponseWriter, r *http.Request) {
	items := s.outgoingTransfers()
	jsonOut(w, 200, map[string]any{"items": items, "counts": transferGroupCounts(s.app.Jobs(), len(items))})
}
func (s *Server) shares(w http.ResponseWriter, r *http.Request) {
	scanning, roots, preview := s.app.Shares()
	jsonOut(w, 200, map[string]any{"scanning": scanning, "roots": roots, "preview": preview, "uploads": s.app.Network.Status().Uploads})
}
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	select {
	case s.streams <- struct{}{}:
		defer func() { <-s.streams }()
	default:
		fail(w, r, app.ErrLimit)
		return
	}
	ctrl := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	initial := r.Header.Get("Last-Event-ID")
	last, _ := strconv.ParseUint(initial, 10, 64)
	if initial == "" {
		_, last, _, _ = s.app.Events.Since(0)
	}
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	expiry := time.NewTimer(5 * time.Minute)
	defer expiry.Stop()
	_ = ctrl.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(w, "retry: 2000\n\n"); err != nil || ctrl.Flush() != nil {
		return
	}
	for {
		events, latest, notify, reset := s.app.Events.Since(last)
		_ = ctrl.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if reset {
			if _, err := fmt.Fprintf(w, "id: %d\nevent: reset\ndata: {}\n\n", latest); err != nil {
				return
			}
		}
		for _, event := range events {
			data, err := json.Marshal(event)
			if err != nil {
				continue
			}
			if _, err = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", event.ID, event.Type, data); err != nil {
				return
			}
		}
		last = latest
		if (reset || len(events) > 0) && ctrl.Flush() != nil {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-expiry.C:
			return
		case <-notify:
		case <-heartbeat.C:
			if r.Header.Get("Authorization") != "" {
				if s.keyScope(r) != "operator" {
					return
				}
			} else {
				if _, ok := s.getSession(r); !ok {
					return
				}
			}
			_ = ctrl.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if _, err := io.WriteString(w, ": heartbeat\n\n"); err != nil || ctrl.Flush() != nil {
				return
			}
		}
	}
}

type preset struct {
	ID      string      `json:"id"`
	Name    string      `json:"name"`
	Query   string      `json:"query"`
	Filters app.Filters `json:"filters"`
	Sort    string      `json:"sort"`
	View    string      `json:"view"`
}

func (s *Server) presets(w http.ResponseWriter, r *http.Request) {
	rows, err := s.app.DB.Query("SELECT data FROM presets ORDER BY rowid")
	if err != nil {
		fail(w, r, err)
		return
	}
	defer rows.Close()
	out := []preset{}
	for rows.Next() {
		var b []byte
		var p preset
		if err = rows.Scan(&b); err != nil {
			fail(w, r, err)
			return
		}
		if err = json.Unmarshal(b, &p); err != nil {
			fail(w, r, err)
			return
		}
		out = append(out, p)
	}
	respond(w, r, 200, out, rows.Err())
}
func (s *Server) savePreset(w http.ResponseWriter, r *http.Request) {
	var p preset
	if !read(w, r, &p) {
		return
	}
	if len(strings.TrimSpace(p.Name)) < 1 || len(p.Name) > 64 || len(strings.TrimSpace(p.Query)) < 2 || len(p.Query) > 300 || !app.ValidFilters(p.Filters) {
		fail(w, r, app.ErrInvalid)
		return
	}
	p.ID = app.ID()
	b, _ := json.Marshal(p)
	res, err := s.app.DB.Exec("INSERT INTO presets SELECT ?,? WHERE (SELECT COUNT(*) FROM presets)<40", p.ID, b)
	if err != nil {
		fail(w, r, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		fail(w, r, app.ErrLimit)
		return
	}
	jsonOut(w, 201, p)
}
func (s *Server) removePreset(w http.ResponseWriter, r *http.Request) {
	res, err := s.app.DB.Exec("DELETE FROM presets WHERE id=?", r.PathValue("id"))
	if err != nil {
		fail(w, r, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		fail(w, r, app.ErrMissing)
		return
	}
	w.WriteHeader(204)
}

type diagnostics struct {
	mu       sync.Mutex
	snapshot snapshot
	runs     map[string]*checkRun
	last     time.Time
	running  string
}
