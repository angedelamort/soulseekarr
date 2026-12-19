package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestListDirectories(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "Music")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	s := &Service{}
	s.downloadFolder = root
	listing, err := s.ListDirectories("")
	if err != nil {
		t.Fatal(err)
	}
	if len(listing.Entries) == 0 {
		t.Fatal("expected roots")
	}
	listing, err = s.ListDirectories(root)
	if err != nil {
		t.Fatal(err)
	}
	if listing.Path != root || len(listing.Entries) != 1 || listing.Entries[0].Path != child {
		t.Fatalf("unexpected listing: %+v", listing)
	}
}

func TestAudioContentType(t *testing.T) {
	if got := AudioContentType("track.flac"); got != "audio/flac" {
		t.Fatalf("flac type = %q", got)
	}
	if got := AudioContentType("track.mp3"); got != "audio/mpeg" {
		t.Fatalf("mp3 type = %q", got)
	}
}
