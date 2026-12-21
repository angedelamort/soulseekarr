package engine

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"soulseekarr/internal/protocol"
)

var (
	ErrOffline = errors.New("Soulseek is offline")
	ErrBusy    = errors.New("peer operation capacity reached")
	ErrChanged = errors.New("peer reported a different file size")
	ErrDenied  = errors.New("peer declined the download")
)

type Status struct {
	State           string     `json:"state"`
	Username        string     `json:"username,omitempty"`
	Port            int        `json:"port,omitempty"`
	Listener        string     `json:"listener"`
	LastSuccess     *time.Time `json:"last_success_at,omitempty"`
	LastShareSearch *time.Time `json:"last_share_search_at,omitempty"`
	Distributed     bool       `json:"distributed"`
	Uploads         int        `json:"uploads"`
}
type File struct {
	Path       string  `json:"path"`
	Size       int64   `json:"size"`
	Bitrate    *uint32 `json:"bitrate"`
	Duration   *uint32 `json:"duration"`
	SampleRate *uint32 `json:"sample_rate"`
	BitDepth   *uint32 `json:"bit_depth"`
}
type Reply struct {
	Peer         string
	Token        uint32
	Files        []File
	Free         bool
	Speed, Queue uint32
}
type Network interface {
	Status() Status
	Search(uint32, string) error
	UserSearch(uint32, string, string) error
	Browse(context.Context, string) ([]File, error)
	BrowseFolder(context.Context, string, string) ([]File, error)
	Download(context.Context, string, File, int64, io.Writer, func(string)) error
	Publish(uint32, uint32)
	SendChat(string, string) error
	SetTransferPolicy(TransferPolicy)
}

type TransferPolicy struct {
	Allowed        bool
	MaxConnections int
	UploadSlots    int
	MaxUploadKiB   int
}
type ReadSeekCloser interface {
	io.Reader
	io.Seeker
	io.Closer
}
type Hooks struct {
	Result    func(Reply)
	Changed   func()
	Shares    func() []File
	OpenShare func(string) (ReadSeekCloser, int64, error)
	Message   func(ChatMessage) error
}
type Options struct {
	Server, Username, Password string
	Port, UploadSlots          int
	AllowPrivate               bool
}
type address struct {
	host netip.Addr
	port uint32
}
type source struct{ user, path string }
type transferToken struct {
	user  string
	token uint32
}

type Client struct {
	ctx            context.Context
	cancel         context.CancelFunc
	opts           Options
	hooks          Hooks
	listener       net.Listener
	wg             sync.WaitGroup
	mu             sync.Mutex
	server         *wire
	publicIP       netip.Addr
	shareStats     *shareStatsRequest
	status         Status
	peers          map[string]*peer
	addresses      map[string]chan address
	indirect       map[uint32]chan net.Conn
	browses        map[string]chan browseResult
	folderBrowses  map[uint32]chan browseResult
	downloads      map[source]*download
	incoming       map[transferToken]*download
	uploadReplies  map[transferToken]chan bool
	uploadQueue    []*uploadTransfer
	activeUploads  map[upload]*uploadTransfer
	nextUpload     uint64
	uploadSlots    int
	uploadsAllowed bool
	uploadRate     Bandwidth
	parentRunning  bool
	excluded       []string
	folders, files uint32
	shareRevision  uint64
	publicationMu  sync.Mutex
	socketMu       sync.Mutex
	sockets        int
	maxConnections int
	connectMu      sync.Mutex
	started        bool
	accepting      bool
	acceptDone     chan struct{}
	sessionCancel  context.CancelFunc
	sessionWG      sync.WaitGroup
}

type wire struct {
	net.Conn
	write sync.Mutex
}

func (w *wire) send(short bool, code uint32, b []byte) error {
	w.write.Lock()
	defer w.write.Unlock()
	if err := w.SetWriteDeadline(time.Now().Add(4 * time.Second)); err != nil {
		return err
	}
	err := protocol.Write(w.Conn, short, code, b)
	if err != nil {
		w.Close()
	}
	return err
}

