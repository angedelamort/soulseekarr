package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"soulseekarr/internal/engine"
)

// LocalSource identifies an indexed shared file or a managed completed file.
// Callers never supply a filesystem path outside the existing share index.
type LocalSource struct {
	Kind     string     `json:"kind"`
	JobID    string     `json:"job_id,omitempty"`
	FileID   string     `json:"file_id,omitempty"`
	Path     string     `json:"path,omitempty"`
	Modified *time.Time `json:"modified_at,omitempty"`
}

type ReplacementRequest struct {
	SearchID string       `json:"search_id,omitempty"`
	BrowseID string       `json:"browse_id,omitempty"`
	ResultID string       `json:"result_id,omitempty"`
	Local    *LocalSource `json:"local_source,omitempty"`
}

type LocalMatchRequest struct {
	Query   string  `json:"query"`
	Filters Filters `json:"filters"`
}

type LocalMatch struct {
	Source LocalSource `json:"source"`
	File   Result      `json:"file"`
}

func jobFileIndex(j *Job, id string) int {
	for i, f := range j.Files {
		if f.ID == id {
			return i
		}
	}
	return -1
}

func compatibleReplacement(target JobFile, source Result) error {
	if source.Size <= 0 || target.Format == "" || !strings.EqualFold(target.Format, source.Format) {
		return fmt.Errorf("%w: choose a file with the same audio format", ErrInvalid)
	}
	if target.SampleRate != nil && *target.SampleRate > 0 && source.SampleRate != nil && *source.SampleRate > 0 && *target.SampleRate != *source.SampleRate {
		return fmt.Errorf("%w: the sample rate differs from the original track", ErrInvalid)
	}
	if target.BitDepth != nil && *target.BitDepth > 0 && source.BitDepth != nil && *source.BitDepth > 0 && *target.BitDepth != *source.BitDepth {
		return fmt.Errorf("%w: the bit depth differs from the original track", ErrInvalid)
	}
	if target.Duration != nil && *target.Duration > 0 && source.Duration != nil && *source.Duration > 0 && math.Abs(float64(*target.Duration)-float64(*source.Duration)) > 3 {
		return fmt.Errorf("%w: the track duration differs by more than three seconds", ErrInvalid)
	}
	return nil
}

// ReplaceSource changes the source of exactly one incomplete file. Its logical
// ID, output filename, job and destination remain the same. The new source gets
// a fresh staging filename because identical file sizes do not prove identical
// bytes.
func (s *Service) ReplaceSource(id, fileID string, request ReplacementRequest) (Job, error) {
	var source Result
	var err error
	if request.Local != nil {
		if request.SearchID != "" || request.BrowseID != "" || request.ResultID != "" {
			return Job{}, ErrInvalid
		}
		ref := *request.Local
		request.Local = &ref
		source, err = s.localResult(ref)
		if err == nil {
			var file engine.ReadSeekCloser
			var size int64
			file, size, err = s.openLocalSource(*request.Local)
			if err == nil {
				modified, statErr := sourceModified(file)
				file.Close()
				if size != source.Size {
					err = ErrMissing
				} else if statErr != nil {
					err = ErrMissing
				} else {
					ref.Modified = &modified
				}
			}
		}
	} else {
		if (request.SearchID == "") == (request.BrowseID == "") || request.ResultID == "" {
			return Job{}, ErrInvalid
		}
		var files []Result
		files, err = s.resolve(QueueRequest{SearchID: request.SearchID, BrowseID: request.BrowseID, ResultIDs: []string{request.ResultID}})
		if err == nil && len(files) == 1 {
			source = files[0]
		} else if err == nil {
			err = ErrMissing
		}
	}
	if err != nil {
		return Job{}, err
	}
	return s.applySources(id, []string{fileID}, []Result{source}, request.Local)
}

type TrackMatch struct {
	FileID   string `json:"file_id"`
	ResultID string `json:"result_id"`
}

func (s *Service) ReplaceRelease(id, searchID string, matches []TrackMatch) (Job, error) {
	if searchID == "" || len(matches) == 0 {
		return Job{}, ErrInvalid
	}
	targets := make([]string, len(matches))
	results := make([]string, len(matches))
	seen := make(map[string]bool)
	for i, match := range matches {
		if match.FileID == "" || seen[match.FileID] {
			return Job{}, ErrInvalid
		}
		seen[match.FileID] = true
		targets[i], results[i] = match.FileID, match.ResultID
	}
	sources, err := s.resolve(QueueRequest{SearchID: searchID, ResultIDs: results})
	if err != nil {
		return Job{}, err
	}
	if len(sources) != len(matches) {
		return Job{}, ErrInvalid
	}
	for _, source := range sources {
		if source.Peer != sources[0].Peer || source.Folder != sources[0].Folder {
			return Job{}, fmt.Errorf("%w: select one release folder", ErrInvalid)
		}
	}
	return s.applySources(id, targets, sources, nil)
}

