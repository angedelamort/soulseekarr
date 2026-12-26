package app

import (
	"bytes"
	"context"
	"encoding/json"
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

type replacementFixture struct {
	restartFixture
	alternate []byte
	local     []byte
	offline   atomic.Bool
	requests  chan struct {
		peer, path string
		offset     int64
	}
	hold chan struct{}
}

func (n *replacementFixture) Status() engine.Status {
	if n.offline.Load() {
		return engine.Status{State: "offline"}
	}
	return engine.Status{State: "connected"}
}

func (n *replacementFixture) Search(token uint32, query string) error {
	if query == "release" {
		n.reply(engine.Reply{Peer: "replacement_peer", Token: token, Files: []engine.File{
			{Path: "Alternate/02.flac", Size: int64(len(n.alternate))},
			{Path: "Alternate/03.flac", Size: int64(len(n.alternate))},
		}})
		return nil
	}
	if query == "replacement" {
		n.reply(engine.Reply{Peer: "replacement_peer", Token: token, Files: []engine.File{
			{Path: "Fixture\\Alternate Album\\02 - Second.flac", Size: int64(len(n.alternate))},
		}})
		return nil
	}
	n.reply(engine.Reply{Peer: "original_peer", Token: token, Files: []engine.File{
		{Path: "Fixture\\Album\\01 - First.flac", Size: int64(len(n.media))},
		{Path: "Fixture\\Album\\02 - Second.flac", Size: int64(len(n.alternate) + 3)},
		{Path: "Fixture\\Album\\03 - Local.flac", Size: int64(len(n.local))},
	}})
	return nil
}

func (n *replacementFixture) Download(ctx context.Context, peer string, f engine.File, offset int64, out io.Writer, state func(string)) error {
	n.requests <- struct {
		peer, path string
		offset     int64
	}{peer, f.Path, offset}
	state("transferring")
	if peer == "replacement_peer" {
		select {
		case <-n.hold:
		case <-ctx.Done():
			return ctx.Err()
		}
		_, err := out.Write(n.alternate[offset:])
		return err
	}
	if f.Path == "Fixture\\Album\\01 - First.flac" {
		_, err := out.Write(n.media[offset:])
		return err
	}
	if offset == 0 && f.Path == "Fixture\\Album\\02 - Second.flac" {
		if _, err := out.Write([]byte("old")); err != nil {
			return err
		}
	}
	return engine.ErrDenied
}

func TestTrackSourceHistorySurvivesRepeatedMatches(t *testing.T) {
	job := Job{ID: "job", DownloadRoot: t.TempDir(), Status: "failed", Peer: "first", Files: []JobFile{{
		Result: newResult("first", engine.File{Path: "Original/Track.flac", Size: 100}),
		Local: "Track.flac", Status: "failed", Attempts: 4, Error: "upload failed", Bytes: 25,
	}}}
	service := &Service{jobs: map[string]*Job{job.ID: &job}}
	for _, peer := range []string{"second", "third"} {
		draft := cloneJob(&job)
		source := newResult(peer, engine.File{Path: peer + "/Alternate.flac", Size: 120})
		if applied, err := service.stageSource(&draft, job.Files[0].ID, source, nil); err != nil || !applied {
			t.Fatalf("stage %s: %v", peer, err)
		}
		job = draft
		job.Files[0].Status = "remote_queued"
	}
	data, err := encodeJob(&job)
	if err != nil {
		t.Fatal(err)
	}
	var saved storedJob
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	file := saved.Files[0]
	history := file.PreviousSources
	if file.Peer != "third" || file.Name != "Track.flac" || len(history) != 2 ||
		history[0].Peer != "first" || history[0].Bytes != 25 || history[0].Attempts != 4 ||
		history[1].Peer != "second" || history[1].Path != "second/Alternate.flac" || history[1].Status != "remote_queued" {
		t.Fatalf("incorrect saved sources: %+v", file)
	}
}

func TestReplacementSourcesCompleteExistingAlbum(t *testing.T) {
	for _, key := range []string{config.AdminUsernameEnv, config.AdminPasswordEnv, config.PeerPortEnv, config.DownloadDirEnv, config.ShareRootsEnv} {
		t.Setenv(key, "")
	}
	c, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	c.Storage.Database = filepath.Join(dir, "state", "state.db")
	c.Transfers.IncompleteDir = filepath.Join(dir, "staging")
	c.Transfers.CompletedDir = filepath.Join(dir, "complete")
	c.Transfers.ReserveBytes = 0
	shared := filepath.Join(dir, "library")
	if err = os.MkdirAll(filepath.Join(shared, "Fixture", "Album"), 0700); err != nil {
		t.Fatal(err)
	}
	localContent := []byte("shared library local track")
	libraryTrack := filepath.Join(shared, "Fixture", "Album", "03 - Local.flac")
	if err = os.WriteFile(libraryTrack, localContent, 0600); err != nil {
		t.Fatal(err)
	}
	c.Sharing.Roots = []config.Share{{Name: "Music", Path: shared}}
	s, err := Open(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	fixture := &replacementFixture{restartFixture: restartFixture{reply: s.Hooks().Result, media: []byte("first track")}, alternate: []byte("completely different replacement track"), local: localContent, hold: make(chan struct{}), requests: make(chan struct {
		peer, path string
		offset     int64
	}, 10)}
	s.Start(fixture)
	search := func(query string) Page {
		t.Helper()
		info, err := s.NewSearch(SearchRequest{Query: query})
		if err != nil {
			t.Fatal(err)
		}
		p, err := s.Results(info.ID, nil, "name", "", 10)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	original := search("original")
	if len(original.Items) != 3 {
		t.Fatalf("unexpected original results: %+v", original)
	}
	ids := []string{original.Items[0].ID, original.Items[1].ID, original.Items[2].ID}
	job, err := s.Queue(QueueRequest{SearchID: original.Search.ID, ResultIDs: ids, Destination: "music"}, "")
	if err != nil {
		t.Fatal(err)
	}
	failed := untilJob(t, s, job.ID, "failed")
	if failed.Files[0].Status != "completed" || failed.Files[1].Bytes != 3 {
		t.Fatalf("unexpected original job: %+v", failed.Files)
	}
	release := search("release")
	if len(release.Items) != 2 {
		t.Fatal("missing release files")
	}
	first, last := release.Items[0].ID, release.Items[1].ID
	_, err = s.ReplaceRelease(job.ID, release.Search.ID, []TrackMatch{{ids[1], first}, {ids[0], last}})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("completed track accepted: %v", err)
	}
	unchanged, err := s.Job(job.ID)
	if err != nil || unchanged.Files[1].SourceID != "" || unchanged.Files[1].Bytes != 3 {
		t.Fatal("invalid batch changed a partial file")
	}
	_, err = s.ReplaceRelease(job.ID, release.Search.ID, []TrackMatch{{ids[1], first}, {ids[2], first}})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("duplicate source accepted: %v", err)
	}
	alt := search("replacement")
	if len(alt.Items) != 1 {
		t.Fatalf("unexpected replacement results: %+v", alt)
	}
	replace := func(jobID, fileID string, req ReplacementRequest) Job {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for {
			v, err := s.ReplaceSource(jobID, fileID, req)
			if err == nil {
				return v
			}
			if !errors.Is(err, ErrConflict) || time.Now().After(deadline) {
				t.Fatal(err)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	replaced := replace(job.ID, ids[1], ReplacementRequest{SearchID: alt.Search.ID, ResultID: alt.Items[0].ID})
	history := replaced.Files[1].PreviousSources
	if len(history) != 1 || history[0].Peer != "original_peer" || history[0].Path != failed.Files[1].Path ||
		history[0].Status != "failed" || history[0].Bytes != 3 || history[0].Error != failed.Files[1].Error {
		t.Fatalf("missing original attempt: %+v", history)
	}
	if replaced.ID != job.ID || replaced.Directory != job.Directory || replaced.Files[1].ID != ids[1] || replaced.Files[1].SourceID != alt.Items[0].ID || replaced.Files[1].Peer != "replacement_peer" || replaced.Files[1].Bytes != 0 {
		t.Fatalf("replacement did not preserve the logical file and job: %+v", replaced)
	}
	<-fixture.requests
	<-fixture.requests
	select {
	case req := <-fixture.requests:
		if req.peer != "replacement_peer" || req.offset != 0 {
			t.Fatalf("replacement used the wrong peer or resumed incompatible data: %+v", req)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("replacement did not start")
	}
	if old, err := os.ReadFile(filepath.Join(c.Transfers.IncompleteDir, partName(job.ID, 1))); err != nil || string(old) != "old" {
		t.Fatalf("original partial was changed before replacement completed: %q, %v", old, err)
	}
	close(fixture.hold)
	failed = untilJob(t, s, job.ID, "failed")
	if failed.Files[1].Status != "completed" || failed.Files[2].Status != "failed" {
		t.Fatalf("replacement did not finish before the next file: %+v", failed.Files)
	}
	if got, err := os.ReadFile(filepath.Join(c.Transfers.CompletedDir, job.Directory, job.Files[1].Local)); err != nil || !bytes.Equal(got, fixture.alternate) {
		t.Fatalf("replacement bytes differ: %q, %v", got, err)
	}
	fixture.offline.Store(true)
	var local LocalMatch
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		matches, err := s.LocalMatches(job.ID, ids[2], LocalMatchRequest{Query: "Fixture Local", Filters: Filters{Extensions: []string{"flac"}}})
		if err != nil {
			t.Fatal(err)
		}
		if len(matches) == 1 {
			local = matches[0]
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if local.Source.Kind != "share" {
		t.Fatalf("shared library file not found: %+v", local)
	}
	replace(job.ID, ids[2], ReplacementRequest{Local: &local.Source})
	completed := untilJob(t, s, job.ID, "completed")
	if completed.Files[2].LocalSource == nil || len(s.Jobs()) != 1 {
		t.Fatalf("local attachment did not complete the same album: %+v", completed)
	}
	if got, err := os.ReadFile(filepath.Join(c.Transfers.CompletedDir, job.Directory, job.Files[2].Local)); err != nil || !bytes.Equal(got, localContent) {
		t.Fatalf("local copy differs: %q, %v", got, err)
	}
	if got, err := os.ReadFile(libraryTrack); err != nil || !bytes.Equal(got, localContent) {
		t.Fatalf("library file changed: %q, %v", got, err)
	}
	fixture.offline.Store(false)
	second, err := s.Queue(QueueRequest{SearchID: original.Search.ID, ResultIDs: []string{ids[1]}, Destination: "music"}, "")
	if err != nil {
		t.Fatal(err)
	}
	untilJob(t, s, second.ID, "failed")
	fixture.offline.Store(true)
	matches, err := s.LocalMatches(second.ID, ids[1], LocalMatchRequest{Query: "Second"})
	if err != nil || len(matches) != 1 || matches[0].Source.Kind != "download" {
		t.Fatalf("completed local download not found: %+v, %v", matches, err)
	}
	replace(second.ID, ids[1], ReplacementRequest{Local: &matches[0].Source})
	untilJob(t, s, second.ID, "completed")
	if got, err := os.ReadFile(filepath.Join(c.Transfers.CompletedDir, second.Directory, second.Files[0].Local)); err != nil || !bytes.Equal(got, fixture.alternate) {
		t.Fatalf("copy from completed download differs: %q, %v", got, err)
	}

	fixture.offline.Store(false)
	batch, err := s.Queue(QueueRequest{SearchID: original.Search.ID, ResultIDs: ids[1:], Destination: "music"}, "")
	if err != nil {
		t.Fatal(err)
	}
	untilJob(t, s, batch.ID, "failed")
	updated, err := s.ReplaceRelease(batch.ID, release.Search.ID, []TrackMatch{{ids[1], first}, {ids[2], last}})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Files[0].SourceID != first || updated.Files[1].SourceID != last {
		t.Fatal("incorrect track mapping")
	}
	final := untilJob(t, s, batch.ID, "completed")
	for _, file := range final.Files {
		if len(file.PreviousSources) != 1 || file.PreviousSources[0].Peer != "original_peer" || file.Status != "completed" {
			t.Fatalf("source history lost after release completed: %+v", file)
		}
	}
}
