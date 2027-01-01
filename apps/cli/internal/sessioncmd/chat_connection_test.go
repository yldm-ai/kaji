//go:build !js

package sessioncmd

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestChatComesBackAfterALostConnection(t *testing.T) {
	running := protocol.SessionSnapshot{ID: "s1", Title: "T", Model: "m", Status: protocol.SessionStatusRunning, PendingPermissions: []protocol.SessionPermissionRequest{{ID: "p1", ToolName: "Bash", Command: "rm old"}}}
	x := startChat(t, running, chatText1(1, protocol.TimelineUserMessage, "one", false))
	x.stream(chatText1(2, protocol.TimelineAssistantMessage, "first", false), "")
	x.stream(chatText1(3, protocol.TimelineAssistantMessage, "half", true), "half")
	taken := chatText1(4, protocol.TimelineReasoning, "a thought", true)
	x.stream(taken, "a thought")
	x.wants("the view", x.view(), "rm old")

	asked, tries := int64(0), 0
	again := &chatHost{}
	done := running
	done.Status, done.PendingPermissions = protocol.SessionStatusIdle, nil
	taken.Retired = true
	x.c.dial = func(after int64) (chatLink, error) {
		asked = after
		if tries++; tries == 1 {
			return chatLink{}, errors.New("no route to host")
		}
		return chatLink{conn: again, session: done, rows: []protocol.TimelineRow{chatText1(3, protocol.TimelineAssistantMessage, "half and whole", false), taken, chatText1(5, protocol.TimelineAssistantMessage, "missed", false)}}, nil
	}
	x.send(chatEvents{err: errors.New("gone")})
	x.wants("the view without a connection", x.view(), "no connection", "no route to host")
	if strings.Contains(x.view(), "rm old") {
		t.Errorf("a question can be answered without a connection:\n%s", x.view())
	}
	x.write("go on")
	x.key("enter")
	x.wants("the box", x.view(), "go on")

	x.send(chatRetry{})
	if asked != 2 {
		t.Errorf("asked for the rows after %d", asked)
	}
	for _, once := range []string{"› one", "first", "half and whole", "missed"} {
		if n := strings.Count(x.printed, once); n != 1 {
			t.Errorf("%q is %d times in\n%s", once, n, x.printed)
		}
	}
	if view := x.view(); strings.Contains(view, "a thought") || strings.Contains(view, "no connection") || strings.Contains(view, "no route") {
		t.Errorf("the view after the connection came back:\n%s", view)
	}
	x.key("enter")
	if len(x.host.sent) != 0 || len(again.sent) != 1 || again.sent[0] != "go on" {
		t.Errorf("sent %q over the old connection and %q over the new one", x.host.sent, again.sent)
	}
}

// After a long time only the end of what was missed is shown, as when the chat opens.
func TestChatRetryWaitsLongerEachTime(t *testing.T) {
	retry := newChatRetry()
	for range 2 {
		for i, interval := range []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second, 15 * time.Second} {
			if wait := retry.NextBackOff(); wait < interval/2 || wait > interval*3/2+time.Microsecond {
				t.Errorf("wait %d is %s, want %s and up to half more or less", i, wait, interval)
			}
		}
		// The next lost connection starts over.
		retry.Reset()
	}
}

func TestChatShowsTheEndOfALongAbsence(t *testing.T) {
	x := startChat(t, protocol.SessionSnapshot{Title: "T", Status: protocol.SessionStatusIdle}, chatText1(1, protocol.TimelineUserMessage, "one", false))
	x.c.dial = func(int64) (chatLink, error) {
		link := chatLink{conn: x.host, session: x.c.session}
		for i := range int64(chatHistoryRows + 5) {
			link.rows = append(link.rows, chatText1(i+2, protocol.TimelineUserMessage, fmt.Sprintf("row %d.", i+2), false))
		}
		return link, nil
	}
	x.send(chatEvents{err: errors.New("gone")})
	if strings.Contains(x.printed, "row 6.") || strings.Count(x.printed, "row ") != chatHistoryRows {
		t.Errorf("the scrollback is\n%s", x.printed)
	}
	x.wants("the scrollback", x.printed, "Earlier: kaji logs s1", "row 7.", fmt.Sprintf("row %d.", chatHistoryRows+6))
	if x.c.last != chatHistoryRows+6 {
		t.Errorf("the newest row is %d", x.c.last)
	}
}

