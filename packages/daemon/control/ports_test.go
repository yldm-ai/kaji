//go:build !js && !ios && !android

package control

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
)

// A computer without a free port refuses a connection at once. The check goes on until its time is up, while a daemon that is gone is still told at once.
func TestHealthCheckWaitsForAFreePort(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"ok","serverId":"srv"}`))
	}))
	defer srv.Close()
	inst := Instance{PIDRecord: config.PIDRecord{ListenAddr: srv.Listener.Addr().String(), ServerID: "srv"}}

	before := healthClient
	defer func() { healthClient = before }()
	refuse := func(times int32, errno syscall.Errno) *atomic.Int32 {
		var asked atomic.Int32
		healthClient = &http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if asked.Add(1) <= times {
				return nil, &net.OpError{Op: "dial", Net: network, Err: os.NewSyscallError("connect", errno)}
			}
			return new(net.Dialer).DialContext(ctx, network, addr)
		}}}
		return &asked
	}

	if asked := refuse(3, syscall.EADDRNOTAVAIL); !inst.Answers(20*time.Second) || asked.Load() != 4 {
		t.Errorf("a daemon that answers once a port is free does not count as answering, after %d tries", asked.Load())
	}
	if refuse(1<<30, syscall.EADDRNOTAVAIL); inst.Answers(600 * time.Millisecond) {
		t.Error("answered without a connection")
	}
	if asked := refuse(1<<30, syscall.ECONNREFUSED); inst.Answers(20*time.Second) || asked.Load() != 1 {
		t.Errorf("a daemon that is gone was asked %d times", asked.Load())
	}
}
