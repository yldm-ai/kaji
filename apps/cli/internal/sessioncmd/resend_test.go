//go:build !js

package sessioncmd

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
)

// A command whose daemon does not come back says so in plain words and still counts as one that lost its connection. Ctrl+C meanwhile is no failure of the connection.
func TestADaemonThatStaysAwayIsSaidPlainly(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("KAJI_HOST", ln.Addr().String())
	t.Setenv("KAJI_HOME", "")
	_ = ln.Close()
	host, home, patient := cmdutil.FlagHost, cmdutil.FlagHome, cmdutil.DaemonReturn
	cmdutil.FlagHost, cmdutil.FlagHome, cmdutil.DaemonReturn = "", "", 10*time.Millisecond
	t.Cleanup(func() { cmdutil.FlagHost, cmdutil.FlagHome, cmdutil.DaemonReturn = host, home, patient })

	conn := &runConn{Client: client.New(client.Options{}, client.EventHandlers{})}
	lost := func(bool) error { return client.ErrConnectionLost }
	err = conn.goOn(t.Context(), time.Time{}, lost)
	if !errors.Is(err, client.ErrConnectionLost) || !strings.HasPrefix(err.Error(), "the daemon did not come back within ") || !strings.Contains(err.Error(), "no Kaji daemon is running at") || strings.Contains(err.Error(), "RPC") {
		t.Errorf("the daemon stayed away: %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	conn.watch = newSessionWatch()
	if err := conn.follow(ctx, "se-1", newTimelineWriter(&strings.Builder{}, "", false, false), nil); err != nil {
		t.Errorf("Ctrl+C ended with %v", err)
	}
}

// An answer counts although the daemon closed the connection right after it.
func TestAnAnswerEndsTheWaitOfALostConnection(t *testing.T) {
	c := &runConn{Client: client.New(client.Options{}, client.EventHandlers{})}
	asked := 0
	if err := c.goOn(t.Context(), time.Now().Add(time.Second), func(bool) error { asked++; return nil }); err != nil || asked != 1 {
		t.Fatalf("asked %d times, %v", asked, err)
	}
}
