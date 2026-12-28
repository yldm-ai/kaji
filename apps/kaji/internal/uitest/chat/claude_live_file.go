//go:build !js

package chat

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fileClaude is a Claude Code that writes one file in pieces: the frames of "begin" beside it, a moment later those of "more", and those of "end" once "finish" exists.
const fileClaude = `#!/bin/sh
case " $* " in
*" --version "*) echo '1.0.0 (Claude Code)'; exit 0;;
*" --input-format "*) ;;
*) exit 1;;
esac
at="$(dirname "$0")"
read -r prompt
cat "$at/begin"
for part in more login end; do
	until [ -e "$at/go-$part" ]; do sleep 0.05; done
	cat "$at/$part"
done
read -r next
`

const liveFile = `package main

import (
	"log"
	"net/http"
)

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", health)
	mux.HandleFunc("POST /login", login)
	log.Fatal(http.ListenAndServe(":8080", mux))
}

func health(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

func login(w http.ResponseWriter, r *http.Request) {
	http.Error(w, "not yet", http.StatusNotImplemented)
}
`

// ClaudeLiveFile covers a file Claude Code writes: its last lines and their number are on screen while the model still writes them, on a computer and on a phone, and the finished call takes their place.
func ClaudeLiveFile(t *testing.T) {
	// A short neutral path keeps the machine's temp directory out of screenshots.
	root, err := os.MkdirTemp("/tmp", "claude-file-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	dir, bin := filepath.Join(root, "app"), filepath.Join(root, "bin")
	for _, d := range []string{dir, bin} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	type frame = map[string]any
	text := func(s string) string {
		b, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	path := filepath.Join(dir, "main.go")
	event := func(e frame) frame { return frame{"type": "stream_event", "session_id": "s1", "event": e} }
	call := func(input frame) frame {
		return frame{"type": "tool_use", "id": "toolu_1", "name": "Write", "input": input}
	}
	piece := func(s string) frame {
		return event(frame{"type": "content_block_delta", "index": 0, "delta": frame{"type": "input_json_delta", "partial_json": s}})
	}
	message := func(role string, content frame) frame {
		return frame{"type": role, "session_id": "s1", "message": frame{"id": "m1", "role": role, "content": []frame{content}}}
	}
	first, rest, _ := strings.Cut(text(liveFile), "func main")
	middle, last, _ := strings.Cut(rest, "func login")
	login, _, _ := strings.Cut(last, "http.Error")
	for name, frames := range map[string][]frame{
		"begin": {
			{"type": "system", "subtype": "init", "session_id": "s1"},
			event(frame{"type": "message_start", "message": frame{"id": "m1"}}),
			event(frame{"type": "content_block_start", "index": 0, "content_block": call(frame{})}),
			piece(`{"file_path": ` + text(path) + `, "content": ` + first),
		},
		"more":  {piece("func main" + middle)},
		"login": {piece("func login" + login)},
		"end": {
			message("assistant", call(frame{"file_path": path, "content": liveFile})),
			message("user", frame{"type": "tool_result", "tool_use_id": "toolu_1", "content": "File created successfully"}),
			{"type": "result", "subtype": "success", "session_id": "s1"},
		},
	} {
		var out []byte
		for _, f := range frames {
			line, err := json.Marshal(f)
			if err != nil {
				t.Fatal(err)
			}
			out = append(append(out, line...), '\n')
		}
		if err := os.WriteFile(filepath.Join(bin, name), out, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(fileClaude), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Start the server", InitialSession: &protocol.SessionConfig{Provider: "claude", Title: "Start the server"}, InitialPrompt: "Write a small server with a login."})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	fixture.RevealRow(app, res.Workspace.ID)
	app.Press("id:ws-row-" + res.Workspace.ID)
	const conversation = "id:session-conversation >> "
	// Claude Code writes the next part once the screens show the one before: what came before a screen opened reaches it with the next part only. The daemon reads the input every 200 ms.
	next := func(part string) {
		t.Helper()
		time.Sleep(250 * time.Millisecond)
		if err := os.WriteFile(filepath.Join(bin, "go-"+part), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	app.WaitFor(conversation+"id:tool-inspect-write", 10*time.Second)
	next("more")
	app.WaitFor(conversation+"id:tool-writing >> text:/StatusNoContent/", 10*time.Second)
	if got := app.Find(conversation + "id:tool-writing-lines").Text; got != "+18" {
		t.Fatalf("the row counts %q lines, want +18", got)
	}
	if app.Exists(conversation + "id:tool-writing >> text:/package main/") {
		t.Fatal("the row shows the whole file, not its last lines")
	}
	app.Settle()
	app.Screenshot("claude-live-file/01-writing")

	phone := fixture.StartPhoneTestAppOn(t, d, state.BootOptions{SkipFirstRun: true})
	fixture.PressMobileTab(phone, "tab-spaces")
	fixture.RevealRow(phone, res.Workspace.ID)
	phone.Press("id:ws-row-" + res.Workspace.ID)
	phone.WaitFor("id:thread-working", 10*time.Second)
	next("login")
	phone.WaitFor("id:thread-working >> text:/^func login/", 10*time.Second)
	phone.Press("id:thread-working")
	phone.WaitFor("id:thread-steps-sheet >> id:thread-step-writing >> text:/StatusNoContent/", 10*time.Second)
	phone.Settle()
	phone.Screenshot("claude-live-file/02-phone")

	next("end")
	app.WaitForGone(conversation+"id:tool-writing", 10*time.Second)
	phone.WaitForGone("id:thread-step-writing", 10*time.Second)
	page, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: res.Session.ID})
	if err != nil {
		t.Fatal(err)
	}
	var calls []protocol.TimelineItem
	for _, row := range page.Rows {
		if row.Item.Type == protocol.TimelineToolCall {
			calls = append(calls, row.Item)
		}
	}
	if len(calls) != 1 || calls[0].Detail == nil || calls[0].Detail.Writing != nil || calls[0].Detail.Content != liveFile {
		t.Fatalf("the finished call is stored as %+v", calls)
	}
}
