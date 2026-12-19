package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"soulseekarr/internal/app"
)

type lidarrConfig struct {
	URL      string `json:"url"`
	Key      string `json:"api_key,omitempty"`
	Download string `json:"download_path"`
	Root     string `json:"library_root"`
}
type lidarrRoot struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
}
type lidarrView struct {
	URL      string       `json:"url"`
	Download string       `json:"download_path"`
	Root     string       `json:"library_root"`
	Saved    bool         `json:"key_saved"`
	Version  string       `json:"version,omitempty"`
	Roots    []lidarrRoot `json:"roots,omitempty"`
}
type lidarrState struct {
	mu       sync.RWMutex
	config   lidarrConfig
	revision uint64
	file     string
	client   *http.Client
	importMu sync.Mutex
	probes   chan struct{}
}
type lidarrCommand struct {
	ID       int    `json:"id,omitempty"`
	Status   string `json:"status,omitempty"`
	Instance string `json:"instance,omitempty"`
}

var (
	errLidarrKey        = errors.New("Lidarr rejected the API key.")
	errLidarrConnection = errors.New("Lidarr is unreachable or returned an unexpected response.")
	errLidarrRoot       = errors.New("The selected library root is unavailable in Lidarr.")
	errLidarrPath       = errors.New("The completed folder is unavailable in Lidarr, or Lidarr found no importable files.")
)

