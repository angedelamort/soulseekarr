package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"soulseekarr/internal/config"
	"soulseekarr/internal/protocol"
)

type fixtureServer struct {
	t *testing.T
	net.Listener
	mu            sync.Mutex
	users         map[string]*fixtureUser
	wg            sync.WaitGroup
	indirect      atomic.Int32
	forceIndirect bool
}
type fixtureUser struct {
	*wire
	port uint32
}

func newServer(t *testing.T, indirect bool) *fixtureServer {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &fixtureServer{t: t, Listener: l, users: make(map[string]*fixtureUser), forceIndirect: indirect}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			s.wg.Add(1)
			go func() { defer s.wg.Done(); s.serve(conn) }()
		}
	}()
	t.Cleanup(func() {
		l.Close()
		s.mu.Lock()
		for _, u := range s.users {
			u.Close()
		}
		s.mu.Unlock()
		s.wg.Wait()
	})
	return s
}
func (s *fixtureServer) serve(conn net.Conn) {
	defer conn.Close()
	w := &wire{Conn: conn}
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	code, b, err := protocol.Read(conn, false)
	if err != nil || code != 1 {
		return
	}
	d := protocol.Decode(b)
	name, password, major, digest, minor := d.String(), d.String(), d.U32(), d.String(), d.U32()
	if d.Err != nil || major != 177 || len(digest) != 32 || minor != 1 {
		s.t.Error("unexpected login frame")
		return
	}
	if password != "fixture-password" {
		_ = w.send(false, 1, []byte{0})
		return
	}
	var login protocol.Encoder
	login.U8(1)
	login.String("fixture")
	login.U32(0x7f000001)
	login.String("")
	login.U8(0)
	if w.send(false, 1, login) != nil {
		return
	}
	code, b, err = protocol.Read(conn, false)
	if err != nil || code != 2 {
		return
	}
	port := protocol.Decode(b).U32()
	s.mu.Lock()
	s.users[name] = &fixtureUser{w, port}
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.users, name); s.mu.Unlock() }()
	conn.SetReadDeadline(time.Time{})
	var published ShareCounts
	for {
		code, b, err = protocol.Read(conn, false)
		if err != nil {
			return
		}
		d := protocol.Decode(b)
		switch code {
		case 3:
			peer := d.String()
			s.mu.Lock()
			u := s.users[peer]
			s.mu.Unlock()
			var out protocol.Encoder
			out.String(peer)
			out.U32(0x7f000001)
			if u == nil || s.forceIndirect {
				out.U32(0)
			} else {
				out.U32(u.port)
			}
			_ = w.send(false, 3, out)
		case 18:
			s.indirect.Add(1)
			token, peer, kind := d.U32(), d.String(), d.String()
			s.mu.Lock()
			target := s.users[peer]
			s.mu.Unlock()
			if target != nil {
				var out protocol.Encoder
				out.String(name)
				out.String(kind)
				out.U32(0x7f000001)
				out.U32(port)
				out.U32(token)
				out.U8(0)
				out.U32(0)
				out.U32(0)
				_ = target.send(false, 18, out)
			}
		case 26:
			token, q := d.U32(), d.String()
			s.forwardSearch(name, "fixture_share", token, q)
		case 42:
			user, token, q := d.String(), d.U32(), d.String()
			s.forwardSearch(name, user, token, q)
		case 35:
			published = ShareCounts{Folders: d.U32(), Files: d.U32()}
		case 36:
			if d.String() != name {
				continue
			}
			var out protocol.Encoder
			out.String(name)
			out.U32(0)
			out.U32(0)
			out.U32(0)
			out.U32(published.Files)
			out.U32(published.Folders)
			_ = w.send(false, 36, out)
		}
	}
}
func (s *fixtureServer) drop(user string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if u := s.users[user]; u != nil {
		u.Close()
	}
}
func (s *fixtureServer) forwardSearch(from, user string, token uint32, query string) {
	s.mu.Lock()
	target := s.users[user]
	s.mu.Unlock()
	if target == nil {
		return
	}
	var out protocol.Encoder
	out.U8(3)
	out.U32(49)
	out.String(from)
	out.U32(token)
	out.String(query)
	_ = target.send(false, 93, out)
}
func waitState(t *testing.T, c *Client, state string) {
	t.Helper()
	end := time.Now().Add(5 * time.Second)
	for time.Now().Before(end) {
		if c.Status().State == state {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("want %s, got %+v", state, c.Status())
}

type fixtureFile struct{ *bytes.Reader }

func (fixtureFile) Close() error { return nil }

func TestDecodePeerAddressWireOrder(t *testing.T) {
	// The wire contains a reversed IPv4 address followed by a little-endian port.
	d := protocol.Decode([]byte{42, 113, 0, 203, 0x7c, 0xc4, 0, 0})
	a := decodeAddress(d)
	if d.Err != nil || a.host.String() != "203.0.113.42" || a.port != 50300 {
		t.Fatalf("unexpected peer address: %+v, %v", a, d.Err)
	}
}

type stopWriter struct {
	n int
	b bytes.Buffer
}

func (s *stopWriter) Write(b []byte) (int, error) {
	n, _ := s.b.Write(b[:min(s.n, len(b))])
	s.n -= n
	if s.n == 0 {
		return n, errors.New("fixture interruption")
	}
	return n, nil
}

func TestPrivateMessageWire(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	_ = server.SetDeadline(time.Now().Add(2 * time.Second))
	messages := make(chan ChatMessage, 1)
	c := &Client{server: &wire{Conn: client}, hooks: Hooks{Message: func(m ChatMessage) error {
		messages <- m
		return nil
	}}}
	sent := make(chan error, 1)
	go func() { sent <- c.SendChat("archivist", "hello") }()
	code, body, err := protocol.Read(server, false)
	if err != nil || code != 22 {
		t.Fatalf("outgoing message code=%d err=%v", code, err)
	}
	d := protocol.Decode(body)
	if peer, text := d.String(), d.String(); d.Err != nil || peer != "archivist" || text != "hello" || d.Remaining() != 0 {
		t.Fatalf("outgoing message peer=%q text=%q", peer, text)
	}
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	var incoming protocol.Encoder
	incoming.U32(89)
	incoming.U32(1700000000)
	incoming.String("archivist")
	incoming.String("hello back")
	incoming.U8(1)
	go c.serverMessage(context.Background(), c.server, 22, incoming)
	code, body, err = protocol.Read(server, false)
	if err != nil || code != 23 || protocol.Decode(body).U32() != 89 {
		t.Fatalf("ack code=%d body=%x err=%v", code, body, err)
	}
	m := <-messages
	if m.ID != 89 || m.Time.Unix() != 1700000000 || m.Peer != "archivist" || m.Text != "hello back" {
		t.Fatalf("unexpected incoming message: %+v", m)
	}
}

func TestUploadWindowAndConnectionCapacity(t *testing.T) {
	opens := make(chan struct{}, 2)
	c, err := New(context.Background(), Options{UploadSlots: 1}, Hooks{OpenShare: func(string) (ReadSeekCloser, int64, error) {
		opens <- struct{}{}
		return fixtureFile{bytes.NewReader(nil)}, 0, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	policy := TransferPolicy{MaxConnections: 8, UploadSlots: 1}
	c.SetTransferPolicy(policy)
	for range 8 {
		if !c.limit() {
			t.Fatal("connection budget exhausted early")
		}
	}
	if c.limit() {
		t.Fatal("connection budget was exceeded")
	}
	for range 8 {
		c.releaseSocket()
	}
	if reason := c.addUpload("listener", "share\\music.flac"); reason != "" {
		t.Fatal(reason)
	}
	<-opens // The request looked up the file while joining the queue.
	if c.Status().Uploads != 0 || len(c.uploadQueue) != 1 {
		t.Fatal("upload started in a closed window")
	}
	queued := c.Uploads()
	if len(queued) != 1 || queued[0].Peer != "listener" || queued[0].Path != "share\\music.flac" || queued[0].Status != "queued" || queued[0].QueuePosition != 1 {
		t.Fatalf("unexpected upload queue snapshot: %+v", queued)
	}
	policy.Allowed = true
	c.SetTransferPolicy(policy)
	select {
	case <-opens:
	case <-time.After(2 * time.Second):
		t.Fatal("queued upload did not start when the window opened")
	}
}

func TestBandwidthSharesCapacityAndCanBeChangedLive(t *testing.T) {
	var cap Bandwidth
	cap.SetKiBPerSecond(4)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out := make(chan error, 2)
	start := time.Now()
	for range 2 {
		go func() {
			_, err := cap.Writer(ctx, io.Discard).Write(make([]byte, 1024))
			out <- err
		}()
	}
	for range 2 {
		if err := <-out; err != nil {
			t.Fatal(err)
		}
	}
	if elapsed := time.Since(start); elapsed < 460*time.Millisecond {
		t.Fatalf("writers exceeded the aggregate cap: %v", elapsed)
	}
	go func() {
		_, err := cap.Writer(ctx, io.Discard).Write(make([]byte, 64<<10))
		out <- err
	}()
	cap.SetKiBPerSecond(0)
	select {
	case err := <-out:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("writer did not pick up the new limit")
	}
}

func TestNetworkSearchBrowseDownloadAndResume(t *testing.T) {
	for _, caseName := range []string{"direct", "mediated"} {
		t.Run(caseName, func(t *testing.T) {
			server := newServer(t, caseName == "mediated")
			ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
			defer cancel()
			media := bytes.Repeat([]byte("controlled fixture"), 9000)
			file := File{Path: "Fixture\\Album\\Meridian.flac", Size: int64(len(media))}
			sharer, err := New(ctx, Options{Server: server.Addr().String(), Username: "fixture_share", Password: "fixture-password", UploadSlots: 1, AllowPrivate: true}, Hooks{
				Shares: func() []File { return []File{file} },
				OpenShare: func(p string) (ReadSeekCloser, int64, error) {
					if p != file.Path {
						return nil, 0, errors.New("missing fixture")
					}
					return fixtureFile{bytes.NewReader(media)}, file.Size, nil
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			sharer.Publish(1, 1)
			sharer.Start()
			defer sharer.Close()
			replies := make(chan Reply, 4)
			down, err := New(ctx, Options{Server: server.Addr().String(), Username: "adlm_test", Password: "fixture-password", AllowPrivate: true}, Hooks{
				Result: func(r Reply) {
					select {
					case replies <- r:
					default:
					}
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			down.Start()
			defer down.Close()
			waitState(t, sharer, "connected")
			waitState(t, down, "connected")
			publication, err := sharer.CheckSharePublication(ctx)
			if err != nil || publication.Indexed != (ShareCounts{Files: 1, Folders: 1}) || publication.Indexed != publication.Reported {
				t.Fatalf("share publication: %+v, %v", publication, err)
			}
			if err = down.Search(1988, "Meridian"); err != nil {
				t.Fatal(err)
			}
			select {
			case r := <-replies:
				if r.Token != 1988 || r.Peer != "fixture_share" || len(r.Files) != 1 || r.Files[0] != file {
					t.Fatalf("unexpected result: %+v", r)
				}
			case <-ctx.Done():
				t.Fatal("no search reply")
			}
			for deadline := time.Now().Add(time.Second); sharer.Status().LastShareSearch == nil && time.Now().Before(deadline); {
				time.Sleep(10 * time.Millisecond)
			}
			if sharer.Status().LastShareSearch == nil {
				t.Fatal("a successful matching search reply was not recorded")
			}
			sharer.Publish(1, 1)
			if sharer.Status().LastShareSearch != nil {
				t.Fatal("search evidence survived replacement of the share index")
			}
			found, err := down.Browse(ctx, "fixture_share")
			if err != nil || len(found) != 1 || found[0] != file {
				t.Fatalf("browse: %+v, %v", found, err)
			}
			partial := &stopWriter{n: 13019}
			if err = down.Download(ctx, "fixture_share", file, 0, partial, func(string) {}); err == nil {
				t.Fatal("expected interrupted file")
			}
			sharer.SetTransferPolicy(TransferPolicy{Allowed: true, MaxConnections: 64, UploadSlots: 1, MaxUploadKiB: 96})
			finished := make(chan error, 1)
			go func() {
				finished <- down.Download(ctx, "fixture_share", file, int64(partial.b.Len()), &partial.b, func(string) {})
			}()
			deadline := time.After(5 * time.Second)
			progress := time.NewTicker(20 * time.Millisecond)
			defer progress.Stop()
			observed := false
			for !observed {
				select {
				case <-deadline:
					t.Fatal("outgoing progress was never reported")
				case <-progress.C:
					for _, u := range sharer.Uploads() {
						if u.Status == "transferring" && u.Bytes > 13019 && u.Bytes < file.Size && u.Rate > 0 && u.Peer == "adlm_test" && u.Path == file.Path {
							observed = true
						}
					}
				}
			}
			if err = <-finished; err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(partial.b.Bytes(), media) {
				t.Fatal("resumed transfer differs from the fixture")
			}
			wrongSize := file
			wrongSize.Size++
			if err := down.Download(ctx, "fixture_share", wrongSize, 0, io.Discard, func(string) {}); !errors.Is(err, ErrChanged) {
				t.Fatalf("changed file size: %v", err)
			}
			if server.forceIndirect && server.indirect.Load() == 0 {
				t.Fatal("fixture never negotiated an indirect connection")
			}
			server.drop("adlm_test")
			waitState(t, down, "offline")
			waitState(t, down, "connected")
			if err = down.Search(1989, "Meridian"); err != nil {
				t.Fatal(err)
			}
			select {
			case r := <-replies:
				if r.Token != 1989 {
					t.Fatalf("stale token %d", r.Token)
				}
			case <-ctx.Done():
				t.Fatal("no reply after reconnect")
			}
		})
	}
}
func TestBrowseReconnectsAfterPeerClosesSearchConnection(t *testing.T) {
	server := newServer(t, false)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	file := File{Path: "Fixture\\Album\\Meridian.flac", Size: 10}
	sharer, err := New(ctx, Options{Server: server.Addr().String(), Username: "fixture_share", Password: "fixture-password", AllowPrivate: true}, Hooks{
		Shares: func() []File { return []File{file} },
	})
	if err != nil {
		t.Fatal(err)
	}
	sharer.Start()
	defer sharer.Close()
	client, err := New(ctx, Options{Server: server.Addr().String(), Username: "adlm_test", Password: "fixture-password", AllowPrivate: true}, Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	client.Start()
	defer client.Close()
	waitState(t, sharer, "connected")
	waitState(t, client, "connected")
	old, remote := net.Pipe()
	defer remote.Close()
	client.adopt("fixture_share", old)
	go func() {
		defer remote.Close()
		_, _, _ = protocol.Read(remote, false)
	}()
	files, err := client.Browse(ctx, "fixture_share")
	if err != nil || len(files) != 1 || files[0] != file {
		t.Fatalf("browse after disconnect: %v, %v", files, err)
	}
}

func TestAlignFolderFilesPrefixesRelativePaths(t *testing.T) {
	files := alignFolderFiles("automated", []File{{Path: "aespa\\track.flac", Size: 4}})
	if len(files) != 1 || files[0].Path != "automated\\aespa\\track.flac" {
		t.Fatalf("relative folder reply: %+v", files)
	}
	kept := alignFolderFiles("automated", []File{{Path: "automated\\aespa\\track.flac", Size: 4}})
	if len(kept) != 1 || kept[0].Path != "automated\\aespa\\track.flac" {
		t.Fatalf("absolute folder reply: %+v", kept)
	}
}

func TestUserSearchAsksOnlyNamedPeer(t *testing.T) {
	server := newServer(t, false)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	file := File{Path: "Music\\aespa\\track.flac", Size: 12}
	sharer, err := New(ctx, Options{Server: server.Addr().String(), Username: "fixture_share", Password: "fixture-password", UploadSlots: 1, AllowPrivate: true}, Hooks{
		Shares: func() []File { return []File{file} },
	})
	if err != nil {
		t.Fatal(err)
	}
	sharer.Start()
	defer sharer.Close()
	replies := make(chan Reply, 2)
	client, err := New(ctx, Options{Server: server.Addr().String(), Username: "adlm_test", Password: "fixture-password", AllowPrivate: true}, Hooks{
		Result: func(r Reply) {
			select {
			case replies <- r:
			default:
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	client.Start()
	defer client.Close()
	waitState(t, sharer, "connected")
	waitState(t, client, "connected")
	if err = client.UserSearch(4242, "fixture_share", "aespa"); err != nil {
		t.Fatal(err)
	}
	select {
	case reply := <-replies:
		if reply.Token != 4242 || reply.Peer != "fixture_share" || len(reply.Files) != 1 || reply.Files[0] != file {
			t.Fatalf("unexpected user search reply: %+v", reply)
		}
	case <-ctx.Done():
		t.Fatal("named peer did not answer the user search")
	}
}

func TestBrowseFolderMergesRequestedDirectory(t *testing.T) {
	server := newServer(t, false)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	shares := []File{
		{Path: "Music\\Root\\keep.flac", Size: 11},
		{Path: "Music\\Album\\a.flac", Size: 12},
		{Path: "Music\\Album\\Disc 2\\b.flac", Size: 13},
	}
	sharer, err := New(ctx, Options{Server: server.Addr().String(), Username: "fixture_share", Password: "fixture-password", AllowPrivate: true}, Hooks{
		Shares: func() []File { return shares },
	})
	if err != nil {
		t.Fatal(err)
	}
	sharer.Start()
	defer sharer.Close()
	client, err := New(ctx, Options{Server: server.Addr().String(), Username: "adlm_test", Password: "fixture-password", AllowPrivate: true}, Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	client.Start()
	defer client.Close()
	waitState(t, sharer, "connected")
	waitState(t, client, "connected")
	files, err := client.BrowseFolder(ctx, "fixture_share", "Music/Album")
	if err != nil || len(files) != 2 {
		t.Fatalf("folder browse: %v (%d files)", err, len(files))
	}
	paths := map[string]bool{}
	for _, file := range files {
		paths[file.Path] = true
	}
	if !paths["Music\\Album\\a.flac"] || !paths["Music\\Album\\Disc 2\\b.flac"] || paths["Music\\Root\\keep.flac"] {
		t.Fatalf("unexpected folder contents: %+v", files)
	}
}

func TestBrowseDecodesAvailableFilesWhenShareExceedsLimit(t *testing.T) {
	var listing protocol.Encoder
	listing.U32(1)
	listing.String("Music\\Album")
	entries := make([]protocol.File, protocol.MaxFiles+1)
	for i := range entries {
		entries[i] = protocol.File{Path: fmt.Sprintf("track-%d.flac", i), Size: 20}
	}
	listing.Files(entries)
	payload, err := protocol.Zip(listing)
	if err != nil {
		t.Fatal(err)
	}
	files, err := decodeShareList(payload)
	if !errors.Is(err, ErrBrowsePartial) || len(files) != protocol.MaxFiles || files[0].Path != "Music\\Album\\track-0.flac" {
		t.Fatalf("large browse decoded %d files: %v", len(files), err)
	}
	if _, err := decodeShareList([]byte("invalid reply")); !errors.Is(err, ErrBrowseUnreadable) {
		t.Fatalf("malformed browse: %v", err)
	}
}

func TestConnectUpdatesCredentials(t *testing.T) {
	server := newServer(t, false)
	c, err := New(context.Background(), Options{Server: server.Addr().String(), AllowPrivate: true}, Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	c.Start()
	defer c.Close()
	if c.Status().State != "not_configured" {
		t.Fatalf("want not_configured, got %+v", c.Status())
	}
	if err = c.Connect("adlm_test", "wrong"); err != nil {
		t.Fatal(err)
	}
	waitState(t, c, "login_rejected")
	if err = c.Connect("adlm_test", "fixture-password"); err != nil {
		t.Fatal(err)
	}
	waitState(t, c, "connected")
	if c.Status().Username != "adlm_test" || c.Status().Port == 0 {
		t.Fatalf("connected status: %+v", c.Status())
	}
	c.Disconnect()
	waitState(t, c, "not_configured")
	if c.Status().Username != "" || c.Status().Port != 0 {
		t.Fatalf("disconnected status: %+v", c.Status())
	}
}

func TestLoginRejected(t *testing.T) {
	server := newServer(t, false)
	c, err := New(context.Background(), Options{Server: server.Addr().String(), Username: "adlm_test", Password: "wrong", AllowPrivate: true}, Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	c.Start()
	defer c.Close()
	waitState(t, c, "login_rejected")
	if err = c.Search(1, "sample"); !errors.Is(err, ErrOffline) {
		t.Fatal(err)
	}
}

var _ io.Closer = fixtureFile{}

func TestLiveLogin(t *testing.T) {
	if os.Getenv("SOULSEEKARR_LIVE_LOGIN") != "1" {
		t.Skip("enable explicitly with a dedicated Soulseek account")
	}
	cfg, err := config.Load("../../config.yaml")
	if err != nil || cfg.Soulseek.Username == "" || cfg.Soulseek.Password == "" {
		t.Fatal("config.yaml must contain the dedicated Soulseek username and password")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	c, err := New(ctx, Options{Server: cfg.Soulseek.Address, Username: cfg.Soulseek.Username, Password: cfg.Soulseek.Password}, Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	c.Start()
	defer c.Close()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		switch c.Status().State {
		case "connected":
			return
		case "login_rejected", "signed_in_elsewhere":
			t.Fatal(c.Status().State)
		}
		select {
		case <-ctx.Done():
			t.Fatal("live login did not complete")
		case <-tick.C:
		}
	}
}
