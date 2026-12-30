package protocol

import (
	"testing"
	"time"
)

func TestWorkspaceOfIssue(t *testing.T) {
	issue := ForgeIssue{Provider: "github", Number: 4, URL: "https://github.com/acme/rocket/issues/4"}
	of := func(url string) *BoardCardIssue { return &BoardCardIssue{Provider: "github", Number: 4, URL: url} }
	now := time.Now()
	list := []Workspace{
		{ID: "plain"},
		{ID: "archived", Issue: of(issue.URL), Archived: true, CreatedAt: now.Add(time.Hour)},
		{ID: "same number elsewhere", Issue: of("https://github.com/acme/shop/issues/4"), CreatedAt: now.Add(time.Hour)},
		{ID: "older", Issue: of(issue.URL), CreatedAt: now.Add(-time.Hour)},
	}
	if ws, ok := WorkspaceOfIssue(list, issue); !ok || ws.ID != "older" {
		t.Errorf("got %q %t", ws.ID, ok)
	}
	if ws, ok := WorkspaceOfIssue(append(list, Workspace{ID: "newer", Issue: of(issue.URL + "/"), CreatedAt: now}), issue); !ok || ws.ID != "newer" {
		t.Errorf("of two: %q %t", ws.ID, ok)
	}
	if ws, ok := WorkspaceOfIssue(list[:3], issue); ok {
		t.Errorf("found %q", ws.ID)
	}
}
