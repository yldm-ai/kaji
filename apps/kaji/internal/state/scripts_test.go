package state

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMainScript(t *testing.T) {
	at := func(minute int) *time.Time {
		v := time.Date(2026, 1, 1, 0, minute, 0, 0, time.UTC)
		return &v
	}
	for _, tt := range []struct {
		name string
		list []protocol.ScriptStatus
		want string
	}{
		{"none", nil, ""},
		{"nothing that runs the project", []protocol.ScriptStatus{{ScriptID: "test"}, {ScriptID: "build"}}, ""},
		{"a service", []protocol.ScriptStatus{{ScriptID: "dev", StartedAt: at(1)}, {ScriptID: "web", Service: true}, {ScriptID: "api", Service: true}}, "web"},
		{"the last run", []protocol.ScriptStatus{{ScriptID: "dev"}, {ScriptID: "test", StartedAt: at(1)}, {ScriptID: "build", StartedAt: at(2)}}, "build"},
		{"a telling name", []protocol.ScriptStatus{{ScriptID: "test"}, {ScriptID: "start"}, {ScriptID: "x", Name: "Dev"}}, "x"},
	} {
		if got, ok := mainScript(tt.list); got.ScriptID != tt.want || ok != (tt.want != "") {
			t.Errorf("%s: %q, %v, want %q", tt.name, got.ScriptID, ok, tt.want)
		}
	}
}

func TestRunningScriptsFollowPushes(t *testing.T) {
	s := newPaneTestState(t)
	s.runningScripts = core.NewSignalFunc(s.Scope, []protocol.ScriptStatus(nil), nil)
	names := func(ws string) []string {
		return core.Untracked(s.Scope, func() []string { return s.RunningScriptsOf(ws) })
	}
	first, second := time.Unix(1, 0), time.Unix(2, 0)
	push := func(ws, id string, at time.Time, running bool) {
		s.noteScriptRun(protocol.ScriptStatus{WorkspaceID: ws, ScriptID: id, Name: id, Running: running, StartedAt: &at, OutputTail: "line"})
	}
	push("a", "web", first, true)
	push("b", "web", first, true)
	if got := names("a"); !slices.Equal(got, []string{"web"}) {
		t.Fatalf("running in a: %q", got)
	}
	before := s.runningRevision
	push("a", "web", first, true)
	if s.runningRevision != before {
		t.Error("a line of output counts as a change")
	}
	// The end of the run before a restart says nothing about the new one.
	push("a", "web", second, true)
	push("a", "web", first, false)
	if got := names("a"); !slices.Equal(got, []string{"web"}) {
		t.Fatalf("running in a after a restart: %q", got)
	}
	push("a", "web", second, false)
	if got := names("a"); len(got) != 0 {
		t.Fatalf("running in a after its end: %q", got)
	}
	if got := names("b"); !slices.Equal(got, []string{"web"}) {
		t.Fatalf("running in b: %q", got)
	}
	// A list asked for before a script ended must not bring it back.
	before = s.runningRevision
	push("c", "web", second, false)
	if s.runningRevision == before {
		t.Error("the end of a script not known to run leaves an older list valid")
	}
}

func TestFixScriptPrompt(t *testing.T) {
	code := func(n int) *int { return &n }
	for _, c := range []struct {
		st   protocol.ScriptStatus
		want bool
	}{
		{protocol.ScriptStatus{}, false},
		{protocol.ScriptStatus{ExitCode: code(0)}, false},
		{protocol.ScriptStatus{ExitCode: code(1)}, true},
		{protocol.ScriptStatus{ExitCode: code(1), Running: true}, false},
		{protocol.ScriptStatus{ExitCode: code(-1)}, false},
		{protocol.ScriptStatus{ExitCode: code(143)}, false},
	} {
		if got := ScriptFailed(c.st); got != c.want {
			t.Errorf("ScriptFailed(%+v) = %v", c.st, got)
		}
	}
	got := fixScriptPrompt(protocol.ScriptStatus{Name: "web", Command: "cd app\nnpm run dev", ExitCode: code(2), OutputTail: "\x1b[31mError:\x1b[0m no module\n  at main\n"})
	for _, want := range []string{`"web"`, "exit code 2", "> cd app\n> npm run dev", "> Error: no module\n>   at main"} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt %q lacks %q", got, want)
		}
	}
	if got := fixScriptPrompt(protocol.ScriptStatus{Name: "web", Command: "x", ExitCode: code(2)}); strings.Contains(got, "output") {
		t.Errorf("a script that wrote nothing: %q", got)
	}
}
