//go:build !js

package providers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A stop has to reach the service, which otherwise writes its answer to the end and bills it: the service here writes for as long as somebody listens.
func TestKajiAgentStopEndsTheRequest(t *testing.T) {
	text := map[string]string{
		protocol.KajiAgentAPIChat:      `{"choices":[{"delta":{"content":"word "}}]}`,
		protocol.KajiAgentAPIResponses: `{"type":"response.output_text.delta","item_id":"m1","output_index":0,"content_index":0,"delta":"word "}`,
		protocol.KajiAgentAPIAnthropic: `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"word "}}`,
	}
	first := map[string][]string{
		protocol.KajiAgentAPIAnthropic: {`{"type":"message_start","message":{"id":"m1","role":"assistant","content":[],"usage":{"input_tokens":1,"output_tokens":1}}}`, `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`},
		protocol.KajiAgentAPIResponses: {`{"type":"response.created","response":{"id":"r1"}}`, `{"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"m1","role":"assistant","content":[]}}`},
	}
	for api, delta := range text {
		t.Run(api, func(t *testing.T) {
			ctx, stop := context.WithCancel(kajiTestContext(t))
			gone := make(chan struct{}, 8)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost {
					http.NotFound(w, r)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				for _, chunk := range first[api] {
					fmt.Fprintf(w, "data: %s\n\n", chunk)
				}
				for i := 0; ; i++ {
					fmt.Fprintf(w, "data: %s\n\n", delta)
					w.(http.Flusher).Flush()
					if i == 3 {
						stop()
					}
					select {
					case <-r.Context().Done():
						gone <- struct{}{}
						return
					case <-time.After(10 * time.Millisecond):
					}
				}
			}))
			defer srv.Close()
			conf := protocol.ProviderUserConf{
				Env:     map[string]string{protocol.KajiAgentAPIKeyEnv: kajiTestKey},
				Options: map[string]any{protocol.KajiAgentOptionBaseURL: srv.URL, protocol.KajiAgentOptionAPI: api},
			}
			p := NewKajiProvider(conf, t.TempDir())
			_, err := p.RunTurn(ctx, TurnRequest{Cwd: t.TempDir(), Prompt: "Write a novel", Model: "first", Mode: "full-access", Background: noBackground{}, Options: conf.Options, Launch: LaunchOverride{Env: conf.Env}}, newRecordingSink())
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v", err)
			}
			select {
			case <-gone:
			case <-time.After(5 * time.Second):
				t.Fatal("the service still writes")
			}
		})
	}
}

func TestKajiAgentStopEndsTheRequestToOllama(t *testing.T) {
	ctx, stop := context.WithCancel(kajiTestContext(t))
	gone := make(chan struct{}, 8)
	f := newFakeOllama(t, 40960, 40960, 0, func(int) []string { return nil })
	inner := f.Config.Handler
	f.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			inner.ServeHTTP(w, r)
			return
		}
		for i := 0; ; i++ {
			fmt.Fprintln(w, `{"model":"qwen3:8b","message":{"role":"assistant","content":"word "},"done":false}`)
			w.(http.Flusher).Flush()
			if i == 3 {
				stop()
			}
			select {
			case <-r.Context().Done():
				gone <- struct{}{}
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
	})
	p := NewKajiProvider(protocol.ProviderUserConf{Options: map[string]any{protocol.KajiAgentOptionBaseURL: f.URL + "/v1"}}, t.TempDir())
	_, err := p.RunTurn(ctx, TurnRequest{Cwd: t.TempDir(), Prompt: "Write a novel", Model: "qwen3:8b", Mode: "full-access", Background: noBackground{}, Options: p.conf.Options}, newRecordingSink())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	select {
	case <-gone:
	case <-time.After(5 * time.Second):
		t.Fatal("Ollama still writes")
	}
}
