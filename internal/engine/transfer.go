package engine

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"slices"
	"strconv"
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
	if offset < 0 || offset > f.Size {
		return ErrChanged
	}
	key := source{user, f.Path}
	d := &download{size: f.Size, conns: make(chan net.Conn, 1), failed: make(chan error, 1), position: make(chan uint32, 1)}
	c.mu.Lock()
	if c.downloads[key] != nil {
		c.mu.Unlock()
		return ErrBusy
	}
	c.downloads[key] = d
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.downloads, key)
		delete(c.incoming, transferToken{user, d.token})
		select {
		case conn := <-d.conns:
			conn.Close()
		default:
		}
		c.mu.Unlock()
	}()
	p, err := c.control(ctx, user)
	if err != nil {
		return err
	}
	var b protocol.Encoder
	b.String(f.Path)
	if err := p.send(false, 43, b); err != nil {
		return err
	}
	state("remote_queued")
	timer := time.NewTimer(20 * time.Minute)
	defer timer.Stop()
	poll := time.NewTicker(time.Minute)
	defer poll.Stop()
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
				return err
			}
			state("transferring")
			_, err := io.CopyN(dst, idleReader{conn}, f.Size-offset)
			return err
		case <-poll.C:
			if peer, err := c.control(ctx, user); err == nil {
				_ = peer.send(false, 51, b)
			}
		case pos := <-d.position:
			state("remote_queued:" + strconv.FormatUint(uint64(pos), 10))
		case err := <-d.failed:
			return err
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return errors.New("peer queue timed out")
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
	if dl != nil && size == uint64(dl.size) && c.incoming[key] == nil {
		delete(c.incoming, transferToken{p.name, dl.token})
		dl.token, dl.ip = t, remoteIP(p)
		c.incoming[key] = dl
		reason = ""
	} else if dl != nil && size != uint64(dl.size) {
		reason = "File size changed"
		dl.fail(ErrChanged)
	}
	c.mu.Unlock()
	_ = sendTransferReply(p, t, reason)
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

func (c *Client) SetTransferPolicy(policy TransferPolicy) {
	c.socketMu.Lock()
	c.maxConnections = policy.MaxConnections
	c.socketMu.Unlock()
	c.uploadRate.SetKiBPerSecond(policy.MaxUploadKiB)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.uploadSlots, c.uploadsAllowed = policy.UploadSlots, policy.Allowed
	if !policy.Allowed || policy.UploadSlots == 0 {
		for _, stop := range c.activeUploads {
			stop()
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
	f, _, err := c.hooks.OpenShare(path)
	if err != nil {
		return "File not shared"
	}
	f.Close()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.uploadSlots == 0 {
		return "File not shared"
	}
	for _, u := range c.uploadQueue {
		if u.user == user && u.path == path {
			return ""
		}
	}
	if len(c.uploadQueue) >= 64 {
		return "Upload queue full"
	}
	c.uploadQueue = append(c.uploadQueue, upload{user, path})
	c.scheduleUploads()
	return ""
}
func (c *Client) scheduleUploads() {
	for c.ctx.Err() == nil && c.uploadsAllowed && c.status.Uploads < c.uploadSlots && len(c.uploadQueue) > 0 {
		i := slices.IndexFunc(c.uploadQueue, func(u upload) bool { return c.activeUploads[u] == nil })
		if i < 0 {
			return
		}
		u := c.uploadQueue[i]
		c.uploadQueue = slices.Delete(c.uploadQueue, i, i+1)
		ctx, cancel := context.WithCancel(c.ctx)
		c.activeUploads[u] = cancel
		c.status.Uploads++
		c.launch(func() {
			defer cancel()
			c.changed()
			c.sendUpload(ctx, u)
			c.mu.Lock()
			delete(c.activeUploads, u)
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
		if u.user == p.name && u.path == path {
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
func (c *Client) sendUpload(ctx context.Context, u upload) {
	if ctx.Err() != nil {
		return
	}
	f, size, err := c.hooks.OpenShare(u.path)
	if err != nil {
		return
	}
	defer f.Close()
	p, err := c.control(ctx, u.user)
	if err != nil {
		return
	}
	t := newToken()
	key := transferToken{u.user, t}
	reply := make(chan bool, 1)
	c.mu.Lock()
	c.uploadReplies[key] = reply
	c.mu.Unlock()
	defer func() { c.mu.Lock(); delete(c.uploadReplies, key); c.mu.Unlock() }()
	var b protocol.Encoder
	b.U32(1)
	b.U32(t)
	b.String(u.path)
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
	conn, err := c.openPeer(ctx, u.user, "F")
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
	if _, err = io.CopyN(c.uploadRate.Writer(ctx, idleWriter{conn}), f, size-int64(offset)); err != nil {
		return
	}
	conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	_, _ = conn.Read(h[:1])
}
