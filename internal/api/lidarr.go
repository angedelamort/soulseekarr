package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"soulseekarr/internal/app"
)

type lidarrConfig struct {
	URL string `json:"url"`
	Key string `json:"api_key,omitempty"`
}
type lidarrView struct {
	URL     string `json:"url"`
	Saved   bool   `json:"key_saved"`
	Version string `json:"version,omitempty"`
}
type lidarrState struct {
	mu       sync.RWMutex
	config   lidarrConfig
	revision uint64
	file     string
	client   *http.Client
	probes   chan struct{}
}

var (
	errLidarrKey        = errors.New("Lidarr rejected the API key.")
	errLidarrConnection = errors.New("Lidarr is unreachable or returned an unexpected response.")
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
	return lidarrView{URL: c.URL, Saved: c.Key != ""}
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
	if c.URL == "" || len(c.URL) > 1000 || c.Key == "" || len(c.Key) > 256 || strings.ContainsAny(c.Key, "\r\n") {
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
	case errors.Is(err, errLidarrKey), errors.Is(err, errLidarrConnection):
		problem(w, r, 502, "lidarr_error", err.Error())
	default:
		fail(w, r, err)
	}
}
