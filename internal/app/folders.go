package app

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"soulseekarr/internal/config"
)

type StorageSettings struct {
	DownloadFolder   string         `json:"download_folder"`
	IncompleteFolder string         `json:"incomplete_folder"`
	DownloadEnv      string         `json:"download_env,omitempty"`
	ShareFolders     []config.Share `json:"share_folders"`
	SharesEnv        string         `json:"shares_env,omitempty"`
}

func (s *Service) loadFolders() error {
	s.downloadFolder = s.Config.Transfers.CompletedDir
	s.incompleteFolder = s.Config.Transfers.IncompleteDir
	s.shareFolders = slices.Clone(s.Config.Sharing.Roots)
	if s.Config.DownloadDirOverride != "" {
		s.downloadFolder = s.Config.DownloadDirOverride
	} else {
		if err := s.GetSetting("download_folder", &s.downloadFolder); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	if err := s.GetSetting("incomplete_folder", &s.incompleteFolder); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if !s.Config.ShareRootsFromEnv {
		if err := s.GetSetting("share_folders", &s.shareFolders); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	var err error
	s.downloadFolder, err = filepath.Abs(s.downloadFolder)
	if err != nil {
		return err
	}
	s.incompleteFolder, err = filepath.Abs(s.incompleteFolder)
	if err != nil {
		return err
	}
	s.Config.Transfers.IncompleteDir = s.incompleteFolder
	for i := range s.shareFolders {
		s.shareFolders[i].Path, err = filepath.Abs(s.shareFolders[i].Path)
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) DownloadFolder() string {
	s.transferMu.Lock()
	defer s.transferMu.Unlock()
	return s.downloadFolder
}

func (s *Service) IncompleteFolder() string {
	s.transferMu.Lock()
	defer s.transferMu.Unlock()
	return s.incompleteFolder
}

func (s *Service) StorageSettings() StorageSettings {
	s.transferMu.Lock()
	v := StorageSettings{DownloadFolder: s.downloadFolder, IncompleteFolder: s.incompleteFolder}
	s.transferMu.Unlock()
	s.shareMu.RLock()
	v.ShareFolders = append([]config.Share{}, s.shareFolders...)
	s.shareMu.RUnlock()
	if s.Config.DownloadDirOverride != "" {
		v.DownloadEnv = config.DownloadDirEnv
	}
	if s.Config.ShareRootsFromEnv {
		v.SharesEnv = config.ShareRootsEnv
	}
	return v
}

func (s *Service) SetDownloadFolder(folder string) error {
	return s.setDownloadFolders(&folder, nil)
}

func (s *Service) SetIncompleteFolder(folder string) error {
	return s.setDownloadFolders(nil, &folder)
}

func (s *Service) SetDownloadFolders(download, incomplete string) error {
	return s.setDownloadFolders(&download, &incomplete)
}

func (s *Service) setDownloadFolders(download, incomplete *string) error {
	current := s.StorageSettings()
	completed, partial := current.DownloadFolder, current.IncompleteFolder
	if download != nil {
		folder, err := normalizeFolder(*download)
		if s.Config.DownloadDirOverride != "" {
			if err != nil || folder != current.DownloadFolder {
				return fmt.Errorf("%w: the download folder is set by %s", ErrConflict, config.DownloadDirEnv)
			}
		} else {
			if err != nil {
				return err
			}
			completed = folder
		}
	}
	if incomplete != nil {
		folder, err := normalizeFolder(*incomplete)
		if err != nil {
			return err
		}
		partial = folder
	}
	if completed == partial {
		return fmt.Errorf("%w: completed and incomplete downloads must use different folders", ErrInvalid)
	}
	if err := s.checkIncompleteShares(partial); err != nil {
		return err
	}
	if err := ensureDownloadFolder(completed, "completed-download"); err != nil {
		return err
	}
	if err := ensureDownloadFolder(partial, "incomplete-download"); err != nil {
		return err
	}
	if err := checkDownloadFolder(partial, completed); err != nil {
		return err
	}
	s.transferMu.Lock()
	defer s.transferMu.Unlock()
	if download != nil && s.Config.DownloadDirOverride == "" && completed != s.downloadFolder {
		if err := s.SetSetting("download_folder", completed); err != nil {
			return err
		}
		s.downloadFolder = completed
	}
	if incomplete != nil && partial != s.incompleteFolder {
		if err := s.SetSetting("incomplete_folder", partial); err != nil {
			return err
		}
		s.incompleteFolder = partial
		s.Config.Transfers.IncompleteDir = partial
	}
	return nil
}

func (s *Service) checkIncompleteShares(incomplete string) error {
	s.shareMu.RLock()
	defer s.shareMu.RUnlock()
	for _, folder := range s.shareFolders {
		if pathsOverlap(incomplete, folder.Path) {
			return fmt.Errorf("%w: the incomplete-download folder cannot overlap a shared folder", ErrInvalid)
		}
	}
	return nil
}

func normalizeFolder(folder string) (string, error) {
	folder = strings.TrimSpace(folder)
	if !filepath.IsAbs(folder) || strings.ContainsRune(folder, 0) {
		return "", fmt.Errorf("%w: enter an absolute path on the Soulseekarr server", ErrInvalid)
	}
	return filepath.Clean(folder), nil
}

func ensureDownloadFolder(path, role string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return fmt.Errorf("%w: Soulseekarr cannot create or write to the %s folder", ErrInvalid, role)
	}
	return nil
}

func checkDownloadFolder(incomplete, completed string) error {
	probe, err := os.MkdirTemp(completed, ".soulseekarr-check-")
	if err != nil {
		return fmt.Errorf("%w: choose a folder that Soulseekarr can write to", ErrInvalid)
	}
	defer os.Remove(probe)
	file, err := os.CreateTemp(incomplete, ".soulseekarr-check-")
	if err != nil {
		return fmt.Errorf("%w: Soulseekarr cannot write to the incomplete-download folder", ErrInvalid)
	}
	defer os.Remove(file.Name())
	if err = file.Close(); err != nil {
		return err
	}
	link := filepath.Join(probe, "download")
	if err := os.Link(file.Name(), link); err != nil {
		return fmt.Errorf("%w: both download folders must support hard links on the same filesystem", ErrInvalid)
	}
	return os.Remove(link)
}

func pathsOverlap(a, b string) bool {
	a, _ = filepath.Abs(a)
	b, _ = filepath.Abs(b)
	if rel, err := filepath.Rel(a, b); err == nil && (rel == "." || filepath.IsLocal(rel)) {
		return true
	}
	if rel, err := filepath.Rel(b, a); err == nil && (rel == "." || filepath.IsLocal(rel)) {
		return true
	}
	return false
}

func (s *Service) SetShareFolders(roots []config.Share) error {
	if s.Config.ShareRootsFromEnv {
		return fmt.Errorf("%w: shared folders are set by %s", ErrConflict, config.ShareRootsEnv)
	}
	roots = slices.Clone(roots)
	for i := range roots {
		roots[i].Name = strings.TrimSpace(roots[i].Name)
		roots[i].Path = strings.TrimSpace(roots[i].Path)
	}
	if err := config.ValidateShares(roots); err != nil {
		return fmt.Errorf("%w: %s", ErrInvalid, err)
	}
	for i, folder := range roots {
		if !filepath.IsAbs(folder.Path) {
			return fmt.Errorf("%w: enter an absolute path for %s", ErrInvalid, folder.Name)
		}
		roots[i].Path = filepath.Clean(folder.Path)
		if base, err := resolveSharePath(folder.Path); err == nil && s.isPrivate(base) {
			return fmt.Errorf("%w: %s points to a private Soulseekarr folder", ErrInvalid, folder.Name)
		}
	}
	s.shareMu.Lock()
	defer s.shareMu.Unlock()
	if err := s.SetSetting("share_folders", roots); err != nil {
		return err
	}
	s.shareFolders = roots
	s.shareGeneration++
	s.shares = make(map[string]shareFile)
	s.shareRoots = nil
	s.rescanLocked()
	return nil
}
