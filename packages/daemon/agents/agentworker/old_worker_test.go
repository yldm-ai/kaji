//go:build unix && !ios && !android

package agentworker_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/agentworker"
	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/internal/stdiorpc"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// inDaemon is a provider that notes the turns the daemon runs itself.
type inDaemon struct {
	providers.Provider
	turns int
}

func (p *inDaemon) RunTurn(context.Context, providers.TurnRequest, providers.EventSink) (providers.TurnResult, error) {
	p.turns++
	return providers.TurnResult{LastText: "in the daemon"}, nil
}

// fakeWorker returns a host that took up session "a" from a worker whose requests handle answers.
func fakeWorker(t *testing.T, handle func(conn *stdiorpc.Conn, r *stdiorpc.Request)) *agentworker.Host {
	t.Helper()
	return fakeWorkerWith(t, agentworker.HostOptions{}, handle)
}

func fakeWorkerWith(t *testing.T, opts agentworker.HostOptions, handle func(conn *stdiorpc.Conn, r *stdiorpc.Request)) *agentworker.Host {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "kaji-old-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "a.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		ready := make(chan struct{})
		var conn *stdiorpc.Conn
		conn = stdiorpc.New(c, c, stdiorpc.Options{Name: "fake worker", Handle: func(r *stdiorpc.Request) {
			<-ready
			handle(conn, r)
		}})
		close(ready)
	}()
	meta, _ := json.Marshal(obj{"sessionId": "a", "socketPath": socket, "build": "old", "pid": 1})
	if err := os.WriteFile(filepath.Join(dir, "a.json"), meta, 0o600); err != nil {
		t.Fatal(err)
	}
	opts.Command, opts.Dir = []string{"/usr/bin/false"}, dir
	host, err := agentworker.NewHost(opts)
	if err != nil {
		t.Fatal(err)
	}
	host.Restore()
	t.Cleanup(host.Detach)
	return host
}

// askingWorker stands in for a busy worker. Its turns ask a question whatever the request says, and end with the answer.
func askingWorker(t *testing.T) *agentworker.Host {
	t.Helper()
	return fakeWorker(t, func(conn *stdiorpc.Conn, r *stdiorpc.Request) {
		switch r.Method {
		case "attach":
			_ = r.Reply(obj{"wire": 3, "build": "old", "background": []obj{{"ID": "shell-1"}}}, nil)
		case "turn.start":
			_ = r.Reply(obj{}, nil)
			_ = conn.Notify("events", []obj{{"seq": 1, "kind": "question", "turnId": "turn-1", "askId": "ask-1", "question": obj{"id": "q-1"}}})
		case "answer":
			var p struct{ Err *struct{ Message string } }
			_ = json.Unmarshal(r.Params, &p)
			_ = r.Reply(obj{}, nil)
			text := "answered"
			if p.Err != nil {
				text = p.Err.Message
			}
			_ = conn.Notify("events", []obj{{"seq": 2, "kind": "done", "turnId": "turn-1", "result": obj{"LastText": text}}})
		default:
			_ = r.Reply(obj{}, nil)
		}
	})
}

func TestWorkerLearnsThatNobodyAnswersItsQuestions(t *testing.T) {
	host := askingWorker(t)
	if _, ok := host.LiveTurns("a"); !ok {
		t.Fatal("the worker must be taken up")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req := providers.TurnRequest{SessionID: "a", TurnID: "turn-1", Detachable: true}
	claude := &inDaemon{}
	res, err := host.Wrap(claude, providers.Adapter{Kind: "claude", Conf: protocol.ProviderUserConf{}}).RunTurn(ctx, req, nil)
	if err != nil || res.LastText != "nobody can answer questions of this agent" || claude.turns != 0 {
		t.Fatalf("the worker must run a Claude turn and learn that nobody answers: %+v %v", res, err)
	}
}

func TestWorkerOfAnotherWireVersionIsToldToExit(t *testing.T) {
	exited := make(chan struct{}, 1)
	host := fakeWorker(t, func(_ *stdiorpc.Conn, r *stdiorpc.Request) {
		if r.Method == "exit" {
			exited <- struct{}{}
		}
		_ = r.Reply(obj{"wire": 2, "build": "old"}, nil)
	})
	if _, ok := host.LiveTurns("a"); ok {
		t.Fatal("a worker of another version must not be taken up")
	}
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Fatal("the worker was not told to exit")
	}
}

