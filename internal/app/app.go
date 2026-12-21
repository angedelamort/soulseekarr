package app

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "modernc.org/sqlite"
	"soulseekarr/internal/config"
	"soulseekarr/internal/engine"
)

var (
	ErrInvalid  = errors.New("invalid request")
	ErrMissing  = errors.New("item not found or expired")
	ErrConflict = errors.New("operation conflicts with current state")
	ErrLimit    = errors.New("capacity reached, try again later")
)

type Service struct {
	Config    config.Config
	DB        *sql.DB
	Network   engine.Network
	Events    *Events
	StartTime time.Time
	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup

	searchMu                     sync.Mutex
	searches                     map[string]*search
	tokens                       map[uint32]*search
	browses                      map[string]*Browse
	retainedCount, retainedBytes int

	transferMu       sync.Mutex
	jobs             map[string]*Job
	running          map[string]context.CancelFunc
	runningPeers     map[string]string
	wake             chan struct{}
	downloadFolder   string
	incompleteFolder string
	traffic          TrafficSettings
	transfersAllowed bool
	downloadRate     engine.Bandwidth

	shareMu         sync.RWMutex
	shares          map[string]shareFile
	shareRoots      []ShareStatus
	shareFolders    []config.Share
	shareGeneration uint64
	scanning        bool

	soulseekMu    sync.Mutex
	soulseekUser  string
	soulseekPass  string
	soulseekSaved bool
}

