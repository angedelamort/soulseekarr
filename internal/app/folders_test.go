package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"soulseekarr/internal/config"
)

func folderService(t *testing.T) (*Service, string) {
	t.Helper()
	t.Setenv(config.AdminUsernameEnv, "")
	t.Setenv(config.AdminPasswordEnv, "")
	t.Setenv(config.PeerPortEnv, "")
	t.Setenv(config.DownloadDirEnv, "")
	t.Setenv(config.ShareRootsEnv, "")
	c, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	c.Storage.Database = filepath.Join(dir, "state", "state.db")
	c.Transfers.IncompleteDir = filepath.Join(dir, "staging")
	c.Transfers.CompletedDir = filepath.Join(dir, "complete")
	c.Transfers.ReserveBytes = 0
	s, err := Open(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	s.Start(restartFixture{reply: s.Hooks().Result, media: []byte("fixture"), entered: make(chan int64, 2)})
	t.Cleanup(func() { s.Close() })
	return s, dir
}

func TestDownloadFoldersAreCreatedAndPersisted(t *testing.T) {
	t.Setenv(config.AdminUsernameEnv, "")
	t.Setenv(config.AdminPasswordEnv, "")
	t.Setenv(config.PeerPortEnv, "")
	t.Setenv(config.DownloadDirEnv, "")
	t.Setenv(config.ShareRootsEnv, "")
	c, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	c.Storage.Database = filepath.Join(dir, "state", "state.db")
	c.Transfers.IncompleteDir = filepath.Join(dir, "staging")
	c.Transfers.CompletedDir = filepath.Join(dir, "complete")
	c.Transfers.ReserveBytes = 0
	s, err := Open(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	completed := filepath.Join(dir, "finished")
	incomplete := filepath.Join(dir, "partials")
	if err := s.SetDownloadFolders(completed, incomplete); err != nil {
		s.Close()
		t.Fatal(err)
	}
	for _, path := range []string{completed, incomplete} {
		info, err := os.Stat(path)
		if err != nil || !info.IsDir() {
			s.Close()
			t.Fatalf("folder %s was not created: %v", path, err)
		}
	}
	if got := s.StorageSettings(); got.DownloadFolder != completed || got.IncompleteFolder != incomplete {
		s.Close()
		t.Fatalf("storage settings = %+v", got)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if got := reopened.StorageSettings(); got.DownloadFolder != completed || got.IncompleteFolder != incomplete {
		t.Fatalf("reopened storage settings = %+v", got)
	}
}

func TestIncompleteFolderRejectsRelativeAndSharedPaths(t *testing.T) {
	s, dir := folderService(t)
	if err := s.SetIncompleteFolder("partials"); err == nil {
		t.Fatal("accepted a relative incomplete folder")
	}
	shared := filepath.Join(dir, "library")
	if err := os.Mkdir(shared, 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.SetShareFolders([]config.Share{{Name: "Music", Path: shared}}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetIncompleteFolder(filepath.Join(shared, "partials")); err == nil {
		t.Fatal("accepted an incomplete folder inside a share")
	}
}

func TestQueuedJobKeepsItsIncompleteFolder(t *testing.T) {
	s, dir := folderService(t)
	search, err := s.NewSearch(SearchRequest{Query: "fixture album"})
	if err != nil {
		t.Fatal(err)
	}
	page, err := s.Results(search.ID, nil, "name", "", 10)
	if err != nil || len(page.Items) == 0 {
		t.Fatalf("search results: %+v %v", page, err)
	}
	job, err := s.Queue(QueueRequest{SearchID: search.ID, ResultIDs: []string{page.Items[0].ID}, Destination: "music"}, "keep-incomplete")
	if err != nil {
		t.Fatal(err)
	}
	original := s.IncompleteFolder()
	next := filepath.Join(dir, "partials")
	if err := s.SetIncompleteFolder(next); err != nil {
		t.Fatal(err)
	}
	stored, err := s.Job(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.IncompleteRoot != original {
		t.Fatalf("job incomplete folder = %q, want %q", stored.IncompleteRoot, original)
	}
	if s.IncompleteFolder() != next {
		t.Fatalf("current incomplete folder = %q, want %q", s.IncompleteFolder(), next)
	}
}
