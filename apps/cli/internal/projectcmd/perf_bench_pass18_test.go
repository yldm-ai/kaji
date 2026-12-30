//go:build !js

package projectcmd

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass18WorkspaceTopicsParity(t *testing.T) {
	refTopics := func(workspaces []protocol.Workspace) []workspaceTopic {
		topics := []workspaceTopic{}
		for _, w := range workspaces {
			if w.Topic == "" {
				continue
			}
			i := slices.IndexFunc(topics, func(tp workspaceTopic) bool { return tp.Topic == w.Topic })
			if i < 0 {
				i, topics = len(topics), append(topics, workspaceTopic{Topic: w.Topic})
			}
			topics[i].WorkspaceIDs = append(topics[i].WorkspaceIDs, w.ID)
		}
		slices.SortFunc(topics, func(a, b workspaceTopic) int {
			return strings.Compare(strings.ToLower(a.Topic), strings.ToLower(b.Topic))
		})
		return topics
	}

	workspaces := []protocol.Workspace{
		{ID: "ws-1", Topic: "Backend"},
		{ID: "ws-2", Topic: ""},
		{ID: "ws-3", Topic: "alpha"},
		{ID: "ws-4", Topic: "Backend"},
		{ID: "ws-5", Topic: "日本語"},
		{ID: "ws-6", Topic: "API"},
		{ID: "ws-7", Topic: "Éclair"},
		{ID: "ws-8", Topic: "Ångström"},
	}
	got := workspaceTopics(workspaces)
	want := refTopics(workspaces)
	if len(got) != len(want) {
		t.Fatalf("len=%d want=%d", len(got), len(want))
	}
	for i := range got {
		if got[i].Topic != want[i].Topic || !slices.Equal(got[i].WorkspaceIDs, want[i].WorkspaceIDs) {
			t.Fatalf("idx %d: got %+v want %+v", i, got[i], want[i])
		}
	}
}

func BenchmarkWorkspaceTopics(b *testing.B) {
	workspaces := make([]protocol.Workspace, 300)
	for i := range workspaces {
		topic := ""
		if i%5 != 0 {
			topic = fmt.Sprintf("Topic-%02d-%s", i%40, []string{"Alpha", "beta", "Core", "Infra"}[i%4])
		}
		workspaces[i] = protocol.Workspace{
			ID:    fmt.Sprintf("ws-%04d", i),
			Topic: topic,
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := workspaceTopics(workspaces)
		if len(out) == 0 {
			b.Fatal("empty")
		}
	}
}
