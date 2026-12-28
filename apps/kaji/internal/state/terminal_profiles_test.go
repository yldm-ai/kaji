package state

import (
	"reflect"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTerminalProfileLines(t *testing.T) {
	current := []protocol.TerminalProfile{
		{ID: "default", Name: "Default Shell", Default: true},
		{ID: "fish", Name: "Fish", Shell: "/opt/homebrew/bin/fish", Args: []string{"-l"}},
		{ID: "web", Name: "a: b", Shell: "~/bin/my shell", Args: []string{"-c", "echo $HOME; exec sh", ""}},
		{ID: "env"},
	}
	const text = "Fish: /opt/homebrew/bin/fish -l\na: b: ~/'bin/my shell' -c 'echo $HOME; exec sh' ''\nenv:"
	if got := TerminalProfileLines(current); got != text {
		t.Fatalf("lines:\n%s\nwant:\n%s", got, text)
	}
	if got, err := ParseTerminalProfiles(text, current); err != nil || !reflect.DeepEqual(got, current) {
		t.Fatalf("unchanged: %+v, %v", got, err)
	}

	got, err := ParseTerminalProfiles("\n Python : python3 -i \nFish: fish --private\n", current)
	if err != nil || len(got) != 3 {
		t.Fatalf("%+v, %v", got, err)
	}
	if got[1].ID == "" || got[1].ID == "default" {
		t.Errorf("a new profile has the ID %q", got[1].ID)
	}
	got[1].ID = ""
	if want := []protocol.TerminalProfile{current[0], {Name: "Python", Shell: "python3", Args: []string{"-i"}}, {ID: "fish", Name: "Fish", Shell: "fish", Args: []string{"--private"}}}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	// What a line says survives being shown and read again.
	made, err := ParseTerminalProfiles(`Quoted: "$HOME/my shell" 'it'"'"'s' a\ b`, nil)
	if err != nil || made[0].Shell != "~/my shell" || !reflect.DeepEqual(made[0].Args, []string{"it's", "a b"}) {
		t.Fatalf("%+v, %v", made, err)
	}
	again, err := ParseTerminalProfiles(TerminalProfileLines(made)+" ", nil)
	if err != nil || again[0].Shell != made[0].Shell || !reflect.DeepEqual(again[0].Args, made[0].Args) {
		t.Fatalf("again %+v, %v", again, err)
	}
	for _, line := range []string{"fish", "Fish:", ": fish", "Fish: 'open"} {
		if _, err := ParseTerminalProfiles("Python: python3\n"+line, nil); err == nil || err.Error() != line {
			t.Errorf("%q: %v", line, err)
		}
	}
}
