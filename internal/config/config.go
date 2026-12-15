package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Share struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

const ShareRootsEnv = "SOULSEEKARR_SHARE_ROOTS"
const DownloadDirEnv = "SOULSEEKARR_DOWNLOAD_DIR"

type LidarrBridge struct {
	Enabled       bool
	BaseURL       string        `yaml:"base_url"`
	SearchTimeout time.Duration `yaml:"search_timeout"`
	SetupArtist   string        `yaml:"setup_artist"`
	SetupAlbum    string        `yaml:"setup_album"`
	IndexerKey    string        `yaml:"-"`
	DownloadKey   string        `yaml:"-"`
}

func (b *LidarrBridge) load() error {
	if !b.Enabled {
		return nil
	}
	u, err := url.ParseRequestURI(b.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(b.BaseURL, "#") {
		return errors.New("lidarr_bridge.base_url must be an HTTP or HTTPS base URL reachable from Lidarr")
	}
	b.BaseURL = strings.TrimRight(b.BaseURL, "/")
	if b.SearchTimeout < time.Second || b.SearchTimeout > 15*time.Second || b.SearchTimeout%time.Second != 0 {
		return errors.New("lidarr_bridge.search_timeout must be between 1 and 15 whole seconds")
	}
	b.SetupArtist, b.SetupAlbum = strings.TrimSpace(b.SetupArtist), strings.TrimSpace(b.SetupAlbum)
	if (b.SetupArtist == "") != (b.SetupAlbum == "") || len(b.SetupArtist)+len(b.SetupAlbum) > 299 || strings.ContainsAny(b.SetupArtist+b.SetupAlbum, "\r\n\x00") {
		return errors.New("configure both lidarr_bridge.setup_artist and setup_album for a specific release")
	}
	b.IndexerKey, err = secret("LIDARR_INDEXER_API_KEY")
	if err != nil {
		return err
	}
	b.DownloadKey, err = secret("LIDARR_DOWNLOAD_CLIENT_API_KEY")
	if err != nil {
		return err
	}
	for _, key := range []string{b.IndexerKey, b.DownloadKey} {
		if len(key) < 16 || len(key) > 256 || url.QueryEscape(key) != key {
			return errors.New("configure separate URL-safe Lidarr indexer and download-client API keys with at least 16 characters each")
		}
	}
	if b.IndexerKey == b.DownloadKey {
		return errors.New("the Lidarr indexer and download-client API keys must differ")
	}
	return nil
}

type TransferLimits struct {
	MaxDownloads   int `yaml:"max_downloads" json:"max_downloads"`
	MaxPerPeer     int `yaml:"max_per_peer" json:"max_per_peer"`
	UploadSlots    int `yaml:"upload_slots" json:"upload_slots"`
	MaxConnections int `yaml:"max_connections" json:"max_connections"`
	MaxUploadKiB   int `yaml:"max_upload_kib" json:"max_upload_kib"`
	MaxDownloadKiB int `yaml:"max_download_kib" json:"max_download_kib"`
}

func (l TransferLimits) Validate() error {
	if l.MaxDownloads < 1 || l.MaxDownloads > 32 || l.MaxPerPeer < 1 || l.MaxPerPeer > l.MaxDownloads {
		return errors.New("concurrent downloads must be between 1 and 32, and downloads per peer cannot exceed that total")
	}
	if l.UploadSlots < 0 || l.UploadSlots > 16 {
		return errors.New("upload slots must be between 0 and 16")
	}
	if l.MaxConnections < 8 || l.MaxConnections > 256 {
		return errors.New("peer connection limit must be between 8 and 256")
	}
	if l.MaxUploadKiB < 0 || l.MaxUploadKiB > 1048576 || l.MaxDownloadKiB < 0 || l.MaxDownloadKiB > 1048576 {
		return errors.New("speed limits must be between 0 and 1048576 KiB/s")
	}
	return nil
}

type Config struct {
	HTTP struct {
		Listen           string
		WebLoginRequired bool `yaml:"web_login_required"`
		SecureCookies    bool `yaml:"secure_cookies"`
	}
	Soulseek struct {
		Username, Address string
		ListenPort        int    `yaml:"listen_port"`
		AllowPrivatePeers bool   `yaml:"allow_private_peers"`
		Password          string `yaml:"-"`
	}
	Search struct {
		Timeout, Retention time.Duration
		MaxActive          int `yaml:"max_active"`
		MaxResults         int `yaml:"max_results_per_search"`
		MaxTotal           int `yaml:"max_total_results"`
	}
	Transfers struct {
		TransferLimits `yaml:",inline"`
		IncompleteDir  string `yaml:"incomplete_dir"`
		CompletedDir   string `yaml:"completed_dir"`
		ReserveBytes   uint64 `yaml:"reserve_bytes"`
		Destinations   map[string]string
	}
	Storage struct{ Database string }
	Sharing struct{ Roots []Share }
	MCP     struct {
		Enabled        bool
		AllowMutations bool `yaml:"allow_mutations"`
	}
	LidarrBridge        LidarrBridge `yaml:"lidarr_bridge"`
	APIKey              string       `yaml:"-"`
	ShareRootsFromEnv   bool         `yaml:"-"`
	DownloadDirOverride string       `yaml:"-"`
}

func Load(name string) (Config, error) {
	return load(name, true)
}

func LoadDemo() (Config, error) {
	c, err := load("", false)
	c.HTTP.WebLoginRequired = false
	c.Storage.Database = filepath.Join("data", "demo", "state.db")
	c.Transfers.IncompleteDir = filepath.Join("data", "demo", "downloads", ".incomplete")
	c.Transfers.CompletedDir = filepath.Join("data", "demo", "downloads", "complete")
	return c, err
}

func load(name string, useFolderEnv bool) (Config, error) {
	var c Config
	c.HTTP.Listen = "127.0.0.1:8080"
	c.HTTP.WebLoginRequired = true
	c.Soulseek.Address = "server.slsknet.org:2242"
	c.Soulseek.ListenPort = 50300
	c.Search.Timeout, c.Search.Retention = 30*time.Second, 15*time.Minute
	c.Search.MaxActive, c.Search.MaxResults, c.Search.MaxTotal = 4, 25000, 100000
	c.LidarrBridge.SearchTimeout = 8 * time.Second
	c.Transfers.MaxDownloads, c.Transfers.MaxPerPeer, c.Transfers.UploadSlots = 8, 2, 2
	c.Transfers.MaxConnections = 64
	c.Transfers.IncompleteDir, c.Transfers.CompletedDir = "downloads/.incomplete", "downloads/complete"
	c.Transfers.ReserveBytes = 256 << 20
	c.Storage.Database = "data/state.db"
	if name != "" {
		f, err := os.Open(name)
		if err != nil {
			return c, err
		}
		defer f.Close()
		d := yaml.NewDecoder(io.LimitReader(f, 1<<20))
		d.KnownFields(true)
		if err := d.Decode(&c); err != nil {
			return c, err
		}
		var extra any
		if err := d.Decode(&extra); !errors.Is(err, io.EOF) {
			return c, errors.New("expected exactly one configuration document")
		}
	}
	if useFolderEnv {
		if value := os.Getenv(ShareRootsEnv); value != "" {
			if err := json.Unmarshal([]byte(value), &c.Sharing.Roots); err != nil || c.Sharing.Roots == nil {
				return c, fmt.Errorf("%s must contain a JSON array of share folders", ShareRootsEnv)
			}
			c.ShareRootsFromEnv = true
		}
		if value := os.Getenv(DownloadDirEnv); value != "" {
			if strings.TrimSpace(value) == "" {
				return c, fmt.Errorf("%s must contain a download path", DownloadDirEnv)
			}
			c.DownloadDirOverride = value
		}
	}
	var err error
	c.APIKey, err = secret("API_TOKEN")
	if err != nil {
		return c, err
	}
	c.Soulseek.Password, err = secret("SLSK_PASSWORD")
	if err != nil {
		return c, err
	}
	if _, _, err = net.SplitHostPort(c.HTTP.Listen); err != nil {
		return c, errors.New("invalid HTTP listen address")
	}
	if _, _, err = net.SplitHostPort(c.Soulseek.Address); err != nil {
		return c, errors.New("invalid Soulseek server address")
	}
	if len(c.Soulseek.Username) > 64 || c.Soulseek.ListenPort < 0 || c.Soulseek.ListenPort > 65535 {
		return c, errors.New("invalid Soulseek username or listen port")
	}
	if c.Search.Timeout < time.Second || c.Search.Timeout > 2*time.Minute || c.Search.Retention < time.Minute || c.Search.Retention > time.Hour ||
		c.Search.MaxActive < 1 || c.Search.MaxActive > 16 || c.Search.MaxResults < 1 || c.Search.MaxTotal < c.Search.MaxResults || c.Search.MaxTotal > 250000 {
		return c, errors.New("invalid search limits")
	}
	if err := c.Transfers.TransferLimits.Validate(); err != nil {
		return c, err
	}
	if strings.TrimSpace(c.Storage.Database) == "" || strings.TrimSpace(c.Transfers.IncompleteDir) == "" || strings.TrimSpace(c.Transfers.CompletedDir) == "" {
		return c, errors.New("storage and download paths are required")
	}
	if err := ValidateShares(c.Sharing.Roots); err != nil {
		return c, err
	}
	if len(c.Transfers.Destinations) > 16 {
		return c, errors.New("too many destinations")
	}
	for profile, subdir := range c.Transfers.Destinations {
		if profile == "" || len(profile) > 64 || !filepath.IsLocal(subdir) || strings.ContainsAny(subdir, "\\:") {
			return c, errors.New("invalid destination profile")
		}
	}
	if err := c.LidarrBridge.load(); err != nil {
		return c, err
	}
	return c, nil
}

func ValidateShares(roots []Share) error {
	if len(roots) > 32 {
		return errors.New("use at most 32 shared folders")
	}
	seen := map[string]bool{}
	for _, s := range roots {
		k := strings.ToLower(s.Name)
		if strings.TrimSpace(k) == "" || len(k) > 96 || !filepath.IsLocal(s.Name) || strings.ContainsAny(s.Name, "/\\:\x00") || seen[k] {
			return errors.New("each shared folder needs a unique name without slashes or colons")
		}
		if strings.TrimSpace(s.Path) == "" || strings.ContainsRune(s.Path, 0) {
			return errors.New("each shared folder needs a path")
		}
		seen[k] = true
	}
	return nil
}

func secret(key string) (string, error) {
	if name := os.Getenv(key + "_FILE"); name != "" {
		f, err := os.Open(name)
		if err != nil {
			return "", fmt.Errorf("cannot open %s_FILE: %w", key, err)
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, 4097))
		if err != nil || len(b) > 4096 {
			return "", fmt.Errorf("cannot read %s_FILE", key)
		}
		return strings.TrimRight(string(b), "\r\n"), nil
	}
	return os.Getenv(key), nil
}
