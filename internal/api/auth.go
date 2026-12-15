package api

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
	"soulseekarr/internal/app"
)

const cookieName = "soulseekarr_session"

type access struct {
	Required bool   `json:"required"`
	Username string `json:"username"`
	Hash     []byte `json:"hash"`
	Salt     []byte `json:"salt"`
}
type session struct {
	CSRF    string
	Expires time.Time
}
type auth struct {
	mu       sync.Mutex
	config   access
	sessions map[[32]byte]session
	window   time.Time
	attempts int
}
type apiKey struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Scope   string `json:"scope"`
	Created string `json:"created_at"`
}

func (s *Server) loadAuth() error {
	s.auth = auth{sessions: make(map[[32]byte]session), config: access{Required: s.app.Config.HTTP.WebLoginRequired}}
	err := s.app.GetSetting("access", &s.auth.config)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}
func equal(a, b string) bool {
	x, y := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(x[:], y[:]) == 1
}
func token() string {
	var b [32]byte
	_, _ = rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}
func (s *Server) keyScope(r *http.Request) string {
	header := r.Header.Get("Authorization")
	key, ok := strings.CutPrefix(header, "Bearer ")
	if !ok || key == "" || len(key) > 4096 {
		return ""
	}
	if s.app.Config.APIKey != "" && equal(s.app.Config.APIKey, key) {
		return "operator"
	}
	var scope string
	d := sha256.Sum256([]byte(key))
	_ = s.app.DB.QueryRow("SELECT scope FROM api_keys WHERE digest=?", d[:]).Scan(&scope)
	return scope
}
func (s *Server) getSession(r *http.Request) (session, bool) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return session{}, false
	}
	d := sha256.Sum256([]byte(c.Value))
	s.auth.mu.Lock()
	defer s.auth.mu.Unlock()
	sess, ok := s.auth.sessions[d]
	return sess, ok && time.Now().Before(sess.Expires)
}
func (s *Server) authorize(required string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			scope := s.keyScope(r)
			switch {
			case scope == "":
				problem(w, r, 401, "unauthorized", "A valid API key is required.")
			case scope == "operator" || scope == required:
				next(w, r)
			default:
				problem(w, r, 403, "forbidden", "This API key does not have the required permission.")
			}
			return
		}
		sess, ok := s.getSession(r)
		if !ok {
			problem(w, r, 401, "unauthorized", "Sign in or supply an API key.")
			return
		}
		if r.Method != "GET" && (!equal(sess.CSRF, r.Header.Get("X-CSRF-Token")) || !sameOrigin(r)) {
			problem(w, r, 403, "csrf_failed", "Refresh the browser session before making changes.")
			return
		}
		next(w, r)
	}
}
func sameOrigin(r *http.Request) bool {
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return false
	}
	origin := r.Header.Get("Origin")
	return origin == "" || origin == "http://"+r.Host || origin == "https://"+r.Host
}
func (s *Server) sessionInfo(w http.ResponseWriter, r *http.Request) {
	s.auth.mu.Lock()
	config := s.auth.config
	s.auth.mu.Unlock()
	sess, ok := s.getSession(r)
	jsonOut(w, 200, map[string]any{"authenticated": ok, "required": config.Required, "bootstrap": len(config.Hash) == 0 && config.Required, "csrf_token": sess.CSRF})
}
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		problem(w, r, 403, "csrf_failed", "Cross-origin sign-in is unavailable.")
		return
	}
	var v struct {
		Username string
		Password string
	}
	if !read(w, r, &v) {
		return
	}
	if len(v.Username) > 64 || len(v.Password) > 1024 {
		fail(w, r, app.ErrInvalid)
		return
	}
	s.auth.mu.Lock()
	defer s.auth.mu.Unlock()
	now := time.Now()
	c := s.auth.config
	if c.Required {
		if now.Sub(s.auth.window) >= time.Minute {
			s.auth.window, s.auth.attempts = now, 0
		}
		if s.auth.attempts >= 12 {
			w.Header().Set("Retry-After", "60")
			problem(w, r, 429, "rate_limited", "Wait a minute before signing in.")
			return
		}
		s.auth.attempts++
		if len(c.Hash) == 0 {
			problem(w, r, 401, "bootstrap_required", "Set up the first operator with the deployment API key.")
			return
		}
		hash := argon2.IDKey([]byte(v.Password), c.Salt, 2, 64*1024, 2, 32)
		if !equal(v.Username, c.Username) || subtle.ConstantTimeCompare(hash, c.Hash) != 1 {
			problem(w, r, 401, "unauthorized", "The username or password is incorrect.")
			return
		}
	}
	for d, sess := range s.auth.sessions {
		if !now.Before(sess.Expires) {
			delete(s.auth.sessions, d)
		}
	}
	if len(s.auth.sessions) >= 128 {
		for d := range s.auth.sessions {
			delete(s.auth.sessions, d)
			break
		}
	}
	key := token()
	sess := session{token(), now.Add(12 * time.Hour)}
	s.auth.sessions[sha256.Sum256([]byte(key))] = sess
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: key, Path: "/", Expires: sess.Expires, HttpOnly: true, Secure: r.TLS != nil || s.app.Config.HTTP.SecureCookies, SameSite: http.SameSiteStrictMode})
	jsonOut(w, 200, map[string]any{"authenticated": true, "required": c.Required, "csrf_token": sess.CSRF})
}
func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		s.auth.mu.Lock()
		delete(s.auth.sessions, sha256.Sum256([]byte(c.Value)))
		s.auth.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", MaxAge: -1, HttpOnly: true, Secure: r.TLS != nil || s.app.Config.HTTP.SecureCookies, SameSite: http.SameSiteStrictMode})
	w.WriteHeader(204)
}
func (s *Server) getAccess(w http.ResponseWriter, r *http.Request) {
	s.auth.mu.Lock()
	defer s.auth.mu.Unlock()
	jsonOut(w, 200, map[string]any{"required": s.auth.config.Required, "username": s.auth.config.Username})
}
func (s *Server) changeAccess(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Required *bool
		Username string
		Password string
	}
	if !read(w, r, &in) {
		return
	}
	if in.Required == nil || len(in.Username) > 64 || len(in.Password) > 1024 || (in.Password != "" && len(in.Password) < 12) {
		fail(w, r, app.ErrInvalid)
		return
	}
	s.auth.mu.Lock()
	defer s.auth.mu.Unlock()
	a := s.auth.config
	a.Required = *in.Required
	if in.Password != "" {
		a.Username = strings.TrimSpace(in.Username)
		if a.Username == "" {
			fail(w, r, app.ErrInvalid)
			return
		}
		a.Salt = make([]byte, 16)
		_, _ = rand.Read(a.Salt)
		a.Hash = argon2.IDKey([]byte(in.Password), a.Salt, 2, 64*1024, 2, 32)
	}
	if a.Required && len(a.Hash) == 0 {
		problem(w, r, 400, "password_required", "Enter a username and a password of at least 12 characters.")
		return
	}
	if err := s.app.SetSetting("access", a); err != nil {
		fail(w, r, err)
		return
	}
	s.auth.config = a
	clear(s.auth.sessions)
	jsonOut(w, 200, map[string]any{"required": a.Required, "username": a.Username})
}
func (s *Server) listKeys(w http.ResponseWriter, r *http.Request) {
	rows, err := s.app.DB.Query("SELECT id,name,scope,created_at FROM api_keys ORDER BY created_at DESC")
	if err != nil {
		fail(w, r, err)
		return
	}
	defer rows.Close()
	keys := []apiKey{}
	for rows.Next() {
		var k apiKey
		if err = rows.Scan(&k.ID, &k.Name, &k.Scope, &k.Created); err != nil {
			fail(w, r, err)
			return
		}
		keys = append(keys, k)
	}
	if err = rows.Err(); err != nil {
		fail(w, r, err)
		return
	}
	jsonOut(w, 200, keys)
}
func (s *Server) newKey(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name, Scope string }
	if !read(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	validScope := in.Scope == "operator" || in.Scope == "diagnostics" ||
		(s.app.Config.MCP.Enabled && (in.Scope == "mcp_read" || in.Scope == "mcp_write"))
	if in.Name == "" || len(in.Name) > 64 || !validScope {
		fail(w, r, app.ErrInvalid)
		return
	}
	k := apiKey{app.ID(), in.Name, in.Scope, time.Now().UTC().Format(time.RFC3339)}
	secret := "sla_" + token()
	d := sha256.Sum256([]byte(secret))
	res, err := s.app.DB.Exec("INSERT INTO api_keys SELECT ?,?,?,?,? WHERE (SELECT COUNT(*) FROM api_keys)<64", k.ID, k.Name, d[:], k.Scope, k.Created)
	if err != nil {
		fail(w, r, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		fail(w, r, app.ErrLimit)
		return
	}
	jsonOut(w, 201, struct {
		apiKey
		Secret string `json:"key"`
	}{k, secret})
}
func (s *Server) deleteKey(w http.ResponseWriter, r *http.Request) {
	res, err := s.app.DB.Exec("DELETE FROM api_keys WHERE id=?", r.PathValue("id"))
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
