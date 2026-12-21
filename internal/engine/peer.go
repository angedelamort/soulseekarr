package engine

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"time"

	"soulseekarr/internal/protocol"
)

type peer struct {
	*wire
	name string
	done chan struct{}
}
type limitedConn struct {
	net.Conn
	release func()
	once    sync.Once
}

func (w *limitedConn) Close() error { err := w.Conn.Close(); w.once.Do(w.release); return err }
func (c *Client) limit() bool {
	c.socketMu.Lock()
	defer c.socketMu.Unlock()
	if c.sockets >= c.maxConnections {
		return false
	}
	c.sockets++
	return true
}
func (c *Client) releaseSocket() {
	c.socketMu.Lock()
	c.sockets--
	c.socketMu.Unlock()
}
func (c *Client) wrap(conn net.Conn) net.Conn {
	return &limitedConn{Conn: conn, release: c.releaseSocket}
}

func (c *Client) accept() {
	for {
		conn, err := c.listener.Accept()
		if err != nil {
			return
		}
		if !c.limit() {
			conn.Close()
			continue
		}
		conn = c.wrap(conn)
		c.launch(func() { c.initInbound(conn) })
	}
}
func (c *Client) initInbound(conn net.Conn) {
	passed := false
	defer func() {
		if !passed {
			conn.Close()
		}
	}()
	stop := context.AfterFunc(c.ctx, func() { conn.Close() })
	defer stop()
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	code, b, err := protocol.Read(conn, true)
	if err != nil {
		return
	}
	d := protocol.Decode(b)
	switch code {
	case 0:
		t := d.U32()
		if d.Err != nil {
			return
		}
		c.mu.Lock()
		if ch := c.indirect[t]; ch != nil {
			select {
			case ch <- conn:
				passed = true
			default:
			}
		}
		c.mu.Unlock()
	case 1:
		user, kind := d.String(), d.String()
		if d.Err != nil || user == "" || len(user) > 64 {
			return
		}
		switch kind {
		case "P":
			passed = true
			c.adopt(user, conn)
		case "F":
			passed = c.receiveFile(user, conn)
		}
	}
}

func (c *Client) adopt(user string, conn net.Conn) *peer {
	p := &peer{wire: &wire{Conn: conn}, name: user, done: make(chan struct{})}
	c.mu.Lock()
	if prev := c.peers[user]; prev != nil {
		c.mu.Unlock()
		conn.Close()
		return prev
	}
	c.peers[user] = p
	c.mu.Unlock()
	c.launch(func() {
		stop := context.AfterFunc(c.ctx, func() { p.Close() })
		defer stop()
		defer func() {
			p.Close()
			c.mu.Lock()
			if c.peers[user] == p {
				delete(c.peers, user)
			}
			close(p.done)
			c.mu.Unlock()
		}()
		for {
			p.SetReadDeadline(time.Now().Add(3 * time.Minute))
			code, b, err := protocol.Read(p, false)
			if err != nil {
				return
			}
			c.peerMessage(p, code, b)
		}
	})
	return p
}
func (c *Client) openPeer(ctx context.Context, user, kind string) (net.Conn, error) {
	if !c.limit() {
		return nil, ErrBusy
	}
	defer c.releaseSocket()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	addr := make(chan address, 1)
	in := make(chan net.Conn, 1)
	t := newToken()
	c.mu.Lock()
	if c.addresses[user] != nil {
		c.mu.Unlock()
		return nil, ErrBusy
	}
	c.addresses[user], c.indirect[t] = addr, in
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.addresses, user)
		delete(c.indirect, t)
		select {
		case conn := <-in:
			conn.Close()
		default:
		}
		c.mu.Unlock()
	}()
	var name protocol.Encoder
	name.String(user)
	if err := c.send(3, name); err != nil {
		return nil, err
	}
	setup := func(a address) (net.Conn, error) {
		if !c.limit() {
			return nil, ErrBusy
		}
		conn, err := c.dialPeer(ctx, a)
		if err != nil {
			c.releaseSocket()
			return nil, err
		}
		w := &wire{Conn: c.wrap(conn)}
		var b protocol.Encoder
		b.String(c.opts.Username)
		b.String(kind)
		b.U32(0)
		if err := w.send(true, 1, b); err != nil {
			w.Close()
			return nil, err
		}
		return w.Conn, nil
	}
	select {
	case a := <-addr:
		if conn, err := setup(a); err == nil {
			return conn, nil
		}
	case <-time.After(600 * time.Millisecond):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	var request protocol.Encoder
	request.U32(t)
	request.String(user)
	request.String(kind)
	if err := c.send(18, request); err != nil {
		return nil, err
	}
	for {
		select {
		case conn := <-in:
			return conn, nil
		case a := <-addr:
			if conn, err := setup(a); err == nil {
				return conn, nil
			}
		case <-ctx.Done():
			return nil, errors.New("peer connection timed out")
		}
	}
}
func (c *Client) control(ctx context.Context, user string) (*peer, error) {
	if c.ctx.Err() != nil {
		return nil, ErrOffline
	}
	c.mu.Lock()
	p := c.peers[user]
	c.mu.Unlock()
	if p != nil {
		return p, nil
	}
	conn, err := c.openPeer(ctx, user, "P")
	if err != nil {
		return nil, err
	}
	return c.adopt(user, conn), nil
}
func (c *Client) backConnect(ctx context.Context, s *wire, user, kind string, a address, t uint32) {
	if kind == "P" {
		c.mu.Lock()
		p := c.peers[user]
		c.mu.Unlock()
		if p != nil {
			return
		}
	}
	if !c.limit() {
		return
	}
	c.launch(func() {
		conn, err := c.dialPeer(ctx, a)
		if err != nil {
			c.releaseSocket()
			var reply protocol.Encoder
			reply.U32(t)
			reply.String(user)
			_ = s.send(false, 1001, reply)
			return
		}
		w := &wire{Conn: c.wrap(conn)}
		var b protocol.Encoder
		b.U32(t)
		if w.send(true, 0, b) != nil {
			w.Close()
			return
		}
		if kind == "P" {
			c.adopt(user, w.Conn)
			return
		}
		if !c.receiveFile(user, w.Conn) {
			w.Close()
		}
	})
}

