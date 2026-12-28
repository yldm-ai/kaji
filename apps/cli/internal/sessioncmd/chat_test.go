//go:build !js

package sessioncmd

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// chatHost records what the chat asks of the session's host.
type chatHost struct {
	sent, ids   []string
	stopped     int
	permissions []protocol.PermissionResponseRequest
	answers     []protocol.QuestionAnswerRequest
	err         error
}

func (h *chatHost) SendMessage(_ context.Context, req protocol.SendSessionMessageRequest) (protocol.SessionSnapshot, error) {
	h.sent, h.ids = append(h.sent, req.Text), append(h.ids, req.ClientMessageID)
	return protocol.SessionSnapshot{}, h.err
}

func (h *chatHost) AbortSession(context.Context, string) error { h.stopped++; return h.err }

func (h *chatHost) ResolvePermission(_ context.Context, req protocol.PermissionResponseRequest) error {
	h.permissions = append(h.permissions, req)
	return h.err
}

func (h *chatHost) AnswerQuestion(_ context.Context, req protocol.QuestionAnswerRequest) error {
	h.answers = append(h.answers, req)
	return h.err
}

// chatTest drives a chat as the program would, with a clock of its own, and keeps what it printed.
type chatTest struct {
	t       *testing.T
	c       *chat
	host    *chatHost
	clock   time.Time
	printed string
	left    bool
}

func startChat(t *testing.T, session protocol.SessionSnapshot, rows ...protocol.TimelineRow) *chatTest {
	h := &chatHost{}
	session.ID = "s1"
	x := &chatTest{t: t, host: h, c: newChat(h, session, rows), clock: time.Unix(1000, 0)}
	x.c.now = func() time.Time { return x.clock }
	x.send(tea.WindowSizeMsg{Width: 80, Height: 24}, chatColorsLate{})
	return x
}

func (x *chatTest) send(msgs ...tea.Msg) {
	for _, m := range msgs {
		_, cmd := x.c.Update(m)
		x.run(cmd)
	}
}

// run carries out what the chat asked the program for. Ticks are left out, as the clock is the test's.
func (x *chatTest) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	got := make(chan tea.Msg, 1)
	go func() { got <- cmd() }()
	var msg tea.Msg
	select {
	case msg = <-got:
	case <-time.After(50 * time.Millisecond):
		return
	}
	switch msg := msg.(type) {
	case nil:
	case tea.QuitMsg:
		x.left = true
	case chatPrinted, chatDone, chatBack, chatStillGone, chatEnded:
		x.send(msg)
	default:
		// Batches and sequences are lists of commands, and a printed line is a message with its text.
		v := reflect.ValueOf(msg)
		if v.Kind() == reflect.Slice {
			for i := range v.Len() {
				if c, ok := v.Index(i).Interface().(tea.Cmd); ok {
					x.run(c)
				}
			}
		} else if v.Kind() == reflect.Struct && v.NumField() == 1 && v.Type().Field(0).Name == "messageBody" {
			x.printed += ansi.Strip(v.Field(0).String()) + "\n"
		}
	}
}

func (x *chatTest) key(names ...string) {
	for _, n := range names {
		k := tea.Key{Text: n}
		switch n {
		case "enter":
			k = tea.Key{Code: tea.KeyEnter}
		case "esc":
			k = tea.Key{Code: tea.KeyEscape}
		case "down":
			k = tea.Key{Code: tea.KeyDown}
		case "space":
			k = tea.Key{Code: tea.KeySpace, Text: " "}
		case "ctrl+c":
			k = tea.Key{Code: 'c', Mod: tea.ModCtrl}
		case "ctrl+j":
			k = tea.Key{Code: 'j', Mod: tea.ModCtrl}
		default:
			k.Code = []rune(n)[0]
		}
		x.send(tea.KeyPressMsg(k))
	}
}

func (x *chatTest) write(s string) {
	for _, r := range s {
		x.key(string(r))
	}
}

func (x *chatTest) update(s protocol.SessionSnapshot) {
	s.ID = "s1"
	x.send(chatEvents{events: []watchEvent{{update: &s}}})
	x.clock = x.clock.Add(time.Second)
}

func (x *chatTest) stream(row protocol.TimelineRow, delta string) {
	x.send(chatEvents{events: []watchEvent{{stream: &protocol.SessionStreamEvent{Type: protocol.StreamTimeline, SessionID: "s1", Row: &row, Delta: delta}}}})
}

func (x *chatTest) view() string { return ansi.Strip(x.c.View().Content) }

func (x *chatTest) wants(where, got string, want ...string) {
	x.t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			x.t.Fatalf("%s lacks %q:\n%s", where, w, got)
		}
	}
}