func (s *Server) loadLidarr() error {
	l := &s.lidarr
	l.client = &http.Client{Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	l.probes = make(chan struct{}, 4)
	l.file = filepath.Join(filepath.Dir(s.app.Config.Storage.Database), ".lidarr-connection.json")
	b, err := os.ReadFile(l.file)
	if err == nil {
		if json.Unmarshal(b, &l.config) != nil {
			return errors.New("invalid saved Lidarr connection")
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	l.config = lidarrConfig{}
	return nil
}
func (l *lidarrState) current() lidarrConfig { l.mu.RLock(); defer l.mu.RUnlock(); return l.config }
func (l *lidarrState) catalogConnection() (lidarrConfig, uint64) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.config, l.revision
}
func (l *lidarrState) save(c lidarrConfig) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(l.file), ".lidarr-connection-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(f.Name(), l.file); err != nil {
		return err
	}
	if l.config.URL != c.URL || l.config.Key != c.Key {
		l.revision++
	}
	l.config = c
	return nil
}
func (c lidarrConfig) view() lidarrView {
	return lidarrView{URL: c.URL, Download: c.Download, Root: c.Root, Saved: c.Key != ""}
}
func absoluteRemote(p string) bool {
	if len(p) > 1000 || strings.ContainsAny(p, "\x00\r\n") {
		return false
	}
	n := strings.ReplaceAll(p, "\\", "/")
	if !strings.HasPrefix(n, "/") && !(len(n) >= 3 && n[1:3] == ":/") {
		return false
	}
	for _, v := range strings.Split(n, "/") {
		if v == ".." || v == "." {
			return false
		}
	}
	return true
}
func (l *lidarrState) request(ctx context.Context, c lidarrConfig, method, endpoint string, body any, out any) error {
	base, err := url.Parse(c.URL)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Hostname() == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" || base.Opaque != "" {
		return app.ErrInvalid
	}
	var data io.Reader
	if body != nil {
		b, e := json.Marshal(body)
		if e != nil {
			return e
		}
		data = bytes.NewReader(b)
	}
	r, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.URL, "/")+"/api/v1/"+endpoint, data)
	if err != nil {
		return app.ErrInvalid
	}
	r.Header.Set("Accept", "application/json")
	r.Header.Set("X-Api-Key", c.Key)
	if data != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	res, err := l.client.Do(r)
	if err != nil {
		return errLidarrConnection
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 401, 403:
		return errLidarrKey
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return errLidarrConnection
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, (2<<20)+1))
	if err != nil || len(b) > 2<<20 || json.Unmarshal(b, out) != nil {
		return errLidarrConnection
	}
	return nil
}
func (l *lidarrState) check(ctx context.Context, c lidarrConfig) (lidarrView, error) {
	v := c.view()
	var status struct{ Version string }
	if err := l.request(ctx, c, "GET", "system/status", nil, &status); err != nil {
		return v, err
	}
	if status.Version == "" {
		return v, errLidarrConnection
	}
	v.Version = status.Version
	if err := l.request(ctx, c, "GET", "rootfolder", nil, &v.Roots); err != nil {
		return v, err
	}
	if c.Root != "" {
		for _, root := range v.Roots {
			if c.Root == root.Path {
				return v, nil
			}
		}
		return v, errLidarrRoot
	}
	return v, nil
}
func (s *Server) getLidarr(w http.ResponseWriter, r *http.Request) {
	jsonOut(w, 200, struct {
		lidarrView
		Bridge lidarrBridgeView `json:"bridge"`
	}{s.lidarr.current().view(), bridgeSetup(s.bridge.current())})
}
func (s *Server) removeLidarr(w http.ResponseWriter, r *http.Request) {
	if err := s.lidarr.save(lidarrConfig{}); err != nil {
		fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (s *Server) changeLidarr(w http.ResponseWriter, r *http.Request) {
	select {
	case s.lidarr.probes <- struct{}{}:
		defer func() { <-s.lidarr.probes }()
	default:
		fail(w, r, app.ErrLimit)
		return
	}
	var c lidarrConfig
	if !read(w, r, &c) {
		return
	}
	old := s.lidarr.current()
	c.URL = strings.TrimRight(strings.TrimSpace(c.URL), "/")
	c.Key = strings.TrimSpace(c.Key)
	if c.Key == "" && (old.URL == "" || strings.TrimRight(old.URL, "/") == c.URL) {
		c.Key = old.Key
	}
	if c.URL == "" || len(c.URL) > 1000 || c.Key == "" || len(c.Key) > 256 || strings.ContainsAny(c.Key, "\r\n") ||
		(c.Download != "" && !absoluteRemote(c.Download)) || (c.Root != "" && !absoluteRemote(c.Root)) {
		fail(w, r, app.ErrInvalid)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	v, err := s.lidarr.check(ctx, c)
	if err != nil {
		lidarrProblem(w, r, err)
		return
	}
	if r.Method == "PUT" {
		if err = s.lidarr.save(c); err != nil {
			fail(w, r, err)
			return
		}
	}
	jsonOut(w, 200, v)
}
func lidarrProblem(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, errLidarrKey), errors.Is(err, errLidarrConnection), errors.Is(err, errLidarrRoot), errors.Is(err, errLidarrPath):
		problem(w, r, 502, "lidarr_error", err.Error())
	default:
		fail(w, r, err)
	}
}
func (s *Server) lidarrImport(w http.ResponseWriter, r *http.Request) {
	job, err := s.app.Job(r.PathValue("id"))
	if err != nil {
		fail(w, r, err)
		return
	}
	c := s.lidarr.current()
	key := "lidarr_import:" + job.ID
	s.lidarr.importMu.Lock()
	defer s.lidarr.importMu.Unlock()
	var cmd lidarrCommand
	if err := s.app.GetSetting(key, &cmd); err != nil && !errors.Is(err, sql.ErrNoRows) {
		fail(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	if r.Method == "GET" {
		if r.URL.Query().Get("refresh") == "1" && cmd.ID > 0 {
			if cmd.Instance != c.URL {
				fail(w, r, app.ErrConflict)
				return
			}
			var updated lidarrCommand
			if err := s.lidarr.request(ctx, c, "GET", "command/"+strconv.Itoa(cmd.ID), nil, &updated); err != nil {
				lidarrProblem(w, r, err)
				return
			}
			if updated.ID != cmd.ID {
				lidarrProblem(w, r, errLidarrConnection)
				return
			}
			cmd.Status = updated.Status
			if err = s.app.SetSetting(key, cmd); err != nil {
				fail(w, r, err)
				return
			}
		}
		jsonOut(w, 200, map[string]any{"id": cmd.ID, "status": cmd.Status})
		return
	}
	if job.Status != "completed" || c.URL == "" || c.Key == "" {
		fail(w, r, app.ErrConflict)
		return
	}
	if cmd.ID > 0 {
		jsonOut(w, 202, map[string]any{"id": cmd.ID, "status": cmd.Status})
		return
	}
	if cmd.Status == "submitting" {
		problem(w, r, 409, "import_unknown", "A previous request may have reached Lidarr. Check Lidarr’s Tasks before importing again.")
		return
	}
	base := c.Download
	if base == "" || job.DownloadRoot != s.app.DownloadFolder() {
		base = job.DownloadRoot
	}
	sep := "/"
	if strings.Contains(base, "\\") {
		sep = "\\"
	}
	candidate := strings.TrimRight(base, "/\\") + sep + strings.ReplaceAll(filepath.ToSlash(job.Directory), "/", sep)
	var files []struct{ Path string }
	if err = s.lidarr.request(ctx, c, "GET", "manualimport?"+url.Values{"folder": []string{candidate}, "filterExistingFiles": []string{"false"}}.Encode(), nil, &files); err != nil || len(files) == 0 {
		if errors.Is(err, errLidarrKey) {
			lidarrProblem(w, r, err)
		} else {
			lidarrProblem(w, r, errLidarrPath)
		}
		return
	}
	cmd = lidarrCommand{Status: "submitting", Instance: c.URL}
	if err = s.app.SetSetting(key, cmd); err != nil {
		fail(w, r, err)
		return
	}
	var sent lidarrCommand
	payload := map[string]string{"name": "DownloadedAlbumsScan", "path": candidate, "importMode": "copy"}
	if err = s.lidarr.request(ctx, c, "POST", "command", payload, &sent); err != nil || sent.ID <= 0 {
		problem(w, r, 502, "import_unknown", "Lidarr did not confirm the import command. Check Lidarr’s Tasks before trying again.")
		return
	}
	cmd.ID, cmd.Status = sent.ID, sent.Status
	if cmd.Status == "" {
		cmd.Status = "queued"
	}
	if err = s.app.SetSetting(key, cmd); err != nil {
		fail(w, r, err)
		return
	}
	jsonOut(w, 202, map[string]any{"id": cmd.ID, "status": cmd.Status})
}
