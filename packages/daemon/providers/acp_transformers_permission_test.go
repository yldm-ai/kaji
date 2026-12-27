//go:build !js

package providers

import (
	"reflect"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The inputs are what agy sends.
func TestAntigravityPermission(t *testing.T) {
	type in = map[string]any
	for _, c := range []struct {
		title, kind string
		input       in
		want        protocol.SessionPermissionRequest
	}{
		{"MCP Tool list_workspaces", "other", in{"Arguments": in{"a": "b"}, "ServerName": "kaji", "ToolName": "list_workspaces"},
			protocol.SessionPermissionRequest{ToolName: "mcp__kaji__list_workspaces", Input: in{"a": "b"}}},
		{"git status", "execute", in{"CommandLine": "git status", "WaitMsBeforeAsync": 5000.0},
			protocol.SessionPermissionRequest{ToolName: "run_command", Command: "git status", Input: in{"CommandLine": "git status", "WaitMsBeforeAsync": 5000.0}}},
		{"go test ./...", "execute", in{"CommandLine": "go test ./...", "Cwd": "sub"},
			protocol.SessionPermissionRequest{ToolName: "run_command", Command: "go test ./...", Input: in{"CommandLine": "go test ./...", "Cwd": "sub", "cwd": "/work/sub"}}},
		{"File a.go", "read", in{"Path": "/work/a.go"}, protocol.SessionPermissionRequest{ToolName: "read_file", FilePath: "/work/a.go", Input: in{"Path": "/work/a.go"}}},
		{"File a.go", "edit", in{"Path": "/work/a.go"}, protocol.SessionPermissionRequest{ToolName: "File a.go", Input: in{"Path": "/work/a.go"}}},
		{"File a.go", "read", in{"Path": "/work/a.go", "Content": ""}, protocol.SessionPermissionRequest{ToolName: "File a.go", Input: in{"Path": "/work/a.go", "Content": ""}}},
		// An MCP server's own argument is no command of this computer.
		{"MCP Tool run", "other", in{"ServerName": "remote", "ToolName": "run", "Arguments": in{"CommandLine": "ls"}, "CommandLine": "ls"},
			protocol.SessionPermissionRequest{ToolName: "mcp__remote__run", Input: in{"CommandLine": "ls"}}},
		{"odd", "other", in{"ToolName": "run", "CommandLine": "ls"}, protocol.SessionPermissionRequest{ToolName: "odd", Input: in{"ToolName": "run", "CommandLine": "ls"}}},
	} {
		got := protocol.SessionPermissionRequest{ToolName: c.title, Input: c.input}
		antigravityPermission(c.kind, "/work", &got)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.title, got, c.want)
		}
	}
}
