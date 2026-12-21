package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestOfficialPortCheck(t *testing.T) {
	for _, tt := range []struct {
		name, reply string
		status      int
		open        bool
		addressErr  bool
		wantErr     bool
	}{
		{name: "open", reply: `<font face="fixedsys">IP: 203.0.113.42 Port: 50300/tcp open. Your router and Soulseek client is configured correctly.<br>`, open: true},
		{name: "closed", reply: `IP: 203.0.113.42 Port: 50300/tcp CLOSED.`},
		{name: "other address", reply: `IP: 203.0.113.43 Port: 50300/tcp open.`, addressErr: true, wantErr: true},
		{name: "other port", reply: `IP: 203.0.113.42 Port: 50301/tcp open.`, addressErr: true, wantErr: true},
		{name: "unavailable", reply: `Service temporarily unavailable`, status: 503, wantErr: true},
		{name: "unexpected page", reply: `No port specified`, wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("port") != "50300" {
					t.Error("wrong port requested")
				}
				if tt.status != 0 {
					w.WriteHeader(tt.status)
				}
				fmt.Fprint(w, tt.reply)
			}))
			defer server.Close()
			open, err := checkPeerPort(context.Background(), server.Client(), server.URL, netip.MustParseAddr("203.0.113.42"), 50300)
			if open != tt.open || (err != nil) != tt.wantErr || errors.Is(err, ErrPortCheckAddress) != tt.addressErr {
				t.Fatalf("open=%t, err=%v", open, err)
			}
		})
	}
}
