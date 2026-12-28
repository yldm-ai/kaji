//go:build !js

package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-agio/agent/builtin"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeOllama loads its one model with the size it is asked for, or with its own, as Ollama does.
type fakeOllama struct {
	*httptest.Server
	mu sync.Mutex
	// own is the size of a load that names none, memory the largest that fits, and chosen what the model's owner set.
	own, memory, chosen, loaded int
	loads                       []int
	chats                       []map[string]any
	openAI                      int
	efforts                     []any
	answer                      func(n int) []string
}

func newFakeOllama(t *testing.T, own, memory, chosen int, answer func(n int) []string) *fakeOllama {
	t.Helper()
	f := &fakeOllama{own: own, memory: memory, chosen: chosen, answer: answer}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		// load gives the model the size a request names, and tells whether it fits.
		load := func() bool {
			size := f.own
			if options, _ := req["options"].(map[string]any); options["num_ctx"] != nil {
				size = int(options["num_ctx"].(float64))
			}
			if size > f.memory {
				w.WriteHeader(http.StatusInternalServerError)
				fmt.Fprint(w, `{"error":"model requires more system memory (9.8 GiB) than is available (6.1 GiB)"}`)
				return false
			}
			if size != f.loaded {
				f.loaded = size
				f.loads = append(f.loads, size)
			}
			return true
		}
		switch r.URL.Path {
		case "/api/version":
			fmt.Fprint(w, `{"version":"0.40.26"}`)
		case "/api/show":
			parameters := "stop \"<|im_end|>\""
			if f.chosen > 0 {
				parameters += fmt.Sprintf("\nnum_ctx                        %d", f.chosen)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"parameters": parameters, "capabilities": []string{"completion", "tools"}, "model_info": map[string]any{"general.architecture": "qwen3", "qwen3.context_length": 40960}})
		case "/api/ps":
			models := []map[string]any{}
			if f.loaded > 0 {
				models = append(models, map[string]any{"name": "qwen3:8b", "context_length": f.loaded})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"models": models})
		case "/api/generate":
			if load() {
				fmt.Fprint(w, `{"model":"qwen3:8b","done":true,"done_reason":"load"}`+"\n")
			}
		case "/api/chat":
			if load() {
				f.chats = append(f.chats, req)
				for _, line := range f.answer(len(f.chats)) {
					fmt.Fprintln(w, line)
				}
			}
		case "/v1/chat/completions":
			f.openAI++
			f.efforts = append(f.efforts, req["reasoning_effort"])
			w.Header().Set("Content-Type", "text/event-stream")
			for _, chunk := range kajiSays("Hello from the other address.") {
				fmt.Fprintf(w, "data: %s\n\n", chunk)
			}
			fmt.Fprint(w, "data: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func ollamaSays(text string) []string {
	return []string{
		`{"model":"qwen3:8b","message":{"role":"assistant","content":"","thinking":"Let me see."},"done":false}`,
		fmt.Sprintf(`{"model":"qwen3:8b","message":{"role":"assistant","content":%q},"done":false}`, text),
		`{"model":"qwen3:8b","message":{"role":"assistant","content":""},"done":true,"done_reason":"stop","prompt_eval_count":6100,"eval_count":12}`,
	}
}

