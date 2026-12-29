//go:build !js

package server

import (
	"encoding/json"
	"testing"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/yldm-ai/kaji/packages/daemon/internal/fieldtest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestFastEncodersKnowEveryField sets one field after another to verify go-json-experiment/json with wireJSONOpts matches encoding/json byte-for-byte.
func TestFastEncodersKnowEveryField(t *testing.T) {
	fieldtest.Each(t, func(t *testing.T, v *protocol.TimelineItem) { sameJSON(t, v) })
	fieldtest.Each(t, func(t *testing.T, v *protocol.ToolCallDetail) {
		sameJSON(t, &protocol.TimelineItem{Type: protocol.TimelineToolCall, Detail: v})
	})
	fieldtest.Each(t, func(t *testing.T, v *protocol.TimelineRow) { sameJSON(t, v) })
	fieldtest.Each(t, func(t *testing.T, v *protocol.SessionStreamEvent) { sameJSON(t, v) })
	fieldtest.Each(t, func(t *testing.T, v *protocol.FetchTimelineResponse) { sameJSON(t, v) })
	fieldtest.Each(t, func(t *testing.T, v *protocol.SessionSnapshot) { sameJSON(t, v) })
	fieldtest.Each(t, func(t *testing.T, v *protocol.TerminalInfo) { sameJSON(t, v) })
	fieldtest.Each(t, func(t *testing.T, v *protocol.FileUpdatePayload) { sameJSON(t, v) })
	fieldtest.Each(t, func(t *testing.T, v *protocol.CheckoutStatus) { sameJSON(t, v) })
	fieldtest.Each(t, func(t *testing.T, v *protocol.PullRequestInfo) {
		sameJSON(t, &protocol.CheckoutStatus{PullRequest: v})
	})
	fieldtest.Each(t, func(t *testing.T, v *protocol.CICheck) {
		sameJSON(t, &protocol.CheckoutStatus{PullRequest: &protocol.PullRequestInfo{Checks: []protocol.CICheck{*v}}})
	})
	fieldtest.Each(t, func(t *testing.T, v *protocol.ForgeInfo) {
		sameJSON(t, &protocol.CheckoutStatus{Forge: v})
	})
	fieldtest.Each(t, func(t *testing.T, v *protocol.CheckoutStatusEvent) { sameJSON(t, v) })
	fieldtest.Each(t, func(t *testing.T, v *protocol.Workspace) { sameJSON(t, v) })
	fieldtest.Each(t, func(t *testing.T, v *protocol.Project) { sameJSON(t, v) })
}

func sameJSON[T any](t *testing.T, v *T) {
	t.Helper()
	got, err := jsonv2.Marshal(v, wireJSONOpts)
	if err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("wireJSONOpts writes %s, encoding/json %s", got, want)
	}
}
