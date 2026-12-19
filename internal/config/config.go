package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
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
const AdminUsernameEnv = "SOULSEEKARR_ADMIN_USERNAME"
const AdminPasswordEnv = "SOULSEEKARR_ADMIN_PASSWORD"
const PeerPortEnv = "SOULSEEKARR_PEER_PORT"
const MinAdminPasswordLength = 12

type LidarrBridge struct {
	Enabled       bool
	BaseURL       string        `yaml:"base_url"`
	SearchTimeout time.Duration `yaml:"search_timeout"`
	SetupArtist   string        `yaml:"setup_artist"`
	SetupAlbum    string        `yaml:"setup_album"`
	IndexerKey    string        `yaml:"indexer_api_key" json:"-"`
	DownloadKey   string        `yaml:"download_client_api_key" json:"-"`
}

func (b *LidarrBridge) load() error {
	b.IndexerKey, b.DownloadKey = strings.TrimSpace(b.IndexerKey), strings.TrimSpace(b.DownloadKey)
	if !b.Enabled {
		return nil
	}
	return b.Validate()
}

func (b *LidarrBridge) Validate() error {
	b.BaseURL = strings.TrimSpace(b.BaseURL)
	if b.BaseURL != "" {
		u, err := url.ParseRequestURI(b.BaseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(b.BaseURL, "#") {
			return errors.New("Enter an HTTP or HTTPS Soulseekarr URL that Lidarr can reach.")
		}
		b.BaseURL = strings.TrimRight(b.BaseURL, "/")
	}
	if b.Enabled && (b.SearchTimeout < time.Second || b.SearchTimeout > 15*time.Second || b.SearchTimeout%time.Second != 0) {
		return errors.New("lidarr_bridge.search_timeout must be between 1 and 15 whole seconds")
	}
	b.SetupArtist, b.SetupAlbum = strings.TrimSpace(b.SetupArtist), strings.TrimSpace(b.SetupAlbum)
	if (b.SetupArtist == "") != (b.SetupAlbum == "") || len(b.SetupArtist)+len(b.SetupAlbum) > 299 || strings.ContainsAny(b.SetupArtist+b.SetupAlbum, "\r\n\x00") {
		return errors.New("Enter both the setup artist and album, or leave both empty.")
	}
	if !b.Enabled || (b.IndexerKey == "" && b.DownloadKey == "") {
		return nil
	}
	if !ValidLidarrKey(b.IndexerKey) || !ValidLidarrKey(b.DownloadKey) || b.IndexerKey == b.DownloadKey {
		return errors.New("lidarr_bridge indexer and download-client API keys must be different URL-safe values of 16 to 256 characters, or leave both empty to generate them")
	}
	return nil
}

func ValidLidarrKey(key string) bool {
	return len(key) >= 16 && len(key) <= 256 && url.QueryEscape(key) == key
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
	SourceFile string `yaml:"-" json:"-"`
	HTTP       struct {
		Listen           string
		WebLoginRequired bool   `yaml:"web_login_required"`
		SecureCookies    bool   `yaml:"secure_cookies"`
		AdminUsername    string `yaml:"admin_username" json:"-"`
		AdminPassword    string `yaml:"admin_password" json:"-"`
	}
	Soulseek struct {
		Username, Address string
		ListenPort        int    `yaml:"listen_port"`
		AllowPrivatePeers bool   `yaml:"allow_private_peers"`
		Password          string `yaml:"password" json:"-"`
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
	c.HTTP.Listen = "127.0.0.1:8842"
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
		var err error
		c.SourceFile, err = filepath.Abs(name)
		if err != nil {
			return c, err
		}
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
	c.HTTP.AdminUsername = strings.TrimSpace(c.HTTP.AdminUsername)
	if user := strings.TrimSpace(os.Getenv(AdminUsernameEnv)); user != "" {
		c.HTTP.AdminUsername = user
	}
	if pass := os.Getenv(AdminPasswordEnv); pass != "" {
		c.HTTP.AdminPassword = pass
	}
	if (c.HTTP.AdminUsername == "") != (c.HTTP.AdminPassword == "") {
		return c, errors.New("set both the admin username and password with " + AdminUsernameEnv + " and " + AdminPasswordEnv + ", or http.admin_username and http.admin_password")
	}
	if len(c.HTTP.AdminUsername) > 64 || len(c.HTTP.AdminPassword) > 1024 {
		slog.Warn("ignoring admin credentials because the username exceeds 64 bytes or the password exceeds 1024 bytes")
		c.HTTP.AdminUsername, c.HTTP.AdminPassword = "", ""
	} else if c.HTTP.AdminPassword != "" && len(c.HTTP.AdminPassword) < MinAdminPasswordLength {
		slog.Warn("http.admin_password is shorter than recommended", "recommended_minimum_bytes", MinAdminPasswordLength)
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
	if port := os.Getenv(PeerPortEnv); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil {
			return c, fmt.Errorf("%s must be a port number", PeerPortEnv)
		}
		c.Soulseek.ListenPort = n
	}
	if _, _, err := net.SplitHostPort(c.HTTP.Listen); err != nil {
		return c, errors.New("invalid HTTP listen address")
	}
	if _, _, err := net.SplitHostPort(c.Soulseek.Address); err != nil {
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
