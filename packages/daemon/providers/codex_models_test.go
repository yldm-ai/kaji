//go:build !js

package providers

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// runFakeCodexModelsServer lists models and answers a turn with the one its thread was started with. It refuses those in KAJI_FAKE_CODEX_REFUSED in the words of the service.
func runFakeCodexModelsServer() {
	enc := json.NewEncoder(os.Stdout)
	sc := bufio.NewScanner(os.Stdin)
	model := ""
	for sc.Scan() {
		var msg rpcEnvelope
		if json.Unmarshal(sc.Bytes(), &msg) != nil || len(msg.ID) == 0 {
			continue
		}
		result := map[string]any{}
		switch msg.Method {
		case "model/list":
			var data []map[string]any
			for _, id := range []string{"gpt-6-luna", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-5.6-luna", "gpt-5.5"} {
				data = append(data, map[string]any{"id": id})
			}
			result["data"] = data
		case "thread/start", "thread/resume":
			var params struct {
				Model string `json:"model"`
			}
			_ = json.Unmarshal(msg.Params, &params)
			model = params.Model
			result["thread"] = map[string]any{"id": "codex-app-1"}
		case "turn/start":
			result["turn"] = map[string]any{"id": "turn-1"}
		}
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})
		if msg.Method != "turn/start" && msg.Method != "thread/compact/start" {
			continue
		}
		turn := map[string]any{"id": "turn-1", "status": "completed"}
		if slices.Contains(strings.Fields(os.Getenv("KAJI_FAKE_CODEX_REFUSED")), model) {
			turn["status"] = "failed"
			turn["error"] = map[string]any{"message": fmt.Sprintf("The '%s' model is not supported when using Codex with a ChatGPT account.", model)}
		} else if msg.Method == "thread/compact/start" {
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "item/completed", "params": map[string]any{"item": map[string]any{"type": "contextCompaction", "id": "c"}}})
		} else {
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "item/agentMessage/delta", "params": map[string]any{"delta": "by " + model}})
		}
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "turn/completed", "params": map[string]any{"turn": turn}})
	}
}

// A session can name a family of models. The first one that the service runs answers, while a model named in full is never replaced by another.
func TestCodexModelByItsFamily(t *testing.T) {
	const solTerra = "gpt-5.6-sol gpt-5.6-terra"
	for name, tc := range map[string]struct {
		model, refused string
		want           string // the answer
		used           string // TurnResult.Model
		notices        int
		err            []string
	}{
		"version":            {model: "5.6", want: "by gpt-5.6-sol", used: "gpt-5.6-sol"},
		"version with gpt":   {model: "gpt-5.6", want: "by gpt-5.6-sol", used: "gpt-5.6-sol"},
		"label":              {model: "GPT 5.6 Terra", want: "by gpt-5.6-terra", used: "gpt-5.6-terra"},
		"without gpt":        {model: "5.6-luna", want: "by gpt-5.6-luna", used: "gpt-5.6-luna"},
		"no variants":        {model: "gpt-5.5", want: "by gpt-5.5"},
		"full ID":            {model: "gpt-5.6-terra", want: "by gpt-5.6-terra"},
		"not listed":         {model: "gpt-7", want: "by gpt-7"},
		"none":               {want: "by "},
		"first ones refused": {model: "5.6", refused: solTerra, want: "by gpt-5.6-luna", used: "gpt-5.6-luna", notices: 2},
		"all refused": {model: "5.6", refused: solTerra + " gpt-5.6-luna", used: "gpt-5.6-luna", notices: 2,
			err: []string{"The 'gpt-5.6-luna' model is not supported", "Choose another model: gpt-6-luna, gpt-5.5"}},
		"full ID refused": {model: "gpt-5.6-sol", refused: solTerra,
			err: []string{"The 'gpt-5.6-sol' model is not supported", "Choose another model: gpt-6-luna, gpt-5.6-terra, gpt-5.6-luna, gpt-5.5"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("KAJI_FAKE_CODEX_REFUSED", tc.refused)
			cx := NewCodexProvider(protocol.ProviderUserConf{BinaryPath: writeHelperWrapper(t, "codex-app-server-models")})
			sink := newRecordingSink()
			res, err := cx.RunTurn(context.Background(), TurnRequest{Cwd: t.TempDir(), Prompt: "go", Model: tc.model}, sink)
			if (err != nil) != (len(tc.err) > 0) {
				t.Fatalf("error = %v", err)
			}
			for _, want := range tc.err {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q lacks %q", err, want)
				}
			}
			if err != nil && !IsRefusedError(err.Error()) {
				t.Errorf("%q no longer counts as refused", err)
			}
			if sink.assistant != tc.want || res.Model != tc.used || len(sink.notices) != tc.notices {
				t.Errorf("answer %q by %q with notices %q", sink.assistant, res.Model, sink.notices)
			}
		})
	}
}

// A session whose first model of the family is refused can be compacted, as its turns run.
func TestCodexCompactsWithAModelOfTheFamily(t *testing.T) {
	t.Setenv("KAJI_FAKE_CODEX_REFUSED", "gpt-5.6-sol")
	for model, want := range map[string]string{"5.6": "gpt-5.6-terra", "gpt-5.6-sol": ""} {
		cx := NewCodexProvider(protocol.ProviderUserConf{BinaryPath: writeHelperWrapper(t, "codex-app-server-models")})
		resume := &protocol.SessionPersistenceHandle{Provider: "codex", ProviderSessionID: "codex-app-1"}
		res, err := cx.Compact(t.Context(), CompactRequest{TurnRequest: TurnRequest{Cwd: t.TempDir(), Model: model, Resume: resume}}, newRecordingSink())
		if (err == nil) != (want != "") || res.Model != want {
			t.Errorf("%s: compacted by %q, %v, want %q", model, res.Model, err, want)
		}
	}
}
