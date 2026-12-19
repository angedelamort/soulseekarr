package app

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

type DirEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type DirListing struct {
	Path    string     `json:"path"`
	Parent  string     `json:"parent,omitempty"`
	Entries []DirEntry `json:"entries"`
}

const maxDirEntries = 500

func (s *Service) ListDirectories(path string) (DirListing, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return DirListing{Entries: directoryRoots(s.DownloadFolder())}, nil
	}
	if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) {
		return DirListing{}, fmt.Errorf("%w: enter an absolute folder path", ErrInvalid)
	}
	path = filepath.Clean(path)
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return DirListing{}, fmt.Errorf("%w: that folder does not exist", ErrMissing)
		}
		return DirListing{}, fmt.Errorf("%w: that folder cannot be opened", ErrInvalid)
	}
	if !info.IsDir() {
		return DirListing{}, fmt.Errorf("%w: choose a folder", ErrInvalid)
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return DirListing{}, fmt.Errorf("%w: that folder cannot be read", ErrInvalid)
	}
	out := DirListing{Path: path, Parent: parentDirectory(path)}
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		out.Entries = append(out.Entries, DirEntry{Name: entry.Name(), Path: filepath.Join(path, entry.Name())})
		if len(out.Entries) >= maxDirEntries {
			break
		}
	}
	sort.Slice(out.Entries, func(i, j int) bool {
		return strings.ToLower(out.Entries[i].Name) < strings.ToLower(out.Entries[j].Name)
	})
	return out, nil
}

func directoryRoots(download string) []DirEntry {
	var roots []DirEntry
	if download != "" {
		roots = append(roots, DirEntry{Name: "Completed downloads", Path: download})
	}
	if runtime.GOOS == "windows" {
		for c := 'A'; c <= 'Z'; c++ {
			drive := string(c) + `:\`
			if info, err := os.Stat(drive); err == nil && info.IsDir() {
				roots = append(roots, DirEntry{Name: drive, Path: drive})
			}
		}
		return roots
	}
	roots = append(roots, DirEntry{Name: "/", Path: "/"})
	if home, err := os.UserHomeDir(); err == nil && home != "" && home != "/" {
		roots = append(roots, DirEntry{Name: "Home", Path: home})
	}
	return roots
}

func parentDirectory(path string) string {
	parent := filepath.Dir(path)
	if parent == path {
		return ""
	}
	if runtime.GOOS == "windows" {
		vol := filepath.VolumeName(path)
		if filepath.Clean(path) == vol+`\` {
			return ""
		}
	}
	return parent
}
