//go:build !js

package cloud

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var testApp = protocol.CloudGitHubApp{ID: 7, KeyFile: "/key.pem"}

// TestNodesWithTheAppAddNoDeployKey: GitHub mails the owner of a repository for each key, so many nodes and many repositories must not add one.
func TestNodesWithTheAppAddNoDeployKey(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.pool.GitHubApp, w.pool.Projects = testApp, &[]string{"acme/lib"} })
		n := order(t, m, protocol.CloudNodeSpec{Repo: testRepo, Image: "base", IdleMinutes: protocol.CloudIdleNever}, "")
		pass(time.Minute)
		if err := m.OpenRepos(t.Context(), n.HostID, []string{"other/tool", "acme/web"}); err != nil {
			t.Fatal(err)
		}
		if err := m.OpenProject(t.Context(), n.HostID, "acme/shop", func(string) {}); err != nil {
			t.Fatal(err)
		}
		pass(3 * time.Hour)
		if s := onlyNode(t, m, protocol.CloudNodeReady).Missing; strings.Contains(s, "cannot push") {
			t.Fatalf("missing %q", s)
		}
		if err := m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID, Force: true}); err != nil {
			t.Fatal(err)
		}
		pass(time.Minute)
		defer w.lock()()
		if w.keysAdded != 0 || !slices.Contains(w.pushes, "acme/app acme/lib acme/web acme/shop") || !slices.Contains(w.pushes, "other/tool") {
			t.Fatalf("%d deploy keys, Git has tokens for %q", w.keysAdded, w.pushes)
		}
	})
}

// TestWorkForAnotherOwnerLeavesPushesAlone: the token of gh is for one owner at a time, and a session that works for the one before still pushes.
func TestWorkForAnotherOwnerLeavesPushesAlone(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.pool.GitHubApp = testApp })
		n := order(t, m, protocol.CloudNodeSpec{Repo: testRepo, Image: "base", IdleMinutes: protocol.CloudIdleNever}, "")
		pass(time.Minute)
		if err := m.OpenRepos(t.Context(), n.HostID, []string{"other/tool"}); err != nil {
			t.Fatal(err)
		}
		on := m.byHost(n.HostID)
		for range 24 {
			pass(5 * time.Minute)
			on.prepare.Lock()
			for owner, repo := range map[string]string{"acme": "acme/app", "other": "other/tool"} {
				if token := on.pushes[owner]; !token.Pushes(repo) || time.Until(token.ExpiresAt) < 20*time.Minute {
					t.Fatalf("Git cannot go on pushing to %s: %+v", repo, token)
				}
			}
			on.prepare.Unlock()
		}
	})
}

// TestNodeSaysWhereItCannotPush: the app may change while the node lives.
func TestNodeSaysWhereItCannotPush(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.pool.GitHubApp, w.appReads = testApp, true })
		n := order(t, m, protocol.CloudNodeSpec{Repo: testRepo, Image: "base", IdleMinutes: protocol.CloudIdleNever}, "")
		pass(time.Minute)
		check := func(when, want string) {
			t.Helper()
			if s := onlyNode(t, m, protocol.CloudNodeReady).Missing; want == "" && s != "" || strings.Count(s, want) != 1 && want != "" {
				t.Fatalf("%s: missing %q, want %q", when, s, want)
			}
		}
		check("the app only reads", "cannot push to acme/app: the GitHub App may not write there")
		w.set(func() { w.appReads = false })
		pass(7 * time.Minute)
		check("the app writes", "")
		w.set(func() { w.appErr = errors.New("GitHub is down") })
		pass(7 * time.Minute)
		check("the token still works", "")
		w.set(func() { w.appErr = appRefusal("not installed") })
		pass(7 * time.Minute)
		check("the app is gone", "cannot push to acme/app: not installed.")
		w.set(func() { w.appErr = nil })
		pass(7 * time.Minute)
		check("the app is back", "")
		w.set(func() { w.appLacks = "acme/lib" })
		if err := m.OpenProject(t.Context(), n.HostID, "acme/lib", func(string) {}); err != nil {
			t.Fatal(err)
		}
		check("another repository without the app", "cannot push to acme/lib: the GitHub App 7 is not installed there.")
	})
}

