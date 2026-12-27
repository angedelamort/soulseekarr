package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"soulseekarr/internal/config"
	"soulseekarr/internal/engine"
)

type restartFixture struct {
	reply   func(engine.Reply)
	media   []byte
	first   bool
	entered chan int64
}

type priorityFixture struct {
	restartFixture
	allowSecond atomic.Bool
	waitSecond  atomic.Bool
	requests    chan string
}

func (n *priorityFixture) Search(token uint32, _ string) error {
	files := make([]engine.File, 0, 3)
	for _, name := range []string{"01.flac", "02.flac", "03.flac"} {
		files = append(files, engine.File{Path: "fixture\\album\\" + name, Size: int64(len(n.media))})
	}
	n.reply(engine.Reply{Peer: "adlm_test", Token: token, Files: files})
	return nil
}

func (n *priorityFixture) Download(ctx context.Context, _ string, f engine.File, offset int64, w io.Writer, progress func(string)) error {
	n.requests <- f.Path
	if f.Path == "fixture\\album\\02.flac" && n.waitSecond.Load() {
		progress("remote_queued:3")
		<-ctx.Done()
		return ctx.Err()
	}
	if f.Path == "fixture\\album\\02.flac" && !n.allowSecond.Load() {
		return engine.ErrDenied
	}
	progress("transferring")
	_, err := w.Write(n.media[offset:])
	return err
}

func TestDoNotDownloadWhileWaitingOnPeer(t *testing.T) {
	s, fixture, _, job, ids := failedAlbum(t, 3)
	fixture.waitSecond.Store(true)
	if _, err := s.RetryFile(job.ID, ids[1]); err != nil {
		t.Fatal(err)
	}
	untilJob(t, s, job.ID, "remote_queued")
	if _, err := s.SetDoNotDownload(job.ID, ids[1], true); err != nil {
		t.Fatal(err)
	}
	done := untilJob(t, s, job.ID, "completed")
	if done.Files[1].Status != "ignored" || done.Files[2].Status != "completed" || done.QueuePosition != nil {
		t.Fatalf("%+v", done)
	}
	fixture.waitSecond.Store(false)
	fixture.allowSecond.Store(true)
	if _, err := s.SetDoNotDownload(job.ID, ids[1], false); err != nil {
		t.Fatal(err)
	}
	if untilJob(t, s, job.ID, "completed").Files[1].Status != "completed" {
		t.Fatal("restored file did not download")
	}
}

func TestDoNotDownloadLastFailedFile(t *testing.T) {
	s, fixture, _, job, _ := failedAlbum(t, 2)
	done := ignoreFailed(t, s, job)
	if done.Status != "completed" || done.Files[1].Status != "ignored" || done.Error != "" {
		t.Fatalf("%+v", done)
	}
	fixture.allowSecond.Store(true)
	updated, err := s.SetDoNotDownload(job.ID, job.Files[1].ID, false)
	if err != nil || updated.Status != "queued" {
		t.Fatalf("%+v %v", updated, err)
	}
	if untilJob(t, s, job.ID, "completed").Files[1].Status != "completed" {
		t.Fatal("file was not restored")
	}
}

func TestDoNotDownloadQueuedFileSurvivesRetry(t *testing.T) {
	s, fixture, _, job, ids := failedAlbum(t, 3)
	updated, err := s.SetDoNotDownload(job.ID, ids[2], true)
	if err != nil || updated.Status != "failed" || updated.Files[2].Status != "ignored" {
		t.Fatalf("%+v %v", updated, err)
	}
	fixture.allowSecond.Store(true)
	if _, err := s.Action(job.ID, "retry"); err != nil {
		t.Fatal(err)
	}
	done := untilJob(t, s, job.ID, "completed")
	if done.Files[2].Status != "ignored" || done.Files[2].Attempts != 0 {
		t.Fatalf("%+v", done.Files)
	}
}

