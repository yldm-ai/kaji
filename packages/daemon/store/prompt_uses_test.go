//go:build !js

package store

import (
	"slices"
	"strconv"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A prompt keeps its newest uses, and those of a session go with it.
func TestPromptUses(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	keep := func(prompt, session string, n int) {
		t.Helper()
		if err := st.KeepPromptUse(protocol.PromptUse{Prompt: prompt, SessionID: session, SessionTitle: "stale", Fields: map[string]string{"n": strconv.Itoa(n)}}); err != nil {
			t.Fatal(err)
		}
	}
	uses := func(prompt string) []protocol.PromptUse {
		t.Helper()
		out, err := st.PromptUses(prompt, "", "")
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	keep("other", "s1", 0)
	for n := range protocol.PromptUsesKept + 3 {
		keep("greet", "s"+strconv.Itoa(n%2+1), n)
	}
	got := uses("greet")
	if len(got) != protocol.PromptUsesKept || got[0].Fields["n"] != strconv.Itoa(protocol.PromptUsesKept+2) || got[len(got)-1].Fields["n"] != "3" {
		t.Fatalf("%d uses from %v to %v", len(got), got[0].Fields, got[len(got)-1].Fields)
	}
	if got[0].ID == "" || got[0].At.IsZero() || got[0].SessionTitle != "" {
		t.Fatalf("use = %+v", got[0])
	}
	if err := st.ForgetPromptUses("greet", got[0].ID); err != nil {
		t.Fatal(err)
	}
	if left := uses("greet"); len(left) != len(got)-1 || left[0].ID != got[1].ID {
		t.Fatalf("%d uses left, the first is %+v", len(left), left[0])
	}
	if err := st.DeleteSession("s1"); err != nil {
		t.Fatal(err)
	}
	for _, u := range uses("greet") {
		if u.SessionID == "s1" {
			t.Fatalf("a use outlived its session: %+v", u)
		}
	}
	if len(uses("greet")) == 0 || len(uses("other")) != 0 {
		t.Fatalf("uses left: %d of greet, %d of other", len(uses("greet")), len(uses("other")))
	}
	if err := st.ForgetPromptUses("greet", ""); err != nil {
		t.Fatal(err)
	}
	if left := uses("greet"); len(left) != 0 {
		t.Fatalf("%d uses left after all were removed", len(left))
	}
}

// The uses of a host that kept them by the name alone stay after the update, and those of prompts of one name are told apart from then on.
func TestPromptUsesFromBeforeScopes(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec(`DROP TABLE prompt_uses;
CREATE TABLE prompt_uses (id TEXT PRIMARY KEY, prompt TEXT NOT NULL, session_id TEXT NOT NULL, at INTEGER NOT NULL, data TEXT NOT NULL);
INSERT INTO prompt_uses(id, prompt, session_id, at, data) VALUES ('old', 'greet', 's1', 1, '{"id":"old","prompt":"greet","at":"2026-12-01T00:00:00Z","fields":{"n":"old"}}');`); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if st, err = Open(home); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	keep := func(scope protocol.PromptScope, repository, n string) {
		t.Helper()
		if err := st.KeepPromptUse(protocol.PromptUse{Prompt: "greet", Scope: scope, Repository: repository, Fields: map[string]string{"n": n}}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(scope protocol.PromptScope, repository string, want ...string) {
		t.Helper()
		uses, err := st.PromptUses("greet", scope, repository)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, u := range uses {
			got = append(got, u.Fields["n"])
		}
		if !slices.Equal(got, want) {
			t.Fatalf("uses of %q in %q = %v, want %v", scope, repository, got, want)
		}
	}
	keep(protocol.PromptScopeRepo, "a", "in a")
	keep(protocol.PromptScopeRepo, "b", "in b")
	keep(protocol.PromptScopeDaemon, "", "host")
	check("", "", "host", "in b", "in a", "old")
	check(protocol.PromptScopeRepo, "a", "in a", "old")
	check(protocol.PromptScopeRepo, "b", "in b", "old")
	check(protocol.PromptScopeDaemon, "", "host", "old")
	// A full history of one repository takes nothing of the others.
	for range protocol.PromptUsesKept + 1 {
		keep(protocol.PromptScopeRepo, "b", "in b")
	}
	check(protocol.PromptScopeRepo, "a", "in a", "old")
	check(protocol.PromptScopeDaemon, "", "host", "old")
	if err := st.ForgetDaemonPromptUses("greet"); err != nil {
		t.Fatal(err)
	}
	check(protocol.PromptScopeDaemon, "")
	check(protocol.PromptScopeRepo, "a", "in a")
}
