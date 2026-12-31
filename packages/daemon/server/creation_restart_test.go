//go:build !js

package server

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// cutCreation leaves a receipt and a journal as a daemon does that is stopped while it makes the workspace of in.
func cutCreation(t *testing.T, svc *creationService, in creationInput) (identity string) {
	t.Helper()
	identity = creationIdentity(in.kind, in.key)
	rec := store.CreationReceipt{Fingerprint: digestJSON(in.request), InFlight: protocol.CreationStageWorkspace, Snapshot: initialCreationSnapshot(in)}
	if err := svc.store.SaveCreationReceipt(identity, rec); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(svc.journalPath(identity), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	return identity
}

func TestCreationServiceRunsACutCreationAgain(t *testing.T) {
	for name, failed := range map[string]error{"nothing left": nil, "in doubt": errors.New("somebody works in it")} {
		t.Run(name, func(t *testing.T) {
			svc, st := newTestCreationService(t)
			f := newFakeCreation()
			in := f.input("cut", "req")
			identity := cutCreation(t, svc, in)
			decide := make(chan struct{})
			svc.recoverCut(in.workspaceExists, func(_ context.Context, journal *os.File) error {
				<-decide
				return failed
			})

			followed := make(chan protocol.CreationSnapshot, 8)
			snap, unsubscribe, err := svc.subscribe(in.kind, in.key, func(s protocol.CreationSnapshot) { followed <- s }, in.workspaceExists, in.sessionExists)
			if err != nil || snap == nil || snap.Phase.Terminal() {
				t.Fatalf("before it is decided: %+v, %v", snap, err)
			}
			defer unsubscribe()
			type result struct {
				snap protocol.CreationSnapshot
				err  error
			}
			done := make(chan result, 1)
			go func() {
				snap, err := svc.create(context.Background(), in, nil)
				done <- result{snap, err}
			}()
			select {
			case r := <-done:
				t.Fatalf("it did not wait: %+v", r)
			case <-time.After(50 * time.Millisecond):
			}
			close(decide)
			r := <-done
			if r.err != nil {
				t.Fatal(r.err)
			}
			if first := <-followed; first.Phase != protocol.CreationFailed || first.OutcomeUnknown != (failed != nil) {
				t.Errorf("a follower was told %+v", first)
			}
			if failed == nil && (r.snap.Phase != protocol.CreationCompleted || f.provisions.Load() != 1) {
				t.Errorf("the request sent again: %+v, made %d times", r.snap, f.provisions.Load())
			}
			if failed != nil && (!r.snap.OutcomeUnknown || r.snap.Error != "workspace_request_outcome_unknown" || f.provisions.Load() != 0) {
				t.Errorf("the request sent again: %+v, made %d times", r.snap, f.provisions.Load())
			}
			if _, err := os.Stat(svc.journalPath(identity)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the journal is still there: %v", err)
			}
			if rec, _, err := st.GetCreationReceipt(identity); err != nil || !rec.Snapshot.Phase.Terminal() {
				t.Errorf("receipt %+v, %v", rec, err)
			}
		})
	}
}

// A daemon that is stopped before it could decide leaves the creation to the one after it.
func TestCreationServiceLeavesACutCreationToTheNextDaemon(t *testing.T) {
	svc, st := newTestCreationService(t)
	in := newFakeCreation().input("cut", "req")
	identity := cutCreation(t, svc, in)
	svc.recoverCut(in.workspaceExists, func(ctx context.Context, _ *os.File) error {
		<-ctx.Done()
		return ctx.Err()
	})
	svc.close()
	if snap, err := svc.create(context.Background(), in, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("created %+v, %v", snap, err)
	}
	if rec, _, err := st.GetCreationReceipt(identity); err != nil || rec.Snapshot.Phase.Terminal() || rec.InFlight != protocol.CreationStageWorkspace {
		t.Fatalf("receipt %+v, %v", rec, err)
	}

	next := newCreationService(st, svc.journals, slog.Default())
	next.recoverCut(in.workspaceExists, func(context.Context, *os.File) error { return nil })
	if snap, err := next.create(context.Background(), in, nil); err != nil || snap.Phase != protocol.CreationCompleted {
		t.Fatalf("the next daemon: %+v, %v", snap, err)
	}
}

// A daemon that did not wait for the cleanup closes its store while the creation still ends, so whether its workspace is registered cannot be looked up any more. That is no unknown outcome, which would be final.
func TestCreationServiceDecidesNothingAfterTheStoreClosed(t *testing.T) {
	svc, st := newTestCreationService(t)
	svc.grace = 0
	f := newFakeCreation()
	in := f.input("cut", "req")
	again, exists := in.provision, in.workspaceExists
	started, end := make(chan struct{}), make(chan struct{})
	in.provision = func(context.Context, string) (protocol.Workspace, error) {
		close(started)
		<-end
		return protocol.Workspace{}, creationRejectedError{errors.New("creating the worktree was stopped before it finished")}
	}
	in.workspaceExists = func(string) bool { return true }
	done := make(chan protocol.CreationSnapshot, 1)
	go func() {
		snap, _ := svc.create(context.Background(), in, nil)
		done <- snap
	}()
	<-started
	svc.close()
	close(end)
	if snap := <-done; snap.Phase != protocol.CreationFailed {
		t.Errorf("the stopped creation ended as %+v", snap)
	}
	identity := creationIdentity(in.kind, in.key)
	if rec, _, err := st.GetCreationReceipt(identity); err != nil || rec.Snapshot.Phase.Terminal() || rec.InFlight != protocol.CreationStageWorkspace {
		t.Fatalf("receipt %+v, %v", rec, err)
	}

	in.provision, in.workspaceExists = again, exists
	next := newCreationService(st, svc.journals, slog.Default())
	next.recoverCut(in.workspaceExists, func(context.Context, *os.File) error { return nil })
	if snap, err := next.create(context.Background(), in, nil); err != nil || snap.Phase != protocol.CreationCompleted {
		t.Fatalf("the next daemon: %+v, %v", snap, err)
	}
}

// The daemon is gone before it has cleaned up. The next one does that and runs the request again, but only when it is certain what the creation made.
func TestCutOffWorkspaceCreationGoesOnInTheNextDaemon(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hook is a shell script")
	}
	for name, theirs := range map[string]bool{"new branch": false, "branch that was there": true} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			repo := filepath.Join(t.TempDir(), "shop")
			if err := os.Mkdir(repo, 0o755); err != nil {
				t.Fatal(err)
			}
			gitT(t, repo, "init", "--quiet", "-b", "main")
			gitT(t, repo, "config", "user.email", "test@kaji.dev")
			gitT(t, repo, "config", "user.name", "Kaji Test")
			gitT(t, repo, "commit", "--quiet", "--allow-empty", "-m", "initial")
			if theirs {
				gitT(t, repo, "checkout", "--quiet", "-b", "feat/demo")
				gitT(t, repo, "commit", "--quiet", "--allow-empty", "-m", "theirs")
				gitT(t, repo, "checkout", "--quiet", "main")
			}
			hooks := t.TempDir()
			started, hook := filepath.Join(hooks, "started"), filepath.Join(hooks, "post-checkout")
			if err := os.WriteFile(hook, []byte("#!/bin/sh\ntouch '"+started+"'\nsleep 50\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			gitT(t, repo, "config", "core.hooksPath", hooks)
			home := t.TempDir()
			start := func() (*Daemon, *client.Client) {
				d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(d.Close)
				return d, dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
			}
			d, cl := start()
			req := protocol.CreateWorkspaceRequest{Cwd: repo, Title: "Demo", CreateWorktree: true, BranchName: "feat/demo", IdempotencyKey: "cut-off"}
			failed := make(chan error, 1)
			go func() {
				_, err := cl.CreateWorkspace(ctx, req)
				failed <- err
			}()
			waitFor(t, 20*time.Second, "the hook to start", func() bool { _, err := os.Stat(started); return err == nil })
			d.creationService().grace = 0
			d.Close()
			if err := <-failed; !errors.Is(err, client.ErrConnectionLost) {
				t.Fatalf("error = %v, want the lost connection that makes the client send the request again", err)
			}
			if err := os.Remove(hook); err != nil {
				t.Fatal(err)
			}
			_, cl = start()
			resp, err := cl.CreateWorkspace(ctx, req)
			if err != nil || resp.Workspace.Branch != "feat/demo" || resp.Workspace.Kind != protocol.WorkspaceKindWorktree {
				t.Fatalf("the request sent again: %+v, %v", resp.Workspace, err)
			}
			if subject := strings.TrimSpace(gitT(t, resp.Workspace.Cwd, "log", "-1", "--format=%s")); (subject == "theirs") != theirs {
				t.Errorf("the worktree is at %q", subject)
			}
			if left, err := os.ReadDir(filepath.Join(home, "creations")); err != nil || len(left) != 0 {
				t.Errorf("journals %v, %v", left, err)
			}
		})
	}
}
