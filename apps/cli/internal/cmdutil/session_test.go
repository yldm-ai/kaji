//go:build !js

package cmdutil

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestMatchSession(t *testing.T) {
	list := []protocol.SessionSnapshot{
		{ID: "se-abc12345", Title: "Fix login"},
		{ID: "se-abd99999", Title: "Docs"},
		{ID: "se-2f3e4d5c", Title: "Release"},
		{ID: "se-77777777", Title: "2"},
	}
	if a, err := matchSession(list, "abc"); err != nil || a.ID != "se-abc12345" {
		t.Fatalf("prefix without se-: %v %v", a.ID, err)
	}
	if a, err := matchSession(list, "fix login"); err != nil || a.ID != "se-abc12345" {
		t.Fatalf("title: %v %v", a.ID, err)
	}
	if _, err := matchSession(list, "ab"); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("expected ambiguity, got %v", err)
	}
	if a, err := matchSession(list, "2"); err == nil || !strings.Contains(err.Error(), "se-2f3e4d5c, se-77777777") {
		t.Fatalf("a title that is also the start of another session's ID took %s, %v", a.ID, err)
	}
	if _, err := matchSession(list, "zzz"); err == nil {
		t.Fatal("expected not found")
	}
}
