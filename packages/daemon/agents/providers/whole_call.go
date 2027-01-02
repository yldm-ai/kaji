//go:build !js

package providers

import "slices"

// wholeCalls are the calls that Kaji knows in full, with every field that each can have. An approval in a chat shows these fields and nothing else, so a tool or a field that is new here is left to Kaji until somebody has looked at what it does.
var wholeCalls = map[string][]string{
	"Bash":      {"command", "description", "timeout", "run_in_background", "dangerouslyDisableSandbox"},
	"Edit":      {"file_path", "old_string", "new_string", "replace_all"},
	"Write":     {"file_path", "content"},
	"Read":      {"file_path", "offset", "limit"},
	"WebFetch":  {"url", "prompt"},
	"WebSearch": {"query", "allowed_domains", "blocked_domains"},
	// The IDs and times say nothing about the command, and Codex reads the actions out of it. An answer that allows it once takes up none of the proposed rules and other decisions.
	"CodexBash":  {"threadId", "turnId", "itemId", "approvalId", "startedAtMs", "command", "cwd", "reason", "commandActions", "proposedExecpolicyAmendment", "availableDecisions"},
	acpShellTool: {"command", "CommandLine", "cmd", "cwd", "Cwd", "description", "timeout", "WaitMsBeforeAsync", "variant", "is_background"},
}

// wholeCall reports whether input tells all that a call of tool does.
func wholeCall(tool string, input map[string]any) bool {
	known, ok := wholeCalls[tool]
	if !ok || len(input) == 0 {
		return false
	}
	for name, v := range input {
		if v != nil && !(slices.Contains(known, name) && (tool == "CodexBash" || plainValue(v))) {
			return false
		}
	}
	return true
}

func plainValue(v any) bool {
	switch v := v.(type) {
	case string, bool, float64, int, int64:
		return true
	case []any:
		return !slices.ContainsFunc(v, func(e any) bool { _, ok := e.(string); return !ok })
	}
	return false
}
