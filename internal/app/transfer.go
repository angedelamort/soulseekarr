package app

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"soulseekarr/internal/engine"
)

const maxJobs = 2000

var (
	errDisk        = errors.New("Download storage has insufficient free space.")
	errStorage     = errors.New("Download storage is unavailable or cannot be written.")
	errFinalize    = errors.New("Could not finalize the file. Check that both download folders are on the same writable filesystem.")
	errLocalSource = errors.New("The selected local file is missing, has changed, or could not be read.")
)

type QueueRequest struct {
	SearchID    string   `json:"search_id,omitempty"`
	BrowseID    string   `json:"browse_id,omitempty"`
	ResultIDs   []string `json:"result_ids"`
	Destination string   `json:"destination_profile"`
}
type Job struct {
	ID             string     `json:"id"`
	Title          string     `json:"title"`
	Peer           string     `json:"peer"`
	Destination    string     `json:"destination_profile"`
	Status         string     `json:"status"`
	Created        time.Time  `json:"created_at"`
	Updated        time.Time  `json:"updated_at"`
	NextRetry      *time.Time `json:"next_retry_at,omitempty"`
	QueuePosition  *uint32    `json:"queue_position,omitempty"`
	Directory      string     `json:"directory"`
	Error          string     `json:"error,omitempty"`
	PriorityFile   string     `json:"priority_file,omitempty"`
	Archived       bool       `json:"archived,omitempty"`
	Files          []JobFile  `json:"files"`
	DownloadRoot   string     `json:"-"`
	IncompleteRoot string     `json:"-"`
	Lidarr         bool       `json:"lidarr,omitempty"`
	LidarrHidden   bool       `json:"-"`
}
type storedJob struct {
	Job
	DownloadRoot   string `json:"download_root,omitempty"`
	IncompleteRoot string `json:"incomplete_root,omitempty"`
	LidarrHidden   bool   `json:"lidarr_hidden,omitempty"`
}

// SourceAttempt records the last observed state when a track changes source.
// Only the current source on JobFile owns a live transfer and staging file.
type SourceAttempt struct {
	Peer     string `json:"peer"`
	Path     string `json:"path,omitempty"`
	Size     int64  `json:"size,omitempty"`
	Bytes    int64  `json:"downloaded_bytes"`
	Status   string `json:"status"`
	Attempts int    `json:"attempts"`
	Error    string `json:"error,omitempty"`
	Local    bool   `json:"local,omitempty"`
}

type JobFile struct {
	Result
	PreviousSources []SourceAttempt `json:"previous_sources,omitempty"`
	Local           string          `json:"local_name"`
	Bytes           int64           `json:"downloaded_bytes"`
	Status          string          `json:"status"`
	Attempts        int             `json:"attempts"`
	Rate            int64           `json:"bytes_per_second"`
	Error           string          `json:"error,omitempty"`
	SourceID        string          `json:"source_id,omitempty"`
	LocalSource     *LocalSource    `json:"local_source,omitempty"`
	StagingVersion  int             `json:"staging_version,omitempty"`
}

