package engine

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"soulseekarr/internal/protocol"
)

func downloadPeer(t *testing.T) (*Client, net.Conn) {
	t.Helper()
	c, err := New(context.Background(), Options{}, Hooks{})
	if err != nil {
		t.Fatal(err)
	}
	local, remote := net.Pipe()
	c.adopt("fixture_peer", local)
	t.Cleanup(c.Close)
	t.Cleanup(func() { remote.Close() })
	_ = remote.SetDeadline(time.Now().Add(4 * time.Second))
	return c, remote
}

func TestDownloadDenialUsesPeerReason(t *testing.T) {
	const path = "0\\Artist\\Album\\10 - Track.flac"
	for _, tc := range []struct {
		name, deniedPath, reason, want string
	}{
		{"explicit ban", path, "Banned (custom message)", "The peer reports that you are banned from their uploads."},
		{"physical path", "D:\\Music\\Artist\\Album\\10 - Track.flac", "File read error.", "The peer could not read the file on their storage."},
		{"file not shared", path, "File not shared.", "The peer replied “File not shared.” The file may be unavailable or access restricted."},
		{"unknown reason", path, "private server-specific detail", "The peer denied this file without a recognized reason."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, remote := downloadPeer(t)
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				done <- c.Download(ctx, "fixture_peer", File{Path: path, Size: 10}, 0, io.Discard, func(string) {})
			}()
			code, body, err := protocol.Read(remote, false)
			if err != nil || code != 43 || protocol.Decode(body).String() != path {
				t.Fatalf("unexpected queue request: code=%d, err=%v", code, err)
			}
			var denial protocol.Encoder
			denial.String(tc.deniedPath)
			denial.String(tc.reason)
			if err := protocol.Write(remote, false, 50, denial); err != nil {
				t.Fatal(err)
			}
			err = <-done
			var failure *DownloadError
			if !errors.Is(err, ErrDenied) || !errors.As(err, &failure) || failure.Error() != tc.want {
				t.Fatalf("download error = %v, want %q wrapping ErrDenied", err, tc.want)
			}
		})
	}
}

func TestUnmaskedFailureRequiresUniqueMatchingFile(t *testing.T) {
	first, second := &download{}, &download{}
	c := &Client{downloads: map[source]*download{
		{"peer", "0\\Artist\\Album\\track.flac"}: first,
		{"peer", "1\\Artist\\Album\\track.flac"}: second,
	}}
	if got := c.failedDownloadLocked("peer", "0\\Artist\\Album\\track.flac"); got != first {
		t.Fatal("exact denial did not match the correct transfer")
	}
	if got := c.failedDownloadLocked("peer", "C:\\Music\\Artist\\Album\\track.flac"); got != nil {
		t.Fatal("ambiguous physical path was attributed to a transfer")
	}
	delete(c.downloads, source{"peer", "1\\Artist\\Album\\track.flac"})
	if got := c.failedDownloadLocked("other_peer", "C:\\Music\\Artist\\Album\\track.flac"); got != nil {
		t.Fatal("denial from another peer matched a transfer")
	}
	if got := c.failedDownloadLocked("peer", "C:\\Music\\Another Album\\track.flac"); got != nil {
		t.Fatal("unrelated file with the same basename matched a transfer")
	}
}

func TestConfirmedQueueWaitsForFileConnection(t *testing.T) {
	c, remote := downloadPeer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	file := File{Path: "Music\\Artist\\track.flac", Size: 1024}
	states := make(chan string, 20)
	done := make(chan error, 1)
	go func() {
		done <- c.downloadFile(ctx, "fixture_peer", file, 0, io.Discard, func(state string) { states <- state },
			downloadTimeouts{queue: 350 * time.Millisecond, file: 200 * time.Millisecond, poll: 50 * time.Millisecond})
	}()
	if code, _, err := protocol.Read(remote, false); err != nil || code != 43 {
		t.Fatalf("queue request: code=%d, err=%v", code, err)
	}
	// Keep the file confirmed in the remote queue past the initial deadline.
	for range 9 {
		if code, _, err := protocol.Read(remote, false); err != nil || code != 51 {
			t.Fatalf("queue position request: code=%d, err=%v", code, err)
		}
		var position protocol.Encoder
		position.String(file.Path)
		position.U32(3)
		if err := protocol.Write(remote, false, 44, position); err != nil {
			t.Fatal(err)
		}
	}
	var offer protocol.Encoder
	offer.U32(1)
	offer.U32(123)
	offer.String(file.Path)
	offer.U64(uint64(file.Size))
	if err := protocol.Write(remote, false, 40, offer); err != nil {
		t.Fatal(err)
	}
	for {
		code, body, err := protocol.Read(remote, false)
		if err != nil {
			t.Fatal(err)
		}
		if code == 41 {
			d := protocol.Decode(body)
			if d.U32() != 123 || d.U8() != 1 || d.Err != nil {
				t.Fatal("transfer offer was not accepted")
			}
			break
		}
		if code != 51 {
			t.Fatalf("unexpected peer message: %d", code)
		}
	}
	// The peer goes silent after offering the file; distinguish this from queueing.
	err := <-done
	if err == nil || err.Error() != "The peer accepted the file request but did not establish a file connection." {
		t.Fatalf("file connection failure = %v", err)
	}
	close(states)
	offered := false
	for state := range states {
		if state == "file_connecting" {
			offered = true
		}
	}
	if !offered {
		t.Fatal("file connection stage was not reported")
	}
}
