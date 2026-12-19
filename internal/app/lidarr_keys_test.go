package app

import (
	"context"
	"path/filepath"
	"testing"

	"soulseekarr/internal/config"
)

func TestLidarrBridgeKeysAreCreatedOnce(t *testing.T) {
	t.Setenv(config.AdminUsernameEnv, "")
	t.Setenv(config.AdminPasswordEnv, "")
	t.Setenv(config.PeerPortEnv, "")
	t.Setenv(config.DownloadDirEnv, "")
	c, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	c.Storage.Database = filepath.Join(dir, "state.db")
	c.Transfers.IncompleteDir = filepath.Join(dir, "parts")
	c.Transfers.CompletedDir = filepath.Join(dir, "complete")
	first, err := Open(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	indexer, download := first.Config.LidarrBridge.IndexerKey, first.Config.LidarrBridge.DownloadKey
	first.Close()
	if !config.ValidLidarrKey(indexer) || !config.ValidLidarrKey(download) || indexer == download {
		t.Fatalf("generated keys: %q %q", indexer, download)
	}
	second, err := Open(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if second.Config.LidarrBridge.IndexerKey != indexer || second.Config.LidarrBridge.DownloadKey != download {
		t.Fatal("restart replaced the Lidarr bridge keys")
	}
	c.LidarrBridge.IndexerKey = "indexer-fixture-key"
	c.LidarrBridge.DownloadKey = "sabnzbd-fixture-key"
	explicit, err := Open(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	defer explicit.Close()
	if explicit.Config.LidarrBridge.IndexerKey != "indexer-fixture-key" || explicit.Config.LidarrBridge.DownloadKey != "sabnzbd-fixture-key" {
		t.Fatalf("config keys were replaced: %+v", explicit.Config.LidarrBridge)
	}
}
