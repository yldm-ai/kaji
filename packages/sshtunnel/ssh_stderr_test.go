//go:build !js && !ios && !android && !windows

package sshtunnel

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// jumpSSH installs an ssh that leaves a process behind with its stderr, as the ssh of a jump host does while it still waits for an answer, and then runs body.
func jumpSSH(t *testing.T, body string) {
	t.Helper()
	bin := t.TempDir()
	jump := filepath.Join(bin, "jump")
	script := "#!/bin/sh\nsleep 20 </dev/null >/dev/null &\necho $! > '" + jump + "'\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Cleanup(func() {
		b, _ := os.ReadFile(jump)
		if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
}

func endsSoon(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s still waits for the ssh of the jump host", what)
	}
}

func TestRunEndsWithItsContextBehindAJumpHost(t *testing.T) {
	jumpSSH(t, "exec sleep 20")
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	endsSoon(t, "Run", func() {
		if _, err := Run(ctx, Target{Host: "box"}, "true"); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v, want the deadline", err)
		}
	})
}

func TestRunKeepsItsResultBehindAJumpHost(t *testing.T) {
	jumpSSH(t, "cat >/dev/null\necho finished\necho noted >&2")
	endsSoon(t, "Run", func() {
		out, err := Run(t.Context(), Target{Host: "box"}, "true")
		if err != nil || out != "finished\nnoted" {
			t.Errorf("Run = %q, %v", out, err)
		}
	})
}

func TestDialReportsItsFailureBehindAJumpHost(t *testing.T) {
	jumpSSH(t, "echo 'dev@box: Permission denied (publickey).' >&2\nexit 255")
	endsSoon(t, "the connection", func() {
		conn, err := DialContext(t.Context(), Target{Host: "box"})
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		var be *BootstrapError
		if _, err := conn.Read(make([]byte, 1)); !errors.As(err, &be) || be.Code != ErrAuthFailed {
			t.Errorf("err = %v, want %s", err, ErrAuthFailed)
		}
	})
}

func TestProxyHangsUpBehindAJumpHost(t *testing.T) {
	jumpSSH(t, "echo 'dev@box: Permission denied (publickey).' >&2\nexit 255")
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
	endsSoon(t, "the proxy", func() { _, _ = io.Copy(io.Discard, conn) })
	if got := p.FailureDetail(); !strings.Contains(got, "Permission denied") {
		t.Fatalf("failure = %q", got)
	}
}
