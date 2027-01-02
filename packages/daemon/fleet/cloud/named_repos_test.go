//go:build !js

package cloud

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestNamedRepos(t *testing.T) {
	for text, want := range map[string]string{
		"Fix the login (repo acme/web private).":                       "acme/web",
		"看acme/web仓库，还有 `Acme/Lib`":                                    "acme/web acme/lib",
		"clone https://github.com/acme/web.git, then acme/web#12":      "acme/web",
		"see https://github.com/acme/web/pull/7 and github.com/acme/a": "acme/web acme/a",
		"git@github.com:acme/web.git ssh://git@github.com/acme/b.git":  "acme/web acme/b",
		"https://x-access-token:t@github.com/acme/web":                 "acme/web",
		"other/tool, and/or, src/main.go, https://github.com/other/x":  "",
		"npm i @acme/web; ls /srv/acme/web ./acme/web":                 "",
		"https://gitlab.com/acme/web ghcr.io/acme/web":                 "",
		"acme/.. acme/... acme/":                                       "",
	} {
		if got := strings.Join(NamedRepos(text, []string{"Acme"}), " "); got != want {
			t.Errorf("%q names %q, want %q", text, got, want)
		}
	}
}

// TestWorkOpensTheRepositoriesItNames: a node that was made without a repository can clone, push to and open pull requests in the one that its work names, and loses all of it with the machine.
func TestWorkOpensTheRepositoriesItNames(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() {
			w.pool.GitHubApp = protocol.CloudGitHubApp{ID: 7, KeyFile: "/key.pem"}
			w.foreign = []string{"acme/secret"}
		})
		n := order(t, m, protocol.CloudNodeSpec{Image: "base", IdleMinutes: protocol.CloudIdleNever}, "")
		pass(time.Minute)
		check := func(when string, ok func() bool) {
			t.Helper()
			defer w.lock()()
			if !ok() {
				t.Fatalf("%s: keys %v, tokens %q, ended %q, looked at %q", when, w.deployKeys, w.issued, w.ended, w.looked)
			}
		}
		check("before any work", func() bool { return len(w.deployKeys) == 0 && len(w.issued) == 0 })
		open := func(repos ...string) {
			t.Helper()
			if err := m.OpenRepos(t.Context(), n.HostID, repos); err != nil {
				t.Fatal(err)
			}
		}
		open("acme/secret", "acme/web")
		check("named", func() bool {
			return w.keysAdded == 0 && slices.Equal(w.issued, []string{"acme/web"}) && slices.Equal(w.pushes, []string{"acme/web"})
		})
		if s := onlyNode(t, m, protocol.CloudNodeReady).Missing; s != "" {
			t.Fatalf("missing %q", s)
		}
		// What is settled asks nobody again.
		open("acme/secret", "acme/web")
		check("named again", func() bool {
			return !slices.Contains(w.looked[1:], "acme/secret") && len(w.issued) == 1 && len(w.pushes) == 1
		})
		pass(35 * time.Minute)
		check("renewal", func() bool { return slices.Equal(w.issued, []string{"acme/web", "acme/web"}) })
		if err := m.OpenRepos(t.Context(), "host-1", []string{"acme/web"}); err != nil {
			t.Fatal(err)
		}
		if err := m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID, Force: true}); err != nil {
			t.Fatal(err)
		}
		pass(time.Minute)
		if left := nodesOf(t, m); len(left) != 0 {
			t.Fatalf("nodes %v", left)
		}
		check("gone", func() bool { return w.keysAdded == 0 && slices.Equal(w.ended, []string{"ghs_1", "ghs_push_1"}) })
	})
}

