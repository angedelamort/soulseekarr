package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func (s *Service) CompletedFilePath(jobID, fileID string) (path, name string, err error) {
	j, err := s.Job(jobID)
	if err != nil {
		return "", "", err
	}
	var file *JobFile
	for i := range j.Files {
		if j.Files[i].ID == fileID {
			file = &j.Files[i]
			break
		}
	}
	if file == nil {
		return "", "", ErrMissing
	}
	if file.Status != "completed" || file.Local == "" {
		return "", "", fmt.Errorf("%w: that file is not available to play yet", ErrConflict)
	}
	if j.DownloadRoot == "" || j.Directory == "" || !filepath.IsLocal(file.Local) {
		return "", "", fmt.Errorf("%w: that file path is invalid", ErrInvalid)
	}
	root := filepath.Clean(j.DownloadRoot)
	path = filepath.Join(root, filepath.FromSlash(j.Directory), file.Local)
	path = filepath.Clean(path)
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return "", "", fmt.Errorf("%w: that file path is invalid", ErrInvalid)
	}
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", "", fmt.Errorf("%w: the completed file is missing on disk", ErrMissing)
		}
		return "", "", fmt.Errorf("%w: the completed file cannot be opened", ErrInvalid)
	}
	if !info.Mode().IsRegular() {
		return "", "", fmt.Errorf("%w: that path is not a file", ErrInvalid)
	}
	name = file.Name
	if name == "" {
		name = file.Local
	}
	return path, name, nil
}

func AudioContentType(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	case ".ogg":
		return "audio/ogg"
	case ".opus":
		return "audio/ogg"
	case ".flac":
		return "audio/flac"
	case ".m4a", ".aac", ".mp4":
		return "audio/mp4"
	default:
		return "application/octet-stream"
	}
}
