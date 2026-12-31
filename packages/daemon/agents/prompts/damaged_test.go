//go:build !js

package prompts

import (
	"database/sql"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A damaged prompt leaves the others in the list. The user's own copy of a built-in prompt is refused, because the built-in one would run without a word.
func TestDamagedPromptLeavesTheOthers(t *testing.T) {
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	l := NewLibrary(st, nil, nil, nil)
	edited, other := Builtins()[0].Name, Builtins()[1].Name
	for _, name := range []string{edited, "greet"} {
		if _, err := l.Save(protocol.SavedPrompt{Name: name, Body: "Say hello"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(home, "kaji.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE saved_prompts SET data = '{"id' WHERE name = ?`, edited); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if st, err = store.Open(home); err != nil {
		t.Fatal(err)
	}
	l = NewLibrary(st, nil, nil, nil)
	list, _, err := l.List(nil)
	if err != nil || !slices.ContainsFunc(list, func(p protocol.SavedPrompt) bool { return p.Name == "greet" }) {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if p, err := l.Resolve(nil, edited); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Errorf("the damaged prompt resolves to %+v, %v", p, err)
	}
	for _, name := range []string{"greet", other} {
		if _, err := l.Resolve(nil, name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := l.Save(protocol.SavedPrompt{Name: edited, Body: "Again"}); err != nil {
		t.Fatal(err)
	}
	if p, err := l.Resolve(nil, edited); err != nil || p.Body != "Again" {
		t.Errorf("saved again: %+v, %v", p, err)
	}
}