func (s *Service) applySources(id string, targets []string, sources []Result, local *LocalSource) (Job, error) {
	s.transferMu.Lock()
	defer s.transferMu.Unlock()
	j := s.jobs[id]
	if j == nil {
		return Job{}, ErrMissing
	}
	v := cloneJob(j)
	changed := false
	for i, target := range targets {
		applied, err := s.stageSource(&v, target, sources[i], local)
		if err != nil {
			return Job{}, err
		}
		changed = changed || applied
	}
	if !changed {
		return v, nil
	}
	if err := s.save(&v); err != nil {
		return Job{}, err
	}
	*j = v
	s.Events.Publish("transfer.updated", id, nil)
	s.signal()
	return cloneJob(j), nil
}

func (s *Service) stageSource(v *Job, fileID string, source Result, local *LocalSource) (bool, error) {
	index := jobFileIndex(v, fileID)
	if index < 0 {
		return false, ErrMissing
	}
	f := v.Files[index]
	if f.SourceID == source.ID && f.Size == source.Size && (local == nil || f.LocalSource != nil && f.LocalSource.Modified != nil && local.Modified.Equal(*f.LocalSource.Modified)) {
		return false, nil
	}
	if f.Status == "completed" || s.running[v.ID] != nil || (v.Status != "failed" && v.Status != "retry_wait" && v.Status != "paused" && v.Status != "queued") {
		return false, fmt.Errorf("%w: pause the transfer before replacing an unfinished file", ErrConflict)
	}
	if f.SourceID == "" && f.ID == source.ID {
		return false, fmt.Errorf("%w: this file already uses the selected source", ErrConflict)
	}
	if err := compatibleReplacement(f, source); err != nil {
		return false, err
	}
	for _, old := range s.jobs {
		if old.ID == v.ID {
			old = v
		}
		if old.Destination != v.Destination || old.Status == "canceled" || old.Status == "completed" || old.ID != v.ID && local != nil {
			continue
		}
		for i, other := range old.Files {
			if old.ID == v.ID && i == index {
				continue
			}
			if other.SourceID == source.ID || other.ID == source.ID {
				return false, fmt.Errorf("%w: this source already belongs to another file", ErrConflict)
			}
		}
	}
	root, err := os.OpenRoot(v.DownloadRoot)
	if err != nil {
		return false, errStorage
	}
	defer root.Close()
	if _, err := root.Lstat(filepath.Join(v.Directory, f.Local)); err == nil {
		return false, fmt.Errorf("%w: the destination file already exists. Retry the original file to finalize it", ErrConflict)
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, errStorage
	}
	replacement := &v.Files[index]
	// Earlier selections in this batch may already have reset queued states
	// on the draft. Capture the original state from the locked job.
	old := s.jobs[v.ID].Files[index]
	if old.SourceID != "" && len(old.PreviousSources) == 0 {
		// Older versions only retained the album's original peer.
		replacement.PreviousSources = append(replacement.PreviousSources, SourceAttempt{Peer: v.Peer, Status: "unknown"})
	}
	replacement.PreviousSources = append(replacement.PreviousSources, SourceAttempt{
		Peer: old.Peer, Path: old.Path, Size: old.Size, Bytes: old.Bytes,
		Status: old.Status, Attempts: old.Attempts, Error: old.Error, Local: old.LocalSource != nil,
	})
	replacement.Result = source
	replacement.ID, replacement.Name = f.ID, f.Name
	replacement.QueuedSource = QueuedSource{}
	replacement.SourceID, replacement.LocalSource = source.ID, local
	replacement.StagingVersion++
	replacement.Bytes = 0
	prepareFileRetry(v, index)
	return true, nil
}

func (s *Service) downloadedSource(ref LocalSource) (Job, JobFile, error) {
	job, err := s.Job(ref.JobID)
	if err != nil {
		return Job{}, JobFile{}, err
	}
	index := jobFileIndex(&job, ref.FileID)
	if index < 0 || job.Files[index].Status != "completed" {
		return Job{}, JobFile{}, ErrMissing
	}
	return job, job.Files[index], nil
}

func downloadedResult(job Job, file JobFile) Result {
	info := file.File
	info.Path = filepath.ToSlash(filepath.Join(job.Directory, file.Local))
	result := newResult("Local download", info)
	result.ID = newResult("local-download", engine.File{Path: job.ID + "/" + file.ID}).ID
	result.Name = file.Name
	return result
}

func (s *Service) localResult(ref LocalSource) (Result, error) {
	switch ref.Kind {
	case "share":
		s.shareMu.RLock()
		file, found := s.shares[ref.Path]
		s.shareMu.RUnlock()
		if !found {
			return Result{}, ErrMissing
		}
		return newResult("Shared library", file.File), nil
	case "download":
		job, file, err := s.downloadedSource(ref)
		if err != nil {
			return Result{}, err
		}
		return downloadedResult(job, file), nil
	default:
		return Result{}, ErrInvalid
	}
}

