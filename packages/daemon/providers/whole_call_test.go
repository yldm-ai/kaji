//go:build !js

package providers

import "testing"

func TestWholeCall(t *testing.T) {
	for _, c := range []struct {
		name, tool string
		input      map[string]any
		want       bool
	}{
		{"a command", "Bash", map[string]any{"command": "ls", "description": "Lists", "timeout": 5000.0}, true},
		{"an edit", "Edit", map[string]any{"file_path": "/a", "old_string": "a", "new_string": "b", "replace_all": true}, true},
		{"a search", "WebSearch", map[string]any{"query": "tides", "allowed_domains": []any{"example.com"}}, true},
		{"a new field", "Bash", map[string]any{"command": "ls", "host": "prod"}, false},
		{"a field with parts", "Write", map[string]any{"file_path": "/a", "content": map[string]any{"text": "b"}}, false},
		{"a tool of a server", "mcp__ops__run", map[string]any{"command": "ls"}, false},
		{"a tool of Kaji", "mcp__kaji__set_session_mode", map[string]any{"modeId": "full-access"}, false},
		{"nothing told", "Bash", nil, false},
		{"Codex", "CodexBash", map[string]any{"threadId": "a", "itemId": "b", "command": "ls", "cwd": "/w", "reason": nil, "commandActions": []any{map[string]any{"type": "listFiles", "command": "ls"}}, "networkApprovalContext": nil}, true},
		{"Codex with more rights", "CodexBash", map[string]any{"command": "ls", "additionalPermissions": map[string]any{"network": true}}, false},
		{"Codex to a host", "CodexBash", map[string]any{"command": "curl example.com", "networkApprovalContext": map[string]any{"host": "example.com"}}, false},
	} {
		if got := wholeCall(c.tool, c.input); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}
