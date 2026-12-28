//go:build !js

package workspaces

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// OpenPaths covers what the file manager hands the app and what is dropped on the sidebar: a folder gets one workspace however often and by whichever link it comes, a file opens in the workspace that contains it, one outside stays closed until its folder is added, and nothing goes to another computer.
func OpenPaths(t *testing.T) {
	d, remote := fixture.StartTestDaemon(t), fixture.StartTestDaemon(t)
	base, err := os.MkdirTemp("/tmp", "open-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	if base, err = filepath.EvalSymlinks(base); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"storefront/src/app.ts", "desk/notes.txt", "papers/letter.txt"} {
		writeTreeFile(t, base, rel, "text of "+rel+"\n")
	}
	for link, to := range map[string]string{"desk-link": "desk", "storefront/letter.txt": "papers/letter.txt"} {
		if err := os.Symlink(filepath.Join(base, to), filepath.Join(base, link)); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	here, there := fixture.DialTestDaemon(t, d), fixture.DialTestDaemon(t, remote)
	shop, err := here.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: filepath.Join(base, "storefront"), Title: "Storefront"})
	if err != nil {
		t.Fatal(err)
	}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return fixture.RootOf(cx, st)
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:ws-row-"+shop.Workspace.ID, 8*time.Second)
	folders := func() []string {
		t.Helper()
		list, err := here.ListWorkspaces(ctx, false)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, w := range list {
			rel, _ := filepath.Rel(base, w.Cwd)
			out = append(out, rel)
		}
		slices.Sort(out)
		return out
	}
	shown := func() string {
		if ws := st.SelectedWorkspace(); ws != nil {
			return ws.Cwd
		}
		return ""
	}
	open := func(rel string) { app.Launch(nsgotest.Launch{Files: []string{filepath.Join(base, rel)}}) }

	// 1. A folder dropped on the sidebar gets a workspace, and only one.
	app.DropFiles("id:left-sidebar", fileURL(base, "desk"))
	fixture.WaitState(t, app, 15*time.Second, func() bool { return shown() == filepath.Join(base, "desk") })
	app.Post(func() { st.SelectWorkspace(shop.Workspace.ID) })
	app.DropFiles("id:left-sidebar", fileURL(base, "desk-link"))
	fixture.WaitState(t, app, 15*time.Second, func() bool { return shown() == filepath.Join(base, "desk") })
	if got := folders(); !slices.Equal(got, []string{"desk", "storefront"}) {
		t.Fatalf("the workspaces are in %q", got)
	}

	// 2. A file opens where it lies.
	open("storefront/src/app.ts")
	fixture.WaitState(t, app, 15*time.Second, func() bool {
		return shown() == filepath.Join(base, "storefront") && st.OpenFilePath.GetUntracked() == "src/app.ts" && st.OpenFileContent.GetUntracked() != ""
	})

	// 3. A link out of a workspace leads to a file outside it, which stays closed until its folder is added.
	open("storefront/letter.txt")
	app.WaitFor("text:No workspace is open for letter.txt", 15*time.Second)
	if got := folders(); len(got) != 2 {
		t.Fatalf("a file outside made a workspace: %q", got)
	}
	if got := fixture.ReadState(app, st.OpenFilePath.GetUntracked); got != "src/app.ts" {
		t.Fatalf("the editor shows %q", got)
	}
	app.Press("text:Add project")
	fixture.WaitState(t, app, 15*time.Second, func() bool { return shown() == filepath.Join(base, "papers") })
	fixture.ExpireToasts(app)

	// 4. Another computer hears nothing of a path of this one.
	app.Post(func() { st.ConnectHost(state.HostEntry{ID: "studio", Name: "Build machine", URL: remote.WSURL()}) })
	fixture.WaitState(t, app, 15*time.Second, func() bool { return st.ActiveHostID.GetUntracked() == "studio" && st.Client() != nil })
	app.DropFiles("id:left-sidebar", fileURL(base, "desk"))
	app.WaitFor("text:/^desk is on this computer/", 5*time.Second)
	if list, err := there.ListWorkspaces(ctx, false); err != nil || len(list) != 0 {
		t.Fatalf("the other computer has %d workspaces: %v", len(list), err)
	}
}
