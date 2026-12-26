package engine

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"soulseekarr/internal/protocol"
)

type download struct {
	size     int64
	token    uint32
	ip       string
	conns    chan net.Conn
	failed   chan error
	position chan uint32
	offered  chan struct{}
}

// DownloadError describes a transfer failure without exposing peer addresses or
// raw network errors to the transfer history and diagnostics API.
type DownloadError struct {
	message string
	cause   error
}

func (e *DownloadError) Error() string { return e.message }
func (e *DownloadError) Unwrap() error { return e.cause }

type downloadTimeouts struct {
	queue, file, poll time.Duration
}

func (d *download) fail(err error) {
	select {
	case d.failed <- err:
	default:
	}
}
func remoteIP(conn net.Conn) string {
	host, _, _ := net.SplitHostPort(conn.RemoteAddr().String())
	return host
}

func (c *Client) Download(ctx context.Context, user string, f File, offset int64, dst io.Writer, state func(string)) error {
	return c.downloadFile(ctx, user, f, offset, dst, state, downloadTimeouts{queue: 20 * time.Minute, file: time.Minute, poll: time.Minute})
}

func (c *Client) downloadFile(ctx context.Context, user string, f File, offset int64, dst io.Writer, state func(string), limits downloadTimeouts) error {
	if offset < 0 || offset > f.Size {
		return ErrChanged
	}
	key := source{user, f.Path}
	d := &download{size: f.Size, conns: make(chan net.Conn, 1), failed: make(chan error, 1), position: make(chan uint32, 1), offered: make(chan struct{}, 1)}
	c.mu.Lock()
	if c.downloads[key] != nil {
		c.mu.Unlock()
		return &DownloadError{"A download of this file is already in progress.", ErrBusy}
	}
	c.downloads[key] = d
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.downloads, key)
		if token := (transferToken{user, d.token}); c.incoming[token] == d {
			delete(c.incoming, token)
		}
		select {
		case conn := <-d.conns:
			conn.Close()
		default:
		}
		c.mu.Unlock()
	}()
	p, err := c.control(ctx, user)
	if err != nil {
		message := "Could not open a connection to the peer to request the file."
		if errors.Is(err, ErrOffline) {
			message = "Soulseek disconnected before the file could be requested."
		} else if errors.Is(err, ErrBusy) {
			message = "Soulseekarr reached its connection limit or is already connecting to this peer."
		}
		return &DownloadError{message, err}
	}
	var b protocol.Encoder
	b.String(f.Path)
	if err := p.send(false, 43, b); err != nil {
		return &DownloadError{"The peer connection closed while requesting the file.", err}
	}
	state("remote_queued")
	timer := time.NewTimer(limits.queue)
	defer timer.Stop()
	poll := time.NewTicker(limits.poll)
	defer poll.Stop()
	fileOffered := false
	var lastPosition uint32
	for {
		select {
		case conn := <-d.conns:
			defer conn.Close()
			stop := context.AfterFunc(ctx, func() { conn.Close() })
			defer stop()
			var offsetMessage protocol.Encoder
			offsetMessage.U64(uint64(offset))
			conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := protocol.WriteAll(conn, offsetMessage); err != nil {
				return &DownloadError{"The peer closed the file connection before accepting the resume offset.", err}
			}
			state("transferring")
			if _, err := io.CopyN(dst, idleReader{conn}, f.Size-offset); err != nil {
				var networkError net.Error
				if errors.As(err, &networkError) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
					select {
					case failure := <-d.failed:
						return failure
					default:
					}
					if networkError != nil && networkError.Timeout() {
						return &DownloadError{"The file connection stopped receiving data for 30 seconds.", err}
					}
				}
				return &DownloadError{"The file transfer was interrupted before all bytes were received.", err}
			}
			return nil
		case <-poll.C:
			if fileOffered {
				continue
			}
			if peer, err := c.control(ctx, user); err == nil {
				_ = peer.send(false, 51, b)
			} else if errors.Is(err, ErrOffline) {
				return &DownloadError{"Soulseek disconnected while waiting in the peer's queue.", err}
			}
		case pos := <-d.position:
			if !fileOffered {
				state("remote_queued:" + strconv.FormatUint(uint64(pos), 10))
				if pos > 0 {
					// A confirmed queue position is a response, even if the queue is long.
					lastPosition = pos
					timer.Reset(limits.queue)
				}
			}
		case <-d.offered:
			fileOffered = true
			state("file_connecting")
			timer.Reset(limits.file)
		case err := <-d.failed:
			return err
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			if fileOffered {
				return &DownloadError{"The peer accepted the file request but did not establish a file connection.", context.DeadlineExceeded}
			}
			if lastPosition > 0 {
				return &DownloadError{fmt.Sprintf("The peer stopped responding to queue checks (last position %d).", lastPosition), context.DeadlineExceeded}
			}
			return &DownloadError{"The peer did not confirm a queue position or start the file transfer.", context.DeadlineExceeded}
		}
	}
}

