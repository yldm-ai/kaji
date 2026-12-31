//go:build !js

package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestARestackThatCannotBeCheckedSaysSo has a session restack a checkout that Git no longer reads afterwards: the chat says that nobody compared the result, and where the old commits are.
func TestARestackThatCannotBeCheckedSaysSo(t *testing.T) {
	for _, name := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+name+"_NAME", "Kaji Test")
		t.Setenv("GIT_"+name+"_EMAIL", "test@example.com")
	}
	d := startTestDaemon(t, t.TempDir())
	prov := &shipScriptProvider{}
	d.providers().Register(prov)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL()}, client.EventHandlers{})

	repo := t.TempDir()
	shipGit(t, repo, "init", "-q", "-b", "main")
	for i, branch := range []string{"", "feat/greeting"} {
		if branch != "" {
			shipGit(t, repo, "checkout", "-q", "-b", branch)
		}
		if err := os.WriteFile(filepath.Join(repo, "greet.go"), []byte(strings.Repeat("// greet\n", i+1)), 0o644); err != nil {
			t.Fatal(err)
		}
		shipGit(t, repo, "add", "-A")
		shipGit(t, repo, "commit", "-q", "-m", "greet")
	}
	created, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo})
	if err != nil {
		t.Fatal(err)
	}
	ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: created.Workspace.ID, Cwd: repo, Config: protocol.SessionConfig{Provider: "shipscript"}})
	if err != nil {
		t.Fatal(err)
	}
	prov.setScript(func(cwd string) error {
		return os.Rename(filepath.Join(cwd, ".git", "HEAD"), filepath.Join(cwd, ".git", "HEAD.away"))
	})
	resp, err := cl.RestackWorkspace(ctx, protocol.WorkspaceRestackRequest{WorkspaceID: created.Workspace.ID})
	if err != nil {
		t.Fatal(err)
	}
	waitShip(t, "the restack to end", func() bool {
		_, ok, err := d.store.GetRestack(resp.Restack.ID)
		return err == nil && !ok
	})
	rows, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: ag.ID})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows.Rows {
		if row.Item.Type == protocol.TimelineNotification && row.Item.Severity == "warning" && strings.Contains(row.Item.Text, resp.Restack.BackupRef) {
			return
		}
	}
	t.Error("the chat does not say that the restack was not checked")
}