// A turn stopped while its worker takes it runs there until the worker hears of the stop. Left running, its output would hold up everything the worker says about later turns.
func TestTurnStoppedWhileItStartsIsStoppedInTheWorker(t *testing.T) {
	host := fakeWorker(t, func(conn *stdiorpc.Conn, r *stdiorpc.Request) {
		var p struct {
			TurnID  string
			Request struct{ TurnID string }
		}
		_ = json.Unmarshal(r.Params, &p)
		switch r.Method {
		case "attach":
			_ = r.Reply(obj{"wire": 3, "build": "old", "background": []obj{{"ID": "shell-1"}}}, nil)
			return
		case "turn.start":
			_ = conn.Notify("events", []obj{{"seq": 1, "kind": "assistant", "turnId": p.Request.TurnID, "text": "working"}})
			if p.Request.TurnID == "turn-2" {
				_ = conn.Notify("events", []obj{{"seq": 2, "kind": "done", "turnId": "turn-2", "result": obj{"LastText": "second"}}})
			}
		case "turn.cancel":
			_ = conn.Notify("events", []obj{{"seq": 2, "kind": "done", "turnId": p.TurnID, "result": obj{}, "err": obj{"kind": "canceled"}}})
		}
		_ = r.Reply(obj{}, nil)
	})
	claude := host.Wrap(&inDaemon{}, providers.Adapter{Kind: "claude"})
	sink := textSink{text: make(chan string, 2)}
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := claude.RunTurn(stopped, providers.TurnRequest{SessionID: "a", TurnID: "turn-1", Detachable: true}, sink); !errors.Is(err, context.Canceled) {
		t.Fatalf("stopped turn: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := claude.RunTurn(ctx, providers.TurnRequest{SessionID: "a", TurnID: "turn-2", Detachable: true}, sink)
	if err != nil || res.LastText != "second" {
		t.Fatalf("next turn: %+v, %v", res, err)
	}
}

// A prompt that is still open when its turn ends is taken back after the outcome was reported, when nobody receives that turn any more.
func TestPromptTakenBackAfterItsTurnHoldsNothingUp(t *testing.T) {
	host := fakeWorker(t, func(conn *stdiorpc.Conn, r *stdiorpc.Request) {
		switch r.Method {
		case "attach":
			_ = r.Reply(busyAttach, nil)
			return
		case "turn.start":
			var p struct{ Request struct{ TurnID string } }
			_ = json.Unmarshal(r.Params, &p)
			id := p.Request.TurnID
			_ = conn.Notify("events", []obj{{"seq": 1, "kind": "question", "turnId": id, "askId": "ask-" + id, "question": obj{"id": "q-1"}}})
			_ = conn.Notify("events", []obj{{"seq": 2, "kind": "done", "turnId": id, "result": obj{"LastText": id}}})
		case "turn.settle":
			_ = conn.Notify("events", []obj{{"seq": 3, "kind": "askCancel", "turnId": "turn-1", "askId": "ask-turn-1"}})
		}
		_ = r.Reply(obj{}, nil)
	})
	claude := host.Wrap(&inDaemon{}, providers.Adapter{Kind: "claude"})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, id := range []string{"turn-1", "turn-2"} {
		req := detachable(id)
		req.AskQuestion = func(ctx context.Context, _ protocol.SessionQuestionRequest) (protocol.QuestionAnswerRequest, error) {
			<-ctx.Done()
			return protocol.QuestionAnswerRequest{}, ctx.Err()
		}
		res, err := claude.RunTurn(ctx, req, textSink{})
		if err != nil || res.LastText != id {
			t.Fatalf("%s: %+v, %v", id, res, err)
		}
		res.Settled()
	}
}

// A worker too busy to answer may take the turn later, when the daemon has given up on it.
func TestWorkerThatDoesNotAnswerAStartIsEnded(t *testing.T) {
	exited := make(chan struct{}, 1)
	host := fakeWorkerWith(t, agentworker.HostOptions{CallTimeout: 200 * time.Millisecond}, func(_ *stdiorpc.Conn, r *stdiorpc.Request) {
		switch r.Method {
		case "attach":
			_ = r.Reply(busyAttach, nil)
		case "exit":
			_ = r.Reply(obj{}, nil)
			exited <- struct{}{}
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := host.Wrap(&inDaemon{}, providers.Adapter{Kind: "claude"}).RunTurn(ctx, detachable("turn-1"), textSink{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("start: %v", err)
	}
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Fatal("the worker was left with the turn")
	}
	if host.Count() != 0 {
		t.Fatal("the next turn must get a worker of its own")
	}
}

// noticeSink keeps the notices of a turn.
type noticeSink struct {
	providers.EventSink
	notices []string
}

func (s *noticeSink) OnNotice(_, text string) { s.notices = append(s.notices, text) }

// A worker from before the owner's commands around tools drops them from a request. A turn that they guard must not run in it.
func TestOldWorkerRunsNoTurnThatCommandsGuard(t *testing.T) {
	for _, c := range []struct {
		name, when string
		knows      bool
		refused    bool
		notices    int
	}{
		{"before a tool", protocol.ToolHookBefore, false, true, 0},
		{"after a tool", protocol.ToolHookAfter, false, false, 1},
		{"a worker that knows them", protocol.ToolHookBefore, true, false, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			started := make(chan struct{}, 1)
			host := fakeWorker(t, func(conn *stdiorpc.Conn, r *stdiorpc.Request) {
				switch r.Method {
				case "attach":
					_ = r.Reply(obj{"wire": 3, "build": "old", "background": []obj{{"ID": "shell-1"}}, "toolHooks": c.knows}, nil)
					return
				case "turn.start":
					started <- struct{}{}
					_ = conn.Notify("events", []obj{{"seq": 1, "kind": "done", "turnId": "turn-1", "result": obj{"LastText": "ran"}}})
				}
				_ = r.Reply(obj{}, nil)
			})
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			req := detachable("turn-1")
			req.ToolHooks.Hooks = []protocol.ToolHook{{ID: "th-1", When: c.when, Command: "exit 2"}}
			claude, sink := &inDaemon{}, &noticeSink{}
			res, err := host.Wrap(claude, providers.Adapter{Kind: "claude"}).RunTurn(ctx, req, sink)
			if (err != nil) != c.refused || len(started) == 1 == c.refused || claude.turns != 0 {
				t.Fatalf("result %+v, %v, started in the worker %d, in the daemon %d", res, err, len(started), claude.turns)
			}
			if len(sink.notices) != c.notices {
				t.Fatalf("notices = %q", sink.notices)
			}
		})
	}
}
