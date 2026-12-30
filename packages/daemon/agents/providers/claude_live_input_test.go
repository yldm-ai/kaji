//go:build !js

package providers

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPartialWrite reads the input of a call cut after every byte: the path comes as a whole, and the text only grows.
func TestPartialWrite(t *testing.T) {
	want := "package main\n\n// \"quoted\" \\ tab\there, 日本, \U0001F600 and <b>\n"
	input, err := json.Marshal(map[string]any{"content": want, "file_path": "/w/main.go"})
	if err != nil {
		t.Fatal(err)
	}
	pathFirst := []byte(`{"replace_all":false,"file_path":"/w/main.go","edits":[{"a":1}],"content":` + strings.Replace(string(input[len(`{"content":`):]), `,"file_path":"/w/main.go"`, "", 1))
	escaped := []byte(`{"file_path":"/w/main.go","content":"\ud83d\ude00 \u00e9\n"}`)
	for _, c := range []struct {
		input []byte
		want  string
	}{{pathFirst, want}, {escaped, "\U0001F600 é\n"}, {input, want}} {
		last := ""
		for n := range len(c.input) + 1 {
			path, text := partialWrite(c.input[:n], "content")
			if path != "" && path != "/w/main.go" {
				t.Fatalf("after %q the path is %q", c.input[:n], path)
			}
			if !strings.HasPrefix(text, last) || !strings.HasPrefix(c.want, text) {
				t.Fatalf("after %q the text went from %q to %q", c.input[:n], last, text)
			}
			last = text
		}
		if last != c.want {
			t.Fatalf("the whole text is %q", last)
		}
	}
	for _, other := range []string{"", "[1]", `"content"`, `{"file_path":7,"content":`, `{"file_path"`, `{"content":12`} {
		if path, text := partialWrite([]byte(other), "content"); path != "" || text != "" {
			t.Errorf("%q gives %q and %q", other, path, text)
		}
	}
}

// inputSink also shows what calls are going to write.
type inputSink struct{ *callSink }

func (s inputSink) OnToolInput(callID, _ string, detail *protocol.ToolCallDetail, text string) {
	s.add("write "+callID+" "+detail.FilePath, text)
}

func (s inputSink) OnToolCallUpdate(callID string, status protocol.ToolCallStatus, _ *protocol.ToolCallDetail) {
	s.calls = append(s.calls, fmt.Sprintf("%s %s", status, callID))
}

func TestClaudeFileIsShownAsItIsWritten(t *testing.T) {
	pace := claudeInputPace
	claudeInputPace = 0
	t.Cleanup(func() { claudeInputPace = pace })
	begin := func(index int, id, name string) string {
		return fmt.Sprintf(`{"type":"stream_event","parent_tool_use_id":null,"event":{"type":"content_block_start","index":%d,"content_block":{"type":"tool_use","id":%q,"name":%q,"input":{}}}}`, index, id, name)
	}
	piece := func(index int, text string) string {
		return fmt.Sprintf(`{"type":"stream_event","parent_tool_use_id":null,"event":{"type":"content_block_delta","index":%d,"delta":{"type":"input_json_delta","partial_json":%q}}}`, index, text)
	}
	whole := func(id, name, input string) string {
		return fmt.Sprintf(`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","content":[{"type":"tool_use","id":%q,"name":%q,"input":%s}]}}`, id, name, input)
	}
	for _, c := range []struct {
		name   string
		frames []string
		want   []string
	}{
		{"a file and an edit", []string{
			messageStart("m1"), begin(1, "w", "Write"), piece(1, ""), piece(1, `{"file_pa`), piece(1, `th":"a.go","content":"one\`), piece(1, `ntwo`), piece(1, `"}`), whole("w", "Write", `{"file_path":"a.go","content":"one\ntwo"}`),
			begin(2, "e", "Edit"), piece(2, `{"file_path":"a.go","old_string":"two","new_string":"th`), piece(2, `ree"}`), whole("e", "Edit", `{"file_path":"a.go","old_string":"two","new_string":"three"}`), resultFrame,
		}, []string{"write w a.go: one\ntwo", "tool w", "write e a.go: three", "tool e"}},
		{"a command", []string{messageStart("m1"), begin(1, "b", "Bash"), piece(1, `{"command":"ls"}`), completeTool("m1", "b"), resultFrame}, []string{"tool b"}},
		{"asked again midway", []string{
			messageStart("m1"), begin(0, "w", "Write"), piece(0, `{"file_path":"a.go","content":"on`), messageStart("m2"), piece(0, `e"}`), begin(0, "x", "Write"), piece(0, `{"file_path":"a.go","content":"one"}`), whole("x", "Write", `{"file_path":"a.go","content":"one"}`), resultFrame,
		}, []string{"write w a.go: on", "canceled w", "write x a.go: one", "tool x"}},
	} {
		for way, handle := range map[string]func(*claudeSession, string){
			"line":  func(s *claudeSession, f string) { s.handleRawLine([]byte(f)) },
			"event": func(s *claudeSession, f string) { handleFrame(t, s, f) },
		} {
			t.Run(c.name+"/"+way, func(t *testing.T) {
				sink := inputSink{&callSink{recordingSink: newRecordingSink()}}
				s, _ := liveSession(sink)
				for _, f := range c.frames {
					handle(s, f)
				}
				if !slices.Equal(sink.calls, c.want) {
					t.Fatalf("shown:\n%q\nwant:\n%q", sink.calls, c.want)
				}
			})
		}
	}
	claudeInputPace = time.Hour
	sink := inputSink{&callSink{recordingSink: newRecordingSink()}}
	s, _ := liveSession(sink)
	for _, f := range []string{messageStart("m1"), begin(0, "w", "Write"), piece(0, `{"file_path":"a.go","content":"on`), piece(0, `e`)} {
		handleFrame(t, s, f)
	}
	if !slices.Equal(sink.calls, []string{"write w a.go: on"}) {
		t.Fatalf("within one pace came %q", sink.calls)
	}
}
