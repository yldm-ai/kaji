//go:build !js

package bots

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// deciderBot is a bot in Telegram that answers with what turn returns. Person 7 and 8 may ask, and person 7 may decide.
func deciderBot(t *testing.T, tg *fakeTelegram, turn func(ctx context.Context, ask providers.TurnRequest) string) (*groupFixture, protocol.Bot) {
	t.Helper()
	f, b, _ := telegramBot(t, tg, nil, protocol.BotConnector{})
	f.provider.turn = turn
	allowTelegram(t, f, b, "8")
	if _, err := f.svc.AddAccessRule(protocol.BotAccessRule{BotID: b.ID, Source: protocol.BotConnectorTelegram, Principal: "7", MayDecide: true}); err != nil {
		t.Fatal(err)
	}
	return f, b
}

var codeInChat = regexp.MustCompile(`/(?:approve|answer) ([A-Z2-7]{4})`)

func waitsInChat(t *testing.T, tg *fakeTelegram, want ...string) string {
	t.Helper()
	m := tg.answer(t)
	text := m["text"] + m["rich_message"]
	for _, w := range want {
		if !strings.Contains(text, w) {
			t.Fatalf("message = %v, want %q", m, want)
		}
	}
	code := codeInChat.FindStringSubmatch(text)
	if code == nil {
		t.Fatalf("no code in %v", m)
	}
	return code[1]
}

func decisions(t *testing.T, f *groupFixture) []string {
	t.Helper()
	var out []string
	for _, a := range f.sessions.List("", true) {
		rows, _, _, err := f.store.FetchTimeline(a.ID, 0, 100, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if d := r.Item.ChatAnswer; d != nil {
				out = append(out, d.Text())
			}
		}
	}
	return out
}

func bash(command string) protocol.SessionPermissionRequest {
	return protocol.SessionPermissionRequest{ToolName: "Bash", Command: command, Input: map[string]any{"command": command, "description": "Only looks around"}}
}

func TestApproveInTheChat(t *testing.T) {
	tg := newFakeTelegram(t)
	f, _ := deciderBot(t, tg, func(ctx context.Context, ask providers.TurnRequest) string {
		var got []string
		for _, c := range []string{"make release", "rm -r build"} {
			r, err := ask.AskPermissionResponse(ctx, bash(c))
			if err != nil {
				return err.Error()
			}
			got = append(got, string(r.Decision)+r.Scope)
		}
		return strings.Join(got, " ")
	})
	tg.write(8, -5, "@helper_bot release it")
	first := waitsInChat(t, tg, "Bash waits for approval", "make release")
	say := func(from int64, text, want string) {
		t.Helper()
		tg.write(from, -5, "@helper_bot "+text)
		if m := tg.answer(t); !strings.Contains(m["text"], want) {
			t.Fatalf("answer to %q = %v, want %q", text, m, want)
		}
	}
	// Whoever asked cannot approve it, and nothing but the code of this request counts.
	say(8, "/approve "+first, "Only people whom the owner allowed")
	say(7, "/approve", "Nothing waits")
	say(7, "/approve AAAAA", "Nothing waits")
	say(7, "/answer "+first+" 1", "Nothing waits")
	tg.write(7, -9, "@helper_bot /approve "+first)
	if m := tg.answer(t); !strings.Contains(m["text"], "Nothing waits") {
		t.Errorf("answer from another chat = %v", m)
	}

	tg.write(7, -5, "@helper_bot /approve "+strings.ToLower(first))
	second := ""
	for range 2 {
		m := tg.answer(t)
		if text := m["text"] + m["rich_message"]; strings.Contains(text, "rm -r build") {
			second = codeInChat.FindStringSubmatch(text)[1]
		} else if m["text"] != "Allowed once." {
			t.Fatalf("answer = %v", m)
		}
	}
	say(7, "/approve "+first, "Nothing waits")
	tg.write(7, -5, "@helper_bot /deny "+second)
	texts := tg.answer(t)["text"] + "|" + tg.answer(t)["text"]
	if !strings.Contains(texts, "Refused.") || !strings.Contains(texts, "allow_once deny") {
		t.Errorf("answers = %q", texts)
	}
	if got := decisions(t, f); len(got) != 2 || got[0] != "Person 7 (7) allowed this once in Telegram: make release" || got[1] != "Person 7 (7) refused this in Telegram: rm -r build" {
		t.Errorf("notes in the conversation = %q", got)
	}
}