type idleReader struct{ net.Conn }

func (r idleReader) Read(b []byte) (int, error) {
	r.SetReadDeadline(time.Now().Add(30 * time.Second))
	return r.Conn.Read(b)
}

type idleWriter struct{ net.Conn }

func (w idleWriter) Write(b []byte) (int, error) {
	w.SetWriteDeadline(time.Now().Add(30 * time.Second))
	return w.Conn.Write(b)
}

func (c *Client) transferRequest(p *peer, d *protocol.Decoder) {
	direction, t, path := d.U32(), d.U32(), d.String()
	if d.Err != nil {
		return
	}
	if direction == 0 {
		c.enqueueUpload(p, path, &t)
		return
	}
	if direction != 1 {
		return
	}
	size := d.U64()
	if d.Err != nil {
		return
	}
	key := transferToken{p.name, t}
	c.mu.Lock()
	dl := c.downloads[source{p.name, path}]
	reason := "Cancelled"
	if dl != nil && size == uint64(dl.size) && (c.incoming[key] == nil || c.incoming[key] == dl) {
		if previous := (transferToken{p.name, dl.token}); c.incoming[previous] == dl {
			delete(c.incoming, previous)
		}
		dl.token, dl.ip = t, remoteIP(p)
		c.incoming[key] = dl
		reason = ""
	} else if dl != nil && size != uint64(dl.size) {
		reason = "File size changed"
		dl.fail(ErrChanged)
	}
	c.mu.Unlock()
	if err := sendTransferReply(p, t, reason); reason == "" {
		if err != nil {
			dl.fail(&DownloadError{"The peer connection closed while accepting its file transfer offer.", err})
			return
		}
		select {
		case dl.offered <- struct{}{}:
		default:
		}
	}
}

// A few peers send their physical file path in a failure message instead of the
// advertised share alias. Match only an unambiguous directory/file suffix from
// the same peer, and never use this fallback to accept file data.
func (c *Client) failedDownloadLocked(user, path string) *download {
	if d := c.downloads[source{user, path}]; d != nil {
		return d
	}
	remote := strings.ReplaceAll(path, "/", "\\")
	absolute := strings.HasPrefix(remote, "\\") || (len(remote) >= 3 && remote[1] == ':' && remote[2] == '\\')
	var match *download
	for key, d := range c.downloads {
		if key.user != user {
			continue
		}
		requested := strings.ReplaceAll(key.path, "/", "\\")
		if requested != remote {
			root, suffix, ok := strings.Cut(requested, "\\")
			if !ok || !strings.Contains(suffix, "\\") || (!absolute && !strings.HasPrefix(root, "@@")) {
				continue
			}
			if !strings.HasSuffix(remote, "\\"+suffix) {
				continue
			}
		}
		if match != nil {
			return nil
		}
		match = d
	}
	return match
}

func peerDenial(reason string) error {
	message := "The peer denied this file without a recognized reason."
	reason = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(reason)), ".")
	if strings.HasPrefix(reason, "banned (") {
		reason = "banned"
	}
	switch reason {
	case "banned":
		message = "The peer reports that you are banned from their uploads."
	case "file not shared":
		message = "The peer replied “File not shared.” The file may be unavailable or access restricted."
	case "file read error", "remote file error":
		message = "The peer could not read the file on their storage."
	case "too many files":
		message = "The peer rejected the file because their upload queue file-count limit was reached."
	case "too many megabytes":
		message = "The peer rejected the file because their upload queue size limit was reached."
	case "pending shutdown":
		message = "The peer is shutting down and declined the file request."
	case "cancelled", "canceled":
		message = "The peer canceled the file request."
	case "disallowed extension":
		message = "The peer does not allow downloads of this file type."
	case "queued":
		message = "The peer declined the file request with a queued response."
	case "complete":
		message = "The peer reported that the requested upload is already complete."
	}
	return &DownloadError{message, ErrDenied}
}
func sendTransferReply(p *peer, t uint32, reason string) error {
	var b protocol.Encoder
	b.U32(t)
	if reason == "" {
		b.U8(1)
	} else {
		b.U8(0)
		b.String(reason)
	}
	return p.send(false, 41, b)
}
func (c *Client) receiveFile(user string, conn net.Conn) bool {
	conn.SetReadDeadline(time.Now().Add(8 * time.Second))
	var b [4]byte
	if _, err := io.ReadFull(conn, b[:]); err != nil {
		return false
	}
	key := transferToken{user, binary.LittleEndian.Uint32(b[:])}
	c.mu.Lock()
	defer c.mu.Unlock()
	d := c.incoming[key]
	if d == nil || d.ip != remoteIP(conn) {
		return false
	}
	select {
	case d.conns <- conn:
		delete(c.incoming, key)
		return true
	default:
		return false
	}
}

