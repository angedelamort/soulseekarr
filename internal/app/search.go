package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"soulseekarr/internal/engine"
)

type Filters struct {
	Extensions    []string `json:"extensions,omitempty"`
	Text          string   `json:"text,omitempty"`
	MinSize       int64    `json:"min_size,omitempty"`
	MaxSize       int64    `json:"max_size,omitempty"`
	MinBitrate    uint32   `json:"min_bitrate,omitempty"`
	MinSampleRate uint32   `json:"min_sample_rate,omitempty"`
	MinSpeed      uint32   `json:"min_speed,omitempty"`
	MaxQueue      *uint32  `json:"max_queue,omitempty"`
	FreeSlots     bool     `json:"free_slots,omitempty"`
}
type SearchRequest struct {
	Query   string  `json:"query"`
	Timeout int     `json:"timeout_seconds,omitempty"`
	Filters Filters `json:"filters,omitempty"`
}
type SearchInfo struct {
	ID       string    `json:"id"`
	Query    string    `json:"query"`
	Status   string    `json:"status"`
	Count    int       `json:"count"`
	Partial  string    `json:"partial_reason,omitempty"`
	Started  time.Time `json:"started_at"`
	Deadline time.Time `json:"deadline"`
	Filters  Filters   `json:"filters"`
}
type Result struct {
	engine.File
	ID        string  `json:"id"`
	Peer      string  `json:"peer"`
	Name      string  `json:"name"`
	Folder    string  `json:"folder"`
	Format    string  `json:"format"`
	Free      *bool   `json:"free_slot"`
	Speed     *uint32 `json:"speed"`
	Queue     *uint32 `json:"queue"`
	QueuedJob string  `json:"queued_job,omitempty"`
}
type search struct {
	SearchInfo
	token uint32
	files []Result
	byID  map[string]int
	bytes int
	dirty bool
}
type Browse struct {
	ID      string    `json:"id"`
	Peer    string    `json:"peer"`
	Status  string    `json:"status"`
	Files   []Result  `json:"files"`
	Error   string    `json:"error,omitempty"`
	Created time.Time `json:"created_at"`
}
type Page struct {
	Items    []Result   `json:"items"`
	Cursor   string     `json:"next_cursor,omitempty"`
	Revision int        `json:"revision"`
	Total    int        `json:"total"`
	Search   SearchInfo `json:"search"`
}