// TestTokenFollowsTheOwnerOfTheWork: a node has one token, for the owner whose repository its work named last, also when the node opens that repository already.
func TestTokenFollowsTheOwnerOfTheWork(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.pool.GitHubApp = protocol.CloudGitHubApp{ID: 7, KeyFile: "/key.pem"} })
		n := order(t, m, protocol.CloudNodeSpec{Repo: testRepo, Image: "base", IdleMinutes: protocol.CloudIdleNever}, "")
		pass(time.Minute)
		want := []string{"acme/app"}
		check := func(when string, err error) {
			t.Helper()
			if got := w.tokensIssued(); err != nil || !slices.Equal(got, want) {
				t.Fatalf("%s: tokens for %q, want %q, %v", when, got, want, err)
			}
		}
		check("new node", nil)
		want = append(want, "other/tool")
		check("another owner", m.OpenRepos(t.Context(), n.HostID, []string{"other/tool"}))
		check("again", m.OpenRepos(t.Context(), n.HostID, []string{"other/tool"}))
		want = append(want, "acme/app")
		check("back by its name", m.OpenRepos(t.Context(), n.HostID, []string{"acme/app"}))
		want = append(want, "other/tool")
		check("the first name counts", m.OpenRepos(t.Context(), n.HostID, []string{"other/tool", "acme/app"}))
		// The node may still refuse the work.
		check("before placement", m.Prepare(t.Context(), n.HostID, testRepo, func(string) {}))
		want = append(want, "acme/app")
		check("back by placement", m.OpenProject(t.Context(), n.HostID, testRepo, func(string) {}))
	})
}

// TestAppOwners: the installations are asked for once in a while only, and an outage does not take them away.
func TestAppOwners(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.appOwners = []string{"guild"} })
		check := func(asked int, want ...string) {
			t.Helper()
			got := m.AppOwners(t.Context())
			defer w.lock()()
			if !slices.Equal(got, want) || w.ownersAsked != asked {
				t.Fatalf("owners %q after %d questions, want %q after %d", got, w.ownersAsked, want, asked)
			}
		}
		check(0)
		w.set(func() { w.pool.GitHubApp = protocol.CloudGitHubApp{ID: 7, KeyFile: "/key.pem"} })
		check(1, "guild")
		check(1, "guild")
		pass(ownersAgain)
		w.set(func() { w.appErr = errors.New("no answer") })
		check(2, "guild")
		w.set(func() { w.appErr, w.appOwners = nil, nil })
		check(3)
	})
}

// TestNamedRepoIsTriedAgain: an outage of GitHub is neither a refusal nor for good.
func TestNamedRepoIsTriedAgain(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		n := order(t, m, protocol.CloudNodeSpec{Image: "base", IdleMinutes: protocol.CloudIdleNever}, "")
		pass(time.Minute)
		w.set(func() { w.gitHubErr = errors.New("no answer") })
		if err := m.OpenRepos(t.Context(), n.HostID, []string{"acme/web"}); err == nil {
			t.Fatal("no error")
		}
		w.set(func() { w.gitHubErr = nil })
		keys := func() int { defer w.lock()(); return len(w.deployKeys) }
		if err := m.OpenRepos(t.Context(), n.HostID, []string{"acme/web"}); err != nil || keys() != 1 {
			t.Fatalf("%d keys, %v", keys(), err)
		}
		w.set(func() { w.pool.GitHub = protocol.CloudGitHubOff })
		if err := m.OpenRepos(t.Context(), n.HostID, []string{"acme/lib"}); err != nil || keys() != 1 {
			t.Fatalf("%d keys although they are off, %v", keys(), err)
		}
	})
}

// TestLongWorkKeepsItsToken: work of several hours always finds a token that lasts, also while the node's daemon is too busy to answer.
func TestLongWorkKeepsItsToken(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() {
			w.pool.GitHubApp = protocol.CloudGitHubApp{ID: 7, KeyFile: "/key.pem"}
			w.activity.Working = []string{"1 turn"}
		})
		n := order(t, m, protocol.CloudNodeSpec{Repo: testRepo, Image: "base"}, "")
		pass(time.Minute)
		on := m.byHost(n.HostID)
		for minute := range 180 {
			if minute == 60 {
				w.set(func() { w.callErr = errors.New("busy") })
			}
			pass(time.Minute)
			on.prepare.Lock()
			left := time.Until(on.gitHub.ExpiresAt)
			on.prepare.Unlock()
			if left < 25*time.Minute {
				t.Fatalf("after %d minutes the token lasts only %s", minute, left)
			}
		}
		defer w.lock()()
		if len(w.issued) < 5 || len(w.issued) > 8 || len(w.pushes) != len(w.issued) || len(w.ended) != 0 {
			t.Fatalf("%d tokens in three hours, ended early: %q", len(w.issued), w.ended)
		}
	})
}
