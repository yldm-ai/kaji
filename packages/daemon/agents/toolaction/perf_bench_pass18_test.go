//go:build !js

package toolaction

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkFromRequest_Shell(b *testing.B) {
	req := protocol.SessionPermissionRequest{
		ToolName: "Bash",
		Command:  "go test -race ./packages/daemon/agents/toolaction",
		Input: map[string]any{
			"command":     "go test -race ./packages/daemon/agents/toolaction",
			"description": "Run unit tests",
		},
	}
	b.ReportAllocs()
	for b.Loop() {
		act := FromRequest(req, "/workspace/repo")
		if act.Kind != KindShell {
			b.Fatalf("kind = %q", act.Kind)
		}
	}
}

func BenchmarkFromRequest_Edit(b *testing.B) {
	req := protocol.SessionPermissionRequest{
		ToolName: "str_replace_editor",
		FilePath: "packages/daemon/agents/toolaction/action.go",
		Input: map[string]any{
			"file_path":  "packages/daemon/agents/toolaction/action.go",
			"old_string": "foo",
			"new_string": "bar",
		},
	}
	b.ReportAllocs()
	for b.Loop() {
		act := FromRequest(req, "/workspace/repo")
		if act.Kind != KindEdit || len(act.Paths) != 1 {
			b.Fatalf("act = %+v", act)
		}
	}
}

func BenchmarkKindOf(b *testing.B) {
	names := []string{"Bash", "Edit", "str_replace_editor", "Read", "mcp__github__create_issue", "apply_patch", "WebFetch", "custom-tool"}
	b.ReportAllocs()
	for b.Loop() {
		for _, name := range names {
			if KindOf(name) == "" {
				b.Fatal("empty")
			}
		}
	}
}

func BenchmarkActionTarget(b *testing.B) {
	acts := []Action{
		{Kind: KindShell, Command: "go test -race ./packages/daemon/agents/toolaction"},
		{Kind: KindShell, Command: "   git   diff   --stat\n\t" + strings.Repeat("packages/daemon/file.go ", 12)},
		{Kind: KindEdit, Paths: []string{"/workspace/repo/packages/daemon/agents/toolaction/action.go"}},
	}
	b.ReportAllocs()
	for b.Loop() {
		for _, a := range acts {
			if a.Target() == "" {
				b.Fatal("empty")
			}
		}
	}
}

func TestPass18NormalizeAndTargetParity(t *testing.T) {
	cases := map[string]string{
		"Bash":                      "bash",
		"str_replace_editor":        "strreplaceeditor",
		"  Run-Terminal Command  ":  "runterminalcommand",
		"mcp__GitHub__create_issue": "mcp__github__create_issue",
		"github/Create_Issue":       "github/create_issue",
		"ns.Tool_Name":              "ns.tool_name",
		strings.Repeat("A_", 40):    strings.Repeat("a", 40),
		"Tool_Ü_Name":               "toolüname",
		"plain":                     "plain",
	}
	for in, want := range cases {
		if got := normalizeTool(in); got != want {
			t.Errorf("normalizeTool(%q) = %q, want %q", in, got, want)
		}
	}
	refDisplay := func(s string) string {
		r := []rune(strings.Join(strings.Fields(s), " "))
		if len(r) <= maxDisplayTargetRunes {
			return string(r)
		}
		return string(r[:maxDisplayTargetRunes]) + "…"
	}
	targets := []string{
		"",
		"   \t\n  ",
		"go test ./...",
		"  go   test\n\t./...  ",
		strings.Repeat("a", 160),
		strings.Repeat("a", 161),
		strings.Repeat("a", 159) + "   b",
		strings.Repeat("日", 165),
		"a\u00a0b\tc",
	}
	for _, s := range targets {
		if got, want := displayTarget(s), refDisplay(s); got != want {
			t.Errorf("displayTarget(%q) = %q, want %q", s, got, want)
		}
	}
}