func Open(ctx context.Context, cfg config.Config) (*Service, error) {
	if err := os.MkdirAll(filepath.Dir(cfg.Storage.Database), 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", cfg.Storage.Database)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err = migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	s := &Service{Config: cfg, DB: db, Events: NewEvents(), StartTime: time.Now().UTC(), ctx: ctx, cancel: cancel,
		searches: make(map[string]*search), tokens: make(map[uint32]*search), browses: make(map[string]*Browse),
		jobs: make(map[string]*Job), running: make(map[string]context.CancelFunc), runningPeers: make(map[string]string), wake: make(chan struct{}, 1), shares: make(map[string]shareFile)}
	if err = s.loadFolders(); err == nil {
		err = s.loadTraffic()
	}
	if err == nil {
		err = s.loadSoulseekAccount()
	}
	if err == nil {
		err = s.loadJobs()
	}
	if err == nil {
		err = s.ensureLidarrKeys()
	}
	if err != nil {
		cancel()
		db.Close()
		return nil, err
	}
	for _, dir := range []string{s.downloadFolder, s.incompleteFolder} {
		_ = os.MkdirAll(dir, 0700)
	}
	return s, nil
}
func migrate(db *sql.DB) error {
	for _, q := range []string{"PRAGMA journal_mode=WAL", "PRAGMA synchronous=FULL", "PRAGMA busy_timeout=5000"} {
		if _, err := db.Exec(q); err != nil {
			return err
		}
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err = tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > 3 {
		return errors.New("database was created by a newer version")
	}
	if version == 0 {
		_, err = tx.Exec(`
CREATE TABLE settings(key TEXT PRIMARY KEY, value BLOB NOT NULL);
CREATE TABLE transfers(id TEXT PRIMARY KEY, data BLOB NOT NULL, idempotency_key TEXT UNIQUE, request_hash TEXT);
CREATE TABLE api_keys(id TEXT PRIMARY KEY, name TEXT NOT NULL, digest BLOB NOT NULL UNIQUE, scope TEXT NOT NULL, created_at TEXT NOT NULL);
CREATE TABLE presets(id TEXT PRIMARY KEY, data BLOB NOT NULL);
PRAGMA user_version=1;`)
		if err != nil {
			return err
		}
	}
	if version < 2 {
		_, err = tx.Exec(`
CREATE TABLE chat_messages (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  peer TEXT NOT NULL,
  body TEXT NOT NULL,
  sent_at TEXT NOT NULL,
  outgoing INTEGER NOT NULL,
  unread INTEGER NOT NULL,
  remote_key TEXT UNIQUE
);
CREATE INDEX chat_peer ON chat_messages(peer, id);
PRAGMA user_version=2;`)
		if err != nil {
			return err
		}
	}
	if version < 3 {
		_, err = tx.Exec(`
CREATE TABLE lidarr_releases (
  token TEXT PRIMARY KEY,
  guid TEXT NOT NULL,
  first_seen INTEGER NOT NULL,
  expires INTEGER NOT NULL,
  data BLOB NOT NULL
);
CREATE INDEX lidarr_release_guid ON lidarr_releases(guid);
CREATE INDEX lidarr_release_expiry ON lidarr_releases(expires);
PRAGMA user_version=3;`)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}
func (s *Service) Start(n engine.Network) {
	s.Network = n
	s.applyTransferWindow(time.Now(), true)
	s.spawn(s.maintainSearches)
	s.spawn(s.scheduler)
	s.Rescan()
}
func (s *Service) Close() error    { s.cancel(); s.wg.Wait(); return s.DB.Close() }
func (s *Service) spawn(fn func()) { s.wg.Add(1); go func() { defer s.wg.Done(); fn() }() }
func ID() string                   { var b [16]byte; _, _ = rand.Read(b[:]); return hex.EncodeToString(b[:]) }
func (s *Service) Hooks() engine.Hooks {
	return engine.Hooks{Result: s.addReply, Changed: func() { s.Events.Publish("session.changed", "", nil); s.signal() },
		Shares: s.shareFiles, OpenShare: s.openShare, Message: s.receiveChat}
}

type Event struct {
	ID        uint64    `json:"id"`
	Type      string    `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	EntityID  string    `json:"entity_id"`
	Payload   any       `json:"payload"`
}
type Events struct {
	mu     sync.Mutex
	next   uint64
	ring   []Event
	notify chan struct{}
}

func NewEvents() *Events { return &Events{notify: make(chan struct{})} }
func (e *Events) Publish(kind, id string, payload any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.next++
	v := Event{e.next, kind, time.Now().UTC(), id, payload}
	if len(e.ring) == 256 {
		copy(e.ring, e.ring[1:])
		e.ring[255] = v
	} else {
		e.ring = append(e.ring, v)
	}
	close(e.notify)
	e.notify = make(chan struct{})
}
func (e *Events) Since(last uint64) ([]Event, uint64, <-chan struct{}, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if last > e.next || (len(e.ring) > 0 && last != 0 && last < e.ring[0].ID-1) {
		return nil, e.next, e.notify, true
	}
	var out []Event
	for _, v := range e.ring {
		if v.ID > last {
			out = append(out, v)
		}
	}
	return out, e.next, e.notify, false
}

type lidarrBridgeKeys struct {
	Indexer  string `json:"indexer"`
	Download string `json:"download"`
}

func (s *Service) ensureLidarrKeys() error {
	b := &s.Config.LidarrBridge
	if b.IndexerKey != "" || b.DownloadKey != "" {
		return nil
	}
	var saved lidarrBridgeKeys
	err := s.GetSetting("lidarr_bridge_keys", &saved)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil && config.ValidLidarrKey(saved.Indexer) && config.ValidLidarrKey(saved.Download) && saved.Indexer != saved.Download {
		b.IndexerKey, b.DownloadKey = saved.Indexer, saved.Download
		return nil
	}
	if err == nil {
		slog.Warn("replacing stored Lidarr bridge keys because they are missing or invalid")
	}
	indexer, err := randomToken()
	if err != nil {
		return err
	}
	download, err := randomToken()
	if err != nil {
		return err
	}
	saved = lidarrBridgeKeys{Indexer: indexer, Download: download}
	if err = s.SetSetting("lidarr_bridge_keys", saved); err != nil {
		return err
	}
	b.IndexerKey, b.DownloadKey = saved.Indexer, saved.Download
	slog.Info("created Lidarr indexer and download-client API keys")
	return nil
}
func randomToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
func (s *Service) GetSetting(key string, out any) error {
	var b []byte
	if err := s.DB.QueryRow("SELECT value FROM settings WHERE key=?", key).Scan(&b); err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}
func (s *Service) SetSetting(key string, value any) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec("INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", key, b)
	return err
}
