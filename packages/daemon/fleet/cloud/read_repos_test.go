//go:build !js

package cloud

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestNodesReadPrivateModules: a node gets a token of its own for each owner of cloud_pool.read_repos, the next one before it ends, and none for what it opens for work.
func TestNodesReadPrivateModules(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		tokens := func() []string { defer w.lock()(); return slices.Clone(w.read) }
		scripts := func(text string) (n int) {
			defer w.lock()()
			for _, s := range w.scripts {
				if strings.Contains(s, text) {
					n++
				}
			}
			return n
		}
		w.set(func() {
			w.pool.GitHubApp = protocol.CloudGitHubApp{ID: 7, KeyFile: "/key.pem"}
			w.pool.ReadRepos = &[]string{"Tools/Voice", "acme/app", "acme/private"}
		})
		n := order(t, m, protocol.CloudNodeSpec{Repo: testRepo, Image: "base", IdleMinutes: protocol.CloudIdleNever}, "")
		pass(time.Minute)
		if s := onlyNode(t, m, protocol.CloudNodeReady).Missing; s != "" || !slices.Equal(tokens(), []string{"acme/private", "Tools/Voice"}) || scripts("ghs_read_1") != 1 {
			t.Fatalf("missing %q, tokens %q", s, tokens())
		}
		pass(28 * time.Minute)
		if got := tokens(); len(got) != 2 {
			t.Fatalf("renewed too early: %q", got)
		}
		pass(5 * time.Minute)
		if got := tokens(); len(got) != 4 || scripts("ghs_read_3") != 1 || scripts("read-repos") != 1 {
			t.Fatalf("tokens %q, Git set up %d times", got, scripts("read-repos"))
		}
		// The last tokens go on working for a while, and the reason comes once they do not.
		w.set(func() { w.readErr = appRefusal("the GitHub App 7 is not installed on Tools/Voice") })
		pass(40 * time.Minute)
		if s := onlyNode(t, m, protocol.CloudNodeReady).Missing; s != "" {
			t.Fatalf("missing %q", s)
		}
		pass(30 * time.Minute)
		if s := onlyNode(t, m, protocol.CloudNodeReady).Missing; !strings.Contains(s, "cannot read Tools/Voice, acme/private: the GitHub App 7") {
			t.Fatalf("missing %q", s)
		}
		w.set(func() { w.readErr = nil })
		pass(7 * time.Minute)
		if s := onlyNode(t, m, protocol.CloudNodeReady).Missing; s != "" {
			t.Fatalf("missing %q", s)
		}
		// Work for one of them opens it for writing, and Git no longer uses the token that only reads.
		if err := m.OpenProject(t.Context(), n.HostID, "acme/private", func(string) {}); err != nil {
			t.Fatal(err)
		}
		before := len(tokens())
		if scripts("read-repos") != 2 {
			t.Fatalf("Git set up %d times", scripts("read-repos"))
		}
		if err := m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID, Force: true}); err != nil {
			t.Fatal(err)
		}
		pass(time.Minute)
		defer w.lock()()
		if len(w.read) != before || !slices.ContainsFunc(w.ended, func(s string) bool { return strings.HasPrefix(s, "ghs_read_") }) {
			t.Fatalf("tokens %q, ended %q", w.read, w.ended)
		}
	})
}

// TestAFailedSetupOfReadsIsDoneAgain: a token that did not reach the node ends at once, and is in no message.
func TestAFailedSetupOfReadsIsDoneAgain(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() {
			w.pool.GitHubApp = protocol.CloudGitHubApp{ID: 7, KeyFile: "/key.pem"}
			w.pool.ReadRepos = &[]string{"acme/private"}
			w.readScriptErr = errors.New("lost the link after ghs_read_0")
		})
		order(t, m, protocol.CloudNodeSpec{Repo: testRepo, Image: "base", IdleMinutes: protocol.CloudIdleNever}, "")
		pass(time.Minute)
		if s := onlyNode(t, m, protocol.CloudNodeReady).Missing; !strings.Contains(s, "cannot read acme/private: lost the link after [token].") {
			t.Fatalf("missing %q", s)
		}
		w.set(func() { w.readScriptErr = nil })
		pass(7 * time.Minute)
		if s := onlyNode(t, m, protocol.CloudNodeReady).Missing; s != "" {
			t.Fatalf("missing %q", s)
		}
		defer w.lock()()
		if !slices.Contains(w.ended, "ghs_read_0") || slices.Contains(w.ended, fmt.Sprintf("ghs_read_%d", len(w.read)-1)) {
			t.Fatalf("ended %q", w.ended)
		}
	})
}

// TestGitReadsEachOwnerWithItsToken runs the scripts in a real shell with Git.
func TestGitReadsEachOwnerWithItsToken(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("nodes run Linux")
	}
	home := t.TempDir()
	env := []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0"}
	ask := func(path string) string {
		return shell(t, "printf 'protocol=https\\nhost=github.com\\npath="+path+"\\n\\n' | git credential fill 2>&1 || :\n", env...)
	}
	// The sign-in for all of github.com answers first unless it is dropped.
	shell(t, `git config --global credential.https://github.com.helper '!f() { [ "$1" != get ] || printf "username=x\npassword=ghs_push\n"; }; f'`+"\n", env...)
	setUp := func(byOwner map[string][]string) { shell(t, helperScript("read", byOwner), env...) }
	setUp(map[string][]string{"tools": {"Tools/Voice"}, "acme": {"acme/lib"}})
	for _, end := range []string{"1", "2"} {
		shell(t, tokenFiles("read", map[string]GitHubToken{"tools": {Value: "ghs_tools" + end}, "acme": {Value: "ghs_acme" + end}}), env...)
		for path, want := range map[string]string{"Tools/Voice": "ghs_tools" + end, "Tools/Voice.git": "ghs_tools" + end, "acme/lib": "ghs_acme" + end, "acme/app": "ghs_push", "Tools/Voice2": "ghs_push"} {
			if out := ask(path); !strings.Contains(out, "password="+want+"\n") {
				t.Errorf("%s: %s, want %s", path, out, want)
			}
		}
	}
	if info, err := os.Stat(filepath.Join(home, ".config", "kaji-node", "read", "acme")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("%v, %v", info, err)
	}
	setUp(map[string][]string{"acme": {"acme/lib"}})
	if out := ask("Tools/Voice"); !strings.Contains(out, "password=ghs_push\n") {
		t.Fatalf("still set up: %s", out)
	}
	if out := ask("acme/lib"); !strings.Contains(out, "password=ghs_acme2\n") {
		t.Fatalf("lost: %s", out)
	}
}
