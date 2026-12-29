//go:build !js

package hub

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// A computer that takes connections and says nothing is busy, for a while; one that takes none or refuses the link is away.
func TestABusyHostIsNotAway(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	gone, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = gone.Close()
	up, down := "ws://"+ln.Addr().String()+"/ws", "ws://"+gone.Addr().String()+"/ws"
	for _, tc := range []struct {
		name, url string
		err       error
		since     time.Duration
		want      string
	}{
		{"silent", up, fmt.Errorf("connection lost: %w", client.ErrSilent), 0, LinkBusy},
		{"no answer in time", up, fmt.Errorf("dial: %w", context.DeadlineExceeded), time.Minute, LinkBusy},
		{"for too long", up, client.ErrSilent, linkBusyLimit, LinkOffline},
		{"refused", up, errors.New("unauthorized"), 0, LinkOffline},
		{"nobody there", down, client.ErrSilent, 0, LinkOffline},
	} {
		l := &hostLink{cfg: protocol.ConnectedHost{ID: "h", URL: tc.url}, settled: make(chan struct{})}
		if tc.since > 0 {
			l.busySince = time.Now().Add(-tc.since)
		}
		busy := l.lost(t.Context(), tc.err)
		if l.status != tc.want || busy != (tc.want == LinkBusy) || l.err == "" {
			t.Errorf("%s: %s (%s), want %s", tc.name, l.status, l.err, tc.want)
		}
	}
}

func TestSSHThatIsNotGreetedRanOutOfTime(t *testing.T) {
	for detail, want := range map[string]bool{
		"Connection timed out during banner exchange":            true,
		"ssh: connect to host box port 22: Connection refused":   false,
		"ssh: Could not resolve hostname box: Name not known":    false,
		"ssh: connect to host box port 22: Connection timed out": true,
	} {
		err := fmt.Errorf("dial: %w", &sshtunnel.BootstrapError{Code: sshtunnel.ErrUnreachable, Detail: detail})
		if ranOutOfTime(err) != want {
			t.Errorf("%s: want %v", detail, want)
		}
	}
}

func TestDialAddress(t *testing.T) {
	for url, want := range map[string]string{
		"ws://10.0.0.1:6767/ws":  "10.0.0.1:6767",
		"wss://kaji.example/ws":  "kaji.example:443",
		"ws://[fd00::1]:6767/ws": "[fd00::1]:6767",
		"nonsense":               "",
	} {
		if got := dialAddress(t.Context(), url); got != want {
			t.Errorf("%s: %q, want %q", url, got, want)
		}
	}
}