func New(ctx context.Context, o Options, h Hooks) (*Client, error) {
	if o.Port < 0 || o.Port > 65535 || len(o.Username) > 64 || len(o.Password) > 4096 {
		return nil, errors.New("invalid Soulseek listener or credential configuration")
	}
	ctx, cancel := context.WithCancel(ctx)
	c := &Client{
		ctx: ctx, cancel: cancel, opts: o, hooks: h,
		status: Status{State: "not_configured", Username: o.Username, Listener: "disabled"},
		peers:  make(map[string]*peer), addresses: make(map[string]chan address),
		indirect: make(map[uint32]chan net.Conn), browses: make(map[string]chan browseResult),
		folderBrowses: make(map[uint32]chan browseResult),
		downloads:     make(map[source]*download), incoming: make(map[transferToken]*download),
		uploadReplies: make(map[transferToken]chan bool), activeUploads: make(map[upload]*uploadTransfer),
		uploadSlots: o.UploadSlots, uploadsAllowed: true, maxConnections: 64,
	}
	if o.Username != "" && o.Password != "" {
		c.listen()
	}
	return c, nil
}
func (c *Client) listen() {
	if c.listener != nil {
		return
	}
	l, err := net.Listen("tcp4", fmt.Sprintf("0.0.0.0:%d", c.opts.Port))
	if err != nil {
		c.mu.Lock()
		c.status.State, c.status.Listener, c.status.Port = "connecting", "failed", 0
		c.mu.Unlock()
		return
	}
	c.listener = l
	c.mu.Lock()
	c.status.Port = l.Addr().(*net.TCPAddr).Port
	c.status.Listener = "listening"
	if c.status.State == "not_configured" {
		c.status.State = "connecting"
	}
	c.mu.Unlock()
}
func (c *Client) startAccept() {
	if c.listener == nil || c.accepting {
		return
	}
	done := make(chan struct{})
	c.accepting, c.acceptDone = true, done
	c.launch(func() {
		defer close(done)
		c.accept()
	})
}
func (c *Client) startSession() {
	c.mu.Lock()
	user, pass := c.opts.Username, c.opts.Password
	c.mu.Unlock()
	if user == "" || pass == "" {
		c.state("not_configured", nil)
		return
	}
	c.listen()
	c.startAccept()
	ctx, cancel := context.WithCancel(c.ctx)
	c.sessionCancel = cancel
	c.sessionWG.Add(1)
	go func() {
		defer c.sessionWG.Done()
		c.run(ctx)
	}()
}
func (c *Client) stopSession() {
	if c.sessionCancel != nil {
		c.sessionCancel()
		c.sessionCancel = nil
	}
	c.mu.Lock()
	server := c.server
	c.server = nil
	c.status.LastShareSearch = nil
	peers := make([]*peer, 0, len(c.peers))
	for _, p := range c.peers {
		peers = append(peers, p)
	}
	c.mu.Unlock()
	if server != nil {
		server.Close()
	}
	for _, p := range peers {
		p.Close()
	}
	c.sessionWG.Wait()
}
func (c *Client) closeListener() {
	if c.listener != nil {
		_ = c.listener.Close()
		c.listener = nil
	}
	done := c.acceptDone
	c.accepting, c.acceptDone = false, nil
	if done != nil {
		<-done
	}
	c.mu.Lock()
	c.status.Port, c.status.Listener = 0, "disabled"
	c.mu.Unlock()
}
func (c *Client) Start() {
	c.connectMu.Lock()
	defer c.connectMu.Unlock()
	if c.started {
		return
	}
	c.started = true
	c.startSession()
}
func (c *Client) Connect(username, password string) error {
	username = strings.TrimSpace(username)
	if username == "" || password == "" || len(username) > 64 || len(password) > 4096 {
		return errors.New("invalid Soulseek listener or credential configuration")
	}
	c.connectMu.Lock()
	defer c.connectMu.Unlock()
	if c.ctx.Err() != nil {
		return ErrOffline
	}
	c.stopSession()
	c.closeListener()
	c.mu.Lock()
	c.opts.Username, c.opts.Password = username, password
	c.status.Username = username
	c.mu.Unlock()
	if c.started {
		c.startSession()
	} else {
		c.listen()
	}
	return nil
}
func (c *Client) Disconnect() {
	c.connectMu.Lock()
	defer c.connectMu.Unlock()
	c.stopSession()
	c.closeListener()
	c.mu.Lock()
	c.opts.Username, c.opts.Password = "", ""
	c.status.Username = ""
	c.mu.Unlock()
	c.state("not_configured", nil)
}
func (c *Client) Close() {
	c.connectMu.Lock()
	c.cancel()
	c.stopSession()
	c.closeListener()
	c.connectMu.Unlock()
	c.wg.Wait()
}
func (c *Client) launch(fn func()) { c.wg.Add(1); go func() { defer c.wg.Done(); fn() }() }
func (c *Client) Status() Status   { c.mu.Lock(); defer c.mu.Unlock(); return c.status }
func (c *Client) changed() {
	if c.hooks.Changed != nil {
		c.hooks.Changed()
	}
}
func (c *Client) state(state string, s *wire) {
	c.mu.Lock()
	if c.server != s || s == nil {
		c.status.LastShareSearch = nil
	}
	c.status.State, c.server = state, s
	if s != nil {
		now := time.Now().UTC()
		c.status.LastSuccess = &now
	}
	c.mu.Unlock()
	c.changed()
}
func (c *Client) run(ctx context.Context) {
	delay := time.Second
	for ctx.Err() == nil {
		c.state("connecting", nil)
		state := c.session(ctx)
		if ctx.Err() != nil {
			return
		}
		c.state(state, nil)
		if state == "login_rejected" || state == "signed_in_elsewhere" {
			delay = time.Minute
		}
		if last := c.Status().LastSuccess; state == "offline" && last != nil && time.Since(*last) < 30*time.Second {
			delay = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, time.Minute)
	}
}
func dial(ctx context.Context, addr string) (net.Conn, error) {
	return (&net.Dialer{Timeout: 4 * time.Second, KeepAlive: 45 * time.Second}).DialContext(ctx, "tcp4", addr)
}
func (c *Client) session(ctx context.Context) string {
	c.mu.Lock()
	server, username, password := c.opts.Server, c.opts.Username, c.opts.Password
	c.mu.Unlock()
	conn, err := dial(ctx, server)
	if err != nil {
		return "offline"
	}
	defer conn.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	s := &wire{Conn: conn}
	var login protocol.Encoder
	login.String(username)
	login.String(password)
	login.U32(177)
	digest := md5.Sum([]byte(username + password))
	login.String(hex.EncodeToString(digest[:]))
	login.U32(1)
	if s.send(false, 1, login) != nil {
		return "offline"
	}
	s.SetReadDeadline(time.Now().Add(10 * time.Second))
	code, b, err := protocol.Read(s, false)
	if err != nil || code != 1 || len(b) == 0 {
		return "offline"
	}
	if b[0] != 1 {
		return "login_rejected"
	}
	// The login reply includes the IPv4 address seen by the Soulseek server.
	// Keep it internal so the port test can verify it is checking the same IP.
	d := protocol.Decode(b[1:])
	_ = d.String()
	publicIP := decodeIP(d.U32())
	if d.Err != nil {
		publicIP = netip.Addr{}
	}
	c.mu.Lock()
	c.publicIP = publicIP
	c.mu.Unlock()
	s.SetReadDeadline(time.Time{})
	var port protocol.Encoder
	port.U32(uint32(c.Status().Port))
	if c.listener != nil && s.send(false, 2, port) != nil {
		return "offline"
	}
	if s.send(false, 28, []byte{2, 0, 0, 0}) != nil {
		return "offline"
	}
	c.reportBranch(s, username, 0, true)
	c.state("connected", s)
	c.publicationMu.Lock()
	c.mu.Lock()
	folders, files := c.folders, c.files
	c.mu.Unlock()
	_ = publishShareCounts(s, folders, files)
	c.publicationMu.Unlock()
	for {
		code, b, err = protocol.Read(s, false)
		if err != nil {
			return "offline"
		}
		if code == 41 {
			return "signed_in_elsewhere"
		}
		c.serverMessage(ctx, s, code, b)
	}
}
func (c *Client) send(code uint32, b []byte) error {
	c.mu.Lock()
	s := c.server
	c.mu.Unlock()
	if s == nil || s.send(false, code, b) != nil {
		return ErrOffline
	}
	return nil
}
func (c *Client) Search(token uint32, query string) error {
	var b protocol.Encoder
	b.U32(token)
	b.String(query)
	return c.send(26, b)
}
func (c *Client) UserSearch(token uint32, user, query string) error {
	var b protocol.Encoder
	b.String(user)
	b.U32(token)
	b.String(query)
	return c.send(42, b)
}
func (c *Client) Publish(folders, files uint32) {
	c.publicationMu.Lock()
	defer c.publicationMu.Unlock()
	c.mu.Lock()
	c.shareRevision++
	c.status.LastShareSearch = nil
	c.folders, c.files = folders, files
	server := c.server
	c.mu.Unlock()
	if server != nil {
		_ = publishShareCounts(server, folders, files)
	}
}
func publishShareCounts(server *wire, folders, files uint32) error {
	var b protocol.Encoder
	b.U32(folders)
	b.U32(files)
	return server.send(false, 35, b)
}
func newToken() uint32 {
	for {
		var b [4]byte
		_, _ = rand.Read(b[:])
		if n := binary.LittleEndian.Uint32(b[:]); n != 0 {
			return n
		}
	}
}
func decodeAddress(d *protocol.Decoder) address {
	return address{decodeIP(d.U32()), d.U32()}
}
func decodeIP(ip uint32) netip.Addr {
	// Soulseek encodes IPv4 as a little-endian uint32, with the first octet
	// in the most significant byte of the integer.
	return netip.AddrFrom4([4]byte{byte(ip >> 24), byte(ip >> 16), byte(ip >> 8), byte(ip)})
}
func (c *Client) dialPeer(ctx context.Context, a address) (net.Conn, error) {
	ip := a.host
	safe := ip.IsGlobalUnicast() && !ip.IsPrivate() && ip.As4()[0] != 0 && ip.As4()[0] < 240 &&
		!netip.MustParsePrefix("100.64.0.0/10").Contains(ip) && !netip.MustParsePrefix("198.18.0.0/15").Contains(ip)
	if c.opts.AllowPrivate && (ip.IsPrivate() || ip.IsLoopback()) {
		safe = true
	}
	if !safe || a.port == 0 || a.port > 65535 {
		return nil, errors.New("peer has no usable address")
	}
	return dial(ctx, netip.AddrPortFrom(ip, uint16(a.port)).String())
}