func (s *Service) openLocalSource(ref LocalSource) (engine.ReadSeekCloser, int64, error) {
	if ref.Kind == "share" {
		file, size, err := s.openShare(ref.Path)
		if err != nil {
			return nil, 0, err
		}
		if ref.Modified != nil {
			modified, err := sourceModified(file)
			if err != nil || !ref.Modified.Equal(modified) {
				file.Close()
				return nil, 0, ErrMissing
			}
		}
		return file, size, nil
	}
	if ref.Kind != "download" {
		return nil, 0, ErrInvalid
	}
	job, f, err := s.downloadedSource(ref)
	if err != nil || !filepath.IsLocal(job.Directory) || !filepath.IsLocal(f.Local) {
		return nil, 0, ErrMissing
	}
	root, err := os.OpenRoot(job.DownloadRoot)
	if err != nil {
		return nil, 0, ErrMissing
	}
	defer root.Close()
	rel := filepath.Join(job.Directory, f.Local)
	entry, err := root.Lstat(rel)
	if err != nil || !entry.Mode().IsRegular() {
		return nil, 0, ErrMissing
	}
	file, err := root.Open(rel)
	if err != nil {
		return nil, 0, ErrMissing
	}
	info, err := file.Stat()
	if err != nil || !os.SameFile(info, entry) || info.Size() != f.Size || (ref.Modified != nil && !ref.Modified.Equal(info.ModTime())) {
		file.Close()
		return nil, 0, ErrMissing
	}
	return file, info.Size(), nil
}

func sourceModified(file engine.ReadSeekCloser) (time.Time, error) {
	stat, ok := file.(interface{ Stat() (os.FileInfo, error) })
	if !ok {
		return time.Time{}, ErrMissing
	}
	info, err := stat.Stat()
	if err != nil {
		return time.Time{}, err
	}
	return info.ModTime(), nil
}

func (s *Service) copyLocalSource(ctx context.Context, ref LocalSource, expected, offset int64, writer io.Writer, progress func(string)) error {
	file, size, err := s.openLocalSource(ref)
	if err != nil {
		return errLocalSource
	}
	defer file.Close()
	if size != expected {
		return errLocalSource
	}
	if _, err = file.Seek(offset, io.SeekStart); err != nil {
		return errLocalSource
	}
	progress("transferring")
	if _, err = io.CopyN(writer, file, expected-offset); err != nil {
		if ctx.Err() != nil || errors.Is(err, errStorage) {
			return err
		}
		return errLocalSource
	}
	return nil
}

func (s *Service) LocalMatches(id, fileID string, request LocalMatchRequest) ([]LocalMatch, error) {
	job, err := s.Job(id)
	if err != nil {
		return nil, err
	}
	index := jobFileIndex(&job, fileID)
	if index < 0 {
		return nil, ErrMissing
	}
	if len(request.Query) > 300 || !ValidFilters(request.Filters) {
		return nil, ErrInvalid
	}
	target := job.Files[index]
	words := strings.FieldsFunc(strings.ToLower(request.Query), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	var matches []LocalMatch
	add := func(source LocalSource, candidate Result, context string) {
		if compatibleReplacement(target, candidate) != nil || !request.Filters.matches(candidate) {
			return
		}
		name := LidarrName(candidate.Path + " " + candidate.Name + " " + context)
		for _, word := range words {
			if !strings.Contains(name, LidarrName(word)) {
				return
			}
		}
		matches = append(matches, LocalMatch{Source: source, File: candidate})
	}
	for _, j := range s.Jobs() {
		for _, f := range j.Files {
			if f.Status == "completed" {
				add(LocalSource{Kind: "download", JobID: j.ID, FileID: f.ID}, downloadedResult(j, f), j.Title)
			}
		}
	}
	for _, f := range s.shareFiles() {
		add(LocalSource{Kind: "share", Path: f.Path}, newResult("Shared library", f), "")
	}
	sort.Slice(matches, func(i, j int) bool {
		a, b := math.Abs(float64(matches[i].File.Size-target.Size)), math.Abs(float64(matches[j].File.Size-target.Size))
		if a != b {
			return a < b
		}
		return matches[i].File.Path < matches[j].File.Path
	})
	available := make([]LocalMatch, 0, min(80, len(matches)))
	for _, match := range matches {
		file, size, err := s.openLocalSource(match.Source)
		if err != nil {
			continue
		}
		modified, statErr := sourceModified(file)
		file.Close()
		if size == match.File.Size && statErr == nil {
			match.Source.Modified = &modified
			available = append(available, match)
		}
		if len(available) == 80 {
			break
		}
	}
	return available, nil
}