func ollamaTurnOf(t *testing.T, f *fakeOllama) TurnResult {
	t.Helper()
	p := NewKajiProvider(protocol.ProviderUserConf{Options: map[string]any{protocol.KajiAgentOptionBaseURL: f.URL + "/v1"}}, t.TempDir())
	res, err := p.RunTurn(kajiTestContext(t), TurnRequest{Cwd: t.TempDir(), Prompt: "Say hello", Model: "qwen3:8b", Mode: "full-access", Background: noBackground{}, Options: p.conf.Options}, newRecordingSink())
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestKajiAgentGivesALocalModelRoom(t *testing.T) {
	skipKajiShell(t)
	f := newFakeOllama(t, 4096, 1<<20, 0, func(n int) []string {
		if n == 1 {
			return []string{
				`{"model":"qwen3:8b","message":{"role":"assistant","content":"","tool_calls":[{"id":"call_1","function":{"index":0,"name":"bash","arguments":{"command":"echo from-the-shell","description":"Say it"}}}]},"done":false}`,
				`{"model":"qwen3:8b","message":{"role":"assistant","content":""},"done":true,"done_reason":"stop","prompt_eval_count":6000,"eval_count":20}`,
			}
		}
		return ollamaSays("Hello.")
	})
	res := ollamaTurnOf(t, f)
	if res.LastText != "Hello." || res.Usage == nil || res.Usage.ContextWindowUsed == 0 || res.Usage.ContextWindowMaxTokens != 32768 {
		t.Errorf("the turn ended with %q and %+v", res.LastText, res.Usage)
	}
	if fmt.Sprint(f.loads) != "[4096 32768]" || f.openAI != 0 || len(f.chats) != 2 {
		t.Fatalf("loads %v, %d chats, %d requests without a size", f.loads, len(f.chats), f.openAI)
	}
	for _, chat := range f.chats {
		if chat["truncate"] != false || chat["shift"] != false || len(chat["tools"].([]any)) == 0 {
			t.Errorf("a chat lets Ollama drop messages, or has no tools: truncate %v, shift %v", chat["truncate"], chat["shift"])
		}
	}
	if raw, _ := json.Marshal(f.chats[1]["messages"]); !strings.Contains(string(raw), "from-the-shell") || !strings.Contains(string(raw), `"tool_calls"`) {
		t.Errorf("the second request lacks the command and its output: %s", raw)
	}
	// Loaded with enough by now, the model stays as it is.
	if ollamaTurnOf(t, f); len(f.loads) != 2 {
		t.Errorf("the next turn loaded the model again: %v", f.loads)
	}
}

// A local model that thinks by itself stops when the session says off, whatever its name is, and whoever chose its context.
func TestKajiAgentTurnsThinkingOff(t *testing.T) {
	for _, chosen := range []int{0, 12000} {
		f := newFakeOllama(t, 4096, 1<<20, chosen, func(int) []string { return ollamaSays("Hello.") })
		p := NewKajiProvider(protocol.ProviderUserConf{Options: map[string]any{protocol.KajiAgentOptionBaseURL: f.URL + "/v1"}}, t.TempDir())
		turn := func(level string, resume *protocol.SessionPersistenceHandle) ([]string, *protocol.SessionPersistenceHandle) {
			sink := newRecordingSink()
			res, err := p.RunTurn(kajiTestContext(t), TurnRequest{Cwd: t.TempDir(), Prompt: "Say hello", Model: "qwen3:8b", ThinkingOption: level, Mode: "full-access", Resume: resume, Background: noBackground{}, Options: p.conf.Options}, sink)
			if err != nil {
				t.Fatal(err)
			}
			return sink.notices, res.Persistence
		}
		notices, handle := turn("off", nil)
		again, handle := turn("off", handle)
		louder, _ := turn("high", handle)
		var got []any
		if chosen == 0 {
			for _, chat := range f.chats {
				got = append(got, chat["think"])
			}
			// This one thinks all the same, which the session hears once.
			if len(notices) != 1 || !strings.Contains(notices[0], "qwen3:8b") || len(again)+len(louder) != 0 {
				t.Errorf("notices %q, then %q and %q", notices, again, louder)
			}
		} else {
			got = f.efforts
		}
		want := "[false false high]"
		if chosen > 0 {
			want = "[none none high]"
		}
		if fmt.Sprint(got) != want {
			t.Errorf("with the context %d the model was told %v, want %s", chosen, got, want)
		}
	}
}

func TestKajiAgentTakesTheContextThereIs(t *testing.T) {
	hello := func(int) []string { return ollamaSays("Hello.") }
	for _, c := range []struct {
		name                string
		own, memory, chosen int
		loads               string
		window, openAI      int
	}{
		{"a computer with much memory", 40960, 1 << 20, 0, "[40960]", 40960, 0},
		{"one with little", 4096, 10000, 0, "[4096 8192]", 8192, 0},
		// The turn runs as before, with the window the agent library knows for the model.
		{"one with too little", 4096, 5000, 0, "[4096]", 131072, 1},
		{"a size the owner chose", 4096, 1 << 20, 12000, "[]", 12000, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFakeOllama(t, c.own, c.memory, c.chosen, hello)
			res := ollamaTurnOf(t, f)
			if fmt.Sprint(f.loads) != c.loads || f.openAI != c.openAI || res.Usage == nil || res.Usage.ContextWindowMaxTokens != c.window {
				t.Errorf("loads %v, %d requests without a size, usage %+v", f.loads, f.openAI, res.Usage)
			}
		})
	}
}

