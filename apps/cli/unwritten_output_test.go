//go:build !js

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A result that does not arrive, as when the disk with the output file is full, is no success: a script would go on with half an export.
func TestAResultThatDoesNotArriveFails(t *testing.T) {
	d := startCLIDaemon(t)
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("notes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ag, err := cl.CreateSession(t.Context(), protocol.CreateSessionRequest{Cwd: dir, Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runCLI(t, "--host", d.Addr(), "wait", ag.ID); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"version", "-o", "json"},
		{"version", "-o", "yaml"},
		{"ls", "--global"},
		{"ls", "--global", "--quiet"},
		{"session", "export", ag.ID},
		{"file", "cat", "notes.txt", "--cwd", dir},
		{"logs", ag.ID},
		{"status"},
		{"wait", ag.ID},
		{"version"},
		{"daemon", "pair"},
		{"daemon", "logs"},
		{"usage", "history"},
		{"help"},
		{"logs", "--help"},
	} {
		args = append([]string{"--host", d.Addr()}, args...)
		if _, err := runCLI(t, args...); err != nil {
			t.Fatalf("kaji %v: %v", args, err)
		}
		if err := runCLIUnwritable(t, args...); err == nil || !strings.Contains(err.Error(), "write the result") {
			t.Errorf("kaji %v ends with %v", args, err)
		}
	}
}

// A follower whose output is lost ends instead of following for nobody.
func TestAFollowerWithoutOutputEnds(t *testing.T) {
	d := startCLIDaemon(t)
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	ag, err := cl.CreateSession(t.Context(), protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}, Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"logs", "-f", ag.ID},
		{"attach", ag.ID},
		{"ls", "--global", "--watch"},
	} {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		cmd := asCommand(t, ctx, append([]string{"--host", d.Addr()}, args...)...)
		out, err := os.Open(os.DevNull)
		if err != nil {
			t.Fatal(err)
		}
		var told strings.Builder
		cmd.Stdout, cmd.Stderr = out, &told
		err = cmd.Run()
		if ctx.Err() != nil {
			t.Errorf("kaji %v goes on without its output", args)
		} else if err == nil || !strings.Contains(told.String(), "write the result") {
			t.Errorf("kaji %v ends with %v and says %q", args, err, told.String())
		}
		cancel()
		_ = out.Close()
	}
}

// A reader that has enough, such as head, is no failure to tell anybody about.
func TestAReaderThatHasEnoughEndsTheCommandQuietly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no signal tells a command there that its reader is gone")
	}
	for _, args := range [][]string{{"help"}, {"version"}, {"version", "--json"}} {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		_ = r.Close()
		var told strings.Builder
		cmd := asCommand(t, t.Context(), args...)
		cmd.Stdout, cmd.Stderr = w, &told
		err = cmd.Run()
		_ = w.Close()
		if err == nil || !strings.Contains(err.Error(), "broken pipe") || told.Len() > 0 {
			t.Errorf("kaji %v ends with %v and says %q", args, err, told.String())
		}
	}
}

// asCommand is kaji in a process of its own.
func asCommand(t *testing.T, ctx context.Context, args ...string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Env = append(os.Environ(), asCommandEnv+"=1", "KAJI_HOME="+t.TempDir())
	return cmd
}

// runCLIUnwritable runs a command whose standard output takes nothing.
func runCLIUnwritable(t *testing.T, args ...string) error {
	t.Helper()
	stdoutMu.Lock()
	defer stdoutMu.Unlock()
	out, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	orig := os.Stdout
	os.Stdout = out
	defer func() { os.Stdout = orig }()
	root := newRootCmd()
	root.SetArgs(args)
	return execute(root)
}