func TestDoNotDownloadResumesQueue(t *testing.T) {
	s, _, _, job, ids := failedAlbum(t, 3)
	if _, err := s.SetDoNotDownload(job.ID, ids[0], true); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	ignoreFailed(t, s, job)
	done := untilJob(t, s, job.ID, "completed")
	if done.Files[0].Status != "completed" || done.Files[1].Status != "ignored" || done.Files[2].Status != "completed" || done.Error != "" {
		t.Fatalf("%+v", done)
	}
}

func ignoreFailed(t *testing.T, s *Service, job Job) Job {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		updated, err := s.SetDoNotDownload(job.ID, job.Files[1].ID, true)
		if err == nil {
			return updated
		}
		if !errors.Is(err, ErrConflict) || time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func failedAlbum(t *testing.T, count int) (*Service, *priorityFixture, config.Config, Job, []string) {
	t.Setenv(config.AdminUsernameEnv, "")
	t.Setenv(config.AdminPasswordEnv, "")
	t.Setenv(config.PeerPortEnv, "")
	t.Setenv(config.DownloadDirEnv, "")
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
	t.Cleanup(func() { s.Close() })
	fixture := &priorityFixture{restartFixture: restartFixture{reply: s.Hooks().Result, media: []byte("fixture track")}, requests: make(chan string, 10)}
	s.Start(fixture)
	search, err := s.NewSearch(SearchRequest{Query: "fixture album"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Results(search.ID, nil, "name", "", 10)
	if err != nil || len(p.Items) != 3 {
		t.Fatalf("unexpected search results %+v: %v", p, err)
	}
	ids := []string{p.Items[0].ID, p.Items[1].ID, p.Items[2].ID}
	job, err := s.Queue(QueueRequest{SearchID: search.ID, ResultIDs: ids[:count], Destination: "music"}, "")
	if err != nil {
		t.Fatal(err)
	}
	failed := untilJob(t, s, job.ID, "failed")
	if failed.Files[0].Status != "completed" || failed.Files[1].Status != "failed" || (count == 3 && failed.Files[2].Status != "queued") {
		t.Fatalf("unexpected initial statuses: %+v", failed.Files)
	}
	queued := s.QueuedSources("adlm_test")
	if queued[ids[0]].QueuedFileStatus != "completed" || queued[ids[1]].QueuedJobStatus != "failed" || (count == 3 && queued[ids[2]].QueuedFileStatus != "queued") {
		t.Fatalf("incorrect source statuses: %+v", queued)
	}
	return s, fixture, c, failed, ids
}

func TestRetryFileDownloadsLaterTrackInExistingAlbum(t *testing.T) {
	s, fixture, c, job, ids := failedAlbum(t, 3)
	failed := job
	retry := func(file string) Job {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for {
			v, err := s.RetryFile(job.ID, file)
			if err == nil {
				return v
			}
			if !errors.Is(err, ErrConflict) || time.Now().After(deadline) {
				t.Fatal(err)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if _, err := s.RetryFile(job.ID, ids[0]); !errors.Is(err, ErrConflict) {
		t.Fatalf("completed file retry: %v", err)
	}
	prioritized := retry(ids[2])
	if prioritized.PriorityFile != ids[2] || prioritized.Directory != job.Directory {
		t.Fatalf("file was not prioritized in existing job: %+v", prioritized)
	}
	failed = untilJob(t, s, job.ID, "failed")
	if failed.Files[0].Status != "completed" || failed.Files[1].Status != "failed" || failed.Files[1].Attempts != 1 || failed.Files[2].Status != "completed" {
		t.Fatalf("retrying later file changed earlier results: %+v", failed.Files)
	}
	if len(fixture.requests) != 3 {
		t.Fatalf("expected three requests, got %d", len(fixture.requests))
	}
	for _, want := range []string{"fixture\\album\\01.flac", "fixture\\album\\02.flac", "fixture\\album\\03.flac"} {
		if got := <-fixture.requests; got != want {
			t.Fatalf("request = %s, want %s", got, want)
		}
	}
	fixture.allowSecond.Store(true)
	retry(ids[1])
	completed := untilJob(t, s, job.ID, "completed")
	if len(s.Jobs()) != 1 || len(s.QueuedSources("adlm_test")) != 0 || completed.Directory != job.Directory {
		t.Fatal("file retry created a new job or left the files queued")
	}
	for _, file := range completed.Files {
		got, err := os.ReadFile(filepath.Join(c.Transfers.CompletedDir, completed.Directory, file.Local))
		if err != nil || !bytes.Equal(got, fixture.media) {
			t.Fatalf("completed file %s differs: %v", file.Name, err)
		}
	}
}

func (n restartFixture) Status() engine.Status                   { return engine.Status{State: "connected"} }
func (n restartFixture) Publish(uint32, uint32)                  {}
func (n restartFixture) SendChat(string, string) error           { return engine.ErrOffline }
func (n restartFixture) SetTransferPolicy(engine.TransferPolicy) {}
func (n restartFixture) Browse(context.Context, string) ([]engine.File, error) {
	return nil, errors.New("no browse in this fixture")
}
func (n restartFixture) BrowseFolder(context.Context, string, string) ([]engine.File, error) {
	return nil, errors.New("no browse in this fixture")
}
func (n restartFixture) UserSearch(token uint32, _ string, query string) error {
	return n.Search(token, query)
}
func (n restartFixture) Search(token uint32, _ string) error {
	n.reply(engine.Reply{Peer: "adlm_test", Token: token, Files: []engine.File{
		{Path: "fixture\\album\\01.flac", Size: int64(len(n.media))},
		{Path: "fixture\\album\\02.flac", Size: int64(len(n.media))},
	}})
	return nil
}
func (n restartFixture) Download(ctx context.Context, peer string, file engine.File, offset int64, w io.Writer, progress func(string)) error {
	if peer != "adlm_test" {
		return errors.New("wrong fixture source")
	}
	progress("transferring")
	if n.first && offset == 0 && file.Path == "fixture\\album\\02.flac" {
		if _, err := w.Write(n.media[:3819]); err != nil {
			return err
		}
		n.entered <- offset
		<-ctx.Done()
		return ctx.Err()
	}
	if !n.first {
		n.entered <- offset
	}
	_, err := w.Write(n.media[offset:])
	return err
}

func TestScheduleGatesDownloadsAndResumesPartials(t *testing.T) {
	t.Setenv(config.AdminUsernameEnv, "")
	t.Setenv(config.AdminPasswordEnv, "")
	t.Setenv(config.PeerPortEnv, "")
	t.Setenv(config.DownloadDirEnv, "")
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
	defer s.Close()
	started := make(chan int64, 2)
	content := bytes.Repeat([]byte("fixture"), 4096)
	s.Start(restartFixture{reply: s.Hooks().Result, media: content, first: true, entered: started})
	settings := s.TrafficSettings()
	settings.Schedule = WeeklySchedule{Enabled: true, TimeZone: "UTC"}
	set := func() {
		t.Helper()
		if err := s.SetTrafficSettings(settings); err != nil {
			t.Fatal(err)
		}
	}
	set()
	search, err := s.NewSearch(SearchRequest{Query: "fixture album"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Results(search.ID, nil, "name", "", 10)
	if err != nil || len(p.Items) != 2 {
		t.Fatalf("unexpected results %+v: %v", p, err)
	}
	j, err := s.Queue(QueueRequest{SearchID: search.ID, ResultIDs: []string{p.Items[1].ID}, Destination: "music"}, "")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
		t.Fatal("download started in a closed window")
	case <-time.After(120 * time.Millisecond):
	}
	settings.Schedule.Enabled = false
	set()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("download did not start after transferring was allowed")
	}
	settings.Schedule.Enabled = true
	set()
	queued := untilJob(t, s, j.ID, "queued")
	if queued.Files[0].Bytes != 3819 || queued.Files[0].Attempts != 0 {
		t.Fatalf("interruption lost progress or used a retry: %+v", queued.Files[0])
	}
	settings.Schedule.Hours = make([]int, 168)
	for hour := range settings.Schedule.Hours {
		settings.Schedule.Hours[hour] = hour
	}
	set()
	complete := untilJob(t, s, j.ID, "completed")
	got, err := os.ReadFile(filepath.Join(c.Transfers.CompletedDir, complete.Directory, complete.Files[0].Local))
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("resumed download differs: %v", err)
	}
}

func TestWeeklyScheduleUsesCalendarTimeAcrossDST(t *testing.T) {
	schedule := WeeklySchedule{Enabled: true, TimeZone: "America/Toronto", Hours: []int{9}}
	if err := schedule.validate(); err != nil {
		t.Fatal(err)
	}
	for _, window := range []struct{ start time.Time }{
		{time.Date(2026, time.January, 5, 14, 0, 0, 0, time.UTC)},
		{time.Date(2026, time.July, 6, 13, 0, 0, 0, time.UTC)},
	} {
		if schedule.allows(window.start.Add(-time.Second)) || !schedule.allows(window.start) || schedule.allows(window.start.Add(time.Hour)) {
			t.Fatalf("wrong Monday window near %s", window.start)
		}
	}
}
func untilJob(t *testing.T, s *Service, id, want string) Job {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		j, err := s.Job(id)
		if err != nil {
			t.Fatal(err)
		}
		if j.Status == want {
			return j
		}
		time.Sleep(10 * time.Millisecond)
	}
	j, _ := s.Job(id)
	t.Fatalf("expected state %s, got %s (%s)", want, j.Status, j.Error)
	return Job{}
}
func TestTransferPersistsCompletedFilesAndResumesAfterRestart(t *testing.T) {
	t.Setenv(config.AdminUsernameEnv, "")
	t.Setenv(config.AdminPasswordEnv, "")
	t.Setenv(config.PeerPortEnv, "")
	c, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	c.Storage.Database = filepath.Join(dir, "state", "state.db")
	c.Transfers.IncompleteDir = filepath.Join(dir, "staging")
	c.Transfers.CompletedDir = filepath.Join(dir, "complete")
	c.Transfers.ReserveBytes = 0
	content := bytes.Repeat([]byte("media fixture"), 4096)
	first, err := Open(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan int64, 4)
	first.Start(restartFixture{reply: first.Hooks().Result, media: content, first: true, entered: started})
	search, err := first.NewSearch(SearchRequest{Query: "fixture album"})
	if err != nil {
		first.Close()
		t.Fatal(err)
	}
	p, err := first.Results(search.ID, nil, "name", "", 10)
	if err != nil || len(p.Items) != 2 {
		first.Close()
		t.Fatalf("unexpected result %+v %v", p, err)
	}
	req := QueueRequest{SearchID: search.ID, ResultIDs: []string{p.Items[0].ID, p.Items[1].ID}, Destination: "music"}
	job, err := first.Queue(req, "durable-idempotency")
	if err != nil {
		first.Close()
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		first.Close()
		t.Fatal("second file did not start")
	}
	newFolder := t.TempDir()
	if err := first.SetDownloadFolder(newFolder); err != nil {
		first.Close()
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := Open(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if second != nil {
			second.Close()
		}
	}()
	if got := second.DownloadFolder(); got != newFolder {
		t.Fatalf("saved download folder = %q, want %q", got, newFolder)
	}
	initial, err := second.Job(job.ID)
	if err != nil || initial.Files[0].Status != "completed" {
		t.Fatalf("completed file not preserved: %+v %v", initial, err)
	}
	replay, err := second.Queue(req, "durable-idempotency")
	if err != nil || replay.ID != job.ID {
		t.Fatalf("idempotency replay: %+v %v", replay, err)
	}
	second.Start(restartFixture{reply: second.Hooks().Result, media: content, entered: started})
	complete := untilJob(t, second, job.ID, "completed")
	select {
	case offset := <-started:
		if offset != 3819 {
			t.Fatalf("resume offset = %d", offset)
		}
	default:
		t.Fatal("download did not resume")
	}
	if len(started) != 0 {
		t.Fatal("already completed file was requested again")
	}
	for _, f := range complete.Files {
		got, err := os.ReadFile(filepath.Join(c.Transfers.CompletedDir, complete.Directory, f.Local))
		if err != nil || !bytes.Equal(got, content) {
			t.Fatalf("completed bytes for %s, error %v", f.Local, err)
		}
	}
	if cleared, err := second.ClearCompleted(); err != nil || cleared != 1 {
		t.Fatalf("clear completed = %d, %v", cleared, err)
	}
	if cleared, err := second.ClearCompleted(); err != nil || cleared != 0 {
		t.Fatalf("repeated clear completed = %d, %v", cleared, err)
	}
	archived, err := second.Job(job.ID)
	if err != nil || !archived.Archived || archived.Status != "completed" {
		t.Fatalf("completed transfer history was lost: %+v, %v", archived, err)
	}
	for _, f := range archived.Files {
		got, err := os.ReadFile(filepath.Join(c.Transfers.CompletedDir, archived.Directory, f.Local))
		if err != nil || !bytes.Equal(got, content) {
			t.Fatalf("archiving changed completed file %s: %v", f.Local, err)
		}
	}
	search, err = second.NewSearch(SearchRequest{Query: "fixture album"})
	if err != nil {
		t.Fatal(err)
	}
	p, err = second.Results(search.ID, nil, "name", "", 10)
	if err != nil || len(p.Items) != 2 {
		t.Fatalf("unexpected result %+v %v", p, err)
	}
	newJob, err := second.Queue(QueueRequest{SearchID: search.ID, ResultIDs: []string{p.Items[0].ID}, Destination: "music"}, "")
	if err != nil {
		t.Fatal(err)
	}
	newJob = untilJob(t, second, newJob.ID, "completed")
	data, err := os.ReadFile(filepath.Join(newFolder, newJob.Directory, newJob.Files[0].Local))
	if err != nil || !bytes.Equal(data, content) {
		t.Fatalf("new download did not land in the saved folder: %v", err)
	}
	if _, err := second.Action(job.ID, "send-to-lidarr"); err != nil {
		t.Fatal(err)
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	second = nil
	third, err := Open(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	defer third.Close()
	archived, err = third.Job(job.ID)
	if !archived.Lidarr || len(third.LidarrJobs()) != 1 {
		t.Fatal("sent download missing from Lidarr after restart")
	}
	if err != nil || !archived.Archived || archived.Status != "completed" {
		t.Fatalf("archive was not persisted: %+v, %v", archived, err)
	}
	newJob, err = third.Job(newJob.ID)
	if err != nil || newJob.Archived {
		t.Fatalf("new download was archived: %+v, %v", newJob, err)
	}
}
func TestNamesAreLocal(t *testing.T) {
	for _, name := range []string{"../escape.flac", "CON.flac", "C:\\Windows\\name", "../..", "nul.\x00", "very" + string(bytes.Repeat([]byte("é"), 300)) + ".flac"} {
		result := safeName(name)
		if !filepath.IsLocal(result) || filepath.Base(result) != result || len(result) > 151 {
			t.Fatalf("%q became %q", name, result)
		}
	}
}
func TestDownloadRetryPolicy(t *testing.T) {
	manual := &Job{}
	lidarr := &Job{Lidarr: true}
	if keepTryingDownload(manual, true, 3) != true || keepTryingDownload(manual, true, 4) || keepTryingDownload(manual, false, 1) {
		t.Fatal("manual downloads should stop after the retry budget or a permanent error")
	}
	if !keepTryingDownload(lidarr, false, 12) || !keepTryingDownload(lidarr, true, 40) {
		t.Fatal("Lidarr grabs should keep retrying until canceled")
	}
	if delay := downloadRetryDelay(1); delay < 2*time.Second || delay > 3*time.Second {
		t.Fatalf("first retry delay = %s", delay)
	}
	if delay := downloadRetryDelay(40); delay < maxDownloadRetry || delay > maxDownloadRetry+time.Second {
		t.Fatalf("capped retry delay = %s", delay)
	}
}

func TestReplayReset(t *testing.T) {
	bus := NewEvents()
	for range 300 {
		bus.Publish("test", "", nil)
	}
	if _, id, _, reset := bus.Since(1); !reset || id != 300 {
		t.Fatal("missing reset after replay loss")
	}
	if list, id, _, reset := bus.Since(295); reset || len(list) != 5 || id != 300 {
		t.Fatal("missing replay")
	}
}