func TestOllamaRefusalsReachTheAgent(t *testing.T) {
	f := newFakeOllama(t, 4096, 1<<20, 0, func(n int) []string {
		return []string{`{"message":{"role":"assistant","content":"Half"},"done":false}`, `{"error":"the runner stopped"}`}
	})
	m, err := ollamaFor(t.Context(), kajiService{api: builtin.APIChat, baseURL: f.URL + "/v1"}, "qwen3:8b")
	if err != nil || m.turn == nil || m.window != 32768 || !m.is || m.pictures == nil || *m.pictures {
		t.Fatalf("ollamaFor = %+v, %v", m, err)
	}
	turn := m.turn
	ask := func() (int, string) {
		t.Helper()
		resp, err := (&http.Client{Transport: turn}).Post(f.URL+"/v1/chat/completions", "application/json", strings.NewReader(`{"model":"qwen3:8b","stream":true,"messages":[{"role":"user","content":"Hello"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, string(raw)
	}
	if code, body := ask(); code != http.StatusOK || !strings.Contains(body, "Half") || !strings.Contains(body, `"message":"the runner stopped"`) || strings.Contains(body, "[DONE]") {
		t.Errorf("an answer cut short came as %d %s", code, body)
	}
	f.mu.Lock()
	f.memory = 100
	f.mu.Unlock()
	if code, body := ask(); code != http.StatusInternalServerError || !strings.Contains(body, `"error":{"message":"model requires more system memory`) {
		t.Errorf("a refusal came as %d %s", code, body)
	}
}

// A turn that fills the context sums its own beginning up. What the summary covers stays away from the model in the rest of the turn, in the next turn and after a restart of the daemon, so no turn has to sum the same messages up again.
func TestKajiAgentKeepsACompactionInsideATurn(t *testing.T) {
	skipKajiShell(t)
	const steps = 8
	var f *fakeOllama
	summaries, step := 0, 0
	f = newFakeOllama(t, 4096, 1<<20, 0, func(n int) []string {
		chat := f.chats[n-1]
		if tools, _ := chat["tools"].([]any); len(tools) == 0 {
			summaries++
			return ollamaSays(fmt.Sprintf("checkpoint-%d", summaries))
		}
		raw, _ := json.Marshal(chat["messages"])
		answer := map[string]any{"role": "assistant", "content": "Ready."}
		if step < steps {
			step++
			command := fmt.Sprintf("echo step-%02d; head -c 16000 /dev/zero | tr '\\0' x", step)
			answer = map[string]any{"role": "assistant", "content": "", "tool_calls": []any{map[string]any{"id": fmt.Sprintf("call_%d", step), "function": map[string]any{"index": 0, "name": "bash", "arguments": map[string]any{"command": command, "description": "Do a step"}}}}}
		}
		said, _ := json.Marshal(map[string]any{"model": "qwen3:8b", "message": answer, "done": false})
		// The model counts what it was sent, about four characters a token.
		return []string{string(said), fmt.Sprintf(`{"model":"qwen3:8b","message":{"role":"assistant","content":""},"done":true,"done_reason":"stop","prompt_eval_count":%d,"eval_count":20}`, len(raw)/4)}
	})
	// seen are the steps and the summaries that a request holds.
	mark := regexp.MustCompile(`step-\d\d|checkpoint-\d`)
	seen := func(chat map[string]any) string {
		raw, _ := json.Marshal(chat["messages"])
		found := mark.FindAllString(string(raw), -1)
		slices.Sort(found)
		return strings.Join(slices.Compact(found), " ")
	}

	home, cwd := t.TempDir(), t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	turn := func(prompt string, resume *protocol.SessionPersistenceHandle) *protocol.SessionPersistenceHandle {
		t.Helper()
		// Each turn has an agent of its own, as after a restart, that knows only what is on the disk.
		p := NewKajiProvider(protocol.ProviderUserConf{Options: map[string]any{protocol.KajiAgentOptionBaseURL: f.URL + "/v1"}}, home)
		res, err := p.RunTurn(ctx, TurnRequest{Cwd: cwd, Prompt: prompt, Model: "qwen3:8b", Mode: "full-access", Resume: resume, Background: noBackground{}, Options: p.conf.Options}, newRecordingSink())
		if err != nil || res.LastText != "Ready." {
			t.Fatalf("the turn ended with %q, %v", res.LastText, err)
		}
		return res.Persistence
	}
	handle := turn("Do all steps", nil)
	if summaries == 0 {
		t.Fatal("the turn never summed anything up")
	}
	after, asked, held := summaries, len(f.chats), seen(f.chats[len(f.chats)-1])
	if strings.Contains(held, "step-01") || !strings.Contains(held, fmt.Sprintf("step-%02d", steps)) || !strings.Contains(held, fmt.Sprintf("checkpoint-%d", after)) {
		t.Fatalf("the end of the turn held %q", held)
	}
	for _, prompt := range []string{"And now?", "Still there?"} {
		handle = turn(prompt, handle)
		if got := seen(f.chats[len(f.chats)-1]); got != held {
			t.Errorf("%q was sent with %q, want %q as at the end of the long turn", prompt, got, held)
		}
	}
	if summaries != after || len(f.chats) != asked+2 {
		t.Errorf("two short turns took %d requests and %d more summaries", len(f.chats)-asked, summaries-after)
	}
}
