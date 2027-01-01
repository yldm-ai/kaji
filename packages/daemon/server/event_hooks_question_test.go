//go:build !js

package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const deviceLogin = "The sign-in waits for you. Open https://github.com/login/device and enter the code 7F3A-91BC."

// signingInProvider is an askingProvider whose reply to "login:" leaves the sign-in that it tells of running.
type signingInProvider struct{ askingProvider }

func (p *signingInProvider) RunTurn(ctx context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	if text, ok := strings.CutPrefix(req.Prompt, "login:"); ok {
		req.Background.OnBackgroundWork([]providers.BackgroundWorkInput{{ID: "b1", Kind: protocol.BackgroundWorkKindShell, Command: "gh auth login"}})
		sink.OnAssistantDelta(text)
		return providers.TurnResult{}, nil
	}
	return p.askingProvider.RunTurn(ctx, req, sink)
}

func startQuestionHook(t *testing.T) (*Daemon, <-chan protocol.HookEvent) {
	t.Helper()
	events := make(chan protocol.HookEvent, 200)
	hook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var ev protocol.HookEvent
		if err := json.NewDecoder(r.Body).Decode(&ev); err != nil {
			t.Error(err)
		}
		events <- ev
	}))
	t.Cleanup(hook.Close)
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("event_webhook:\n  url: "+hook.URL+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := &signingInProvider{askingProvider{MockProvider: providers.NewMockProvider()}}
	d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{p}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d, events
}

// A question reaches the event webhook at once, over HTTP, with the session and what it asks. Nobody has to look at the session to learn of it.
func TestEventWebhookDeliversAQuestionAtOnce(t *testing.T) {
	d, events := startQuestionHook(t)
	id := dispatch(t, d, "form:Which region should the bucket be in?", protocol.ProvenanceCLI)
	ev := nextControlEvent(t, events, "the question", func(ev protocol.HookEvent) bool {
		return about(id)(ev) && ev.Type == protocol.HookSessionQuestion
	})
	if ev.State != protocol.HookStateNeedsInput || len(ev.Needs) != 1 || !strings.Contains(ev.Needs[0].Text, "Which region should the bucket be in?") || ev.Needs[0].RequestID == "" || ev.Needs[0].Code != "" {
		t.Fatalf("event = %+v", ev)
	}
	if ev.NeedsInputSince == nil || ev.Time.Sub(*ev.NeedsInputSince) > 5*time.Second {
		t.Fatalf("asked at %v and told at %v", ev.NeedsInputSince, ev.Time)
	}
	if !strings.Contains(ev.Summary, "Which region") {
		t.Fatalf("summary = %q", ev.Summary)
	}
}

// The code of a device sign-in is in the event, and the session that waits for it is neither done nor in need of input while its command runs.
func TestEventWebhookDeliversThePendingCode(t *testing.T) {
	d, events := startQuestionHook(t)
	for prompt, state := range map[string]string{
		"login:" + deviceLogin: protocol.HookStateWaiting,
		"say:" + deviceLogin:   protocol.HookStateBlocked,
	} {
		id := dispatch(t, d, prompt, protocol.ProvenanceCLI)
		var seen []string
		ev := nextControlEvent(t, events, "the code", func(ev protocol.HookEvent) bool {
			if !about(id)(ev) {
				return false
			}
			seen = append(seen, ev.Type+":"+ev.State)
			return ev.Type == protocol.HookSessionQuestion
		})
		if ev.State != state || len(ev.Needs) != 1 || ev.Needs[0].Code != "7F3A-91BC" || !strings.Contains(ev.Summary, "7F3A-91BC") {
			t.Fatalf("%s: event = %+v", prompt, ev)
		}
		for _, s := range seen {
			if strings.HasSuffix(s, ":"+protocol.HookStateDone) || strings.HasSuffix(s, ":"+protocol.HookStateNeedsInput) {
				t.Errorf("%s: events before the code: %v", prompt, seen)
			}
		}
	}
}

// The same holds for the control center, which watches the sessions of other hosts.
func TestControlCenterDeliversThePendingCode(t *testing.T) {
	_, host, _, events := startAskingHost(t, false)
	id := dispatch(t, host, "say:"+deviceLogin, protocol.ProvenanceCLI)
	ev := nextControlEvent(t, events, "the code", func(ev protocol.HookEvent) bool {
		return about(id)(ev) && ev.Type == protocol.HookSessionQuestion
	})
	if ev.HostName != "alpha" || len(ev.Needs) != 1 || ev.Needs[0].Code != "7F3A-91BC" {
		t.Fatalf("event = %+v", ev)
	}
}
