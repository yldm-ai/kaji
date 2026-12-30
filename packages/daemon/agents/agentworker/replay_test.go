//go:build unix && !ios && !android

package agentworker_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/internal/stdiorpc"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// textSink passes on the text of a turn.
type textSink struct {
	providers.EventSink
	text chan string
}

func (s textSink) OnAssistantDelta(text string) { s.text <- text }

// The session manager resumes the turn and the session from different goroutines, so the turn's may come first and catch up before the session is there.
func TestEndOfTheReplayWaitsForTheSession(t *testing.T) {
	acked := make(chan struct{}, 1)
	host := fakeWorker(t, func(conn *stdiorpc.Conn, r *stdiorpc.Request) {
		switch r.Method {
		case "attach":
			_ = r.Reply(obj{"wire": 3, "build": "b", "turns": []obj{{"id": "turn-1"}}}, nil)
			_ = conn.Notify("events", []obj{{"seq": 1, "kind": "assistant", "turnId": "turn-1", "text": "before"}, {"seq": 2, "kind": "replayed"}})
		case "ack":
			acked <- struct{}{}
		default:
			_ = r.Reply(obj{}, nil)
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sink := textSink{text: make(chan string, 1)}
	go func() { _, _ = host.ResumeTurn(ctx, providers.TurnRequest{SessionID: "a", TurnID: "turn-1"}, sink) }()
	select {
	case <-sink.text:
	case <-time.After(10 * time.Second):
		t.Fatal("the turn's events must reach it before the session is resumed")
	}
	select {
	case <-acked:
		t.Fatal("the end of the replay was applied before anyone could hear of it")
	case <-time.After(300 * time.Millisecond):
	}
	drained := make(chan struct{})
	host.ResumeSession(providers.TurnRequest{SessionID: "a"}, func() { close(drained) })
	select {
	case <-drained:
	case <-time.After(10 * time.Second):
		t.Fatal("the end of the replay must be reported, or the agent holds its prompts for good")
	}
}

// compactionSink passes on the compactions of a turn.
type compactionSink struct {
	providers.EventSink
	began     chan struct{}
	compacted chan protocol.CompactionDetail
}

func (s compactionSink) OnCompactionStart() { close(s.began) }

func (s compactionSink) OnCompaction(d protocol.CompactionDetail) { s.compacted <- d }

func TestAgentsOwnCompactionReachesTheTurn(t *testing.T) {
	host := fakeWorker(t, func(conn *stdiorpc.Conn, r *stdiorpc.Request) {
		if r.Method != "attach" {
			_ = r.Reply(obj{}, nil)
			return
		}
		_ = r.Reply(obj{"wire": 3, "build": "b", "turns": []obj{{"id": "turn-1"}}}, nil)
		_ = conn.Notify("events", []obj{{"seq": 1, "kind": "compacting", "turnId": "turn-1"}, {"seq": 2, "kind": "compaction", "turnId": "turn-1", "compaction": obj{"trigger": "auto", "beforeTokens": 182000}}})
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sink := compactionSink{began: make(chan struct{}), compacted: make(chan protocol.CompactionDetail, 1)}
	go func() { _, _ = host.ResumeTurn(ctx, providers.TurnRequest{SessionID: "a", TurnID: "turn-1"}, sink) }()
	select {
	case got := <-sink.compacted:
		if want := (protocol.CompactionDetail{Trigger: protocol.CompactionAuto, BeforeTokens: 182000}); got != want {
			t.Fatalf("the turn was told %+v, want %+v", got, want)
		}
		select {
		case <-sink.began:
		default:
			t.Fatal("the turn never heard that the compaction began")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the turn never heard of the compaction")
	}
}

// inputSink passes on the text a call is going to write.
type inputSink struct {
	providers.EventSink
	written chan string
}

func (s inputSink) OnToolInput(callID, name string, detail *protocol.ToolCallDetail, text string) {
	s.written <- callID + " " + name + " " + detail.FilePath + " " + text
}

func TestFileBeingWrittenReachesTheTurn(t *testing.T) {
	host := fakeWorker(t, func(conn *stdiorpc.Conn, r *stdiorpc.Request) {
		if r.Method != "attach" {
			_ = r.Reply(obj{}, nil)
			return
		}
		_ = r.Reply(obj{"wire": 3, "build": "b", "turns": []obj{{"id": "turn-1"}}}, nil)
		_ = conn.Notify("events", []obj{{"seq": 1, "kind": "toolInput", "turnId": "turn-1", "callId": "call-1", "tool": "Write", "detail": obj{"type": "write", "filePath": "main.go"}, "text": "package main"}})
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sink := inputSink{written: make(chan string, 1)}
	go func() { _, _ = host.ResumeTurn(ctx, providers.TurnRequest{SessionID: "a", TurnID: "turn-1"}, sink) }()
	select {
	case got := <-sink.written:
		if want := "call-1 Write main.go package main"; got != want {
			t.Fatalf("the turn was told %q, want %q", got, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the turn never heard of the file")
	}
}

func TestMessagesTheWorkerDidNotTakeComeBackWithTheTurn(t *testing.T) {
	for name, result := range map[string]obj{
		"current worker": {"LastText": "ok", "Undelivered": []string{"held back"}},
		"older worker":   {"LastText": "ok"},
	} {
		t.Run(name, func(t *testing.T) {
			host := fakeWorker(t, func(conn *stdiorpc.Conn, r *stdiorpc.Request) {
				switch r.Method {
				case "attach":
					_ = r.Reply(obj{"wire": 3, "build": "b", "turns": []obj{{"id": "turn-1"}}}, nil)
				case "turn.steer":
					_ = r.Reply(nil, errors.New("the turn takes no messages"))
					_ = conn.Notify("events", []obj{{"seq": 1, "kind": "done", "turnId": "turn-1", "result": result}})
				default:
					_ = r.Reply(obj{}, nil)
				}
			})
			steer := make(chan string, 1)
			steer <- "refused"
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			res, err := host.ResumeTurn(ctx, providers.TurnRequest{SessionID: "a", TurnID: "turn-1", SteerCh: steer}, textSink{})
			if err != nil || res.LastText != "ok" {
				t.Fatalf("result %+v, %v", res, err)
			}
			var want []string
			if held, ok := result["Undelivered"].([]string); ok {
				want = held
			}
			if want = append(want, "refused"); !slices.Equal(res.Undelivered, want) {
				t.Fatalf("undelivered = %q, want %q", res.Undelivered, want)
			}
		})
	}
}

// lateReturn is a context whose derived contexts, once the turn was sent, end only after the daemon let go of its workers: a request waits there before it returns its error.
type lateReturn struct {
	context.Context
	done, sent, detached chan struct{}
}

func (c lateReturn) Done() <-chan struct{} { return c.done }

// AfterFunc is what the context package asks of a foreign context it derives from; it calls the function it gets back when the derived context ends.
func (c lateReturn) AfterFunc(func()) func() bool {
	return func() bool {
		select {
		case <-c.sent:
			<-c.detached
		default:
		}
		return true
	}
}

// A daemon that closes before it hears that the worker took a turn leaves the turn to the worker instead of running it a second time.
func TestTurnBeingStartedIsLeftToItsWorker(t *testing.T) {
	ctx := lateReturn{context.Background(), make(chan struct{}), make(chan struct{}), make(chan struct{})}
	host := fakeWorker(t, func(_ *stdiorpc.Conn, r *stdiorpc.Request) {
		switch r.Method {
		case "attach":
			_ = r.Reply(obj{"wire": 3, "build": "old", "background": []obj{{"ID": "shell-1"}}}, nil)
		case "turn.start":
			close(ctx.sent)
		default:
			_ = r.Reply(obj{}, nil)
		}
	})
	go func() {
		<-ctx.sent
		host.Detach()
		close(ctx.detached)
	}()
	claude := &inDaemon{}
	_, err := host.Wrap(claude, providers.Adapter{Kind: "claude"}).RunTurn(ctx, providers.TurnRequest{SessionID: "a", TurnID: "turn-1", Detachable: true}, nil)
	if !errors.Is(err, providers.ErrTurnDetached) || claude.turns != 0 {
		t.Fatalf("the turn must be left to the worker: %v, run %d times in the daemon", err, claude.turns)
	}
}
