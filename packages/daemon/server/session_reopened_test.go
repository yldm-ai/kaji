//go:build !js

package server

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A pull request that was closed can be opened again. Until that is known, a session with another one that is merged would count as over and be archived with its work open.
func TestAReopenedPullRequestKeepsItsSession(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake gh is a shell script")
	}
	bin := t.TempDir()
	state := filepath.Join(bin, "state")
	set := func(s string) {
		t.Helper()
		if err := os.WriteFile(state+".new", []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(state+".new", state); err != nil {
			t.Fatal(err)
		}
	}
	set("CLOSED")
	script := `#!/bin/sh
case "$1 $2" in
"api graphql")
  echo read >> "STATE.reads"
  printf 'HTTP/2.0 200 OK\r\n\r\n{"data":{"repository":{"pullRequest":{"state":"%s","headRefOid":"a1","reviewDecision":null,"statusCheckRollup":null,"comments":{"nodes":[]},"reviews":{"nodes":[]},"reviewThreads":{"nodes":[]}}}}}\n' "$(cat "STATE")"
  ;;
*) echo "unsupported: $*" >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(strings.ReplaceAll(script, "STATE", state)), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	mock := providers.NewMockProvider()
	mock.StepDelay = time.Millisecond
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{mock}, ChangeRequestPollInterval: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	a := finishedIn(t, d, t.TempDir())
	const pull = "https://github.com/acme/app/pull/"
	linkPR(t, d, a.ID, pull+"6", "closed", "")
	done, _ := protocol.ParseChangeRequestURL(pull + "7")
	if err := d.store.SaveSessionPRRef(protocol.SessionPRRef{SessionID: a.ID, Origin: protocol.SessionPRRefCreated, FirstSeenAt: time.Now(), ChangeRequestRef: done, Status: &protocol.ChangeRequestStatus{State: "merged", MergeCommit: "c1"}}); err != nil {
		t.Fatal(err)
	}
	d.cr.syncPRRefs()
	stored := func(url string) string {
		refs, err := d.store.ListSessionPRRefsByURL(url)
		if err != nil || len(refs) != 1 || refs[0].Status == nil {
			t.Fatalf("%s: %+v, %v", url, refs, err)
		}
		return refs[0].Status.State
	}
	if got := d.cr.poller.Keys(); len(got) != 1 || got[0] != "closed:"+pull+"6" {
		t.Fatalf("followed = %q", got)
	}
	set("OPEN")
	waitFor(t, 30*time.Second, "the pull request to be seen open again", func() bool { return stored(pull+"6") == "open" })
	archivePass(t, d, 2*time.Hour)
	if got, _ := d.sessions.Get(a.ID); got.Archived {
		t.Fatal("a session with an open pull request was archived")
	}

	// It is followed as closely as any open one again.
	set("MERGED")
	waitFor(t, 30*time.Second, "the merge to be seen", func() bool { return stored(pull+"6") == "merged" })
}

// A creation that was cut off removes the folder of a workspace that was never registered. A store that cannot be read does not say that.
func TestAWorkspaceThatCannotBeReadCountsAsThere(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	d := &Daemon{store: st}
	if d.workspaceExists("ws-1") {
		t.Error("a workspace nobody made is there")
	}
	if _, err := st.SaveWorkspace(protocol.Workspace{ID: "ws-1", Cwd: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if !d.workspaceExists("ws-1") {
		t.Error("the workspace is not there")
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if !d.workspaceExists("ws-2") {
		t.Error("a workspace that could not be looked up counts as gone")
	}
}
