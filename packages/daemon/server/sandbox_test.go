//go:build unix && !js

package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/repo/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSandboxOverALinkThatBreaks(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	here, there, link := newPlacedHosts(t, ctx, 4)
	if err := os.WriteFile(filepath.Join(here.repo, "new.txt"), []byte("not committed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cl := there.cl
	const id, repo = "sb-test-0001", "0123456789abcdef"
	src, err := git.SandboxSnapshot(ctx, here.repo, id)
	if err != nil {
		t.Fatal(err)
	}
	have, err := cl.PrepareSandbox(ctx, protocol.SandboxPrepareRequest{Repo: repo, RemoteURL: src.Remote})
	if err != nil {
		t.Fatal(err)
	}
	if len(have.Have) == 0 {
		t.Error("the project that the host has is not used")
	}
	file := filepath.Join(t.TempDir(), "bundle")
	if err := src.Bundle(ctx, file, have.Have); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	part := protocol.SessionMovePart{Name: protocol.SandboxPartBundle, Size: int64(len(raw)), SHA256: hex.EncodeToString(sum[:])}
	if err := cl.UploadMovePart(ctx, id, part, strings.NewReader(string(raw)), nil); err != nil {
		t.Fatal(err)
	}
	release := filepath.Join(t.TempDir(), "go")
	req := protocol.SandboxStartRequest{ID: id, Repo: repo, Tree: repo, Commit: src.Commit, Head: src.Head, Command: []string{"/bin/sh", "-c", "cat new.txt; while [ ! -e '" + release + "' ]; do sleep 0.1; done; echo after; exit 5"}}
	if res, err := cl.StartSandbox(ctx, req); err != nil || res.Job == nil || res.Held {
		t.Fatalf("start = %+v, %v", res, err)
	}
	var offset int64
	waitFor(t, 20*time.Second, "the first output", func() bool {
		res, err := cl.ReadSandbox(ctx, protocol.SandboxReadRequest{ID: id, WaitMs: 1000})
		offset = int64(len(res.Data))
		return err == nil && string(res.Data) == "not committed\n"
	})
	// A node that builds is not idle, and the control computer sees the load.
	if a, err := there.cloudActivity(ctx); err != nil || !strings.Contains(strings.Join(a.Working, ";"), "1 command for another host") {
		t.Errorf("activity = %+v, %v", a, err)
	}
	here.conn.placer.Refresh(ctx)
	for _, h := range here.conn.placer.Status(ctx).Hosts {
		if h.ID == link && (h.Load == nil || h.Load.SandboxJobs != 1) {
			t.Errorf("load = %+v", h.Load)
		}
	}
	_ = cl.Close()
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	again := dialTestClient(t, ctx, client.Options{URL: there.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	var rest string
	waitFor(t, 20*time.Second, "the end", func() bool {
		res, err := again.ReadSandbox(ctx, protocol.SandboxReadRequest{ID: id, Offset: offset + int64(len(rest)), WaitMs: 1000})
		if err != nil {
			t.Fatal(err)
		}
		rest += string(res.Data)
		if res.End && (res.Job.ExitCode == nil || *res.Job.ExitCode != 5) {
			t.Errorf("job = %+v", res.Job)
		}
		return res.End
	})
	if rest != "after\n" {
		t.Errorf("the rest is %q", rest)
	}
}
