//go:build unix && !ios && !android

package agentworker_test

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/internal/stdiorpc"
)

// busyAttach describes a worker that keeps its place although its build differs from the host's.
var busyAttach = obj{"wire": 3, "build": "b", "background": []obj{{"ID": "shell-1"}}}

func detachable(turnID string) providers.TurnRequest {
	return providers.TurnRequest{SessionID: "a", TurnID: turnID, Detachable: true}
}

// What a worker reported before it went counts, however far behind the daemon is with it.
func TestOutcomeReportedBeforeTheWorkerWentCounts(t *testing.T) {
	for range 50 {
		host := fakeWorker(t, func(conn *stdiorpc.Conn, r *stdiorpc.Request) {
			switch r.Method {
			case "attach":
				_ = r.Reply(busyAttach, nil)
			case "turn.start":
				_ = r.Reply(obj{}, nil)
				batch := []obj{}
				for i := range 40 {
					batch = append(batch, obj{"seq": i + 1, "kind": "assistant", "turnId": "turn-1", "text": "x"})
				}
				batch = append(batch, obj{"seq": 41, "kind": "done", "turnId": "turn-1", "result": obj{"LastText": "done"}})
				_ = conn.Notify("events", batch)
				_ = conn.Close()
			default:
				_ = r.Reply(obj{}, nil)
			}
		})
		res, err := host.Wrap(&inDaemon{}, providers.Adapter{Kind: "claude"}).RunTurn(context.Background(), detachable("turn-1"), slowSink{})
		if err != nil || res.LastText != "done" {
			t.Fatalf("the reported outcome was lost: %+v %v", res, err)
		}
	}
}

type slowSink struct{ providers.EventSink }

func (slowSink) OnAssistantDelta(string) { time.Sleep(200 * time.Microsecond) }
