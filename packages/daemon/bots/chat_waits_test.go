//go:build !js

package bots

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// larkBot is a bot in Lark that person ou_7 may ask, and that answers with what turn returns.
func larkBot(t *testing.T, fs *fakeFeishu, decides bool, turn func(ctx context.Context, ask providers.TurnRequest) string) *groupFixture {
	t.Helper()
	f, b, _ := chatBot(t, fs.URL, nil, nil, protocol.BotConnector{Kind: protocol.BotConnectorLark, AppID: feishuApp, SigningSecret: feishuSecret})
	f.provider.turn = turn
	if _, err := f.svc.AddAccessRule(protocol.BotAccessRule{BotID: b.ID, Source: protocol.BotConnectorLark, Principal: "ou_7", MayDecide: decides}); err != nil {
		t.Fatal(err)
	}
	return f
}

// waitingSession waits until the session of the chat asks for something other than before.
func waitingSession(t *testing.T, f *groupFixture, before string) (session, request string) {
	t.Helper()
	for range 1000 {
		for _, a := range f.sessions.List("", false) {
			if p := a.PendingPermissions; len(p) > 0 && p[0].ID != before {
				return a.ID, p[0].ID
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("nothing waits")
	return "", ""
}

// A turn that asks in Kaji again and again tells the chat once per message.
func TestLarkHearsOnceThatItWaits(t *testing.T) {
	fs := newFakeFeishu(t)
	f := larkBot(t, fs, false, func(ctx context.Context, ask providers.TurnRequest) string {
		for range 4 {
			if _, err := ask.AskPermissionResponse(ctx, bash("make release")); err != nil {
				return err.Error()
			}
		}
		return "released"
	})
	for range 2 {
		id := fs.write(feishuWrite{from: "ou_7", chat: "oc_1", content: feishuPlain("release it")})
		if m := fs.answer(t); m.Reply != id || m.Text != chatWaits+chatWaitsHint {
			t.Fatalf("answer = %+v", m)
		}
		request := ""
		for range 4 {
			var session string
			session, request = waitingSession(t, f, request)
			// Time for a notice that should not come.
			fs.silent(t)
			if err := f.sessions.ResolvePermission(protocol.PermissionResponseRequest{SessionID: session, PermissionID: request, Decision: protocol.PermissionAllowOnce}); err != nil {
				t.Fatal(err)
			}
		}
		if m := fs.answer(t); m.Reply != id || m.Text != "released" {
			t.Fatalf("answer = %+v", m)
		}
	}
	fs.silent(t)
}

// A message that Lark delivers twice is one message.
func TestLarkDeliversTwice(t *testing.T) {
	fs := newFakeFeishu(t)
	larkBot(t, fs, false, func(context.Context, providers.TurnRequest) string { return "answer" })
	for range 2 {
		fs.next = 0
		fs.write(feishuWrite{from: "ou_7", chat: "oc_1", content: feishuPlain("hello")})
	}
	if m := fs.answer(t); m.Text != "answer" {
		t.Fatalf("answer = %+v", m)
	}
	fs.silent(t)
}

// What a permitted person writes while a question waits is its answer.
func TestLarkTakesAPlainAnswer(t *testing.T) {
	fs := newFakeFeishu(t)
	f := larkBot(t, fs, true, func(ctx context.Context, ask providers.TurnRequest) string {
		r, err := ask.AskQuestion(ctx, protocol.SessionQuestionRequest{Kind: "question", Open: true, Questions: []protocol.SessionQuestionItem{
			{Question: "Which one?", OptionsOnly: true, Options: []protocol.SessionQuestionOption{{Label: "Red"}, {Label: "Blue"}}},
			{Question: "Any wish?"},
		}})
		if err != nil {
			return err.Error()
		}
		return r.Answers["Which one?"] + "/" + r.Answers["Any wish?"]
	})
	say := func(text string) {
		fs.write(feishuWrite{from: "ou_7", chat: "oc_1", content: feishuPlain(text)})
	}
	say("buy a bicycle")
	if m := fs.answer(t); codeInChat.FindString(m.Text) == "" {
		t.Fatalf("question = %+v", m)
	}
	say("green")
	if m := fs.answer(t); m.Text != "Answer with the number of a choice." {
		t.Fatalf("answer = %+v", m)
	}
	say("2")
	if m := fs.answer(t); codeInChat.FindString(m.Text) == "" {
		t.Fatalf("second question = %+v", m)
	}
	say("soon, please")
	// The reply of the turn that goes on can come first.
	if texts := []string{fs.answer(t).Text, fs.answer(t).Text}; !slices.Contains(texts, "Answered.") || !slices.Contains(texts, "Blue/soon, please") {
		t.Errorf("answers = %q", texts)
	}
	if got := decisions(t, f); len(got) != 2 {
		t.Errorf("notes = %q", got)
	}
}

// Words without the code never approve anything.
func TestLarkApprovesOnlyWithTheCode(t *testing.T) {
	fs := newFakeFeishu(t)
	f := larkBot(t, fs, true, func(ctx context.Context, ask providers.TurnRequest) string {
		_, err := ask.AskPermissionResponse(ctx, bash("make release"))
		if err != nil {
			return ""
		}
		return "released"
	})
	fs.write(feishuWrite{from: "ou_7", chat: "oc_1", content: feishuPlain("release it")})
	if m := fs.answer(t); codeInChat.FindString(m.Text) == "" {
		t.Fatalf("request = %+v", m)
	}
	fs.write(feishuWrite{from: "ou_7", chat: "oc_1", content: feishuPlain("yes")})
	fs.silent(t)
	if session, _ := waitingSession(t, f, ""); session == "" || len(decisions(t, f)) != 0 {
		t.Error("the request was decided")
	}
}
