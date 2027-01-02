//go:build unix && !js

package main

import (
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func sandboxHosts(t *testing.T) (d, node cliDaemon, repo string) {
	t.Helper()
	for _, name := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "CLAUDE_CODE_OAUTH_TOKEN"} {
		t.Setenv(name, "")
	}
	d, node = startCLIDaemon(t), startCLIDaemonWith(t, server.Options{SandboxHome: t.TempDir()})
	linkHost(t, d, node, "Builder")
	repo = t.TempDir()
	writeTestFile(t, repo, "a.txt", "one\n")
	for _, args := range [][]string{{"init", "--quiet", "-b", "main"}, {"add", "."}, {"-c", "user.name=Kaji Test", "-c", "user.email=test@kaji.dev", "commit", "--quiet", "-m", "initial"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return d, node, repo
}

func TestCLISandbox(t *testing.T) {
	d, node, repo := sandboxHosts(t)
	addr := d.Addr()
	writeTestFile(t, repo, "a.txt", "two\n")
	if out := runCLICapture(t, addr, "sandbox", "run", "--on", "Builder", "--dir", repo, "-e", "GREETING=hello", "--", "cat a.txt; echo $GREETING"); out != "two\nhello\n" {
		t.Errorf("output = %q", out)
	}
	// Several words are a program with its arguments, which no shell reads.
	if out := runCLICapture(t, addr, "sandbox", "run", "--on", "Builder", "--dir", repo, "--", "echo", "$HOME", "--on", "x"); out != "$HOME --on x\n" {
		t.Errorf("output = %q", out)
	}
	err := runCLIError(addr, "sandbox", "run", "--on", "Builder", "--dir", repo, "--", "exit 9")
	if exit := new(cmdutil.ExitError); !errors.As(err, &exit) || exit.Code != 9 {
		t.Errorf("err = %v, want exit code 9", err)
	}
	cliFails(t, addr, "no cloud node can run the command now", "sandbox", "run", "--dir", repo, "--", "true")
	cliFails(t, addr, "Git checkout", "sandbox", "run", "--on", "Builder", "--dir", t.TempDir(), "--", "true")

	ref := strings.TrimSpace(runCLICapture(t, addr, "sandbox", "run", "--on", "Builder", "--dir", repo, "--detach", "--", "echo begun; sleep 300"))
	_, id, _ := strings.Cut(ref, "/")
	waitUntil(t, "the command to run", func() bool {
		res, err := node.cl.ReadSandbox(node.ctx, protocol.SandboxReadRequest{ID: id})
		return err == nil && string(res.Data) == "begun\n"
	})
	if job := cliJSON[protocol.SandboxJob](t, addr, "sandbox", "stop", ref); job.ID != id || job.State != protocol.SandboxStopped {
		t.Errorf("stopped %+v", job)
	}
	if err := runCLIError(addr, "sandbox", "attach", ref); !errors.As(err, new(*cmdutil.ExitError)) {
		t.Errorf("attach to a stopped command: %v", err)
	}
	list := cliJSON[[]struct {
		Host string `json:"host"`
		protocol.SandboxJob
	}](t, addr, "sandbox", "ls", "--on", "Builder")
	if len(list) != 4 || list[0].ID != id || list[0].State != protocol.SandboxStopped || list[0].Host != "Builder" {
		t.Errorf("list = %+v", list)
	}
}

// gate forwards connections to a daemon, and can cut them all and take no more for a while.
type gate struct {
	net.Listener
	to string

	mu    sync.Mutex
	shut  bool
	conns []net.Conn
}

func (g *gate) serve() {
	for {
		in, err := g.Accept()
		if err != nil {
			return
		}
		g.mu.Lock()
		out, err := net.Dial("tcp", g.to)
		if g.shut || err != nil {
			_ = in.Close()
			if err == nil {
				_ = out.Close()
			}
			g.mu.Unlock()
			continue
		}
		g.conns = append(g.conns, in, out)
		g.mu.Unlock()
		for _, pair := range [][2]net.Conn{{in, out}, {out, in}} {
			go func() {
				_, _ = io.Copy(pair[0], pair[1])
				_ = pair[0].Close()
				_ = pair[1].Close()
			}()
		}
	}
}

func (g *gate) set(shut bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.shut = shut
	if shut {
		for _, c := range g.conns {
			_ = c.Close()
		}
		g.conns = nil
	}
}

func TestCLISandboxGoesOnAfterALostConnection(t *testing.T) {
	d, node, repo := sandboxHosts(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	g := &gate{Listener: ln, to: d.Addr()}
	t.Cleanup(func() { g.set(true); _ = ln.Close() })
	go g.serve()
	begun, release := filepath.Join(t.TempDir(), "begun"), filepath.Join(t.TempDir(), "go")
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 400 {
			if _, err := os.Stat(begun); err == nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		// Its first lines are read, then the command ends while nobody is connected.
		time.Sleep(500 * time.Millisecond)
		g.set(true)
		_ = os.WriteFile(release, nil, 0o600)
		for range 200 {
			if jobs, err := node.cl.ListSandbox(node.ctx); err == nil && len(jobs) == 1 && jobs[0].Ended() {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		g.set(false)
	}()
	line := "echo first; touch '" + begun + "'; while [ ! -e '" + release + "' ]; do sleep 0.1; done; echo second; seq 1 100000"
	out, err := runCLI(t, "--host", ln.Addr().String(), "sandbox", "run", "--on", "Builder", "--dir", repo, "--", line)
	<-done
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 100002 || lines[0] != "first" || lines[1] != "second" || lines[2] != "1" || lines[len(lines)-1] != "100000" {
		t.Errorf("%d lines, beginning with %q", len(lines), lines[:min(len(lines), 3)])
	}
}