func (s *Service) loadJobs() error {
	rows, err := s.DB.Query("SELECT data FROM transfers ORDER BY rowid")
	if err != nil {
		return err
	}
	defer rows.Close()
	var legacy []*Job
	for rows.Next() {
		var b []byte
		var data storedJob
		if err = rows.Scan(&b); err != nil {
			return err
		}
		if err = json.Unmarshal(b, &data); err != nil {
			return err
		}
		j := data.Job
		j.DownloadRoot = data.DownloadRoot
		j.IncompleteRoot = data.IncompleteRoot
		j.LidarrHidden = data.LidarrHidden
		legacyRoot := false
		if j.DownloadRoot == "" {
			j.DownloadRoot, err = filepath.Abs(s.Config.Transfers.CompletedDir)
			if err != nil {
				return err
			}
			legacyRoot = true
		}
		if j.IncompleteRoot == "" {
			j.IncompleteRoot = s.incompleteFolder
			legacyRoot = true
		}
		if legacyRoot {
			legacy = append(legacy, &j)
		}
		if active(j.Status) {
			j.Status = "queued"
			j.QueuePosition = nil
		}
		for i := range j.Files {
			j.Files[i].Rate = 0
			if active(j.Files[i].Status) {
				j.Files[i].Status = "queued"
			}
		}
		s.jobs[j.ID] = &j
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(legacy) == 0 {
		return nil
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, j := range legacy {
		b, err := encodeJob(j)
		if err != nil {
			return err
		}
		if _, err := tx.Exec("UPDATE transfers SET data=? WHERE id=?", b, j.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}
func active(state string) bool {
	switch state {
	case "negotiating", "remote_queued", "file_connecting", "transferring", "verifying":
		return true
	}
	return false
}
func cloneJob(j *Job) Job {
	x := *j
	x.Files = append([]JobFile(nil), j.Files...)
	for i := range x.Files {
		x.Files[i].PreviousSources = slices.Clone(j.Files[i].PreviousSources)
	}
	return x
}
func encodeJob(j *Job) ([]byte, error) {
	return json.Marshal(storedJob{Job: *j, DownloadRoot: j.DownloadRoot, IncompleteRoot: j.IncompleteRoot, LidarrHidden: j.LidarrHidden})
}
func (s *Service) save(j *Job) error {
	b, err := encodeJob(j)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec("UPDATE transfers SET data=? WHERE id=?", b, j.ID)
	return err
}
func (s *Service) Destinations() []string {
	if len(s.Config.Transfers.Destinations) == 0 {
		return []string{"music"}
	}
	names := make([]string, 0, len(s.Config.Transfers.Destinations))
	for name := range s.Config.Transfers.Destinations {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
func (s *Service) destination(name string) (string, bool) {
	if len(s.Config.Transfers.Destinations) == 0 {
		return ".", name == "music"
	}
	v, ok := s.Config.Transfers.Destinations[name]
	return v, ok
}
func (s *Service) Queue(r QueueRequest, key string) (Job, error) {
	subdir, ok := s.destination(r.Destination)
	if !ok || (r.SearchID == "") == (r.BrowseID == "") || len(r.ResultIDs) < 1 || len(r.ResultIDs) > 100 || len(key) > 128 {
		return Job{}, ErrInvalid
	}
	body, _ := json.Marshal(r)
	digest := sha256.Sum256(body)
	return s.queueSelection(r.Destination, subdir, key, hex.EncodeToString(digest[:]), func() (transferSelection, error) {
		files, err := s.resolve(r)
		return transferSelection{files: files}, err
	})
}

type transferSelection struct {
	files  []Result
	title  string
	lidarr bool
}

func (s *Service) queueSelection(destination, subdir, key, hash string, resolve func() (transferSelection, error)) (Job, error) {
	s.transferMu.Lock()
	defer s.transferMu.Unlock()
	if key != "" {
		var id, old string
		err := s.DB.QueryRow("SELECT id,request_hash FROM transfers WHERE idempotency_key=?", key).Scan(&id, &old)
		if err == nil {
			if old != hash || s.jobs[id] == nil {
				return Job{}, ErrConflict
			}
			return cloneJob(s.jobs[id]), nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return Job{}, err
		}
	}
	if len(s.jobs) >= maxJobs {
		return Job{}, ErrLimit
	}
	selection, err := resolve()
	if err != nil {
		return Job{}, err
	}
	results := selection.files
	if len(results) < 1 || len(results) > 100 {
		return Job{}, ErrInvalid
	}
	now := time.Now().UTC()
	j := Job{ID: ID(), Title: results[0].Name, Peer: results[0].Peer, Status: "queued", Destination: destination,
		Created: now, Updated: now, DownloadRoot: s.downloadFolder, IncompleteRoot: s.incompleteFolder, Lidarr: selection.lidarr}
	if selection.title != "" {
		j.Title = selection.title
	} else if len(results) > 1 {
		folder := strings.Split(results[0].Folder, "/")
		j.Title = folder[len(folder)-1]
		if j.Title == "" {
			j.Title = j.Peer
		}
	}
	j.Directory = filepath.Join(subdir, safeName(j.Title)+" ["+j.ID[:12]+"]")
	used := map[string]bool{}
	for i, r := range results {
		if r.Peer != j.Peer {
			return Job{}, fmt.Errorf("%w: select files from one peer per transfer", ErrInvalid)
		}
		for _, old := range s.jobs {
			if old.Destination != j.Destination || old.Status == "canceled" || old.Status == "completed" || (j.Lidarr && old.LidarrHidden) {
				continue
			}
			for _, f := range old.Files {
				if r.ID == f.ID || r.ID == f.SourceID {
					return Job{}, fmt.Errorf("%w: files are already queued", ErrConflict)
				}
			}
		}
		name := safeName(r.Name)
		for used[strings.ToLower(name)] {
			name = fmt.Sprintf("%03d-%s", i+1, name)
		}
		used[strings.ToLower(name)] = true
		j.Files = append(j.Files, JobFile{Result: r, Local: name, Status: "queued"})
	}
	b, err := encodeJob(&j)
	if err != nil {
		return Job{}, err
	}
	var idem any
	if key != "" {
		idem = key
	}
	if _, err = s.DB.Exec("INSERT INTO transfers(id,data,idempotency_key,request_hash) VALUES(?,?,?,?)", j.ID, b, idem, hash); err != nil {
		return Job{}, err
	}
	s.jobs[j.ID] = &j
	s.Events.Publish("transfer.updated", j.ID, nil)
	s.signal()
	return cloneJob(&j), nil
}
func (s *Service) resolve(r QueueRequest) ([]Result, error) {
	s.searchMu.Lock()
	defer s.searchMu.Unlock()
	out := make([]Result, 0, len(r.ResultIDs))
	seen := make(map[string]bool)
	add := func(item Result) {
		if !seen[item.ID] {
			out = append(out, item)
			seen[item.ID] = true
		}
	}
	if r.SearchID != "" {
		x := s.searches[r.SearchID]
		if x == nil {
			return nil, ErrMissing
		}
		for _, id := range r.ResultIDs {
			i, ok := x.byID[id]
			if !ok {
				return nil, ErrMissing
			}
			add(x.files[i])
		}
	} else {
		b := s.browses[r.BrowseID]
		if b == nil || (b.Status != "completed" && b.Status != "partial") {
			return nil, ErrMissing
		}
		index := make(map[string]Result, len(b.Files))
		for _, f := range b.Files {
			index[f.ID] = f
		}
		for _, id := range r.ResultIDs {
			f, ok := index[id]
			if !ok {
				return nil, ErrMissing
			}
			add(f)
		}
	}
	return out, nil
}
func safeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune("<>:\"/\\|?*", r) {
			return '_'
		}
		return r
	}, s)
	if len(s) > 150 {
		ext := filepath.Ext(s)
		if len(ext) > 12 {
			ext = ""
		}
		s = s[:150-len(ext)]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
		s += ext
	}
	s = strings.Trim(s, " .")
	base, _, _ := strings.Cut(strings.ToUpper(s), ".")
	if !filepath.IsLocal(s) || base == "CON" || base == "PRN" || base == "AUX" || base == "NUL" ||
		(len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && base[3] >= '0' && base[3] <= '9') {
		s = "_" + s
	}
	if s == "" {
		return "_file"
	}
	return s
}

type QueuedSource struct {
	QueuedJob        string `json:"queued_job,omitempty"`
	QueuedJobStatus  string `json:"queued_job_status,omitempty"`
	QueuedFileStatus string `json:"queued_file_status,omitempty"`
}

func (s *Service) QueuedSources(peer string) map[string]QueuedSource {
	s.transferMu.Lock()
	defer s.transferMu.Unlock()
	out := make(map[string]QueuedSource)
	for _, j := range s.jobs {
		if j.Status == "completed" || j.Status == "canceled" {
			continue
		}
		for _, f := range j.Files {
			if f.Status == "ignored" {
				continue
			}
			ids := make([]string, 0, 2)
			if peer == "" || peer == j.Peer {
				ids = append(ids, f.ID)
			}
			if f.SourceID != "" && f.LocalSource == nil && (peer == "" || peer == f.Peer) {
				ids = append(ids, f.SourceID)
			}
			for _, id := range ids {
				if old := s.jobs[out[id].QueuedJob]; old != nil && (old.Created.After(j.Created) || (old.Created.Equal(j.Created) && old.ID < j.ID)) {
					continue
				}
				out[id] = QueuedSource{QueuedJob: j.ID, QueuedJobStatus: j.Status, QueuedFileStatus: f.Status}
			}
		}
	}
	return out
}
func (s *Service) Jobs() []Job {
	s.transferMu.Lock()
	defer s.transferMu.Unlock()
	out := make([]Job, 0, len(s.jobs))
	for _, j := range s.jobs {
		out = append(out, cloneJob(j))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Created.Equal(out[j].Created) {
			return out[i].ID < out[j].ID
		}
		return out[i].Created.After(out[j].Created)
	})
	return out
}
func (s *Service) Job(id string) (Job, error) {
	s.transferMu.Lock()
	defer s.transferMu.Unlock()
	if j := s.jobs[id]; j != nil {
		return cloneJob(j), nil
	}
	return Job{}, ErrMissing
}

// ClearCompleted archives completed transfers while retaining their files and history.
func (s *Service) ClearCompleted() (int, error) {
	s.transferMu.Lock()
	defer s.transferMu.Unlock()
	var completed []*Job
	for _, j := range s.jobs {
		if j.Status == "completed" && !j.Archived {
			completed = append(completed, j)
		}
	}
	if len(completed) == 0 {
		return 0, nil
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	for _, j := range completed {
		v := *j
		v.Archived = true
		data, err := encodeJob(&v)
		if err != nil {
			return 0, err
		}
		if _, err = tx.Exec("UPDATE transfers SET data=? WHERE id=?", data, j.ID); err != nil {
			return 0, err
		}
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	for _, j := range completed {
		j.Archived = true
	}
	s.Events.Publish("transfer.updated", "", nil)
	return len(completed), nil
}

func (s *Service) Action(id, action string) (Job, error) {
	s.transferMu.Lock()
	defer s.transferMu.Unlock()
	j := s.jobs[id]
	if j == nil {
		return Job{}, ErrMissing
	}
	return s.actionLocked(j, action, false)
}

// RetryFile prioritizes an incomplete file in its existing transfer, keeping
// the destination and the on-disk partial-file indexes intact.
func (f JobFile) finished() bool {
	return f.Status == "completed" || f.Status == "ignored"
}

func (s *Service) SetDoNotDownload(id, fileID string, skip bool) (Job, error) {
	s.transferMu.Lock()
	defer s.transferMu.Unlock()
	j := s.jobs[id]
	if j == nil {
		return Job{}, ErrMissing
	}
	v := cloneJob(j)
	for i := range v.Files {
		f := &v.Files[i]
		if f.ID != fileID {
			continue
		}
		if v.Archived || v.Status == "canceled" || f.Status == "completed" || f.Status == "verifying" {
			return Job{}, ErrConflict
		}
		if skip == (f.Status == "ignored") {
			return v, nil
		}
		previous := f.Status
		stopDownload := skip && active(previous)
		if stopDownload {
			v.Status = "queued"
		}
		if skip {
			f.Status = "ignored"
			if v.PriorityFile == fileID {
				v.PriorityFile = ""
			}
		} else {
			f.Status = "queued"
			f.Attempts = 0
			if v.Status == "paused" {
				f.Status = "paused"
			}
		}
		f.Error, f.Rate = "", 0
		v.Updated = time.Now().UTC()
		event := "transfer.updated"
		if nextFileIndex(&v) < 0 {
			finishJob(&v)
			if v.Status == "completed" {
				if !slices.ContainsFunc(v.Files, func(file JobFile) bool { return file.Status == "completed" }) {
					return Job{}, ErrConflict
				}
				event = "transfer.completed"
			}
		} else if v.Status == "completed" || previous == "retry_wait" || (previous == "failed" && v.Status == "failed") {
			v.Status = "queued"
		}
		if v.Status == "queued" || v.Status == "completed" {
			v.Error, v.NextRetry, v.QueuePosition = "", nil, nil
		}
		if err := s.save(&v); err != nil {
			return Job{}, err
		}
		*j = v
		if cancel := s.running[id]; stopDownload && cancel != nil {
			cancel()
		}
		s.Events.Publish(event, id, nil)
		s.signal()
		return cloneJob(j), nil
	}
	return Job{}, ErrMissing
}

func (s *Service) RetryFile(id, fileID string) (Job, error) {
	s.transferMu.Lock()
	defer s.transferMu.Unlock()
	j := s.jobs[id]
	if j == nil {
		return Job{}, ErrMissing
	}
	index := -1
	for i, f := range j.Files {
		if f.ID == fileID {
			index = i
			break
		}
	}
	if index < 0 {
		return Job{}, ErrMissing
	}
	if j.Files[index].finished() || s.running[id] != nil || (j.Status != "failed" && j.Status != "retry_wait" && j.Status != "paused" && j.Status != "queued") {
		return Job{}, ErrConflict
	}
	v := cloneJob(j)
	prepareFileRetry(&v, index)
	if err := s.save(&v); err != nil {
		return Job{}, err
	}
	*j = v
	s.Events.Publish("transfer.updated", id, nil)
	s.signal()
	return cloneJob(j), nil
}

func prepareFileRetry(j *Job, index int) {
	j.Status, j.PriorityFile = "queued", j.Files[index].ID
	j.QueuePosition, j.NextRetry, j.Error = nil, nil, ""
	for i := range j.Files {
		f := &j.Files[i]
		if !f.finished() && f.Status != "failed" {
			f.Status, f.Rate = "queued", 0
		}
	}
	j.Files[index].Status, j.Files[index].Attempts, j.Files[index].Error, j.Files[index].Rate = "queued", 0, "", 0
	j.Updated = time.Now().UTC()
}

func (s *Service) actionLocked(j *Job, action string, hideFromLidarr bool) (Job, error) {
	v := cloneJob(j)
	switch action {
	case "send-to-lidarr":
		if j.Status != "completed" {
			return Job{}, ErrConflict
		}
		if j.Lidarr {
			return v, nil
		}
		v.Lidarr = true
	case "pause":
		if !active(j.Status) && j.Status != "queued" && j.Status != "retry_wait" || j.Status == "verifying" {
			return Job{}, ErrConflict
		}
		v.Status = "paused"
	case "cancel":
		if j.Status == "completed" || j.Status == "canceled" || j.Status == "verifying" {
			return Job{}, ErrConflict
		}
		v.Status = "canceled"
		v.PriorityFile = ""
	case "resume":
		if j.Status != "paused" {
			return Job{}, ErrConflict
		}
		v.Status = "queued"
	case "retry":
		if j.Status != "failed" && j.Status != "retry_wait" {
			return Job{}, ErrConflict
		}
		v.Status = "queued"
		v.PriorityFile = ""
		for i := range v.Files {
			if !v.Files[i].finished() {
				v.Files[i].Attempts = 0
				v.Files[i].Error = ""
			}
		}
	default:
		return Job{}, ErrInvalid
	}
	for i := range v.Files {
		if !v.Files[i].finished() {
			v.Files[i].Status = v.Status
			v.Files[i].Rate = 0
		}
	}
	v.QueuePosition, v.NextRetry, v.Error = nil, nil, ""
	v.Updated = time.Now().UTC()
	v.LidarrHidden = v.LidarrHidden || hideFromLidarr
	if err := s.save(&v); err != nil {
		return Job{}, err
	}
	*j = v
	if cancel := s.running[j.ID]; cancel != nil && (v.Status == "paused" || v.Status == "canceled") {
		cancel()
	}
	s.Events.Publish("transfer.updated", j.ID, nil)
	s.signal()
	return cloneJob(j), nil
}
func (s *Service) Discard(id string) (Job, error) {
	s.transferMu.Lock()
	defer s.transferMu.Unlock()
	j := s.jobs[id]
	if j == nil {
		return Job{}, ErrMissing
	}
	if j.Status != "canceled" || s.running[id] != nil {
		return Job{}, ErrConflict
	}
	root, err := os.OpenRoot(jobIncompleteRoot(j, s.incompleteFolder))
	if err != nil {
		return Job{}, errStorage
	}
	defer root.Close()
	v := cloneJob(j)
	for i := range v.Files {
		if v.Files[i].Status == "completed" {
			continue
		}
		for version := 0; version <= v.Files[i].StagingVersion; version++ {
			if err = root.Remove(versionedPartName(id, i, version)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return Job{}, errStorage
			}
		}
		v.Files[i].Bytes = 0
	}
	if err = s.save(&v); err != nil {
		return Job{}, err
	}
	*j = v
	s.Events.Publish("transfer.updated", id, nil)
	return cloneJob(j), nil
}
func (s *Service) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}
func (s *Service) scheduler() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.wake:
		case <-t.C:
		}
		state := s.Network.Status().State
		s.transferMu.Lock()
		s.applyTransferWindow(time.Now(), false)
		if !s.transfersAllowed {
			s.transferMu.Unlock()
			continue
		}
		peers := map[string]int{}
		for _, peer := range s.runningPeers {
			peers[peer]++
		}
		ordered := make([]*Job, 0)
		for id, j := range s.jobs {
			if s.running[id] == nil && (j.Status == "queued" || (j.Status == "retry_wait" && j.NextRetry != nil && time.Now().After(*j.NextRetry))) {
				ordered = append(ordered, j)
			}
		}
		sort.Slice(ordered, func(i, j int) bool { return ordered[i].Created.Before(ordered[j].Created) })
		for _, j := range ordered {
			if len(s.running) >= s.traffic.Limits.MaxDownloads || s.ctx.Err() != nil {
				break
			}
			peer := transferPeer(j, nextFileIndex(j))
			if peer != "" && (state != "connected" && state != "demo" || peers[peer] >= s.traffic.Limits.MaxPerPeer) {
				continue
			}
			ctx, cancel := context.WithCancel(s.ctx)
			s.running[j.ID] = cancel
			s.runningPeers[j.ID] = peer
			peers[peer]++
			s.spawn(func() { defer cancel(); s.runJob(ctx, j.ID, peer) })
		}
		s.transferMu.Unlock()
	}
}
func (s *Service) updateJob(id string, fn func(*Job) bool) bool {
	s.transferMu.Lock()
	defer s.transferMu.Unlock()
	j := s.jobs[id]
	v := cloneJob(j)
	if !fn(&v) {
		return false
	}
	v.Updated = time.Now().UTC()
	if err := s.save(&v); err != nil {
		slog.Error("could not persist transfer state", "transfer_id", id)
		return false
	}
	*j = v
	event := "transfer.updated"
	if v.Status == "completed" {
		event = "transfer.completed"
	}
	if v.Status == "failed" {
		event = "transfer.failed"
	}
	s.Events.Publish(event, id, nil)
	return true
}
func nextFileIndex(j *Job) int {
	next := -1
	for i, f := range j.Files {
		if f.finished() || f.Status == "failed" {
			continue
		}
		if f.ID == j.PriorityFile {
			return i
		}
		if next == -1 {
			next = i
		}
	}
	return next
}

