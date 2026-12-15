package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestConfigExamplesAndSecretFilePrecedence(t *testing.T) {
	for _, key := range []string{"API_TOKEN_FILE", "SLSK_PASSWORD_FILE", "API_TOKEN", "SLSK_PASSWORD", ShareRootsEnv, DownloadDirEnv} {
		t.Setenv(key, "")
	}
	for _, name := range []string{"../../config.example.yaml", "../../deploy/synology/config.example.yaml"} {
		c, err := Load(name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if c.Search.Timeout != 30*time.Second || c.Soulseek.ListenPort != 50300 {
			t.Fatalf("%s has unexpected config", name)
		}
	}
	secret := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(secret, []byte("fixture-password\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SLSK_PASSWORD_FILE", secret)
	t.Setenv("SLSK_PASSWORD", "fallback")
	c, err := Load("")
	if err != nil || c.Soulseek.Password != "fixture-password" {
		t.Fatal("secret file did not take precedence")
	}
}

func TestDeploymentFolderOverrides(t *testing.T) {
	t.Setenv("API_TOKEN_FILE", "")
	t.Setenv("SLSK_PASSWORD_FILE", "")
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
