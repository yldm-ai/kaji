//go:build !js

package mcp

import (
	"context"
	"slices"
	"strings"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Workers and the lead tell each other things while they work, and one that has not begun reads them with its task.
func TestSwarmMembersTalk(t *testing.T) {
	b := newSwarmBench(t, 8)
	b.swarm(map[string]any{"maxWorkers": 2}, part("a", nil), part("b", nil), part("c", nil))
	b.works("a", "b")
	a := connect(t, b.srv, b.g.turnsOf("a")[0].session)
	fails := func(cs *sdkmcp.ClientSession, want string, to ...string) {
		t.Helper()
		res, err := cs.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: "message_swarm", Arguments: map[string]any{"to": to, "text": "x"}})
		if err != nil {
			t.Fatal(err)
		}
		if text := res.Content[0].(*sdkmcp.TextContent).Text; !res.IsError || !strings.Contains(text, want) {
			t.Fatalf("error %v, %q does not say %q", res.IsError, text, want)
		}
	}
	fails(a, `no task is called "d"; the others are "b", "c"`, "d")
	fails(b.cs, `no task is called "lead"`, "lead")

	var res struct{ Told, Later []string }
	call(t, a, "message_swarm", map[string]any{"to": []string{"all"}, "text": "Open takes a context now"}, &res)
	if !slices.Equal(res.Told, []string{"b"}) || !slices.Equal(res.Later, []string{"c"}) {
		t.Fatalf("%+v", res)
	}
	call(t, a, "message_swarm", map[string]any{"to": []string{"lead"}, "text": "who owns go.mod?"}, nil)
	b.until("the lead to hear it", func() bool { return strings.Contains(b.heard(), "who owns go.mod?") })
	call(t, b.cs, "message_swarm", map[string]any{"to": []string{"a"}, "text": "you do"}, nil)

	b.g.end("b", nil)
	b.until("c to start", func() bool { return len(b.g.turnsOf("c")) == 1 })
	if got := b.g.turnsOf("c")[0].prompt; !strings.Contains(got, `Message from the worker of "a" while you were waiting:`) || !strings.Contains(got, "Open takes a context now") {
		t.Fatalf("c began with %s", got)
	}
	session := b.g.turnsOf("b")[0].session
	b.until("b to read its message", func() bool {
		tl, err := b.am.FetchTimeline(protocol.FetchTimelineRequest{SessionID: session, Limit: 50})
		return err == nil && slices.ContainsFunc(tl.Rows, func(r protocol.TimelineRow) bool {
			return r.Item.Detail != nil && strings.Contains(r.Item.Detail.Output, "Open takes a context now")
		})
	})
	b.until("b to be done", func() bool { return strings.HasSuffix(b.kinds("b"), "finished") })
	fails(a, `"b" is done already`, "b")

	b.g.end("a", nil)
	b.g.end("c", nil)
	b.until("the results", func() bool { return strings.Contains(b.heard(), "All 3 sessions") })
	fails(b.cs, "over", "all")
	if n := strings.Count(strings.Join(b.log(), "\n"), " message To "); n != 3 {
		t.Fatalf("%d messages in the log:\n%s", n, strings.Join(b.log(), "\n"))
	}
}
