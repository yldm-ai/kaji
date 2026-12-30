//go:build !js

package toolhooks

import (
	"fmt"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agents/toolaction"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkToolHooksMatches(b *testing.B) {
	acts := []toolaction.Action{
		{Kind: toolaction.KindShell, Tool: "exec_command"},
		{Kind: toolaction.KindEdit, Tool: "apply_patch"},
		{Kind: toolaction.KindOther, Tool: "mcp__github__create_issue"},
		{Kind: toolaction.KindRead, Tool: "Read"},
	}
	patterns := []string{"Edit|Write|MultiEdit", "Bash|mcp__github__*", "Read|Grep|Glob", "mcp__gitlab__*"}
	b.ReportAllocs()
	for b.Loop() {
		matched := 0
		for _, pat := range patterns {
			for _, act := range acts {
				if matches(pat, act) {
					matched++
				}
			}
		}
		if matched == 0 {
			b.Fatal("expected matches")
		}
	}
}

func BenchmarkToolHooksEnvironment(b *testing.B) {
	baseProcess := make([]string, 80)
	for i := range baseProcess {
		baseProcess[i] = fmt.Sprintf("PROC_ENV_%02d=value_%02d", i, i)
	}
	baseProcess[5] = "BASH_ENV=/tmp/bad"
	baseProcess[10] = "KAJI_TOOL=stale"
	session := make(map[string]string, 20)
	for i := range 20 {
		session[fmt.Sprintf("PROC_ENV_%02d", i*2)] = fmt.Sprintf("override_%02d", i)
	}
	session["CUSTOM_SESSION_KEY"] = "val"
	act := toolaction.Action{
		Kind:  toolaction.KindEdit,
		Tool:  "Edit",
		Cwd:   "/workspace/repo",
		Paths: []string{"pkg/a.go", "pkg/b.go", "/workspace/repo/pkg/c.go"},
	}
	procCopy := make([]string, len(baseProcess))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		copy(procCopy, baseProcess)
		env, err := environment("darwin", procCopy, session, act)
		if err != nil || len(env) == 0 {
			b.Fatalf("env=%d err=%v", len(env), err)
		}
	}
}

func BenchmarkToolHooksDescribe(b *testing.B) {
	call := Call{
		SessionID: "sess-0123456789",
		Provider:  "claude",
		Cwd:       "/workspace/repo",
		CallID:    "toolu_012345",
		Tool:      "Edit",
		Input: map[string]any{
			"file_path":  "packages/daemon/agents/toolhooks/toolhooks.go",
			"old_string": "old line content",
			"new_string": "new line content",
		},
		Output: "File updated successfully.",
	}
	act := call.action()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out := describe(protocol.ToolHookAfter, call, act)
		if len(out) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkToolHooksPatchedFiles(b *testing.B) {
	patch := "*** Begin Patch\n" +
		strings.Repeat("*** Update File: packages/daemon/agents/toolhooks/toolhooks.go\n@@ -1,3 +1,3 @@\n-old\n+new\n", 16) +
		"*** Add File: packages/daemon/agents/toolhooks/new.go\n+package toolhooks\n*** End Patch\n"
	b.ReportAllocs()
	for b.Loop() {
		files := patchedFiles(patch)
		if len(files) != 17 {
			b.Fatalf("len=%d", len(files))
		}
	}
}
