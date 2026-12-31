//go:build !js

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	return root.Execute()
}
