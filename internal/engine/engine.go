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
	State       string     `json:"state"`
	Username    string     `json:"username,omitempty"`
	Port        int        `json:"port,omitempty"`
	Listener    string     `json:"listener"`
	LastSuccess *time.Time `json:"last_success_at,omitempty"`
	Distributed bool       `json:"distributed"`
	Uploads     int        `json:"uploads"`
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
	status         Status
	peers          map[string]*peer
	addresses      map[string]chan address
	indirect       map[uint32]chan net.Conn
	browses        map[string]chan browseResult
	folderBrowses  map[uint32]chan browseResult
	downloads      map[source]*download
	incoming       map[transferToken]*download
	uploadReplies  map[transferToken]chan bool
	uploadQueue    []upload
	activeUploads  map[upload]context.CancelFunc
	uploadSlots    int
	uploadsAllowed bool
	uploadRate     Bandwidth
	parentRunning  bool
	excluded       []string
	folders, files uint32
	socketMu       sync.Mutex
	sockets        int
	maxConnections int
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
		uploadReplies: make(map[transferToken]chan bool), activeUploads: make(map[upload]context.CancelFunc),
		uploadSlots: o.UploadSlots, uploadsAllowed: true, maxConnections: 64,
	}
	if o.Username == "" || o.Password == "" {
		return c, nil
	}
	l, err := net.Listen("tcp4", fmt.Sprintf("0.0.0.0:%d", o.Port))
	if err != nil {
		c.status.State, c.status.Listener = "connecting", "failed"
		return c, nil
	}
	c.listener = l
	c.status.Port = l.Addr().(*net.TCPAddr).Port
	c.status.State = "connecting"
	c.status.Listener = "listening"
	return c, nil
}
func (c *Client) Start() {
	if c.listener != nil {
		c.launch(c.accept)
	}
	if c.opts.Username != "" && c.opts.Password != "" {
		c.launch(c.run)
	}
}
func (c *Client) Close() {
	c.cancel()
	if c.listener != nil {
		c.listener.Close()
	}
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
	c.status.State, c.server = state, s
	if s != nil {
		now := time.Now().UTC()
		c.status.LastSuccess = &now
	}
	c.mu.Unlock()
	c.changed()
}
func (c *Client) run() {
	delay := time.Second
	for c.ctx.Err() == nil {
		c.state("connecting", nil)
		state := c.session()
		c.state(state, nil)
		if state == "login_rejected" || state == "signed_in_elsewhere" {
			delay = time.Minute
		}
		if last := c.Status().LastSuccess; state == "offline" && last != nil && time.Since(*last) < 30*time.Second {
			delay = time.Second
		}
		select {
		case <-c.ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, time.Minute)
	}
}
func dial(ctx context.Context, addr string) (net.Conn, error) {
	return (&net.Dialer{Timeout: 4 * time.Second, KeepAlive: 45 * time.Second}).DialContext(ctx, "tcp4", addr)
}
func (c *Client) session() string {
	conn, err := dial(c.ctx, c.opts.Server)
	if err != nil {
		return "offline"
	}
	defer conn.Close()
	ctx, cancel := context.WithCancel(c.ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	s := &wire{Conn: conn}
	var login protocol.Encoder
	login.String(c.opts.Username)
	login.String(c.opts.Password)
	login.U32(177)
	digest := md5.Sum([]byte(c.opts.Username + c.opts.Password))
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
	s.SetReadDeadline(time.Time{})
	var port protocol.Encoder
	port.U32(uint32(c.Status().Port))
	if c.listener != nil && s.send(false, 2, port) != nil {
		return "offline"
	}
	if s.send(false, 28, []byte{2, 0, 0, 0}) != nil {
		return "offline"
	}
	c.reportBranch(s, c.opts.Username, 0, true)
	c.state("connected", s)
	c.mu.Lock()
	folders, files := c.folders, c.files
	c.mu.Unlock()
	c.Publish(folders, files)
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
func (c *Client) Publish(folders, files uint32) {
	c.mu.Lock()
	c.folders, c.files = folders, files
	c.mu.Unlock()
	var b protocol.Encoder
	b.U32(folders)
	b.U32(files)
	_ = c.send(35, b)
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
	ip := d.U32()
	return address{netip.AddrFrom4([4]byte{byte(ip), byte(ip >> 8), byte(ip >> 16), byte(ip >> 24)}), d.U32()}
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
