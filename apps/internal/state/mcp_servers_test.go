package state

import (
	"errors"
	"reflect"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMcpDraftRoundTrip(t *testing.T) {
	for _, c := range []protocol.McpServerConfig{
		{Type: "stdio", Command: "npx", Args: []string{"-y", "@playwright/mcp", "--key=${DOCS_TOKEN}"}, Env: map[string]string{"HEADLESS": "1", "TOKEN": "${DOCS_TOKEN}"}},
		{Type: "stdio", Command: "/Applications/My Tools/mcp", Args: []string{"it's", "a b", ""}},
		{Type: "http", URL: "https://example.com/mcp", Headers: map[string]string{"Authorization": "Bearer ${DOCS_TOKEN}"}},
		{Type: "sse", URL: "https://example.com/sse", AlwaysLoad: true},
	} {
		got, err := McpDraftOf(c).Config(c)
		if err != nil {
			t.Errorf("%+v: %v", c, err)
			continue
		}
		if len(got.Args) == 0 {
			got.Args = nil
		}
		if !reflect.DeepEqual(got, c) {
			t.Errorf("%+v comes back as %+v", c, got)
		}
	}
}

// TestMcpCommandKeepsTheHomeFolder types a path in the home folder, which was saved as a secret named HOME that nobody has.
func TestMcpCommandKeepsTheHomeFolder(t *testing.T) {
	c, err := (McpDraft{Target: `~/bin/notes --key=$NOTES_KEY ~ ~root/x ~/"My Notes" '~/a b' a~b`}).Config(protocol.McpServerConfig{})
	if want := []string{"--key=${NOTES_KEY}", "~", "~root/x", "~/My Notes", "~/a b", "a~b"}; err != nil || c.Command != "~/bin/notes" || !reflect.DeepEqual(c.Args, want) {
		t.Fatalf("the command is %q with %q, %v", c.Command, c.Args, err)
	}
	if again, err := McpDraftOf(c).Config(c); err != nil || !reflect.DeepEqual(again, c) {
		t.Errorf("%+v comes back as %+v, %v", c, again, err)
	}
}

// TestMcpDraftKeepsValuesOfSeveralLines edits a server whose environment has a key of several lines. The form split it, and its last line became a variable of its own.
func TestMcpDraftKeepsValuesOfSeveralLines(t *testing.T) {
	c := protocol.McpServerConfig{Type: "stdio", Command: "notes", Env: map[string]string{
		"KEY": "first\nc2Vjb25k==", "WINDOWS": "a\r\nb", "QUOTED": `"a\nb"`, "TWICE": `"\"a\nb\""`, "PLAIN": `"a b"`, "PATH_LIKE": `C:\new`,
	}}
	got, err := McpDraftOf(c).Config(c)
	if err != nil || !reflect.DeepEqual(got.Env, c.Env) {
		t.Errorf("%q comes back as %q, %v", c.Env, got.Env, err)
	}
}

func TestMcpDraftOfANewServerIsEmpty(t *testing.T) {
	if d := McpDraftOf(protocol.McpServerConfig{}); d != (McpDraft{}) {
		t.Fatalf("the form of a new server starts with %+v", d)
	}
}

func TestMcpDraftRefusesWhatCannotRun(t *testing.T) {
	for _, d := range []McpDraft{{}, {Target: "docs 'open"}, {Target: "https://"}} {
		if _, err := d.Config(protocol.McpServerConfig{}); err == nil {
			t.Errorf("%+v is accepted", d)
		}
	}
	if _, err := (McpDraft{Target: "docs", Values: "TOKEN"}).Config(protocol.McpServerConfig{}); !errors.Is(err, ErrMcpValues) {
		t.Errorf("a line without a value: %v", err)
	}
}