type upload struct{ user, path string }

type UploadTransfer struct {
	ID            string    `json:"id"`
	Peer          string    `json:"peer"`
	Path          string    `json:"path"`
	Size          int64     `json:"size"`
	Bytes         int64     `json:"uploaded_bytes"`
	Rate          int64     `json:"bytes_per_second"`
	Status        string    `json:"status"`
	Created       time.Time `json:"created_at"`
	Updated       time.Time `json:"updated_at"`
	QueuePosition int       `json:"queue_position,omitempty"`
}

type uploadTransfer struct {
	key       upload
	info      UploadTransfer
	cancel    context.CancelFunc
	rateAt    time.Time
	rateBytes int64
}

// Uploads returns a snapshot of the outgoing work, including the local queue.
func (c *Client) Uploads() []UploadTransfer {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]UploadTransfer, 0, len(c.activeUploads)+len(c.uploadQueue))
	for _, u := range c.activeUploads {
		v := u.info
		if time.Since(v.Updated) > 2*time.Second {
			v.Rate = 0
		}
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b UploadTransfer) int { return b.Created.Compare(a.Created) })
	for i, u := range c.uploadQueue {
		v := u.info
		v.QueuePosition = i + 1
		out = append(out, v)
	}
	return out
}

func (c *Client) SetTransferPolicy(policy TransferPolicy) {
	c.socketMu.Lock()
	c.maxConnections = policy.MaxConnections
	c.socketMu.Unlock()
	c.uploadRate.SetKiBPerSecond(policy.MaxUploadKiB)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.uploadSlots, c.uploadsAllowed = policy.UploadSlots, policy.Allowed
	if !policy.Allowed || policy.UploadSlots == 0 {
		for _, u := range c.activeUploads {
			u.cancel()
		}
	}
	c.scheduleUploads()
}