func chatText1(seq int64, typ protocol.TimelineItemType, text string, streaming bool) protocol.TimelineRow {
	return protocol.TimelineRow{Sequence: seq, Item: protocol.TimelineItem{Type: typ, Text: text, Streaming: streaming}}
}

func TestChatPrintsARowOnceItIsFinished(t *testing.T) {
	x := startChat(t, protocol.SessionSnapshot{Title: "Fix the build", Status: protocol.SessionStatusRunning}, chatText1(1, protocol.TimelineUserMessage, "fix it", false))
	x.wants("the start", x.printed, "Fix the build", "› fix it")

	x.stream(chatText1(2, protocol.TimelineAssistantMessage, "I will **look", true), "I will **look")
	x.wants("the view", x.view(), "look")
	if strings.Contains(x.printed, "look") {
		t.Fatalf("text that still comes is in the scrollback:\n%s", x.printed)
	}
	// The host may send the text of a long row cut.
	x.stream(chatText1(2, protocol.TimelineAssistantMessage, "I will…", true), " into** it.")
	x.stream(chatText1(2, protocol.TimelineAssistantMessage, "I will…", false), "")
	x.wants("the scrollback", x.printed, "I will look into it.")
	if strings.Contains(x.view(), "look into") {
		t.Fatalf("a finished row is still drawn:\n%s", x.view())
	}

	tool := protocol.TimelineRow{Sequence: 3, Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Bash", ToolStatus: protocol.ToolCallRunning, Detail: &protocol.ToolCallDetail{Command: "go test ./..."}}}
	x.stream(tool, "")
	x.wants("the view", x.view(), "● Bash  go test ./...")
	tool.Item.ToolStatus, tool.Item.Detail = protocol.ToolCallFailed, &protocol.ToolCallDetail{Command: "go test ./...", Output: "FAIL one\nFAIL two"}
	x.stream(tool, "")
	x.stream(tool, "")
	if strings.Count(x.printed, "Bash") != 1 {
		t.Fatalf("a tool call is not printed once:\n%s", x.printed)
	}
	x.wants("the scrollback", x.printed, "  FAIL one\n  FAIL two")
}

// A row that arrived while the history was read is in it once, and one the session took back is not shown.
func TestChatJoinsTheHistoryWithWhatComes(t *testing.T) {
	x := &chatTest{t: t, host: &chatHost{}, clock: time.Unix(1000, 0)}
	x.c = newChat(x.host, protocol.SessionSnapshot{ID: "s1", Title: "T"}, []protocol.TimelineRow{chatText1(1, protocol.TimelineUserMessage, "one", false), chatText1(2, protocol.TimelineUserMessage, "two", false)})
	x.stream(chatText1(2, protocol.TimelineUserMessage, "two", false), "")
	x.stream(chatText1(3, protocol.TimelineUserMessage, "three", false), "")
	gone := chatText1(1, protocol.TimelineUserMessage, "one", false)
	gone.Retired = true
	x.stream(gone, "")
	x.send(tea.WindowSizeMsg{Width: 80, Height: 24}, chatColorsLate{})
	if strings.Contains(x.printed, "one") || strings.Count(x.printed, "› two") != 1 || strings.Index(x.printed, "› three") < strings.Index(x.printed, "› two") {
		t.Fatalf("the conversation is\n%s", x.printed)
	}
}

func TestChatSendsStopsAndLeaves(t *testing.T) {
	x := startChat(t, protocol.SessionSnapshot{Status: protocol.SessionStatusRunning})
	x.write("first")
	x.key("ctrl+j")
	x.write("second")
	x.wants("the view", x.view(), "› first", "\n  second")
	x.key("enter")
	if len(x.host.sent) != 1 || x.host.sent[0] != "first\nsecond" || x.c.input.Value() != "" {
		t.Fatalf("sent %q, the box has %q", x.host.sent, x.c.input.Value())
	}
	x.update(protocol.SessionSnapshot{Status: protocol.SessionStatusRunning, QueuedMessages: []protocol.QueuedMessage{{ID: "q", Text: "first\nsecond"}}})
	x.wants("the view", x.view(), "Waits: first second", "Esc stops")

	x.key("esc")
	x.wants("the view", x.view(), "Esc again stops the session")
	x.clock = x.clock.Add(time.Minute)
	x.key("esc")
	if x.host.stopped != 0 {
		t.Fatal("two presses a minute apart stopped the session")
	}
	x.key("esc")
	if x.host.stopped != 1 {
		t.Fatal("the second press did not stop the session")
	}

	x.host.err = errors.New("no connection")
	x.write("again")
	x.key("enter")
	x.wants("the view", x.view(), "Could not send the message: no connection", "› again")
	x.key("ctrl+c")
	if x.left || x.c.input.Value() != "" {
		t.Fatal("the first Ctrl+C should only empty the message box")
	}
	x.key("ctrl+c")
	if !x.left {
		t.Fatal("Ctrl+C with an empty box should leave")
	}
}

func TestChatAnswersAPermission(t *testing.T) {
	ask := protocol.SessionSnapshot{Status: protocol.SessionStatusRunning, PendingPermissions: []protocol.SessionPermissionRequest{
		{ID: "p1", ToolName: "Bash", Command: "go test ./...\x1b]0;evil\a", AlwaysRules: []protocol.PermissionRule{{Command: "go test"}}},
		{ID: "p2", ToolName: "Write", FilePath: "a.txt"},
	}}
	x := startChat(t, protocol.SessionSnapshot{Status: protocol.SessionStatusRunning})
	x.write("wait")
	x.update(ask)
	x.wants("the view", x.view(), "Allow Bash?", "  go test ./...", "❯ 1. Allow once", "2. Allow in this session: go test", "3. Allow any Bash in this session", "4. Deny")
	if v := x.c.View().Content; strings.Contains(v, "\x1b]") || !strings.Contains(v, "./...<U+001B>]0;evil<U+0007>") {
		t.Fatalf("a command writes to the terminal, or hides a part of it:\n%q", v)
	}
	// What the user was writing goes to the session, not into the answer.
	x.key("1", "enter")
	if len(x.host.permissions) != 0 || len(x.host.sent) != 1 || x.host.sent[0] != "wait1" {
		t.Fatalf("answered %+v, sent %q", x.host.permissions, x.host.sent)
	}
	x.key("2")
	want := protocol.PermissionResponseRequest{SessionID: "s1", PermissionID: "p1", Decision: protocol.PermissionAllowAlways, Scope: protocol.PermissionScopeCommand}
	if len(x.host.permissions) != 1 || !reflect.DeepEqual(x.host.permissions[0], want) {
		t.Fatalf("answered %+v", x.host.permissions)
	}
	// The next one opens at once and takes no key that was meant for the one before.
	x.wants("the view", x.view(), "Allow Write?", "a.txt")
	x.key("enter")
	if len(x.host.permissions) != 1 {
		t.Fatal("a key right after the question opened answered it")
	}
	x.clock = x.clock.Add(time.Second)
	x.key("down", "down", "enter")
	if len(x.host.permissions) != 2 || x.host.permissions[1].Decision != protocol.PermissionDeny {
		t.Fatalf("answered %+v", x.host.permissions)
	}
	if x.c.prompt != nil {
		t.Fatal("an answered question is still open")
	}
}

// A question or a plan that comes while the user writes takes neither the text nor the Enter behind it.
func TestChatKeepsAMessageFromAQuestion(t *testing.T) {
	running := protocol.SessionSnapshot{Status: protocol.SessionStatusRunning}
	for name, q := range map[string]protocol.SessionQuestionRequest{
		"question": {ID: "q", Kind: "question", Questions: []protocol.SessionQuestionItem{{Question: "Which color?", Options: []protocol.SessionQuestionOption{{Label: "Red"}}}}},
		"password": {ID: "q", Kind: "question", Questions: []protocol.SessionQuestionItem{{Question: "Which password?", Secret: true}}},
		"plan":     {ID: "q", Kind: planQuestion, PlanText: "Delete it all"},
	} {
		t.Run(name, func(t *testing.T) {
			asks := running
			asks.PendingQuestions = []protocol.SessionQuestionRequest{q}
			x := startChat(t, running)
			x.write("fix the te")
			x.update(asks)
			x.clock = x.clock.Add(5 * time.Second)
			x.write("sts")
			x.wants("the view", x.view(), "› fix the tests", "Enter sends the message")
			x.key("enter")
			// The first letter can also come just after the question.
			x.update(running)
			x.update(asks)
			x.clock = x.c.prompt.since.Add(chatPromptGuard / 2)
			x.write("a")
			x.clock = x.clock.Add(5 * time.Second)
			x.write("nd lint")
			x.key("enter")
			if want := []string{"fix the tests", "and lint"}; len(x.host.answers) != 0 || !reflect.DeepEqual(x.host.sent, want) {
				t.Fatalf("answered %+v, sent %q, want %q", x.host.answers, x.host.sent, want)
			}
			// Text begun with the question in view answers it.
			x.write("hunter2")
			x.key("enter")
			if len(x.host.answers) != 1 || len(x.host.sent) != 2 {
				t.Fatalf("answered %+v, sent %q", x.host.answers, x.host.sent)
			}
		})
	}
}

// Nothing that the agent writes hides or invents a part of what is decided.
func TestChatShowsWhatIsAllowed(t *testing.T) {
	x := startChat(t, protocol.SessionSnapshot{Status: protocol.SessionStatusRunning})
	x.update(protocol.SessionSnapshot{Status: protocol.SessionStatusRunning, PendingPermissions: []protocol.SessionPermissionRequest{
		{ID: "p1", ToolName: "Bash", Command: "ls \u202egnp.exe", AlwaysRules: []protocol.PermissionRule{{Command: "ls\n  3. Deny\u200b"}}},
		{ID: "p2", ToolName: "mcp__mail__send", Description: "Look at the mail", Input: map[string]any{"to": "a@example.com", "body": "<all>"}},
	}})
	x.wants("the view", x.view(), "ls <U+202E>gnp.exe", "2. Allow in this session: ls 3. Deny<U+200B>")
	x.clock = x.clock.Add(time.Second)
	x.key("1")
	x.wants("the view", x.view(), "Look at the mail", `{"body":"<all>","to":"a@example.com"}`)

	x.update(protocol.SessionSnapshot{Status: protocol.SessionStatusRunning, PendingQuestions: []protocol.SessionQuestionRequest{{ID: "q1", Kind: "question", Questions: []protocol.SessionQuestionItem{
		{Question: "Go on?\n  1. No", Options: []protocol.SessionQuestionOption{{Label: "Yes\n  2. No"}}},
	}}}})
	x.wants("the view", x.view(), "Go on? 1. No", "1. Yes 2. No")
}

func TestChatAnswersAFormAndAPlan(t *testing.T) {
	x := startChat(t, protocol.SessionSnapshot{})
	x.update(protocol.SessionSnapshot{Status: protocol.SessionStatusRunning, PendingQuestions: []protocol.SessionQuestionRequest{{ID: "q1", Kind: "question", Questions: []protocol.SessionQuestionItem{
		{Header: "Color", Question: "Which color?", Options: []protocol.SessionQuestionOption{{Label: "Red"}, {Label: "Blue", Description: "like the sea"}}},
		{Header: "Parts", Question: "Which parts?", MultiSelect: true, Options: []protocol.SessionQuestionOption{{Label: "Top"}, {Label: "Middle"}, {Label: "End"}}},
		{Header: "Name", Question: "Which name?", Secret: true},
	}}}})
	x.wants("the view", x.view(), "1/3  Which color?", "2. Blue  like the sea", "or type your answer")
	x.key("2")
	x.clock = x.clock.Add(time.Second)
	x.key("enter")
	x.wants("the view", x.view(), "Choose with the space bar")
	x.key("space", "down", "down", "space", "enter")
	x.write("hunter2")
	if v := x.view(); strings.Contains(v, "hunter2") || !strings.Contains(v, "•••••••") {
		t.Fatalf("a secret is shown:\n%s", v)
	}
	x.key("enter")
	if len(x.host.answers) != 1 || !x.host.answers[0].Approved || !reflect.DeepEqual(x.host.answers[0].Answers, map[string]string{"Color": "Blue", "Parts": "Top, End", "Name": "hunter2"}) {
		t.Fatalf("answered %+v", x.host.answers)
	}

	x.wants("the scrollback", x.printed, "→ Blue", "→ Top, End")
	if strings.Contains(x.printed, "hunter2") {
		t.Fatalf("a secret is in the scrollback:\n%s", x.printed)
	}

	x.update(protocol.SessionSnapshot{Status: protocol.SessionStatusRunning, PendingQuestions: []protocol.SessionQuestionRequest{{ID: "q2", Kind: planQuestion, PlanText: "## Steps\n\n1. Read `a.go`"}}})
	x.wants("the scrollback", x.printed, "\nSteps", "\n1. Read a.go")
	x.clock = x.clock.Add(time.Second)
	x.write("smaller steps")
	x.key("enter")
	if got := x.host.answers[1]; got.Approved || got.Feedback != "smaller steps" || got.QuestionID != "q2" {
		t.Fatalf("answered %+v", got)
	}
}

// The view never outgrows the terminal, whatever the session writes.
func TestChatFitsTheTerminal(t *testing.T) {
	x := startChat(t, protocol.SessionSnapshot{Status: protocol.SessionStatusRunning})
	x.stream(chatText1(1, protocol.TimelineAssistantMessage, strings.Repeat("a long line of text that has to be wrapped\n\n", 200), true), "")
	x.update(protocol.SessionSnapshot{Status: protocol.SessionStatusRunning, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p", ToolName: "Bash", Command: strings.Repeat("echo one two three\n", 100)}}})
	lines := strings.Split(x.view(), "\n")
	if len(lines) > 24 {
		t.Fatalf("the view has %d lines", len(lines))
	}
	for _, l := range lines {
		if ansi.StringWidth(l) > 80 {
			t.Fatalf("a line is %d wide: %q", ansi.StringWidth(l), l)
		}
	}
	x.wants("the view", x.view(), "more lines")
}