func (c *Client) serverMessage(ctx context.Context, s *wire, code uint32, b []byte) {
	d := protocol.Decode(b)
	switch code {
	case 3:
		user := d.String()
		a := decodeAddress(d)
		if d.Err != nil {
			return
		}
		c.mu.Lock()
		ch := c.addresses[user]
		c.mu.Unlock()
		if ch != nil {
			select {
			case ch <- a:
			default:
			}
		}
	case 18:
		user, kind := d.String(), d.String()
		a, t := decodeAddress(d), d.U32()
		if d.Err == nil && user != "" && len(user) <= 64 && (kind == "P" || kind == "F") {
			c.backConnect(ctx, s, user, kind, a, t)
		}
	case messageUser:
		c.receiveChat(s, d)
	case 26:
		user, t, q := d.String(), d.U32(), d.String()
		if d.Err == nil {
			c.answerSearch(user, t, q)
		}
	case 36:
		c.receiveShareStats(s, d)
	case 93:
		if len(b) > 0 && b[0] == 3 {
			c.distributedSearch(b[1:])
		}
	case 102:
		c.parents(ctx, s, d)
	case 160:
		var phrases []string
		for n := d.Count(1000); n > 0 && d.Err == nil; n-- {
			phrases = append(phrases, strings.ToLower(d.String()))
		}
		if d.Err == nil {
			c.mu.Lock()
			c.excluded = phrases
			c.mu.Unlock()
		}
	}
}

func (c *Client) peerMessage(p *peer, code uint32, b []byte) {
	d := protocol.Decode(b)
	switch code {
	case 4:
		c.sendShares(p, nil, 0, "")
	case 5:
		c.browseReply(p.name, b)
	case 37:
		c.folderBrowseReply(b)
	case 9:
		buf, err := protocol.Unzip(b)
		if err != nil {
			return
		}
		d = protocol.Decode(buf)
		user, t := d.String(), d.U32()
		if d.Err != nil || user != p.name {
			return
		}
		files := d.Files(protocol.MaxFiles)
		free, speed, queue := d.U8(), d.U32(), d.U32()
		if d.Err != nil || free > 1 || c.hooks.Result == nil {
			return
		}
		reply := Reply{Peer: user, Token: t, Free: free == 1, Speed: speed, Queue: queue, Files: make([]File, 0, len(files))}
		for _, f := range files {
			reply.Files = append(reply.Files, File(f))
		}
		c.hooks.Result(reply)
	case 36:
		t, path := d.U32(), d.String()
		if d.Err == nil {
			c.sendShares(p, &path, t, path)
		}
	case 40:
		c.transferRequest(p, d)
	case 41:
		t, allow := d.U32(), d.U8()
		if d.Err != nil {
			return
		}
		c.mu.Lock()
		ch := c.uploadReplies[transferToken{p.name, t}]
		c.mu.Unlock()
		if ch != nil {
			select {
			case ch <- allow == 1:
			default:
			}
		}
	case 43:
		path := d.String()
		if d.Err == nil {
			c.enqueueUpload(p, path, nil)
		}
	case 44:
		path, position := d.String(), d.U32()
		if d.Err == nil {
			c.mu.Lock()
			dl := c.downloads[source{p.name, path}]
			c.mu.Unlock()
			if dl != nil {
				select {
				case dl.position <- position:
				default:
				}
			}
		}
	case 46, 50:
		path := d.String()
		if d.Err != nil {
			return
		}
		var failure error = &DownloadError{message: "The peer reported that its upload failed."}
		if code == 50 {
			failure = peerDenial(d.String())
		}
		c.mu.Lock()
		dl := c.failedDownloadLocked(p.name, path)
		c.mu.Unlock()
		if dl != nil {
			dl.fail(failure)
		}
	case 51:
		c.queuePosition(p, d)
	}
}
