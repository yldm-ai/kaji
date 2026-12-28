package mcpview

import (
	"reflect"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass10McpEqualParity(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	s1 := protocol.SharedMcpServer{
		Name:     "github",
		Scope:    protocol.SecretScopeDaemon,
		Disabled: false,
		SignedIn: true,
		Config: protocol.McpServerConfig{
			Type:    "stdio",
			Command: "npx",
			Args:    []string{"-y", "@modelcontextprotocol/server-github"},
			Env:     map[string]string{"TOKEN": "${GITHUB_TOKEN}"},
			Headers: map[string]string{"Accept": "application/json"},
		},
		UpdatedAt: now,
	}
	s2 := s1
	s2.Config.Args = append([]string(nil), s1.Config.Args...)
	s2.Config.Env = map[string]string{"TOKEN": "${GITHUB_TOKEN}"}
	s2.Config.Headers = map[string]string{"Accept": "application/json"}
	s3 := s2
	s3.Config.Env = map[string]string{"TOKEN": "${OTHER}"}

	if got, want := equalSharedMcpServer(s1, s2), reflect.DeepEqual(s1, s2); got != want {
		t.Errorf("equalSharedMcpServer(same) = %v, want %v", got, want)
	}
	if got, want := equalSharedMcpServer(s1, s3), reflect.DeepEqual(s1, s3); got != want {
		t.Errorf("equalSharedMcpServer(diff) = %v, want %v", got, want)
	}

	e1 := protocol.McpDirectoryEntry{
		Name: "io.github.org/srv", Title: "Srv", Version: "1.0.0",
		Options: []protocol.McpDirectoryOption{{
			Config: s1.Config,
			Inputs: []protocol.McpDirectoryInput{{Name: "API_KEY", Choices: []string{"a", "b"}, Required: true}},
		}},
	}
	e2 := e1
	e2.Options = []protocol.McpDirectoryOption{{
		Config: s2.Config,
		Inputs: []protocol.McpDirectoryInput{{Name: "API_KEY", Choices: []string{"a", "b"}, Required: true}},
	}}
	e3 := e2
	e3.Options = []protocol.McpDirectoryOption{{
		Config: s2.Config,
		Inputs: []protocol.McpDirectoryInput{{Name: "API_KEY", Choices: []string{"a", "c"}, Required: true}},
	}}
	if got, want := equalMcpDirectoryEntry(e1, e2), reflect.DeepEqual(e1, e2); got != want {
		t.Errorf("equalMcpDirectoryEntry(same) = %v, want %v", got, want)
	}
	if got, want := equalMcpDirectoryEntry(e1, e3), reflect.DeepEqual(e1, e3); got != want {
		t.Errorf("equalMcpDirectoryEntry(diff) = %v, want %v", got, want)
	}
}
