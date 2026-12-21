package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"

	"soulseekarr/internal/protocol"
)

type ShareCounts struct {
	Files   uint32
	Folders uint32
}

type SharePublication struct {
	Indexed  ShareCounts
	Reported ShareCounts
}

type shareStatsRequest struct {
	server *wire
	user   string
	reply  chan ShareCounts
}

// CheckSharePublication reads the share counts visible to other users on the
// Soulseek server (GetUserStats, message 36).
func (c *Client) CheckSharePublication(ctx context.Context) (SharePublication, error) {
	c.mu.Lock()
	if c.server == nil || c.status.State != "connected" {
		c.mu.Unlock()
		return SharePublication{}, ErrOffline
	}
	if c.shareStats != nil {
		c.mu.Unlock()
		return SharePublication{}, ErrBusy
	}
	req := &shareStatsRequest{server: c.server, user: c.status.Username, reply: make(chan ShareCounts, 1)}
	indexed := ShareCounts{Files: c.files, Folders: c.folders}
	revision := c.shareRevision
	c.shareStats = req
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		if c.shareStats == req {
			c.shareStats = nil
		}
		c.mu.Unlock()
	}()
	var b protocol.Encoder
	b.String(req.user)
	if err := req.server.send(false, 36, b); err != nil {
		return SharePublication{}, ErrOffline
	}
	select {
	case counts := <-req.reply:
		c.mu.Lock()
		current := c.server == req.server && c.shareRevision == revision
		c.mu.Unlock()
		if !current {
			return SharePublication{}, errors.New("session or share index changed during check")
		}
		return SharePublication{Indexed: indexed, Reported: counts}, nil
	case <-ctx.Done():
		return SharePublication{}, ctx.Err()
	}
}

func (c *Client) receiveShareStats(s *wire, d *protocol.Decoder) {
	user := d.String()
	_ = d.U32() // upload speed
	_ = d.U32() // upload number
	_ = d.U32() // obsolete field
	counts := ShareCounts{Files: d.U32(), Folders: d.U32()}
	if d.Err != nil {
		return
	}
	c.mu.Lock()
	req := c.shareStats
	if req != nil && req.server == s && c.server == s && req.user == user {
		select {
		case req.reply <- counts:
		default:
		}
	}
	c.mu.Unlock()
}

var ErrPortCheckAddress = errors.New("the port test did not report the Soulseek session address")

const soulseekPortTest = "http://tools.slsknet.org/porttest.php"

// Soulseek's official port-test page reports the address it tested, the TCP
// port, and whether the connection was accepted. Match all three before
// interpreting the result. The page is served over HTTP and needs no account.
var portTestResult = regexp.MustCompile(`(?i)\bIP:\s*([0-9.]+)\s+Port:\s*([0-9]{1,5})/tcp\s+(open|closed)\.`)

func (c *Client) CheckPeerPort(ctx context.Context) (bool, error) {
	c.mu.Lock()
	server, ip, port := c.server, c.publicIP, c.status.Port
	c.mu.Unlock()
	if server == nil || port == 0 {
		return false, ErrOffline
	}
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false, ErrPortCheckAddress
	}
	// The result must describe the IPv4 connection used by Soulseek, so do not
	// route the request through an HTTP proxy or follow redirects.
	transport := &http.Transport{DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
		return dial(ctx, address)
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	open, err := checkPeerPort(ctx, client, soulseekPortTest, ip, port)
	c.mu.Lock()
	current := c.server == server && c.status.Port == port && c.publicIP == ip
	c.mu.Unlock()
	if !current {
		return false, ErrOffline
	}
	return open, err
}

func checkPeerPort(ctx context.Context, client *http.Client, endpoint string, ip netip.Addr, port int) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?port="+strconv.Itoa(port), nil)
	if err != nil {
		return false, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("port test returned HTTP %d", resp.StatusCode)
	}
	const maxBody = 64 << 10
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return false, err
	}
	match := portTestResult.FindAllStringSubmatch(string(body), 2)
	if len(body) > maxBody || len(match) != 1 {
		return false, errors.New("unrecognized port test response")
	}
	observedIP, err := netip.ParseAddr(match[0][1])
	if err != nil || observedIP != ip || match[0][2] != strconv.Itoa(port) {
		return false, ErrPortCheckAddress
	}
	return strings.EqualFold(match[0][3], "open"), nil
}
