package engine

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"soulseekarr/internal/protocol"
)

var (
	ErrBrowseUnreachable  = errors.New("could not connect to the peer")
	ErrBrowseDisconnected = errors.New("peer disconnected during browse")
	ErrBrowseUnreadable   = errors.New("unreadable peer share list")
	ErrBrowsePartial      = errors.New("peer share list exceeds the file limit")
)

type browseResult struct {
	files []File
	err   error
}

func (c *Client) Browse(ctx context.Context, user string) ([]File, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	ch := make(chan browseResult, 1)
	c.mu.Lock()
	if c.browses[user] != nil || len(c.browses) >= 8 {
		c.mu.Unlock()
		return nil, ErrBusy
	}
	c.browses[user] = ch
	c.mu.Unlock()
	defer func() { c.mu.Lock(); delete(c.browses, user); c.mu.Unlock() }()
	for range 2 {
		p, err := c.control(ctx, user)
		if err != nil {
			if errors.Is(err, ErrOffline) || errors.Is(err, ErrBusy) {
				return nil, err
			}
			return nil, ErrBrowseUnreachable
		}
		if err := p.send(false, 4, nil); err != nil {
			p.Close()
		}
		select {
		case result := <-ch:
			return result.files, result.err
		case <-p.done:
			// A peer may close its search connection just as we request its shares.
			select {
			case result := <-ch:
				return result.files, result.err
			default:
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return nil, ErrBrowseDisconnected
}

func (c *Client) BrowseFolder(ctx context.Context, user, folder string) ([]File, error) {
	folder = strings.ReplaceAll(strings.TrimSpace(folder), "/", "\\")
	if user == "" || folder == "" || len(folder) > 512 || strings.Contains(folder, "..") || strings.ContainsAny(folder, "\x00\r\n") {
		return nil, ErrBrowseUnreadable
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	token := newToken()
	ch := make(chan browseResult, 1)
	c.mu.Lock()
	if len(c.folderBrowses) >= 8 {
		c.mu.Unlock()
		return nil, ErrBusy
	}
	c.folderBrowses[token] = ch
	c.mu.Unlock()
	defer func() { c.mu.Lock(); delete(c.folderBrowses, token); c.mu.Unlock() }()
	for range 2 {
		p, err := c.control(ctx, user)
		if err != nil {
			if errors.Is(err, ErrOffline) || errors.Is(err, ErrBusy) {
				return nil, err
			}
			return nil, ErrBrowseUnreachable
		}
		var req protocol.Encoder
		req.U32(token)
		req.String(folder)
		if err := p.send(false, 36, req); err != nil {
			p.Close()
		}
		select {
		case result := <-ch:
			return alignFolderFiles(folder, result.files), result.err
		case <-p.done:
			select {
			case result := <-ch:
				return alignFolderFiles(folder, result.files), result.err
			default:
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return nil, ErrBrowseDisconnected
}

func (c *Client) browseReply(user string, b []byte) {
	c.mu.Lock()
	ch := c.browses[user]
	c.mu.Unlock()
	if ch == nil {
		return
	}
	files, err := decodeShareList(b)
	select {
	case ch <- browseResult{files, err}:
	default:
	}
}

func (c *Client) folderBrowseReply(b []byte) {
	files, token, err := decodeFolderContents(b)
	c.mu.Lock()
	ch := c.folderBrowses[token]
	c.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- browseResult{files, err}:
	default:
	}
}

func alignFolderFiles(folder string, files []File) []File {
	folder = strings.Trim(strings.ReplaceAll(folder, "/", "\\"), "\\")
	if folder == "" || len(files) == 0 {
		return files
	}
	prefix := folder + "\\"
	under := 0
	for i := range files {
		files[i].Path = strings.ReplaceAll(files[i].Path, "/", "\\")
		if files[i].Path == folder || strings.HasPrefix(files[i].Path, prefix) {
			under++
		}
	}
	if under > 0 {
		return files
	}
	for i := range files {
		if files[i].Path != "" {
			files[i].Path = prefix + strings.TrimPrefix(files[i].Path, "\\")
		}
	}
	return files
}

func decodeShareList(b []byte) ([]File, error) {
	buf, err := protocol.Unzip(b)
	if err != nil {
		return nil, ErrBrowseUnreadable
	}
	files, err := decodeShareFolders(protocol.Decode(buf))
	return files, err
}

func decodeFolderContents(b []byte) ([]File, uint32, error) {
	buf, err := protocol.Unzip(b)
	if err != nil {
		return nil, 0, ErrBrowseUnreadable
	}
	d := protocol.Decode(buf)
	token, root := d.U32(), d.String()
	if d.Err != nil || token == 0 {
		return nil, 0, ErrBrowseUnreadable
	}
	_ = root
	files, err := decodeShareFolders(d)
	return files, token, err
}

func decodeShareFolders(d *protocol.Decoder) ([]File, error) {
	files := make([]File, 0)
	for i, n := uint32(0), d.U32(); i < n && d.Err == nil; i++ {
		if i >= protocol.MaxFiles {
			return files, ErrBrowsePartial
		}
		folder := d.String()
		for n := d.U32(); n > 0 && d.Err == nil; n-- {
			if len(files) >= protocol.MaxFiles {
				return files, ErrBrowsePartial
			}
			item := d.File()
			if folder != "" {
				item.Path = folder + "\\" + item.Path
			}
			files = append(files, File(item))
		}
	}
	if d.Err != nil {
		return nil, ErrBrowseUnreadable
	}
	return files, nil
}
func (c *Client) sendShares(p *peer, folder *string, t uint32, path string) {
	dirs := map[string][]protocol.File{}
	names := make([]string, 0)
	if c.hooks.Shares != nil {
		for _, file := range c.hooks.Shares() {
			i := strings.LastIndexByte(file.Path, '\\')
			if i < 0 {
				continue
			}
			dir := file.Path[:i]
			if folder != nil && dir != *folder && !strings.HasPrefix(dir, *folder+"\\") {
				continue
			}
			if _, ok := dirs[dir]; !ok {
				names = append(names, dir)
			}
			file.Path = file.Path[i+1:]
			dirs[dir] = append(dirs[dir], protocol.File(file))
		}
	}
	sort.Strings(names)
	var b protocol.Encoder
	code := uint32(5)
	if folder != nil {
		code = 37
		b.U32(t)
		b.String(path)
	}
	b.U32(uint32(len(names)))
	for _, name := range names {
		b.String(name)
		b.Files(dirs[name])
	}
	if folder == nil {
		b.U32(0)
		b.U32(0)
	}
	if data, err := protocol.Zip(b); err == nil {
		_ = p.send(false, code, data)
	}
}

func (c *Client) answerSearch(user string, t uint32, query string) {
	c.mu.Lock()
	username, server, revision := c.opts.Username, c.server, c.shareRevision
	c.mu.Unlock()
	if c.hooks.Shares == nil || user == "" || user == username || len(user) > 64 || len(query) > 512 {
		return
	}
	if !c.limit() {
		return
	}
	c.launch(func() {
		defer c.releaseSocket()
		words := strings.Fields(strings.ToLower(query))
		if len(words) == 0 {
			return
		}
		c.mu.Lock()
		slots := c.uploadSlots
		excluded, free, queue := c.excluded, c.uploadsAllowed && c.status.Uploads < slots, len(c.uploadQueue)
		c.mu.Unlock()
		if slots == 0 {
			return
		}
		files := make([]protocol.File, 0)
		for _, f := range c.hooks.Shares() {
			name := strings.ToLower(f.Path)
			if match(name, words, excluded) {
				files = append(files, protocol.File(f))
			}
			if len(files) == 250 {
				break
			}
		}
		if len(files) == 0 {
			return
		}
		p, err := c.control(c.ctx, user)
		if err != nil {
			return
		}
		var b protocol.Encoder
		b.String(username)
		b.U32(t)
		b.Files(files)
		if free {
			b.U8(1)
		} else {
			b.U8(0)
		}
		b.U32(0)
		b.U32(uint32(queue))
		b.U32(0)
		b.U32(0)
		if data, err := protocol.Zip(b); err == nil {
			if p.send(false, 9, data) == nil {
				now := time.Now().UTC()
				c.mu.Lock()
				first := false
				if c.server == server && server != nil && c.shareRevision == revision {
					first = c.status.LastShareSearch == nil
					c.status.LastShareSearch = &now
				}
				c.mu.Unlock()
				if first {
					c.changed()
				}
			}
		}
	})
}
func match(name string, words, excluded []string) bool {
	for _, phrase := range excluded {
		if phrase != "" && strings.Contains(name, phrase) {
			return false
		}
	}
	positive := false
	for _, word := range words {
		if strings.HasPrefix(word, "-") && len(word) > 1 {
			if strings.Contains(name, word[1:]) {
				return false
			}
			continue
		}
		word = strings.TrimLeft(word, "*")
		if word != "" {
			positive = true
			if !strings.Contains(name, word) {
				return false
			}
		}
	}
	return positive
}
func (c *Client) reportBranch(s *wire, root string, level uint32, noParent bool) {
	var b protocol.Encoder
	b.U32(level)
	_ = s.send(false, 126, b)
	b = nil
	b.String(root)
	_ = s.send(false, 127, b)
	missing := byte(0)
	if noParent {
		missing = 1
	}
	_ = s.send(false, 71, []byte{missing})
	_ = s.send(false, 100, []byte{0})
}
func (c *Client) distributedSearch(b []byte) {
	d := protocol.Decode(b)
	id, user, t, q := d.U32(), d.String(), d.U32(), d.String()
	if d.Err == nil && id == 49 {
		c.answerSearch(user, t, q)
	}
}

type parentCandidate struct {
	name string
	addr address
}

func (c *Client) parents(ctx context.Context, s *wire, d *protocol.Decoder) {
	list := make([]parentCandidate, 0, 10)
	for n := d.Count(10); n > 0; n-- {
		list = append(list, parentCandidate{d.String(), decodeAddress(d)})
	}
	if d.Err != nil || len(list) == 0 {
		return
	}
	c.mu.Lock()
	if c.parentRunning {
		c.mu.Unlock()
		return
	}
	c.parentRunning = true
	c.mu.Unlock()
	c.launch(func() {
		defer func() { c.mu.Lock(); c.parentRunning = false; c.mu.Unlock() }()
		for _, p := range list {
			if ctx.Err() != nil || !c.limit() {
				return
			}
			conn, err := c.dialPeer(ctx, p.addr)
			if err != nil {
				c.releaseSocket()
				continue
			}
			adopted := c.readParent(ctx, s, p.name, &wire{Conn: c.wrap(conn)})
			if adopted {
				return
			}
		}
	})
}
func (c *Client) readParent(ctx context.Context, s *wire, name string, w *wire) bool {
	defer w.Close()
	stop := context.AfterFunc(ctx, func() { w.Close() })
	defer stop()
	var init protocol.Encoder
	init.String(c.opts.Username)
	init.String("D")
	init.U32(0)
	if w.send(true, 1, init) != nil {
		return false
	}
	var level uint32
	var root string
	haveLevel, adopted := false, false
	deadline := time.Now().Add(12 * time.Second)
	defer func() {
		if adopted {
			c.mu.Lock()
			c.status.Distributed = false
			c.mu.Unlock()
			c.changed()
			if ctx.Err() == nil {
				c.reportBranch(s, c.opts.Username, 0, true)
			}
		}
	}()
	for {
		w.SetReadDeadline(deadline)
		code, b, err := protocol.Read(w, true)
		if err != nil {
			return adopted
		}
		d := protocol.Decode(b)
		switch code {
		case 4:
			level = d.U32()
			haveLevel = d.Err == nil && level < 100
			if level == 0 {
				root = name
			}
		case 5:
			root = d.String()
		case 3:
			if !adopted && haveLevel && root != "" {
				adopted = true
				deadline = time.Time{}
				c.reportBranch(s, root, level+1, false)
				c.mu.Lock()
				c.status.Distributed = true
				c.mu.Unlock()
				c.changed()
			}
			if adopted {
				c.distributedSearch(b)
			}
		}
	}
}
