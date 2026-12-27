//go:build !js

package projectcmd

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSelectPermissions(t *testing.T) {
	pending := []protocol.SessionPermissionRequest{{ID: "perm-aaaa"}, {ID: "perm-bbbb"}}
	if got, _ := selectPermissions(pending, "", false); len(got) != 2 {
		t.Fatal("no id should select all")
	}
	if got, err := selectPermissions(pending, "perm-b", false); err != nil || got[0].ID != "perm-bbbb" {
		t.Fatalf("prefix = %v %v", got, err)
	}
	if _, err := selectPermissions(pending, "perm-x", false); err == nil {
		t.Fatal("expected not found")
	}
}

// An ID must name one request: codex numbers its requests, so codex-mcp-1 is also the beginning of codex-mcp-10.
func TestSelectPermissionsNamesOneRequest(t *testing.T) {
	pending := []protocol.SessionPermissionRequest{{ID: "codex-mcp-10"}, {ID: "codex-mcp-1"}, {ID: "perm-aaaa"}}
	if got, err := selectPermissions(pending, "codex-mcp-1", false); err != nil || len(got) != 1 || got[0].ID != "codex-mcp-1" {
		t.Errorf("exact ID = %v %v", got, err)
	}
	if got, err := selectPermissions(pending, "codex", false); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Errorf("ambiguous prefix = %v %v", got, err)
	}
}

func TestPermissionListShowsTheWholeOperation(t *testing.T) {
	long := "go test " + strings.Repeat("./pkg ", 30) + "&& rm -rf build"
	for _, c := range []struct {
		in   protocol.SessionPermissionRequest
		want string
	}{
		{protocol.SessionPermissionRequest{Description: "Run the tests", Command: long}, long},
		{protocol.SessionPermissionRequest{Description: "Save notes", FilePath: "/tmp/notes.md"}, "/tmp/notes.md"},
		{protocol.SessionPermissionRequest{Description: "Look something up"}, "Look something up"},
		{protocol.SessionPermissionRequest{Command: "rm -rf build\x1b[2K\rgit\nstatus\u202e"}, "rm -rf build<U+001B>[2K git status<U+202E>"},
	} {
		got := collectPermissions([]protocol.SessionSnapshot{{PendingPermissions: []protocol.SessionPermissionRequest{c.in}}})
		if op := got[0].operation(); op != c.want {
			t.Errorf("operation = %q, want %q", op, c.want)
		}
	}
}