// TestKeysFromBeforeTheAppStay: a node that lives through the change goes on working with tokens, and its keys end with it.
func TestKeysFromBeforeTheAppStay(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		n := order(t, m, protocol.CloudNodeSpec{Repo: testRepo, Image: "base", IdleMinutes: protocol.CloudIdleNever}, "")
		pass(time.Minute)
		keys := func() int { defer w.lock()(); return len(w.deployKeys) }
		if keys() != 1 {
			t.Fatalf("%d keys", keys())
		}
		w.set(func() { w.pool.GitHubApp = testApp })
		pass(7 * time.Minute)
		rec := m.record(m.byHost(n.HostID))
		if keys() != 1 || rec.DeployRepos != "acme/app" || rec.Node.Missing != "" {
			t.Fatalf("%d keys, record %+v", keys(), rec)
		}
		if !m.byHost(n.HostID).pushes["acme"].Pushes("acme/app") {
			t.Fatal("Git has no token to push with")
		}
		if err := m.OpenProject(t.Context(), n.HostID, testRepo, func(s string) { t.Errorf("said %q", s) }); err != nil {
			t.Fatal(err)
		}
		if err := m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID, Force: true}); err != nil {
			t.Fatal(err)
		}
		pass(5 * time.Minute)
		if keys() != 0 {
			t.Fatalf("%d keys outlast the node", keys())
		}
		defer w.lock()()
		if w.keysAdded != 1 {
			t.Fatalf("%d keys added", w.keysAdded)
		}
	})
}

func TestOpenedRepos(t *testing.T) {
	rec := store.CloudNodeRecord{DeployRepos: "acme/app", AppRepos: "acme/lib acme/app"}
	openWithApp(&rec, "acme/app")
	openWithApp(&rec, "acme/web")
	if got := openedRepos(rec); !slices.Equal(got, []string{"acme/app", "acme/lib", "acme/web"}) {
		t.Fatal(got)
	}
}

// TestGitPushesWithTheTokenOfTheOwner runs the scripts in a real shell with Git, on a node that had deploy keys.
func TestGitPushesWithTheTokenOfTheOwner(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("nodes run Linux")
	}
	home, bin := t.TempDir(), t.TempDir()
	// Only what the scripts need, so that no installed gh answers.
	for _, name := range []string{"sh", "git", "grep", "sed", "head", "mkdir", "mv", "chmod", "mktemp", "base64", "rm", "cp", "cat", "cmp", "env", "sort", "touch"} {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	env := []string{"HOME=" + home, "PATH=" + bin, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0"}
	shell(t, `git config --global core.sshCommand "$HOME/.config/kaji-node/git-ssh"
for r in acme/app Acme/App; do git config --global --add url."git@github.com:acme/app".insteadOf "https://github.com/$r"; done
git config --global url."https://mirror.example/".insteadOf https://go.example/
`, env...)
	sign, err := ghScript(GitHubToken{GitHubAccess: GitHubAccess{Login: "acme-nodes[bot]"}, Value: "ghs_gh"})
	if err != nil {
		t.Fatal(err)
	}
	shell(t, sign, env...)
	byOwner := map[string][]string{"acme": {"acme/app", "Acme/App"}, "other": {"other/tool"}}
	for _, end := range []string{"1", "2"} {
		shell(t, gitHubOverHTTPS+helperScript("push", byOwner)+tokenFiles("push", map[string]GitHubToken{"acme": {Value: "ghs_acme" + end}, "other": {Value: "ghs_other" + end}}), env...)
		for path, want := range map[string]string{"acme/app": "ghs_acme" + end, "Acme/App.git": "ghs_acme" + end, "other/tool.git": "ghs_other" + end, "acme/application": "ghs_gh"} {
			out := shell(t, "printf 'protocol=https\\nhost=github.com\\npath="+path+"\\n\\n' | git credential fill\n", env...)
			if !strings.Contains(out, "username=x-access-token\npassword="+want+"\n") {
				t.Errorf("%s: %s, want %s", path, out, want)
			}
		}
	}
	for _, address := range []string{"git@github.com:Acme/App.git", "ssh://git@github.com/Acme/App.git", "https://github.com/Acme/App.git"} {
		if out := strings.TrimSpace(shell(t, "git ls-remote --get-url "+address+"\n", env...)); out != "https://github.com/Acme/App.git" {
			t.Errorf("%s goes to %s", address, out)
		}
	}
	out := shell(t, "git config --global --list\n", env...)
	if strings.Contains(out, "sshcommand") || strings.Count(out, "url.https://github.com/.insteadof") != 2 || !strings.Contains(out, "mirror.example") {
		t.Fatalf("%s", out)
	}
	for path, want := range map[string]os.FileMode{"push/acme": 0o600, "git-token": 0o700} {
		if info, err := os.Stat(filepath.Join(home, ".config", "kaji-node", path)); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v, %v", path, info, err)
		}
	}
}