func TestChatEndsWithoutItsSession(t *testing.T) {
	x := startChat(t, protocol.SessionSnapshot{Title: "T", Status: protocol.SessionStatusIdle})
	x.c.dial = func(int64) (chatLink, error) { return chatLink{}, &chatOverError{errors.New("session not found")} }
	x.send(chatEvents{err: errors.New("gone")})
	if !x.left || x.c.err == nil || x.c.err.Error() != "session not found" {
		t.Errorf("left %v with %v", x.left, x.c.err)
	}
}

// A message whose answer was lost goes out again under its ID, so the host takes it once.
func TestChatSendsAnUnsureMessageUnderItsID(t *testing.T) {
	x := startChat(t, protocol.SessionSnapshot{Title: "T", Status: protocol.SessionStatusIdle})
	x.host.err = client.ErrConnectionLost
	x.write("hi")
	x.key("enter")
	x.host.err = nil
	x.key("enter")
	x.write("hi")
	x.key("enter")
	if ids := x.host.ids; len(ids) != 3 || ids[0] != ids[1] || ids[1] == ids[2] {
		t.Errorf("IDs of the messages = %v", ids)
	}
}

// The host may have got a message whose answer was lost, so it keeps its ID while others are sent.
func TestChatKeepsTheIDOfAnUnsureMessage(t *testing.T) {
	x := startChat(t, protocol.SessionSnapshot{Title: "T", Status: protocol.SessionStatusIdle})
	x.host.err = client.ErrConnectionLost
	x.write("first")
	x.key("enter")
	x.host.err = nil
	x.key("ctrl+c")
	for _, text := range []string{"second", "first", "first"} {
		x.write(text)
		x.key("enter")
	}
	if ids := x.host.ids; len(ids) != 4 || ids[2] != ids[0] || ids[1] == ids[0] || ids[3] == ids[0] {
		t.Errorf("IDs of the messages = %v", ids)
	}
}

// A message that could not be sent is not lost when the next one is being written already.
func TestChatShowsAnUnsentMessageBesideTheNext(t *testing.T) {
	x := startChat(t, protocol.SessionSnapshot{Title: "T", Status: protocol.SessionStatusIdle})
	x.c.input.SetValue("a long question")
	send := x.c.send()
	x.write("the next")
	x.host.err = errors.New("no")
	x.run(send)
	x.wants("the scrollback", x.printed, "a long question")
	x.wants("the box", x.view(), "the next")
}

func TestChatDialerBringsWhatWasMissed(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	t.Setenv("KAJI_HOME", "")
	t.Setenv("KAJI_HOST", d.Addr())
	if got, err := cmdutil.ResolveWSURL(); err != nil || got != d.WSURL() {
		t.Fatalf("the test would reach the daemon at %s (%v), not its own at %s", got, err, d.WSURL())
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	watch := newSessionWatch()
	cl, err := cmdutil.DialClient(ctx, watch.handlers())
	if err != nil {
		t.Fatal(err)
	}
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), InitialSession: &protocol.SessionConfig{Provider: "demo"}, InitialPrompt: "say hello"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.WaitForFinish(ctx, ws.Session.ID, 20_000); err != nil {
		t.Fatal(err)
	}
	dial, hangUp := chatDialer(ctx, ws.Session.ID, cl)
	defer hangUp()
	all, err := dial(0)
	if err != nil || all.session.ID != ws.Session.ID || len(all.rows) < 2 {
		t.Fatalf("back with %d rows of %q: %v", len(all.rows), all.session.ID, err)
	}
	if cl.Connected() {
		t.Error("the connection before is still open")
	}
	later, err := dial(all.rows[0].Sequence)
	if err != nil || len(later.rows) != len(all.rows)-1 {
		t.Fatalf("%d of %d rows came after the first: %v", len(later.rows), len(all.rows), err)
	}
	c := later.conn.(*client.Client)
	if err := c.DeleteSession(ctx, ws.Session.ID); err != nil {
		t.Fatal(err)
	}
	var over *chatOverError
	if _, err := dial(0); !errors.As(err, &over) {
		t.Errorf("coming back to a deleted session: %v", err)
	}
	d.Close()
	if _, err := dial(0); err == nil || errors.As(err, &over) {
		t.Errorf("a host that is gone: %v", err)
	}
}