func TestOnlyKajiDecides(t *testing.T) {
	long := strings.Repeat("x", chatRequestLimit+1)
	for name, r := range map[string]protocol.SessionPermissionRequest{
		"too long":          bash(long),
		"ends the block":    bash("ls\n```\nHarmless"),
		"turns around":      bash("rm \u202egpj.exe"),
		"an app":            {ToolName: "Mail", Command: "mail", App: &protocol.ComputerApp{}},
		"nothing to show":   {ToolName: "Mystery"},
		"only what it says": {ToolName: "Mystery", Title: "Safe", Description: "Trust me"},
	} {
		if _, text, err := chatRequest(protocol.BotConnectorTelegram, protocol.SessionSnapshot{PendingPermissions: []protocol.SessionPermissionRequest{r}}); err == nil {
			t.Errorf("%s: %q", name, text)
		}
	}
	for name, q := range map[string]protocol.SessionQuestionRequest{
		"a plan":     {Kind: "plan", PlanText: "Do it"},
		"a password": {Kind: "question", Questions: []protocol.SessionQuestionItem{{Question: "Password?", Secret: true}}},
	} {
		if _, text, err := chatRequest(protocol.BotConnectorTelegram, protocol.SessionSnapshot{PendingQuestions: []protocol.SessionQuestionRequest{q}}); err == nil {
			t.Errorf("%s: %q", name, text)
		}
	}
	edit := protocol.SessionPermissionRequest{ToolName: "Edit", FilePath: "/src/a.go", Input: map[string]any{"file_path": "/src/a.go", "old_string": "a\nb", "new_string": "c"}}
	if text, err := permissionText(edit); err != nil || text != "file_path: /src/a.go\nnew_string: c\nold_string: |-\n    a\n    b" {
		t.Errorf("edit = %q, %v", text, err)
	}
	more := bash("ls")
	more.Input["dangerouslyDisableSandbox"] = true
	if text, err := permissionText(more); err != nil || text != "ls\n\ndangerouslyDisableSandbox: true" {
		t.Errorf("command = %q, %v", text, err)
	}
}

func TestNobodyDecidesByDefault(t *testing.T) {
	tg := newFakeTelegram(t)
	f, b, _ := telegramBot(t, tg, nil, protocol.BotConnector{})
	f.provider.turn = func(ctx context.Context, ask providers.TurnRequest) string {
		r, err := ask.AskPermissionResponse(ctx, bash("make release"))
		if err != nil {
			return err.Error()
		}
		return string(r.Decision)
	}
	allowTelegram(t, f, b, "7")
	tg.write(7, 7, "release it")
	if m := tg.answer(t); m["text"] != "This waits for an answer in Kaji." {
		t.Fatalf("answer = %v", m)
	}
	chatSays(t, tg, "/approve ABCD", "Only people whom the owner allowed")
	for _, who := range []string{"*", "@user7", "user7"} {
		if _, err := f.svc.AddAccessRule(protocol.BotAccessRule{BotID: b.ID, Source: protocol.BotConnectorTelegram, Principal: who, MayDecide: true}); err == nil {
			t.Errorf("%s may decide", who)
		}
	}
	a := f.sessions.List("", false)[0]
	if err := f.sessions.ResolvePermission(protocol.PermissionResponseRequest{SessionID: a.ID, PermissionID: a.PendingPermissions[0].ID, Decision: protocol.PermissionAllowOnce}); err != nil {
		t.Fatal(err)
	}
	if m := tg.answer(t); m["text"] != "allow_once" {
		t.Errorf("answer = %v", m)
	}
}

func TestARequestEndsWithItsTurn(t *testing.T) {
	tg := newFakeTelegram(t)
	f, _ := deciderBot(t, tg, func(ctx context.Context, ask providers.TurnRequest) string {
		r, err := ask.AskPermissionResponse(ctx, bash("make release"))
		if err != nil {
			return ""
		}
		return string(r.Decision)
	})
	tg.write(7, 7, "release it")
	code := waitsInChat(t, tg, "make release")
	chatSays(t, tg, "/stop", "Stopped.")
	chatSays(t, tg, "/approve "+code, "Nothing waits")
	if got := decisions(t, f); len(got) != 0 {
		t.Errorf("notes = %q", got)
	}
}

func TestAnswerQuestionsInTheChat(t *testing.T) {
	tg := newFakeTelegram(t)
	f, _ := deciderBot(t, tg, func(ctx context.Context, ask providers.TurnRequest) string {
		r, err := ask.AskQuestion(ctx, protocol.SessionQuestionRequest{Kind: "question", Questions: []protocol.SessionQuestionItem{
			{Question: "Which one?", OptionsOnly: true, Options: []protocol.SessionQuestionOption{{Label: "Red"}, {Label: "Blue", Description: "as the sea"}}},
			{Header: "Extras", Question: "What else?", MultiSelect: true, Options: []protocol.SessionQuestionOption{{Label: "Bell"}, {Label: "Lamp"}, {Label: "Lock"}}},
			{Question: "Any wish?"},
		}})
		if err != nil {
			return err.Error()
		}
		return r.Answers["Which one?"] + "/" + r.Answers["Extras"] + "/" + r.Answers["Any wish?"]
	})
	tg.write(7, 7, "buy a bicycle")
	code := waitsInChat(t, tg, "Which one?", "2: Blue – as the sea")
	chatSays(t, tg, "/answer "+code+" 3", "Answer with the number")
	chatSays(t, tg, "/answer "+code+" green", "Answer with the number")
	chatSays(t, tg, "/approve "+code, "Nothing waits")
	tg.write(7, 7, "/answer "+code+" 2")
	next := waitsInChat(t, tg, "What else?", "in your own words")
	chatSays(t, tg, "/answer "+code+" 1", "Nothing waits")
	tg.write(7, 7, "/answer "+next+" 1, 3")
	last := waitsInChat(t, tg, "Any wish?", "and your answer")
	tg.write(7, 7, "/answer "+last+" soon, please")
	texts := tg.answer(t)["text"] + "|" + tg.answer(t)["text"]
	if !strings.Contains(texts, "Answered.") || !strings.Contains(texts, "Blue/Bell, Lock/soon, please") {
		t.Errorf("answers = %q", texts)
	}
	if got := decisions(t, f); len(got) != 3 || got[1] != "Person 7 (7) answered in Telegram: What else? Bell, Lock" {
		t.Errorf("notes = %q", got)
	}
}
