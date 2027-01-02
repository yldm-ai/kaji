//go:build !js

package providers

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
)

// runFakeOpenCode2 emulates OpenCode 2: it reports its version and speaks ACP. session/load streams the earlier conversation again and session/resume does not; FAKE_NO_RESUME hides session/resume. With FAKE_MODELS, a list with commas, session/new offers only a free model of OpenCode, and the list follows in an update; "none" never sends one. FAKE_NOT_READY refuses the first session/new, as OpenCode does while it reads its providers. A prompt answers with the MCP servers the session was opened with, and every method called is appended to FAKE_CALLS.
func runFakeOpenCode2() {
	if slices.Contains(os.Args, "--version") {
		version := os.Getenv("FAKE_VERSION")
		if version == "" {
			version = "opencode v2.5.1"
		}
		fmt.Println(version)
		return
	}
	if !slices.Contains(os.Args, "acp") {
		os.Exit(3)
	}
	enc := json.NewEncoder(os.Stdout)
	reply := func(id json.RawMessage, result any) {
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
	}
	say := func(text string) {
		_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "ses_2", "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": text}}}})
	}
	model := ""
	options := func(models ...string) []map[string]any {
		choices := make([]map[string]string, 0, len(models))
		for _, m := range models {
			choices = append(choices, map[string]string{"value": m, "name": m})
		}
		return []map[string]any{{"id": "model", "name": "Model", "category": "model", "type": "select", "currentValue": model, "options": choices}}
	}
	late := os.Getenv("FAKE_MODELS")
	noResume := os.Getenv("FAKE_NO_RESUME") != ""
	notReady := os.Getenv("FAKE_NOT_READY") != ""
	servers := ""
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		var msg rpcEnvelope
		if json.Unmarshal(sc.Bytes(), &msg) != nil || msg.Method == "" {
			continue
		}
		if f, err := os.OpenFile(os.Getenv("FAKE_CALLS"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			_, _ = fmt.Fprintln(f, msg.Method)
			_ = f.Close()
		}
		var params struct {
			McpServers []struct {
				Name    string              `json:"name"`
				URL     string              `json:"url"`
				Headers []map[string]string `json:"headers"`
			} `json:"mcpServers"`
			SessionID string `json:"sessionId"`
			Value     string `json:"value"`
			Prompt    []struct {
				Text string `json:"text"`
			} `json:"prompt"`
		}
		_ = json.Unmarshal(msg.Params, &params)
		for _, s := range params.McpServers {
			servers += s.Name + " " + s.URL
			for _, h := range s.Headers {
				servers += " " + h["name"] + "=" + h["value"]
			}
		}
		switch msg.Method {
		case "initialize":
			caps := map[string]any{"resume": map[string]any{}}
			if noResume {
				caps = map[string]any{}
			}
			reply(msg.ID, map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{"loadSession": true, "sessionCapabilities": caps}})
		case "session/new":
			if notReady {
				notReady = false
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32603, "message": "Internal error: No models are available", "data": map[string]any{"errorName": "CatalogNotReady"}}})
				continue
			}
			res := map[string]any{"sessionId": "ses_2"}
			if os.Getenv("FAKE_ACP_MODES") != "" {
				res["modes"] = map[string]any{
					"currentModeId": "build",
					"availableModes": []map[string]any{
						{"id": "build", "name": "Build"},
						{"id": "plan", "name": "Plan"},
					},
				}
			}
			if late != "" {
				model = "opencode/free"
				res["configOptions"] = options(model)
			}
			reply(msg.ID, res)
			if late != "" && late != "none" {
				time.Sleep(200 * time.Millisecond)
				list := append(strings.Split(late, ","), "opencode/free")
				model = list[0]
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "ses_2", "update": map[string]any{"sessionUpdate": "config_option_update", "configOptions": options(list...)}}})
			}
		case "session/set_config_option":
			model = params.Value
			reply(msg.ID, map[string]any{"configOptions": options(append(strings.Split(late, ","), "opencode/free")...)})
		case "session/resume":
			reply(msg.ID, map[string]any{})
		case "session/load":
			if params.SessionID == "nosuch" {
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32602, "message": "Invalid params: session not found: nosuch"}})
				continue
			}
			say("EARLIER REPLY ")
			update := func(u map[string]any) {
				_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "ses_2", "update": u}})
			}
			chunk := func(kind, id, text string) {
				update(map[string]any{"sessionUpdate": kind, "messageId": id, "content": map[string]any{"type": "text", "text": text}})
			}
			chunk("user_message_chunk", "m1", "<system-instructions>\nrules\n</system-instructions>")
			chunk("user_message_chunk", "m1", "Explain this repo")
			update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "t1", "title": "read", "status": "pending", "rawInput": map[string]any{"filePath": "README.md"}})
			update(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "t1", "status": "completed", "rawOutput": map[string]any{"output": "# Kaji"}})
			chunk("agent_message_chunk", "m2", "It is ")
			chunk("agent_message_chunk", "m2", "Kaji.")
			reply(msg.ID, map[string]any{})
		case "session/list":
			reply(msg.ID, map[string]any{"sessions": []map[string]any{
				{"sessionId": "ses_child", "cwd": "/w", "title": "child", "updatedAt": "2026-12-22T07:08:05.865Z", "_meta": map[string]any{"opencode/child-session": map[string]any{"id": "ses_child"}}},
				{"sessionId": "ses_2", "cwd": "/w", "title": "Repo tour", "updatedAt": "2026-12-22T07:04:53.605Z"},
			}})
		case "session/prompt":
			if os.Getenv("FAKE_ASK_PERMISSION") != "" {
				_ = enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      "perm-bash-1",
					"method":  "session/request_permission",
					"params": map[string]any{
						"sessionId": "ses_2",
						"toolCall":  map[string]any{"toolCallId": "tc-bash-1", "name": "bash", "title": "echo hi", "kind": "execute", "rawInput": map[string]any{"command": "echo hi"}},
						"options":   []map[string]string{{"optionId": "allow_once", "kind": "allow_once"}, {"optionId": "reject_once", "kind": "reject_once"}},
					},
				})
				var ans struct {
					Result struct {
						Outcome struct {
							OptionID string `json:"optionId"`
						} `json:"outcome"`
					} `json:"result"`
				}
				for sc.Scan() {
					if json.Unmarshal(sc.Bytes(), &ans) == nil && ans.Result.Outcome.OptionID != "" {
						break
					}
				}
				say("perm=" + ans.Result.Outcome.OptionID + "|")
			}
			if late != "" {
				say("model=" + model + "|")
			}
			say(params.Prompt[len(params.Prompt)-1].Text + "|" + servers)
			reply(msg.ID, map[string]any{"stopReason": "end_turn"})
		default:
			reply(msg.ID, map[string]any{})
		}
	}
}
