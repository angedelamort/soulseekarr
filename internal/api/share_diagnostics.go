package api

import (
	"context"
	"errors"
	"fmt"
	"time"

	"soulseekarr/internal/engine"
)

func (s *Server) peerReachability(ss engine.Status, probe bool) check {
	c := check{Name: "peer_reachability", Status: "unknown", Code: "unverified", Port: ss.Port,
		Message: "Run checks to test the listening port from Soulseek's external port checker."}
	if ss.State != "connected" || ss.Port == 0 {
		c.Message = "Connect to Soulseek with a listening peer port before testing reachability."
		return c
	}
	network, ok := s.app.Network.(interface {
		CheckPeerPort(context.Context) (bool, error)
	})
	if !probe || !ok {
		return c
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	open, err := network.CheckPeerPort(ctx)
	checked := time.Now().UTC()
	c.Checked = &checked
	switch {
	case errors.Is(err, engine.ErrPortCheckAddress):
		c.Code, c.Message = "address_unverified", "Soulseek's port checker did not confirm the address used by this session."
	case err != nil:
		c.Code, c.Message = "port_check_unavailable", "Soulseek's external port checker could not complete the test."
	case open:
		c.Status, c.Code, c.Message = "passed", "port_open", fmt.Sprintf("Soulseek's external checker reports TCP port %d open.", ss.Port)
	default:
		c.Status, c.Code, c.Message = "failed", "port_closed", fmt.Sprintf("Soulseek's external checker reports TCP port %d closed.", ss.Port)
		c.Action = "Check the router's TCP port forward and the NAS firewall."
	}
	return c
}

func (s *Server) sharePublication(ss engine.Status, scanning bool, fileCount int, probe bool) check {
	c := check{Name: "share_publication", Status: "unknown", Code: "unverified",
		Message: "Run checks to verify the shared-file and folder counts reported by Soulseek."}
	if scanning {
		c.Message = "Wait for the share scan to complete."
		return c
	}
	if fileCount == 0 {
		c.Status, c.Code, c.Message = "not_configured", "no_shared_files", "No indexed files are available to publish."
		return c
	}
	if ss.State != "connected" {
		c.Message = "Connect to Soulseek to verify the published shares."
		return c
	}
	network, ok := s.app.Network.(interface {
		CheckSharePublication(context.Context) (engine.SharePublication, error)
	})
	if !probe || !ok {
		return c
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	publication, err := network.CheckSharePublication(ctx)
	checked := time.Now().UTC()
	c.Checked = &checked
	switch {
	case err != nil:
		c.Code, c.Message = "share_check_unavailable", "Soulseek did not return share statistics for this check."
	case publication.Indexed != publication.Reported || int(publication.Indexed.Files) != fileCount:
		c.Status, c.Code = "warning", "share_count_mismatch"
		c.Message = fmt.Sprintf("Soulseek reports %d files in %d folders. The local index has %d files in %d published folders.", publication.Reported.Files, publication.Reported.Folders, fileCount, publication.Indexed.Folders)
		c.Action = "Rescan your shares and run checks again."
	default:
		c.Status, c.Code = "passed", "shares_published"
		c.Message = fmt.Sprintf("Soulseek reports all %d indexed files in %d folders.", publication.Reported.Files, publication.Reported.Folders)
	}
	return c
}

func (s *Server) shareDiscoverability(ss engine.Status, scanning bool, fileCount int, now time.Time) check {
	c := check{Name: "share_discoverability", Status: "unknown", Code: "awaiting_peer_search", Checked: &now,
		Message: "Waiting for a matching search from another Soulseek user."}
	switch {
	case scanning:
		c.Code, c.Message = "scanning", "The share scan is running."
	case fileCount == 0:
		c.Status, c.Code, c.Message = "not_configured", "no_shared_files", "No indexed files are available for discovery."
	case ss.State != "connected":
		c.Code, c.Message = "offline", "Connect to Soulseek to receive peer searches."
	case s.app.TrafficSettings().Limits.UploadSlots == 0:
		c.Status, c.Code, c.Message = "warning", "uploads_disabled", "Sharing is disabled by the upload slot limit."
		c.Action = "Set at least one upload slot in Settings → Transfers."
	case ss.LastShareSearch != nil:
		c.Status, c.Code, c.Message = "passed", "search_reply_sent", "A matching share search reply was sent to another Soulseek user during this session."
		c.Success = ss.LastShareSearch
	case ss.Distributed:
		c.Message = "Connected to distributed search. Waiting for a matching search from another Soulseek user."
	default:
		c.Status, c.Code, c.Message = "warning", "distributed_search_pending", "Waiting to connect to the distributed search network."
	}
	return c
}

func sameSoulseekSession(a, b engine.Status) bool {
	return a.State == "connected" && b.State == "connected" && a.Username == b.Username &&
		a.Port == b.Port && a.LastSuccess != nil && b.LastSuccess != nil && a.LastSuccess.Equal(*b.LastSuccess)
}