func (s *Service) NewSearch(r SearchRequest) (SearchInfo, error) {
	q := strings.TrimSpace(r.Query)
	if len(q) < 2 || len(q) > 300 || strings.ContainsAny(q, "\r\n\x00") || !utf8.ValidString(q) || !ValidFilters(r.Filters) {
		return SearchInfo{}, ErrInvalid
	}
	timeout := s.Config.Search.Timeout
	if r.Timeout != 0 {
		if r.Timeout < 1 || r.Timeout > 120 {
			return SearchInfo{}, ErrInvalid
		}
		timeout = time.Duration(r.Timeout) * time.Second
	}
	now := time.Now().UTC()
	x := &search{SearchInfo: SearchInfo{ID: ID(), Query: q, Status: "running", Started: now, Deadline: now.Add(timeout), Filters: r.Filters}, byID: make(map[string]int)}
	s.searchMu.Lock()
	active := 0
	for _, old := range s.searches {
		if old.Status == "running" {
			active++
		}
	}
	if active >= s.Config.Search.MaxActive || len(s.searches) >= 64 {
		s.searchMu.Unlock()
		return SearchInfo{}, ErrLimit
	}
	for x.token == 0 || s.tokens[x.token] != nil {
		var b [4]byte
		_, _ = rand.Read(b[:])
		x.token = binary.LittleEndian.Uint32(b[:])
	}
	s.searches[x.ID], s.tokens[x.token] = x, x
	info := x.SearchInfo
	s.searchMu.Unlock()
	if err := s.Network.Search(x.token, q); err != nil {
		s.searchMu.Lock()
		s.removeSearch(x)
		s.searchMu.Unlock()
		return SearchInfo{}, err
	}
	s.Events.Publish("search.started", x.ID, nil)
	return info, nil
}
func (s *Service) removeSearch(x *search) {
	delete(s.searches, x.ID)
	delete(s.tokens, x.token)
	s.retainedBytes -= x.bytes
	s.retainedCount -= len(x.files)
}
func (s *Service) maintainSearches() {
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case now := <-t.C:
			online := s.Network.Status().State == "connected" || s.Network.Status().State == "demo"
			s.searchMu.Lock()
			for _, x := range s.searches {
				if now.After(x.Deadline.Add(s.Config.Search.Retention)) {
					s.removeSearch(x)
					continue
				}
				if x.Status == "running" && (now.After(x.Deadline) || !online) {
					x.Status = "finished"
					if !online {
						x.Partial = "connection_lost"
					}
					delete(s.tokens, x.token)
					s.Events.Publish("search.finished", x.ID, x.SearchInfo)
				} else if x.dirty {
					s.Events.Publish("search.results", x.ID, x.SearchInfo)
				}
				x.dirty = false
			}
			for id, b := range s.browses {
				if now.Sub(b.Created) > 5*time.Minute {
					delete(s.browses, id)
				}
			}
			s.searchMu.Unlock()
		}
	}
}
func (s *Service) addReply(reply engine.Reply) {
	s.searchMu.Lock()
	defer s.searchMu.Unlock()
	x := s.tokens[reply.Token]
	if x == nil || time.Now().After(x.Deadline) {
		return
	}
	for _, f := range reply.Files {
		if f.Size < 0 || f.Path == "" || strings.ContainsRune(f.Path, 0) || !utf8.ValidString(f.Path) {
			continue
		}
		r := newResult(reply.Peer, f)
		if _, ok := x.byID[r.ID]; ok {
			continue
		}
		cost := len(f.Path) + len(reply.Peer) + 384
		if len(x.files) >= s.Config.Search.MaxResults || s.retainedCount >= s.Config.Search.MaxTotal || s.retainedBytes+cost > 64<<20 {
			if x.Partial == "" {
				x.Partial = "capacity_reached"
				x.dirty = true
			}
			break
		}
		r.Free, r.Speed, r.Queue = &reply.Free, &reply.Speed, &reply.Queue
		x.byID[r.ID] = len(x.files)
		x.files = append(x.files, r)
		x.Count++
		x.bytes += cost
		x.dirty = true
		s.retainedCount++
		s.retainedBytes += cost
	}
}
func newResult(peer string, f engine.File) Result {
	parts := strings.ReplaceAll(f.Path, "\\", "/")
	dir, name := path.Split(parts)
	sum := sha256.Sum256([]byte(peer + "\x00" + f.Path))
	return Result{File: f, ID: hex.EncodeToString(sum[:16]), Peer: peer, Name: name, Folder: strings.TrimSuffix(dir, "/"), Format: strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))}
}
func (s *Service) Searches() []SearchInfo {
	s.searchMu.Lock()
	defer s.searchMu.Unlock()
	out := make([]SearchInfo, 0, len(s.searches))
	for _, x := range s.searches {
		out = append(out, x.SearchInfo)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Started.After(out[j].Started) })
	return out
}
func (s *Service) Search(id string, stop bool) (SearchInfo, error) {
	s.searchMu.Lock()
	defer s.searchMu.Unlock()
	x := s.searches[id]
	if x == nil {
		return SearchInfo{}, ErrMissing
	}
	if stop && x.Status == "running" {
		x.Status = "stopped"
		delete(s.tokens, x.token)
		s.Events.Publish("search.finished", id, x.SearchInfo)
	}
	return x.SearchInfo, nil
}
func ValidFilters(f Filters) bool {
	if len(f.Extensions) > 20 || len(f.Text) > 300 || f.MinSize < 0 || f.MaxSize < 0 || (f.MaxSize != 0 && f.MaxSize < f.MinSize) {
		return false
	}
	for _, v := range f.Extensions {
		if v == "" || len(v) > 15 || strings.IndexFunc(v, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) >= 0 {
			return false
		}
	}
	return true
}
func (f Filters) matches(r Result) bool {
	if len(f.Extensions) > 0 && !slices.ContainsFunc(f.Extensions, func(x string) bool { return strings.EqualFold(x, r.Format) }) {
		return false
	}
	if f.Text != "" && !strings.Contains(strings.ToLower(r.Path+" "+r.Peer), strings.ToLower(f.Text)) {
		return false
	}
	return r.Size >= f.MinSize && (f.MaxSize == 0 || r.Size <= f.MaxSize) &&
		(f.MinBitrate == 0 || (r.Bitrate != nil && *r.Bitrate >= f.MinBitrate)) &&
		(f.MinSampleRate == 0 || (r.SampleRate != nil && *r.SampleRate >= f.MinSampleRate)) &&
		(f.MinSpeed == 0 || (r.Speed != nil && *r.Speed >= f.MinSpeed)) &&
		(f.MaxQueue == nil || (r.Queue != nil && *r.Queue <= *f.MaxQueue)) &&
		(!f.FreeSlots || (r.Free != nil && *r.Free))
}
func before(a, b Result, order string) bool {
	if order == "name" {
		if a.Name != b.Name {
			return a.Name < b.Name
		}
	} else {
		if order == "recommended" {
			free := func(v *bool) int {
				if v == nil {
					return 0
				}
				if *v {
					return 2
				}
				return 1
			}
			if free(a.Free) != free(b.Free) {
				return free(a.Free) > free(b.Free)
			}
		}
		if order != "fastest" {
			if a.Queue != nil && b.Queue == nil {
				return true
			}
			if b.Queue != nil && a.Queue == nil {
				return false
			}
			if a.Queue != nil && *a.Queue != *b.Queue {
				return *a.Queue < *b.Queue
			}
		}
		if a.Speed != nil && b.Speed == nil {
			return true
		}
		if b.Speed != nil && a.Speed == nil {
			return false
		}
		if a.Speed != nil && *a.Speed != *b.Speed {
			return *a.Speed > *b.Speed
		}
	}
	return a.ID < b.ID
}
func (s *Service) Results(id string, f *Filters, order, cursor string, limit int) (Page, error) {
	if limit < 1 || limit > 250 {
		return Page{}, ErrInvalid
	}
	if order == "" {
		order = "recommended"
	}
	if !slices.Contains([]string{"recommended", "fastest", "queue", "name"}, order) {
		return Page{}, ErrInvalid
	}
	s.searchMu.Lock()
	x := s.searches[id]
	if x == nil {
		s.searchMu.Unlock()
		return Page{}, ErrMissing
	}
	info := x.SearchInfo
	if f == nil {
		f = &info.Filters
	}
	if !ValidFilters(*f) {
		s.searchMu.Unlock()
		return Page{}, ErrInvalid
	}
	signature, _ := json.Marshal(f)
	hash := sha256.Sum256([]byte(id + "|" + order + "|" + string(signature)))
	binding := hex.EncodeToString(hash[:12])
	revision, offset := len(x.files), 0
	if cursor != "" {
		b, err := base64.RawURLEncoding.DecodeString(cursor)
		p := strings.Split(string(b), ":")
		if err != nil || len(p) != 3 || p[0] != binding {
			s.searchMu.Unlock()
			return Page{}, ErrInvalid
		}
		var e1, e2 error
		revision, e1 = strconv.Atoi(p[1])
		offset, e2 = strconv.Atoi(p[2])
		if e1 != nil || e2 != nil || revision < 0 || revision > len(x.files) || offset < 0 || offset > revision {
			s.searchMu.Unlock()
			return Page{}, ErrInvalid
		}
	}
	// Admitted records are immutable for a view's lifetime.
	files := x.files[:revision:revision]
	s.searchMu.Unlock()
	matching := make([]int, 0, len(files))
	for i, r := range files {
		if f.matches(r) {
			matching = append(matching, i)
		}
	}
	if offset > len(matching) {
		return Page{}, ErrInvalid
	}
	sort.Slice(matching, func(i, j int) bool { return before(files[matching[i]], files[matching[j]], order) })
	out := Page{Items: make([]Result, 0, min(limit, len(matching))), Revision: revision, Total: len(matching), Search: info}
	end := min(offset+limit, len(matching))
	queued := s.queuedSources()
	for _, i := range matching[offset:end] {
		r := files[i]
		r.QueuedJob = queued[r.ID]
		out.Items = append(out.Items, r)
	}
	if end < len(matching) {
		out.Cursor = base64.RawURLEncoding.EncodeToString([]byte(binding + ":" + strconv.Itoa(revision) + ":" + strconv.Itoa(end)))
	}
	return out, nil
}
func (s *Service) NewBrowse(peer string) (Browse, error) {
	if strings.TrimSpace(peer) == "" || len(peer) > 64 || strings.ContainsAny(peer, "\x00\r\n") {
		return Browse{}, ErrInvalid
	}
	b := &Browse{ID: ID(), Peer: peer, Status: "running", Created: time.Now().UTC(), Files: []Result{}}
	s.searchMu.Lock()
	if len(s.browses) >= 24 {
		s.searchMu.Unlock()
		return Browse{}, ErrLimit
	}
	active := 0
	for _, old := range s.browses {
		if old.Status == "running" {
			active++
			if peer == old.Peer {
				s.searchMu.Unlock()
				return Browse{}, ErrConflict
			}
		}
	}
	if active >= 4 {
		s.searchMu.Unlock()
		return Browse{}, ErrLimit
	}
	s.browses[b.ID] = b
	info := *b
	s.searchMu.Unlock()
	s.spawn(func() {
		ctx, cancel := context.WithTimeout(s.ctx, 30*time.Second)
		defer cancel()
		files, err := s.Network.Browse(ctx, peer)
		s.searchMu.Lock()
		if err != nil {
			b.Status, b.Error = "failed", "The peer did not return a share list."
		} else {
			b.Status = "completed"
			size := 0
			for _, f := range files {
				if !utf8.ValidString(f.Path) || strings.ContainsRune(f.Path, 0) {
					continue
				}
				size += len(f.Path) + 384
				if size > 1<<20 {
					b.Status = "partial"
					break
				}
				b.Files = append(b.Files, newResult(peer, f))
			}
		}
		s.searchMu.Unlock()
		s.Events.Publish("browse.finished", b.ID, nil)
	})
	return info, nil
}
func (s *Service) Browse(id string) (Browse, error) {
	s.searchMu.Lock()
	defer s.searchMu.Unlock()
	if b := s.browses[id]; b != nil {
		return *b, nil
	}
	return Browse{}, ErrMissing
}
