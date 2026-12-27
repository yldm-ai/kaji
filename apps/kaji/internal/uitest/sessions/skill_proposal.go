//go:build !js

package sessions

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SkillProposal covers the skill a session offers: the user reads the whole of it, is told that its name is taken, installs it under another one, finds it in the settings and removes it there.
func SkillProposal(t *testing.T) {
	user := t.TempDir()
	t.Setenv("HOME", user)
	taken := filepath.Join(user, ".claude", "skills", "release-notes")
	home := seedRuleHome(t)
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	snap, _, err := st.GetSession("se-orders")
	if err != nil {
		t.Fatal(err)
	}
	snap.RuleProposals = nil
	snap.SkillProposal = &protocol.SkillProposal{ID: "skill-1", Name: "release-notes", Description: "Write the notes of a release from its merged pull requests. Use it before a release.", Instructions: "1. List the merged pull requests since the last tag.\n2. Write one plain sentence for each change a user sees.\n3. Leave out the rest.", Reason: "You asked for the notes of three releases the same way.", CreatedAt: time.Now().UTC()}
	if _, err := st.SaveSession(snap); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return fixture.Root(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:ws-row-ws-orders", 5*time.Second)
	app.Press("id:ws-row-ws-orders")
	app.WaitFor("id:skill-proposal-text >> text:/^release-notes: Write the notes/", 5*time.Second)
	app.Settle()
	app.Screenshot("skill-proposal/card")

	// Somebody installs a skill of that name before the user has read this one.
	if err := os.MkdirAll(taken, 0o755); err != nil {
		t.Fatal(err)
	}
	app.Press("id:skill-proposal-review")
	app.WaitFor("id:skill-dialog >> id:skill-instructions", 5*time.Second)
	if got := app.Find("id:skill-instructions").Text; !strings.HasPrefix(got, "1. List the merged") {
		t.Fatalf("the review shows %q", got)
	}
	app.Settle()
	app.Screenshot("skill-proposal/review")
	app.Press("id:skill-install")
	app.WaitFor("id:skill-error >> text:/that name is installed/", 5*time.Second)
	app.Clear("id:skill-name")
	app.Type("id:skill-name", "our-release-notes")
	app.Settle()
	app.Screenshot("skill-proposal/taken")
	app.Press("id:skill-install")
	app.WaitForGone("id:skill-dialog", 5*time.Second)
	app.WaitForGone("id:skill-proposal", 5*time.Second)
	b, err := os.ReadFile(filepath.Join(user, ".agents", "skills", "our-release-notes", "SKILL.md"))
	if err != nil || !strings.Contains(string(b), "name: our-release-notes") || !strings.Contains(string(b), "3. Leave out the rest.") {
		t.Fatalf("installed %q, %v", b, err)
	}
	if a, err := cl.GetSession(ctx, "se-orders"); err != nil || a.SkillProposal != nil {
		t.Fatalf("the proposal is still there: %v", err)
	}

	fixture.OpenSettingsSection(app, "profiles")
	app.WaitFor("id:repository-skill-our-release-notes", 5*time.Second)
	app.ScrollIntoView("id:repository-skill-our-release-notes")
	app.WaitFor("id:repository-skill-our-release-notes >> text:/^From a session/", 3*time.Second)
	if app.Exists("id:repository-skill-update-our-release-notes") {
		t.Error("a skill without a repository can be updated from it")
	}
	app.Settle()
	app.Screenshot("skill-proposal/settings")
	app.Press("id:repository-skill-remove-our-release-notes")
	app.WaitFor("id:repository-skill-remove-dialog", 3*time.Second)
	app.Press("id:repository-skill-remove")
	app.WaitForGone("id:repository-skill-our-release-notes", 5*time.Second)
}