func finishJob(j *Job) {
	j.Status, j.PriorityFile, j.Error = "completed", "", ""
	for _, f := range j.Files {
		if f.Status == "failed" {
			j.Status, j.Error = "failed", f.Error
			return
		}
	}
}

// transferPeer returns the peer reserved for the next file. Local copies do
// not use a Soulseek connection or a peer's download slot.
func transferPeer(j *Job, index int) string {
	if index < 0 || j.Files[index].LocalSource != nil {
		return ""
	}
	if j.Files[index].Peer != "" {
		return j.Files[index].Peer
	}
	return j.Peer
}

func (s *Service) runJob(ctx context.Context, id, reservedPeer string) {
	defer func() {
		// A stopped worker may be between files, before the next attempt starts.
		if ctx.Err() != nil {
			s.updateJob(id, func(j *Job) bool {
				if j.Status != "negotiating" {
					return false
				}
				j.Status = "queued"
				return true
			})
		}
		s.transferMu.Lock()
		delete(s.running, id)
		delete(s.runningPeers, id)
		s.transferMu.Unlock()
		s.signal()
	}()
	for {
		if ctx.Err() != nil {
			return
		}
		j, _ := s.Job(id)
		index := nextFileIndex(&j)
		if index < 0 {
			s.updateJob(id, func(j *Job) bool {
				if ctx.Err() != nil || j.Status == "completed" || j.Status == "failed" || j.Status == "paused" || j.Status == "canceled" {
					return false
				}
				if nextFileIndex(j) >= 0 {
					j.Status = "queued"
					return true
				}
				finishJob(j)
				return true
			})
			return
		}
		if transferPeer(&j, index) != reservedPeer {
			// Yield to the scheduler when another file uses a different peer so
			// its concurrency limit is respected as well.
			s.updateJob(id, func(j *Job) bool {
				if ctx.Err() != nil || j.Status == "paused" || j.Status == "canceled" || j.Status == "completed" {
					return false
				}
				j.Status = "queued"
				return true
			})
			return
		}
		if !s.updateJob(id, func(j *Job) bool {
			if ctx.Err() != nil || j.Status == "paused" || j.Status == "canceled" {
				return false
			}
			if j.Files[index].finished() {
				if j.Status == "negotiating" {
					j.Status = "queued"
				}
				return false
			}
			j.Status, j.Files[index].Status = "negotiating", "negotiating"
			j.NextRetry, j.QueuePosition, j.Error = nil, nil, ""
			j.Files[index].Attempts++
			return true
		}) {
			return
		}
		err := s.getFile(ctx, j, index)
		if err == nil {
			if !s.updateJob(id, func(j *Job) bool {
				j.Files[index].Status, j.Files[index].Error, j.Files[index].Rate = "completed", "", 0
				j.Files[index].Bytes = j.Files[index].Size
				if j.PriorityFile == j.Files[index].ID {
					j.PriorityFile = ""
				}
				if nextFileIndex(j) < 0 {
					finishJob(j)
				} else {
					j.Status = "negotiating"
				}
				return true
			}) {
				return
			}
			if root, e := os.OpenRoot(jobIncompleteRoot(&j, s.IncompleteFolder())); e == nil {
				for version := 0; version <= j.Files[index].StagingVersion; version++ {
					_ = root.Remove(versionedPartName(id, index, version))
				}
				root.Close()
			}
			continue
		}
		s.updateJob(id, func(j *Job) bool {
			f := &j.Files[index]
			// A priority change already saved the new state before canceling this attempt.
			if ctx.Err() != nil && !active(f.Status) {
				return false
			}
			f.Rate = 0
			j.QueuePosition = nil
			if ctx.Err() != nil {
				if j.Status != "paused" && j.Status != "canceled" {
					j.Status = "queued"
					f.Status = "queued"
					f.Attempts--
				}
				return true
			}
			retry := false
			var failure *engine.DownloadError
			switch {
			case errors.Is(err, engine.ErrChanged):
				j.Error = "The peer reported a different file size. Search again to select the updated file."
			case errors.Is(err, errDisk):
				j.Error = errDisk.Error()
			case errors.Is(err, errStorage):
				j.Error = errStorage.Error()
			case errors.Is(err, errFinalize):
				j.Error = errFinalize.Error()
			case errors.Is(err, errLocalSource):
				j.Error = errLocalSource.Error()
			case errors.As(err, &failure):
				j.Error = failure.Error()
				retry = !errors.Is(err, engine.ErrDenied)
			case errors.Is(err, engine.ErrDenied):
				j.Error = "The peer denied this file. Check the peer’s share or select another source."
			default:
				j.Error = "The peer connection ended before the file was complete."
				retry = true
			}
			j.Status = "failed"
			if keepTryingDownload(j, retry, f.Attempts) {
				j.Status = "retry_wait"
				next := time.Now().UTC().Add(downloadRetryDelay(f.Attempts))
				j.NextRetry = &next
			} else {
				j.PriorityFile = ""
			}
			f.Status, f.Error = j.Status, j.Error
			return true
		})
		return
	}
}

