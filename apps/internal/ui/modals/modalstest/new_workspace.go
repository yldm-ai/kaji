//go:build !js && !windows

package modalstest

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SlowWorkspace is the new workspace dialog over an open workspace, on a host whose git takes as long for a worktree as the test wants.
type SlowWorkspace struct {
	*nsgotest.App
	State *state.AppState
	// repo is where the worktree comes from, and gate the file its creation waits for.
	repo, gate string
	// Other is a second workspace, that the user can go to.
	Other string
	// Launch is what the worktree's creation starts, "" for a chat.
	Launch string
}

// StartSlowWorkspace opens the app on that host, with dialog and the notices of the app on the screen.
func StartSlowWorkspace(t *testing.T, idiom core.Idiom, dialog Mount) *SlowWorkspace {
	t.Helper()
	t.Setenv("KAJI_METADATA_GENERATION", "manual")
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	r := &SlowWorkspace{repo: filepath.Join(t.TempDir(), "billing"), gate: filepath.Join(t.TempDir(), "go")}
	for _, args := range [][]string{{"init", "-q", r.repo}, {"-C", r.repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "start"}} {
		if out, err := exec.Command(git, args...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	bin := t.TempDir()
	script := "#!/bin/sh\nif [ \"$1 $2\" = 'worktree add' ]; then while [ ! -e '" + r.gate + "' ]; do sleep 0.05; done; fi\nexec '" + git + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientID: "new-workspace-test"}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	open, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Open"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Notes"})
	if err != nil {
		t.Fatal(err)
	}
	r.Other = other.Workspace.ID

	size := core.Size{Width: 1100, Height: 860}
	if idiom == core.IdiomPhone {
		size = core.Size{Width: 390, Height: 844}
	}
	r.App = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(theme.CampusTheme(""))
		r.State = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{dialog(cx, r.State), ui.Toasts{Toaster: r.State.Toasts}}}
	}, nsgotest.Size(size.Width, size.Height), nsgotest.Idiom(idiom), nsgotest.Environment(core.Environment{Idiom: idiom, Locale: "en"}))
	r.WaitUntil(30*time.Second, func() bool {
		return r.State.ConnStatus.GetUntracked() == "connected" && len(r.State.Workspaces.GetUntracked()) == 2
	})
	r.Post(func() { r.State.SelectWorkspace(open.Workspace.ID) })
	r.Settle()
	return r
}

// SetOpen opens or closes the dialog.
func (r *SlowWorkspace) SetOpen(open bool) {
	r.Post(func() { r.State.NewWorkspaceOpen.Set(open) })
	if open {
		r.WaitFor("id:new-ws-submit", 5*time.Second)
	} else {
		r.WaitForGone("id:new-ws-submit", 5*time.Second)
	}
}

// SubmitWorktree asks for a worktree named Invoices and closes the dialog while git is at work.
func (r *SlowWorkspace) SubmitWorktree() {
	r.SetOpen(true)
	r.Type("id:new-ws-path", r.repo)
	r.Type("id:new-ws-title", "Invoices")
	r.Press("id:new-ws-worktree-switch")
	if r.Launch != "" {
		r.Post(func() { r.State.Shell.NewWorkspaceLaunch.Set(r.Launch) })
		r.Settle()
	}
	r.Press("id:new-ws-submit")
	r.WaitUntil(5*time.Second, func() bool { return r.State.WorkspaceCreation.GetUntracked() != nil })
	r.SetOpen(false)
}

// Finish lets git go on and waits until the workspace is there.
func (r *SlowWorkspace) Finish(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(r.gate, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	r.WaitUntil(30*time.Second, func() bool { return r.State.WorkspaceCreation.GetUntracked() == nil })
	r.Settle()
}

// Selected is the title of the workspace the user is in.
func (r *SlowWorkspace) Selected() string {
	if w := r.State.SelectedWorkspace(); w != nil {
		return w.Title
	}
	return ""
}
