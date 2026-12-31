//go:build !js && !ios && !android

package state

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/widget"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSpokenAnswer(t *testing.T) {
	words := locales.In("en")
	session := func(title string, kind AttentionKind) liveSession { return liveSession{Title: title, Kind: kind} }
	for _, c := range []struct {
		name   string
		waits  []liveSession
		silent []string
		nobody bool
		want   string
	}{
		{"nothing", nil, nil, false, "Nothing is waiting for you."},
		{"one", []liveSession{session("Parser", AttentionReady)}, nil, false, "One conversation is waiting for you.\nParser: Finished."},
		{"the urgent ones first, and no more than three by name", []liveSession{session("A", AttentionReady), session("B", AttentionReady), session("C", AttentionPermission), session("D", AttentionQuestion)}, nil, false,
			"4 conversations are waiting for you.\nC: Waiting for approval.\nD: Waiting for an answer.\nA: Finished."},
		{"one computer is silent", nil, []string{"Studio"}, false, "Nothing is waiting for you.\nNo answer from Studio."},
		{"nobody answered", nil, []string{"Studio", "Laptop"}, true, "No answer from Studio, Laptop."},
	} {
		if got := spokenAnswer(words, c.waits, c.silent, c.nobody); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// The question what waits is answered from the computers themselves, without a word of the conversation, and the answer changes nothing there.
func TestSiriAsksWhatWaits(t *testing.T) {
	if text, err := AnswerIntent(t.Context(), widget.Intent{ID: "other"}); err == nil {
		t.Fatalf("an unknown question is answered with %q", text)
	}
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if text, err := AnswerIntent(gone, widget.Intent{ID: waitingIntent, Language: "ja"}); err != nil || text != locales.In("ja").SpokenNotOpen() {
		t.Fatalf("without a window: %q, %v", text, err)
	}

	d, owner := startPairingDaemon(t)
	made, err := owner.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "Parser"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := owner.CreateSession(t.Context(), protocol.CreateSessionRequest{WorkspaceID: made.Workspace.ID, Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	hosts, err := json.Marshal([]HostEntry{{ID: "studio", Name: "Studio", URL: d.WSURL()}})
	if err != nil {
		t.Fatal(err)
	}
	stored, err := json.Marshal(map[string]any{"version": 0, "value": string(hosts)})
	if err != nil {
		t.Fatal(err)
	}
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Size(390, 844), nsgotest.Environment(core.Environment{Idiom: core.IdiomPhone, Locale: "en"}), nsgotest.Secrets(map[string]string{}), nsgotest.Widgets(true),
		nsgotest.Storage(map[string]string{"kaji.remoteHosts": string(stored), "kaji.lastHost": `{"version":0,"value":"studio"}`}))
	app.WaitUntil(20*time.Second, func() bool {
		return s.ConnStatus.GetUntracked() == "connected" && len(s.Sessions.GetUntracked()) == 1
	})
	ask := func() string {
		t.Helper()
		type answer struct {
			text string
			err  error
		}
		done := make(chan answer, 1)
		go func() {
			text, err := AnswerIntent(context.Background(), widget.Intent{ID: waitingIntent})
			done <- answer{text, err}
		}()
		var got answer
		app.WaitUntil(30*time.Second, func() bool {
			select {
			case got = <-done:
				return true
			default:
				return false
			}
		})
		if got.err != nil {
			t.Fatal(got.err)
		}
		return got.text
	}
	if got := ask(); got != "Nothing is waiting for you." {
		t.Fatalf("with nothing done: %q", got)
	}
	if _, err := owner.SendMessage(t.Context(), protocol.SendSessionMessageRequest{SessionID: a.ID, Text: "Rename the parser"}); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.WaitForFinish(t.Context(), a.ID, 20000); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if got := ask(); !strings.HasPrefix(got, "One conversation is waiting for you.\n") || !strings.HasSuffix(got, ": Finished.") {
			t.Fatalf("after a turn: %q", got)
		}
	}
}