const (
	maxDownloadAttempts = 4
	maxDownloadRetry    = 15 * time.Minute
)

// keepTryingDownload keeps Lidarr grabs open until they complete or the user
// cancels them. Manual downloads still stop after a bounded retry budget.
func keepTryingDownload(j *Job, retryable bool, attempts int) bool {
	if j.Lidarr {
		return true
	}
	return retryable && attempts < maxDownloadAttempts
}

func downloadRetryDelay(attempts int) time.Duration {
	shift := attempts
	if shift < 1 {
		shift = 1
	}
	if shift > 10 {
		shift = 10
	}
	delay := time.Duration(1<<shift) * time.Second
	if delay > maxDownloadRetry {
		delay = maxDownloadRetry
	}
	return delay + time.Duration(rand.IntN(1000))*time.Millisecond
}

func partName(id string, index int) string { return fmt.Sprintf("%s-%03d.part", id, index) }

func versionedPartName(id string, index, version int) string {
	if version == 0 {
		return partName(id, index)
	}
	return fmt.Sprintf("%s-%03d-source-%d.part", id, index, version)
}

func jobIncompleteRoot(j *Job, fallback string) string {
	if j != nil && j.IncompleteRoot != "" {
		return j.IncompleteRoot
	}
	return fallback
}

func (s *Service) getFile(ctx context.Context, j Job, i int) error {
	f := j.Files[i]
	incomplete := jobIncompleteRoot(&j, s.IncompleteFolder())
	completed := j.DownloadRoot
	in, err := os.OpenRoot(incomplete)
	if err != nil {
		return errStorage
	}
	defer in.Close()
	out, err := os.OpenRoot(completed)
	if err != nil {
		return errStorage
	}
	defer out.Close()
	part := versionedPartName(j.ID, i, f.StagingVersion)
	final := filepath.Join(j.Directory, f.Local)
	if err = out.MkdirAll(j.Directory, 0700); err != nil {
		return errStorage
	}
	if fi, e := out.Lstat(final); e == nil {
		pi, pe := in.Lstat(part)
		if pe == nil && fi.Mode().IsRegular() && pi.Mode().IsRegular() && fi.Size() == f.Size && os.SameFile(pi, fi) {
			return nil
		}
		return errFinalize
	} else if !errors.Is(e, os.ErrNotExist) {
		return errFinalize
	}
	if info, e := in.Lstat(part); e == nil && !info.Mode().IsRegular() {
		return errStorage
	}
	file, err := in.OpenFile(part, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return errStorage
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > f.Size {
		return errStorage
	}
	offset := info.Size()
	if _, err = file.Seek(offset, io.SeekStart); err != nil {
		return errStorage
	}
	remaining := uint64(f.Size - offset)
	if free, e := FreeBytes(incomplete); e == nil && (free < remaining || free-remaining < s.Config.Transfers.ReserveBytes) {
		return errDisk
	}
	progress := &progressWriter{w: file, bytes: offset, lastBytes: offset, last: time.Now()}
	progress.report = func(n, rate int64) {
		s.transferMu.Lock()
		live := s.jobs[j.ID]
		if live.Status == "canceled" || live.Status == "paused" {
			rate = 0
		}
		live.Files[i].Bytes, live.Files[i].Rate = n, rate
		s.transferMu.Unlock()
		s.Events.Publish("transfer.updated", j.ID, nil)
	}
	if offset < f.Size || f.Size == 0 {
		stateChange := func(state string) {
			status, pos, _ := strings.Cut(state, ":")
			s.updateJob(j.ID, func(j *Job) bool {
				if ctx.Err() != nil || j.Status == "paused" || j.Status == "canceled" {
					return false
				}
				j.Status, j.Files[i].Status = status, status
				j.QueuePosition = nil
				if pos != "" {
					var n uint32
					if _, e := fmt.Sscan(pos, &n); e == nil {
						j.QueuePosition = &n
					}
				}
				return true
			})
		}
		writer := s.downloadRate.Writer(ctx, progress)
		if f.LocalSource != nil {
			err = s.copyLocalSource(ctx, *f.LocalSource, f.Size, offset, writer, stateChange)
		} else {
			err = s.Network.Download(ctx, transferPeer(&j, i), f.File, offset, writer, stateChange)
		}
		if err != nil {
			progress.report(progress.bytes, 0)
			return err
		}
	}
	if !s.updateJob(j.ID, func(j *Job) bool {
		if ctx.Err() != nil || j.Status == "paused" || j.Status == "canceled" {
			return false
		}
		j.Status, j.Files[i].Status = "verifying", "verifying"
		return true
	}) {
		if err := ctx.Err(); err != nil {
			return err
		}
		return errStorage
	}
	if info, err = file.Stat(); err != nil || info.Size() != f.Size {
		return errStorage
	}
	if file.Sync() != nil || file.Close() != nil {
		return errStorage
	}
	if err = linkPaths(filepath.Join(incomplete, part), filepath.Join(completed, final)); err != nil {
		return errFinalize
	}
	return nil
}
func linkPaths(source, target string) error {
	a, err := filepath.Abs(source)
	if err != nil {
		return err
	}
	b, err := filepath.Abs(target)
	if err != nil {
		return err
	}
	for base := filepath.Dir(a); ; base = filepath.Dir(base) {
		rel, err := filepath.Rel(base, b)
		if err == nil && filepath.IsLocal(rel) {
			in, _ := filepath.Rel(base, a)
			root, err := os.OpenRoot(base)
			if err != nil {
				return err
			}
			defer root.Close()
			return root.Link(in, rel)
		}
		if filepath.Dir(base) == base {
			return errFinalize
		}
	}
}

type progressWriter struct {
	w                io.Writer
	bytes, lastBytes int64
	last             time.Time
	report           func(int64, int64)
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	p.bytes += int64(n)
	now := time.Now()
	if elapsed := now.Sub(p.last); elapsed >= 500*time.Millisecond {
		p.report(p.bytes, int64(float64(p.bytes-p.lastBytes)/elapsed.Seconds()))
		p.last, p.lastBytes = now, p.bytes
	}
	if err != nil {
		return n, errStorage
	}
	return n, nil
}
