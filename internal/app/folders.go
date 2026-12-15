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
	s.shareFolders = slices.Clone(s.Config.Sharing.Roots)
	if s.Config.DownloadDirOverride != "" {
		s.downloadFolder = s.Config.DownloadDirOverride
	} else {
		if err := s.GetSetting("download_folder", &s.downloadFolder); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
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

func (s *Service) StorageSettings() StorageSettings {
	v := StorageSettings{DownloadFolder: s.DownloadFolder()}
	v.IncompleteFolder, _ = filepath.Abs(s.Config.Transfers.IncompleteDir)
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
	if s.Config.DownloadDirOverride != "" {
		return fmt.Errorf("%w: the download folder is set by %s", ErrConflict, config.DownloadDirEnv)
	}
	folder = strings.TrimSpace(folder)
	if !filepath.IsAbs(folder) || strings.ContainsRune(folder, 0) {
		return fmt.Errorf("%w: enter an absolute path on the Soulseekarr server", ErrInvalid)
	}
	folder = filepath.Clean(folder)
	if err := checkDownloadFolder(s.Config.Transfers.IncompleteDir, folder); err != nil {
		return err
	}
	s.transferMu.Lock()
	defer s.transferMu.Unlock()
	if err := s.SetSetting("download_folder", folder); err != nil {
		return err
	}
	s.downloadFolder = folder
	return nil
}

func checkDownloadFolder(incomplete, completed string) error {
	probe, err := os.MkdirTemp(completed, ".soulseekarr-check-")
	if err != nil {
		return fmt.Errorf("%w: choose an existing folder that Soulseekarr can write to", ErrInvalid)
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