func (c *Client) enqueueUpload(p *peer, path string, legacy *uint32) {
	reason := c.addUpload(p.name, path)
	if legacy != nil {
		if reason == "" {
			reason = "Queued"
		}
		_ = sendTransferReply(p, *legacy, reason)
	} else if reason != "" {
		var b protocol.Encoder
		b.String(path)
		b.String(reason)
		_ = p.send(false, 50, b)
	}
}
func (c *Client) addUpload(user, path string) string {
	if c.hooks.OpenShare == nil {
		return "File not shared"
	}
	f, size, err := c.hooks.OpenShare(path)
	if err != nil {
		return "File not shared"
	}
	f.Close()
	c.mu.Lock()
	added := false
	defer func() {
		c.mu.Unlock()
		if added {
			c.changed()
		}
	}()
	if c.uploadSlots == 0 {
		return "File not shared"
	}
	for _, u := range c.uploadQueue {
		if u.key.user == user && u.key.path == path {
			return ""
		}
	}
	if len(c.uploadQueue) >= 64 {
		return "Upload queue full"
	}
	c.nextUpload++
	now := time.Now().UTC()
	c.uploadQueue = append(c.uploadQueue, &uploadTransfer{key: upload{user, path}, info: UploadTransfer{
		ID: "upload-" + strconv.FormatUint(c.nextUpload, 10), Peer: user, Path: path, Size: size,
		Status: "queued", Created: now, Updated: now,
	}})
	added = true
	c.scheduleUploads()
	return ""
}
func (c *Client) scheduleUploads() {
	for c.ctx.Err() == nil && c.uploadsAllowed && c.status.Uploads < c.uploadSlots && len(c.uploadQueue) > 0 {
		i := slices.IndexFunc(c.uploadQueue, func(u *uploadTransfer) bool { return c.activeUploads[u.key] == nil })
		if i < 0 {
			return
		}
		u := c.uploadQueue[i]
		c.uploadQueue = slices.Delete(c.uploadQueue, i, i+1)
		ctx, cancel := context.WithCancel(c.ctx)
		u.cancel = cancel
		u.info.Status, u.info.Updated = "negotiating", time.Now().UTC()
		c.activeUploads[u.key] = u
		c.status.Uploads++
		c.launch(func() {
			defer cancel()
			c.changed()
			c.sendUpload(ctx, u)
			c.mu.Lock()
			delete(c.activeUploads, u.key)
			c.status.Uploads--
			c.scheduleUploads()
			c.mu.Unlock()
			c.changed()
		})
	}
}
func (c *Client) queuePosition(p *peer, d *protocol.Decoder) {
	path := d.String()
	if d.Err != nil {
		return
	}
	c.mu.Lock()
	var pos uint32
	for i, u := range c.uploadQueue {
		if u.key.user == p.name && u.key.path == path {
			pos = uint32(i + 1)
			break
		}
	}
	c.mu.Unlock()
	if pos > 0 {
		var b protocol.Encoder
		b.String(path)
		b.U32(pos)
		_ = p.send(false, 44, b)
	}
}
func (c *Client) sendUpload(ctx context.Context, u *uploadTransfer) {
	if ctx.Err() != nil {
		return
	}
	f, size, err := c.hooks.OpenShare(u.key.path)
	if err != nil {
		return
	}
	defer f.Close()
	c.mu.Lock()
	u.info.Size = size
	c.mu.Unlock()
	p, err := c.control(ctx, u.key.user)
	if err != nil {
		return
	}
	t := newToken()
	key := transferToken{u.key.user, t}
	reply := make(chan bool, 1)
	c.mu.Lock()
	c.uploadReplies[key] = reply
	c.mu.Unlock()
	defer func() { c.mu.Lock(); delete(c.uploadReplies, key); c.mu.Unlock() }()
	var b protocol.Encoder
	b.U32(1)
	b.U32(t)
	b.String(u.key.path)
	b.U64(uint64(size))
	if p.send(false, 40, b) != nil {
		return
	}
	select {
	case ok := <-reply:
		if !ok {
			return
		}
	case <-ctx.Done():
		return
	case <-time.After(15 * time.Second):
		return
	}
	conn, err := c.openPeer(ctx, u.key.user, "F")
	if err != nil {
		return
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	var h [8]byte
	binary.LittleEndian.PutUint32(h[:4], t)
	if protocol.WriteAll(conn, h[:4]) != nil {
		return
	}
	if _, err = io.ReadFull(conn, h[:]); err != nil {
		return
	}
	offset := binary.LittleEndian.Uint64(h[:])
	if offset > uint64(size) {
		return
	}
	if _, err = f.Seek(int64(offset), io.SeekStart); err != nil {
		return
	}
	c.mu.Lock()
	u.info.Status, u.info.Bytes, u.info.Updated = "transferring", int64(offset), time.Now().UTC()
	u.rateAt, u.rateBytes = u.info.Updated, int64(offset)
	c.mu.Unlock()
	c.changed()
	w := uploadWriter{Writer: idleWriter{conn}, progress: func(n int) { c.uploadProgress(u, n) }}
	if _, err = io.CopyN(c.uploadRate.Writer(ctx, w), f, size-int64(offset)); err != nil {
		return
	}
	c.mu.Lock()
	u.info.Status, u.info.Rate, u.info.Updated = "verifying", 0, time.Now().UTC()
	c.mu.Unlock()
	c.changed()
	conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	_, _ = conn.Read(h[:1])
}

type uploadWriter struct {
	io.Writer
	progress func(int)
}

func (w uploadWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if n > 0 {
		w.progress(n)
	}
	return n, err
}

func (c *Client) uploadProgress(u *uploadTransfer, n int) {
	c.mu.Lock()
	now := time.Now().UTC()
	u.info.Bytes += int64(n)
	u.info.Updated = now
	elapsed := now.Sub(u.rateAt)
	updated := elapsed >= 500*time.Millisecond
	if updated {
		u.info.Rate = int64(float64(u.info.Bytes-u.rateBytes) / elapsed.Seconds())
		u.rateAt, u.rateBytes = now, u.info.Bytes
	}
	c.mu.Unlock()
	if updated {
		c.changed()
	}
}
