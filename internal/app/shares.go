package app

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"soulseekarr/internal/config"
	"soulseekarr/internal/engine"
	"soulseekarr/internal/protocol"
)

type ShareStatus struct {
	Name    string     `json:"name"`
	Status  string     `json:"status"`
	Count   int        `json:"file_count"`
	Checked *time.Time `json:"checked_at,omitempty"`
	Error   string     `json:"error,omitempty"`
}
type shareFile struct {
	engine.File
	root, relative string
	modified       time.Time
}

func (s *Service) Shares() (bool, []ShareStatus, []engine.File) {
	s.shareMu.RLock()
	defer s.shareMu.RUnlock()
	status := append([]ShareStatus{}, s.shareRoots...)
	preview := make([]engine.File, 0, min(50, len(s.shares)))
	for _, f := range s.shares {
		preview = append(preview, f.File)
		if len(preview) == 50 {
			break
		}
	}
	sort.Slice(preview, func(i, j int) bool { return preview[i].Path < preview[j].Path })
	return s.scanning, status, preview
}
func (s *Service) shareFiles() []engine.File {
	s.shareMu.RLock()
	defer s.shareMu.RUnlock()
	files := make([]engine.File, 0, len(s.shares))
	for _, f := range s.shares {
		files = append(files, f.File)
	}
	return files
}
func (s *Service) Rescan() {
	s.shareMu.Lock()
	defer s.shareMu.Unlock()
	s.rescanLocked()
}
func (s *Service) rescanLocked() {
	if s.scanning {
		return
	}
	s.scanning = true
	s.spawn(s.scan)
}
func (s *Service) scan() {
	for {
		s.shareMu.RLock()
		roots, generation := s.shareFolders, s.shareGeneration
		s.shareMu.RUnlock()
		files, status, folders := s.scanFolders(roots)
		s.shareMu.Lock()
		if generation != s.shareGeneration {
			s.shareMu.Unlock()
			continue
		}
		s.shares, s.shareRoots = files, status
		s.shareMu.Unlock()
		s.Network.Publish(folders, uint32(len(files)))
		s.shareMu.Lock()
		if generation != s.shareGeneration {
			s.shareMu.Unlock()
			continue
		}
		s.scanning = false
		s.shareMu.Unlock()
		s.Events.Publish("share.scan_completed", "", nil)
		return
	}
}
func (s *Service) scanFolders(roots []config.Share) (map[string]shareFile, []ShareStatus, uint32) {
	files := make(map[string]shareFile)
	folders := map[string]bool{}
	status := make([]ShareStatus, 0)
	protected := s.protectedSharePaths()
	budget := 0
	for _, cfg := range roots {
		now := time.Now().UTC()
		info := ShareStatus{Name: cfg.Name, Status: "ready", Checked: &now}
		root, err := os.OpenRoot(cfg.Path)
		if err == nil {
			base, e := resolveSharePath(cfg.Path)
			if e != nil {
				err = e
			} else {
				err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
					if s.ctx.Err() != nil {
						return s.ctx.Err()
					}
					if err != nil {
						return err
					}
					if name == "." {
						if isPrivateSharePath(base, protected) {
							return fs.SkipDir
						}
						return nil
					}
					if excludedName(path.Base(name)) || isPrivateSharePath(filepath.Join(base, filepath.FromSlash(name)), protected) {
						if d.IsDir() {
							return fs.SkipDir
						}
						return nil
					}
					if d.IsDir() || !d.Type().IsRegular() {
						return nil
					}
					if !utf8.ValidString(name) || len(name) > 1024 || strings.ContainsAny(name, "\\\x00") {
						return nil
					}
					if len(files) >= protocol.MaxFiles || budget+len(name)+96 > 4<<20 {
						info.Status = "partial"
						return fs.SkipAll
					}
					stat, err := d.Info()
					if err != nil {
						return nil
					}
					remote := cfg.Name + "\\" + strings.ReplaceAll(name, "/", "\\")
					files[remote] = shareFile{engine.File{Path: remote, Size: stat.Size()}, cfg.Path, filepath.FromSlash(name), stat.ModTime()}
					folders[path.Join(cfg.Name, path.Dir(name))] = true
					budget += len(name) + 96
					info.Count++
					return nil
				})
			}
			root.Close()
		}
		if err != nil {
			slog.Warn("could not index share", "share", cfg.Name, "error", err)
			info.Status, info.Error = "failed", "The configured share could not be read."
		}
		status = append(status, info)
	}
	return files, status, uint32(len(folders))
}
func excludedName(name string) bool {
	low := strings.ToLower(name)
	return strings.HasPrefix(name, ".") || low == "secrets" || low == "slsk_password" || low == "api_token" ||
		strings.HasSuffix(low, ".part") || strings.HasSuffix(low, ".pem") || strings.HasSuffix(low, ".key")
}
func (s *Service) isPrivate(name string) bool {
	return isPrivateSharePath(name, s.protectedSharePaths())
}
func (s *Service) protectedSharePaths() []string {
	paths := []string{s.IncompleteFolder(), filepath.Dir(s.Config.Storage.Database), s.Config.SourceFile}
	for _, job := range s.Jobs() {
		if job.IncompleteRoot != "" {
			paths = append(paths, job.IncompleteRoot)
		}
	}
	protected := make([]string, 0, len(paths))
	for _, p := range paths {
		if p == "" {
			continue
		}
		if real, e := resolveSharePath(p); e == nil {
			p = real
		}
		p, _ = filepath.Abs(p)
		protected = append(protected, p)
	}
	return protected
}
func isPrivateSharePath(name string, protected []string) bool {
	abs, _ := filepath.Abs(name)
	for _, p := range protected {
		if rel, err := filepath.Rel(p, abs); err == nil && filepath.IsLocal(rel) {
			return true
		}
	}
	return false
}
func (s *Service) openShare(remote string) (engine.ReadSeekCloser, int64, error) {
	s.shareMu.RLock()
	f, ok := s.shares[remote]
	s.shareMu.RUnlock()
	if !ok {
		return nil, 0, ErrMissing
	}
	root, err := os.OpenRoot(f.root)
	if err != nil {
		return nil, 0, err
	}
	defer root.Close()
	if real, e := resolveSharePath(filepath.Join(f.root, f.relative)); e != nil || s.isPrivate(real) {
		return nil, 0, ErrMissing
	}
	entry, err := root.Lstat(f.relative)
	if err != nil || !entry.Mode().IsRegular() {
		return nil, 0, ErrMissing
	}
	file, err := root.Open(f.relative)
	if err != nil {
		return nil, 0, err
	}
	info, err := file.Stat()
	if err != nil || !os.SameFile(info, entry) || info.Size() != f.Size || !info.ModTime().Equal(f.modified) {
		file.Close()
		return nil, 0, errors.New("share changed since scan")
	}
	return file, f.Size, nil
}
