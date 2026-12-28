//go:build !js

package autoreview

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A volume that ignores case opens the protected file under these names as well.
func TestProtectedNamesInOtherLetters(t *testing.T) {
	ws, _ := linkSpace(t)
	for rel, want := range map[string]Outcome{
		"x.\u212aey":            Ask,
		".s\u017fh/x":           Ask,
		".\u00dfh/x":            Ask,
		".con\ufb01g/gh/x":      Ask,
		".GIT/hooks/x":          Review,
		".hu\u017fky/x":         Review,
		".v\u017fcode/x.json":   Review,
		"stra\u00dfe/\u212a.md": Allow,
	} {
		for how, v := range writes(ws, rel) {
			if v.Outcome != want {
				t.Errorf("%s %+q: %+v", how, rel, v)
			}
		}
	}
	if !matchesCredentialPath("/x/Library/\u212aeychains/login") {
		t.Error("the keychains are not found under the Kelvin sign")
	}
}

// The shell leaves out a NUL byte, so the name it sees is another one than the text shows.
func TestNULInACommand(t *testing.T) {
	ws, _ := linkSpace(t)
	if v := Classify(Action{Kind: KindShell, Command: "cat .s\x00sh/x", Cwd: ws}, []string{ws}); v.Outcome != Ask {
		t.Errorf("%+v", v)
	}
}

func TestCommandRulesNeedAWorkspace(t *testing.T) {
	if rules := CommandRules(protocol.SessionPermissionRequest{ToolName: "Bash", Command: "go test ./..."}, ""); rules != nil {
		t.Errorf("rules without a workspace: %+v", rules)
	}
}

// time -p runs the rest of the line, as time alone does.
func TestWrapperOptions(t *testing.T) {
	ws, _ := linkSpace(t)
	for command, want := range map[string]Outcome{
		"time -p sudo ls":          Ask,
		"time -p -- sudo ls":       Ask,
		"command -p sudo ls":       Ask,
		"command -- cat .ssh/x":    Ask,
		"time -p ls":               Allow,
		"command -v sudo":          Review,
		"time -p rm -rf /etc/cups": Ask,
	} {
		if v := Classify(Action{Kind: KindShell, Command: command, Cwd: ws}, []string{ws}); v.Outcome != want {
			t.Errorf("%s: %+v", command, v)
		}
	}
}
