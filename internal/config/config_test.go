package config

import (
	"bytes"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func clearDeploymentEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{AdminUsernameEnv, AdminPasswordEnv, PeerPortEnv, ShareRootsEnv, DownloadDirEnv} {
		t.Setenv(key, "")
	}
}

func TestConfigExamplesAndPassword(t *testing.T) {
	clearDeploymentEnv(t)
	for _, name := range []string{"../../config.example.yaml", "../../deploy/synology/config.example.yaml"} {
		c, err := Load(name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if c.Search.Timeout != 30*time.Second || c.Soulseek.ListenPort != 50300 || c.Soulseek.Password != "" || c.APIKey != "" {
			t.Fatalf("%s has unexpected config", name)
		}
	}
	synology, err := Load("../../deploy/synology/config.example.yaml")
	if err != nil || synology.Storage.Database != "/config/state.db" || synology.Transfers.CompletedDir != "/downloads/complete" || synology.HTTP.Listen != "0.0.0.0:8842" {
		t.Fatalf("container config paths: %+v %v", synology.Storage, err)
	}
	path := filepath.Join(t.TempDir(), "instance.yaml")
	if err := os.WriteFile(path, []byte("soulseek:\n  username: adlm\n  password: fixture-password\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil || c.Soulseek.Username != "adlm" || c.Soulseek.Password != "fixture-password" {
		t.Fatalf("password did not load from YAML: %v", err)
	}
}

func TestDeploymentFolderOverrides(t *testing.T) {
	clearDeploymentEnv(t)
	t.Setenv(ShareRootsEnv, `[{"name":"Music","path":"/shares/music"}]`)
	t.Setenv(DownloadDirEnv, "/downloads/music")
	c, err := Load("../../config.example.yaml")
	if err != nil || !c.ShareRootsFromEnv || len(c.Sharing.Roots) != 1 || c.DownloadDirOverride != "/downloads/music" {
		t.Fatalf("folder overrides did not load: %v", err)
	}
	demo, err := LoadDemo()
	if err != nil || demo.ShareRootsFromEnv || len(demo.Sharing.Roots) != 0 || demo.DownloadDirOverride != "" {
		t.Fatalf("demo inherited deployment folders: %v", err)
	}
}

func TestAdminCredentialsFromYAML(t *testing.T) {
	clearDeploymentEnv(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "instance.yaml")
	if err := os.WriteFile(path, []byte("http:\n  admin_username: ' admin '\n  admin_password: 'fixture-password'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil || c.HTTP.AdminUsername != "admin" || c.HTTP.AdminPassword != "fixture-password" || c.APIKey != "" || c.SourceFile != path {
		t.Fatalf("admin credentials did not load from YAML: %v", err)
	}
	if err := os.WriteFile(path, []byte("http:\n  admin_username: admin\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("accepted an incomplete admin account")
	}
}

func TestAdminCredentialLengthWarnings(t *testing.T) {
	clearDeploymentEnv(t)
	for _, tc := range []struct {
		name, username, password string
		keepCredentials          bool
	}{
		{"short password", "admin", "short-pass", true},
		{"oversized username", strings.Repeat("a", 65), "fixture-password", false},
		{"oversized password", "admin", strings.Repeat("p", 1025), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
			t.Cleanup(func() { slog.SetDefault(previous) })
			path := filepath.Join(t.TempDir(), "instance.yaml")
			yaml := fmt.Sprintf("http:\n  admin_username: %q\n  admin_password: %q\n", tc.username, tc.password)
			if err := os.WriteFile(path, []byte(yaml), 0600); err != nil {
				t.Fatal(err)
			}
			c, err := Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(logs.String(), "level=WARN") {
				t.Fatalf("expected a warning, got %q", logs.String())
			}
			wantUsername, wantPassword := tc.username, tc.password
			if !tc.keepCredentials {
				wantUsername, wantPassword = "", ""
			}
			if c.HTTP.AdminUsername != wantUsername || c.HTTP.AdminPassword != wantPassword || !c.HTTP.WebLoginRequired {
				t.Fatal("unexpected browser sign-in configuration")
			}
		})
	}
}

func TestAdminEnvOverridesYAML(t *testing.T) {
	clearDeploymentEnv(t)
	path := filepath.Join(t.TempDir(), "instance.yaml")
	if err := os.WriteFile(path, []byte("http:\n  admin_username: from-file\n  admin_password: file-password-ok\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil || c.HTTP.AdminUsername != "from-file" || c.HTTP.AdminPassword != "file-password-ok" {
		t.Fatalf("YAML admin credentials: %+v %v", c.HTTP, err)
	}
	t.Setenv(AdminUsernameEnv, "from-env")
	c, err = Load(path)
	if err != nil || c.HTTP.AdminUsername != "from-env" || c.HTTP.AdminPassword != "file-password-ok" {
		t.Fatalf("username env did not override YAML: %+v %v", c.HTTP, err)
	}
	t.Setenv(AdminPasswordEnv, "env-password-ok")
	c, err = Load(path)
	if err != nil || c.HTTP.AdminUsername != "from-env" || c.HTTP.AdminPassword != "env-password-ok" {
		t.Fatalf("password env did not override YAML: %+v %v", c.HTTP, err)
	}
}

func TestPeerPortOverride(t *testing.T) {
	clearDeploymentEnv(t)
	t.Setenv(PeerPortEnv, "51000")
	c, err := Load("../../config.example.yaml")
	if err != nil || c.Soulseek.ListenPort != 51000 {
		t.Fatalf("peer port: %d %v", c.Soulseek.ListenPort, err)
	}
	t.Setenv(PeerPortEnv, "nope")
	if _, err = Load("../../config.example.yaml"); err == nil {
		t.Fatal("accepted a non-numeric peer port")
	}
}

func TestLidarrBridgeKeysStayInConfig(t *testing.T) {
	clearDeploymentEnv(t)
	path := filepath.Join(t.TempDir(), "instance.yaml")
	body := "lidarr_bridge:\n  enabled: true\n  base_url: http://soulseekarr:8842\n  search_timeout: 8s\n  setup_artist: Juniper Static\n  setup_album: Night Atlas\n"
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil || !c.LidarrBridge.Enabled || c.LidarrBridge.IndexerKey != "" || c.LidarrBridge.DownloadKey != "" {
		t.Fatalf("empty keys should be left for first-start generation: %+v %v", c.LidarrBridge, err)
	}
	oneKey := body + "  indexer_api_key: indexer-fixture-key\n"
	if err := os.WriteFile(path, []byte(oneKey), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = Load(path); err == nil {
		t.Fatal("accepted one Lidarr bridge key")
	}
	body += "  indexer_api_key: indexer-fixture-key\n  download_client_api_key: sabnzbd-fixture-key\n"
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	c, err = Load(path)
	if err != nil || !c.LidarrBridge.Enabled || c.LidarrBridge.IndexerKey != "indexer-fixture-key" || c.LidarrBridge.DownloadKey != "sabnzbd-fixture-key" {
		t.Fatalf("bridge keys: %+v %v", c.LidarrBridge, err)
	}
}
