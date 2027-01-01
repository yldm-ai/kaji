//go:build !js

package bots

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// larkBot is a bot in Lark that person ou_7 may ask, and that answers with what turn returns.
func larkBot(t *testing.T, fs *fakeFeishu, decides bool, turn func(ctx context.Context, ask providers.TurnRequest) string) *groupFixture {
	t.Helper()
	f, b, _ := chatBot(t, fs.URL, nil, nil, protocol.BotConnector{Kind: protocol.BotConnectorLark, AppID: feishuApp, SigningSecret: feishuSecret})
	ask := protocol.BotPermAsk
	if _, err := f.svc.UpdateBot(protocol.BotUpdateRequest{BotID: b.ID, PermissionMode: &ask}); err != nil {
		t.Fatal(err)
	}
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

// Words that follow a question which never reached the chat do not answer it. The chat is asked then.
func TestLarkAsksAgainWhatDidNotArrive(t *testing.T) {
	questions := []protocol.SessionQuestionItem{{Question: "Which colour?"}, {Question: "Any wish?"}}
	for name, lost := range map[string]int{"the first question": 0, "the next question": 1} {
		t.Run(name, func(t *testing.T) {
			fs := newFakeFeishu(t)
			larkBot(t, fs, true, func(ctx context.Context, ask providers.TurnRequest) string {
				if strings.Contains(ask.Prompt, "are you there") {
					return "here"
				}
				r, err := ask.AskQuestion(ctx, protocol.SessionQuestionRequest{Kind: "question", Open: true, Questions: questions})
				if err != nil {
					return err.Error()
				}
				return r.Answers["Which colour?"] + "/" + r.Answers["Any wish?"]
			})
			say := func(text string) {
				fs.write(feishuWrite{from: "ou_7", chat: "oc_1", content: feishuPlain(text)})
			}
			asked := func(i int, text string) {
				t.Helper()
				if !strings.Contains(text, questions[i].Question) || codeInChat.FindString(text) == "" {
					t.Fatalf("the chat got %q, want the question %q", text, questions[i].Question)
				}
			}
			answers := []string{"blue", "soon, please"}
			before := "buy a bicycle"
			for i := range lost {
				say(before)
				asked(i, fs.answer(t).Text)
				before = answers[i]
			}
			fs.deaf.Store(true)
			say(before)
			select {
			case text := <-fs.refused:
				asked(lost, text)
			case <-time.After(20 * time.Second):
				t.Fatal("no question")
			}
			// Time for the failure to be noted.
			fs.silent(t)
			fs.deaf.Store(false)
			say("are you there")
			asked(lost, fs.answer(t).Text)
			for i := lost; i < len(answers); i++ {
				say(answers[i])
				if i+1 < len(answers) {
					asked(i+1, fs.answer(t).Text)
				}
			}
			var texts []string
			for range 3 {
				texts = append(texts, fs.answer(t).Text)
			}
			slices.Sort(texts)
			if want := []string{"Answered.", "blue/soon, please", "here"}; !slices.Equal(texts, want) {
				t.Errorf("answers = %q, want %q", texts, want)
			}
		})
	}
}
