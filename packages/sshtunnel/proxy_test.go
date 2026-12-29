//go:build !js && !ios && !android && !windows

package sshtunnel

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A host connected to for the first time leaves ssh's notice about its key in the output, which is not why a connection ended.
func TestProxyFailureLeavesOutTheRecordedKey(t *testing.T) {
	const notice = "Warning: Permanently added 'box' (ED25519) to the list of known hosts."
	for name, tt := range map[string]struct{ stderr, want string }{
		"only the notice":     {notice, "ssh exited"},
		"a reason follows it": {notice + "\r\nchannel 0: open failed: connect failed: Connection refused", "channel 0: open failed: connect failed: Connection refused"},
		"not writable":        {"Failed to add the host to the list of known hosts (/home/dev/.ssh/known_hosts).", "ssh exited"},
	} {
		t.Run(name, func(t *testing.T) {
			bin := t.TempDir()
			out := filepath.Join(bin, "stderr")
			if err := os.WriteFile(out, []byte(tt.stderr+"\r\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte("#!/bin/sh\ncat '"+out+"' >&2\nexit 255\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			p, err := Start(Target{Host: "box"})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			conn, err := net.Dial("tcp", p.ln.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			_, _ = io.Copy(io.Discard, conn)
			for deadline := time.Now().Add(5 * time.Second); p.FailureDetail() == "" && time.Now().Before(deadline); {
				time.Sleep(10 * time.Millisecond)
			}
			if got := p.FailureDetail(); !strings.HasPrefix(got, tt.want) {
				t.Fatalf("failure = %q, want %q", got, tt.want)
			}
		})
	}
}

// The app waits 10 seconds for a connection. An ssh that waits as long for a host whose firewall drops the packets is ended before it says why.
func TestProxySSHGivesUpBeforeTheApp(t *testing.T) {
	bin := t.TempDir()
	script := `#!/bin/sh
for a in "$@"; do case "$a" in ConnectTimeout=*) echo "gave up after ${a#*=}s" >&2;; esac; done
exit 255
`
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	p, err := Start(Target{Host: "box"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	conn, err := net.Dial("tcp", p.ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// The proxy hangs up only after it kept the reason, which the app reads right then.
	_, _ = io.Copy(io.Discard, conn)
	if got := p.FailureDetail(); got != "gave up after 8s" {
		t.Fatalf("failure = %q, want ssh to give up after 8s", got)
	}
}

// A client that leaves in the middle of a long answer takes its ssh along. Nobody read its output any more, so it waited for room to write until the proxy was closed.
func TestProxyEndsSSHOfAClientThatLeft(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte("#!/bin/sh\nexec yes 'a long answer of the daemon'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	p, err := Start(Target{Host: "box"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	conn, err := net.Dial("tcp", p.ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(conn, make([]byte, 1<<16)); err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	running := func() int {
		p.mu.Lock()
		defer p.mu.Unlock()
		return len(p.procs)
	}
	for deadline := time.Now().Add(5 * time.Second); running() > 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("ssh still runs after its client left")
		}
	}
	if got := p.FailureDetail(); got != "" {
		t.Fatalf("failure = %q for a client that left", got)
	}
}
