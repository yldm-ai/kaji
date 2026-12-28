package state

import (
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestBuildWorkspaceTopicSections(t *testing.T) {
	var got []string
	for _, sec := range BuildWorkspaceTopicSections([]protocol.Workspace{
		{ID: "1"}, {ID: "2", Topic: "releases"}, {ID: "3", Topic: "Payments"}, {ID: "4", Topic: "発表"}, {ID: "5", Topic: "releases"},
	}) {
		line := sec.Key + "="
		for _, w := range sec.Workspaces {
			line += w.ID
		}
		got = append(got, line)
	}
	if want := []string{"topic:Payments=3", "topic:releases=25", "topic:発表=4", "topic:=1"}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	if secs := BuildWorkspaceTopicSections(nil); len(secs) != 0 {
		t.Fatalf("an empty list has %d groups", len(secs))
	}
}
