//go:build !js

package server_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCrossHostRemoteDirectorySyncPushAndPull(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Start two independent daemons (Daemon A = local, Daemon B = remote host).
	daemonA, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("start daemon A: %v", err)
	}
	defer daemonA.Close()

	daemonB, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("start daemon B: %v", err)
	}
	defer daemonB.Close()

	clA := client.New(client.Options{
		URL:        daemonA.WSURL(),
		ClientType: protocol.ClientCLI,
	}, client.EventHandlers{})
	if err := clA.Connect(ctx); err != nil {
		t.Fatalf("dial daemon A: %v", err)
	}
	defer clA.Close()

	remoteHost, err := clA.AddHubHost(ctx, protocol.ConnectedHost{
		Name: "Build Box B",
		URL:  daemonB.WSURL(),
	})
	if err != nil {
		t.Fatalf("register remote host: %v", err)
	}

	dirA := t.TempDir()
	dirB := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dirA, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirA, "sub", "app.go"), []byte("package main\n// v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirB, "stale.txt"), []byte("remove-me"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Push A -> B with DeleteExtra.
	pushRes, err := clA.SyncDirectory(ctx, protocol.DirectorySyncRequest{
		SourceDir:    dirA,
		TargetDir:    dirB,
		TargetHostID: remoteHost.ID,
		Direction:    "push",
		DeleteExtra:  true,
	})
	if err != nil {
		t.Fatalf("remote push failed: %v", err)
	}
	if !pushRes.Remote || pushRes.HostName != "Build Box B" || len(pushRes.Copied) != 1 || len(pushRes.Deleted) != 1 {
		t.Fatalf("unexpected remote push result: %+v", pushRes)
	}
	gotB, err := os.ReadFile(filepath.Join(dirB, "sub", "app.go"))
	if err != nil || string(gotB) != "package main\n// v1\n" {
		t.Fatalf("remote pushed file mismatch: %q err=%v", string(gotB), err)
	}
	if _, err := os.Stat(filepath.Join(dirB, "stale.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected stale.txt deleted on remote host")
	}

	// 2. Second push with identical content should skip via SHA-256 match.
	pushRes2, err := clA.SyncDirectory(ctx, protocol.DirectorySyncRequest{
		SourceDir:    dirA,
		TargetDir:    dirB,
		TargetHostID: remoteHost.ID,
		Direction:    "push",
	})
	if err != nil || pushRes2.Skipped != 1 || len(pushRes2.Copied) != 0 || len(pushRes2.Updated) != 0 {
		t.Fatalf("expected SHA-256 skip on second push, got %+v err=%v", pushRes2, err)
	}

	// 3. Edit on remote B and Pull B -> A.
	if err := os.WriteFile(filepath.Join(dirB, "sub", "app.go"), []byte("package main\n// v2 from remote\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirB, "remote_only.md"), []byte("# Remote"), 0o644); err != nil {
		t.Fatal(err)
	}
	pullRes, err := clA.SyncDirectory(ctx, protocol.DirectorySyncRequest{
		SourceDir:    dirA,
		TargetDir:    dirB,
		TargetHostID: remoteHost.ID,
		Direction:    "pull",
	})
	if err != nil {
		t.Fatalf("remote pull failed: %v", err)
	}
	if len(pullRes.Updated) != 1 || len(pullRes.Copied) != 1 {
		t.Fatalf("unexpected remote pull result: %+v", pullRes)
	}
	gotA, _ := os.ReadFile(filepath.Join(dirA, "sub", "app.go"))
	if string(gotA) != "package main\n// v2 from remote\n" {
		t.Fatalf("pulled file mismatch: %q", string(gotA))
	}
}
