//go:build !js

package sessioncmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"github.com/cenkalti/backoff/v5"
	"github.com/charmbracelet/colorprofile"
	"golang.org/x/term"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// chatHistoryRows is how much of the conversation the chat starts with; the rest is in kaji logs.
	chatHistoryRows = 60
	// chatStopWindow is how long a first Esc waits for the second one that stops the session.
	chatStopWindow = 3 * time.Second
	// chatPromptGuard is how long a new question takes no keys, so that one typed for something else does not answer it.
	chatPromptGuard = 500 * time.Millisecond
)

// chatConn is what the chat does with the session's host.
type chatConn interface {
	SendMessage(ctx context.Context, req protocol.SendSessionMessageRequest) (protocol.SessionSnapshot, error)
	AbortSession(ctx context.Context, sessionID string) error
	ResolvePermission(ctx context.Context, req protocol.PermissionResponseRequest) error
	AnswerQuestion(ctx context.Context, req protocol.QuestionAnswerRequest) error
}

// chatInTerminal reports whether a person can use the chat here: both ends are a terminal that can move its cursor and nothing asked for structured output.
func chatInTerminal() bool {
	return !cmdutil.StructuredOutput() && os.Getenv("TERM") != "dumb" && term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

// runChat shows the session as a chat until the user leaves. It comes back by itself when the connection is lost.
func runChat(ctx context.Context, cl *client.Client, watch *sessionWatch, session protocol.SessionSnapshot, rows []protocol.TimelineRow) error {
	dial, hangUp := chatDialer(ctx, session.ID, cl)
	defer hangUp()
	c := newChat(cl, session, rows)
	c.watch, c.dial = watch, dial
	p := tea.NewProgram(c, tea.WithContext(ctx))
	end, err := p.Run()
	if err != nil && !errors.Is(err, tea.ErrInterrupted) && ctx.Err() == nil {
		return err
	}
	if c, ok := end.(*chat); ok && c.err != nil {
		return c.err
	}
	fmt.Printf("The session goes on. Come back with kaji attach %s\n", session.ID)
	return nil
}

type (
	// chatEvents are the session's updates since the last ones.
	chatEvents struct {
		events []watchEvent
		err    error
	}
	// chatPrinted says that the lines given to the terminal are there, so that the next ones can follow in order.
	chatPrinted struct{}
	// chatColorsLate says that the terminal had its time to tell its background color.
	chatColorsLate struct{}
	chatTick       struct{}
	chatDone       struct {
		what string
		err  error
		undo func()
	}
)

// chatRow is a row the session still works on.
type chatRow struct {
	seq           int64
	item          protocol.TimelineItem
	text          string
	renderedText  string
	renderedOut   string
	renderedWidth int
	renderedDark  bool
	hasRendered   bool
}

// chat is the model of the terminal chat. Finished rows are printed above it into the terminal's own scrollback; it draws only what still changes, the open question and the message box.
type chat struct {
	conn    chatConn
	watch   *sessionWatch
	dial    func(after int64) (chatLink, error) // connects again, with the rows after a sequence
	retry   backoff.BackOff
	lost    bool // no connection to the host now
	session protocol.SessionSnapshot
	history []protocol.TimelineRow

	input   textarea.Model
	live    []*chatRow
	shown   map[int64]string // what a finished row looked like when it was printed
	last    int64            // sequence of the newest row
	lines   []string
	busy    bool // lines are on their way to the terminal
	prompt  *chatPrompt
	settled map[string]bool // questions this chat answered, which the host may still list for a moment

	width, height  int
	dark, colors   bool // colors: the terminal's background is known, or it did not say
	profile        colorprofile.Profile
	styles         chatStyles
	markdown       *chatMarkdown
	windowTitleRaw string
	windowTitle    string

	unsure   map[string]string // the ID of each message that failed, by its text: the host may or may not have got it
	notice   string
	stopAt   time.Time // of the first Esc
	ticking  bool
	started  bool
	now      func() time.Time
	err      error
	quitting bool
}

func newChat(conn chatConn, session protocol.SessionSnapshot, history []protocol.TimelineRow) *chat {
	in := textarea.New()
	in.SetPromptFunc(2, func(p textarea.PromptInfo) string {
		if p.LineNumber == 0 {
			return "› "
		}
		return "  "
	})
	in.Placeholder = "Message"
	in.ShowLineNumbers = false
	in.DynamicHeight, in.MinHeight, in.MaxHeight, in.MaxContentHeight = true, 1, 8, 100_000
	in.CharLimit = 0
	in.KeyMap.InsertNewline = key.NewBinding(key.WithKeys("shift+enter", "alt+enter", "ctrl+j"))
	c := &chat{conn: conn, session: session, history: history, input: in, shown: map[int64]string{}, settled: map[string]bool{}, unsure: map[string]string{}, dark: true, profile: colorprofile.TrueColor, now: time.Now, retry: newChatRetry()}
	c.input.Focus()
	c.restyle()
	return c
}

func (c *chat) Init() tea.Cmd {
	return tea.Batch(c.listen(), tea.RequestBackgroundColor, tea.Tick(200*time.Millisecond, func(time.Time) tea.Msg { return chatColorsLate{} }))
}

func (c *chat) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		c.width, c.height = msg.Width, msg.Height
		c.input.SetWidth(msg.Width)
		c.restyle()
	case tea.BackgroundColorMsg:
		c.dark, c.colors = msg.IsDark(), true
		c.restyle()
	case chatColorsLate:
		c.colors = true
	case tea.ColorProfileMsg:
		c.profile = msg.Profile
	case chatEvents:
		c.take(msg.events)
		if msg.err != nil {
			cmd = c.lose(msg.err)
			break
		}
		cmd = c.listen()
	case chatStillGone:
		c.notice = msg.err.Error()
		cmd = tea.Tick(c.retry.NextBackOff(), func(time.Time) tea.Msg { return chatRetry{} })
	case chatRetry:
		cmd = c.reach()
	case chatBack:
		c.resume(msg.link)
		cmd = c.listen()
	case chatEnded:
		c.err = msg.err
		return c, c.leave()
	case chatPrinted:
		c.busy = false
	case chatTick:
		c.ticking = false
	case chatDone:
		if msg.err != nil {
			c.notice = msg.what + ": " + msg.err.Error()
			if msg.undo != nil {
				msg.undo()
			}
		}
	case tea.KeyPressMsg:
		if quit, handled, keyCmd := c.press(msg); quit {
			return c, c.leave()
		} else if handled {
			cmd = keyCmd
			break
		}
		c.input, cmd = c.input.Update(msg)
	default:
		c.input, cmd = c.input.Update(msg)
	}
	if !c.started && c.width > 0 && c.colors {
		c.started = true
		c.open()
	}
	return c, tea.Batch(cmd, c.flush(), c.tick())
}

// open prints the start of the chat: what it is and the last rows of the conversation.
func (c *chat) open() {
	c.print(c.styles.title.Render(chatText(cmp.Or(c.session.Title, c.session.ID))) + "\n" + c.styles.dim.Render(chatText(c.session.Cwd)))
	rows := c.history
	if n := len(rows) - chatHistoryRows; n > 0 {
		rows = rows[n:]
		c.print(c.styles.dim.Render("Earlier: kaji logs " + c.session.ID))
	}
	if len(c.history) > 0 {
		c.last = c.history[len(c.history)-1].Sequence
	}
	c.history = nil
	for i := range rows {
		c.row(&rows[i], "")
	}
	if c.session.Status != protocol.SessionStatusRunning {
		c.endLive()
	}
	c.ask()
}

// take applies what the session's host reported.
func (c *chat) take(events []watchEvent) {
	for _, ev := range events {
		switch {
		case ev.update != nil && ev.update.ID == c.session.ID:
			c.session = *ev.update
			if c.started {
				c.ask()
			}
		case ev.stream != nil && ev.stream.SessionID == c.session.ID:
			c.stream(ev.stream)
		}
	}
}

func (c *chat) stream(ev *protocol.SessionStreamEvent) {
	switch ev.Type {
	case protocol.StreamTimeline:
		if ev.Row == nil {
			return
		}
		if !c.started {
			c.history = mergeChatRow(c.history, *ev.Row)
			return
		}
		c.row(ev.Row, ev.Delta)
	case protocol.StreamTurnCompleted, protocol.StreamTurnCanceled, protocol.StreamTurnFailed:
		// Nothing changes any more in what the turn left open.
		c.endLive()
		if ev.Type == protocol.StreamTurnFailed && ev.Error != "" {
			c.notice = ev.Error
		}
	}
}

// endLive prints what is still open as it stands.
func (c *chat) endLive() {
	for _, r := range c.live {
		c.finish(r)
	}
	c.live = nil
}

// mergeChatRow puts a row that arrived before the chat was drawn among those of the history.
func mergeChatRow(rows []protocol.TimelineRow, row protocol.TimelineRow) []protocol.TimelineRow {
	i, found := slices.BinarySearchFunc(rows, row.Sequence, func(r protocol.TimelineRow, seq int64) int { return cmp.Compare(r.Sequence, seq) })
	switch {
	case row.Retired && found:
		return slices.Delete(rows, i, i+1)
	case row.Retired:
		return rows
	case found:
		rows[i] = row
		return rows
	}
	return slices.Insert(rows, i, row)
}

// row shows a row: below while it changes, and in the scrollback once it is finished.
func (c *chat) row(row *protocol.TimelineRow, delta string) {
	c.last = max(c.last, row.Sequence)
	i := slices.IndexFunc(c.live, func(r *chatRow) bool { return r.seq == row.Sequence })
	if row.Retired {
		if i >= 0 {
			c.live = slices.Delete(c.live, i, i+1)
		}
		return
	}
	var r *chatRow
	if i >= 0 {
		r = c.live[i]
	} else {
		r = &chatRow{seq: row.Sequence}
	}
	// The host may cut the text of a long row, so what was heard of it so far is kept.
	switch text := row.Item.Text; {
	case delta == "" && len(text) >= len(r.text), delta != "" && strings.HasSuffix(text, delta):
		r.text = text
	default:
		r.text += delta
	}
	r.item = row.Item
	if row.Item.Streaming || row.Item.Type == protocol.TimelineToolCall && !toolEnded(row.Item.ToolStatus) {
		if i < 0 {
			c.live = append(c.live, r)
		}
		return
	}
	if i >= 0 {
		c.live = slices.Delete(c.live, i, i+1)
	}
	c.finish(r)
}

func toolEnded(s protocol.ToolCallStatus) bool {
	return s == protocol.ToolCallCompleted || s == protocol.ToolCallFailed || s == protocol.ToolCallCanceled
}

// finish prints a row, unless it looks as it did when it was printed before.
func (c *chat) finish(r *chatRow) {
	look := c.render(r)
	if look == "" || c.shown[r.seq] == look {
		return
	}
	// A message and a tool call are finished once; only what the session keeps up to date, such as its to-do list, is printed again.
	if _, again := c.shown[r.seq]; again && r.item.Type != protocol.TimelineTodo && r.item.Type != protocol.TimelineCompaction {
		return
	}
	c.shown[r.seq] = look
	c.print(look)
}

func (c *chat) print(s string) { c.lines = append(c.lines, s) }

// flush gives the terminal the printed lines, in order: the next ones wait until these are there.
func (c *chat) flush() tea.Cmd {
	if c.busy || len(c.lines) == 0 {
		return nil
	}
	text := strings.Join(c.lines, "\n\n") + "\n"
	c.lines, c.busy = nil, true
	return tea.Sequence(tea.Println(chatColors(text, c.profile)), func() tea.Msg { return chatPrinted{} })
}

// leave prints what is left and ends the program.
func (c *chat) leave() tea.Cmd {
	c.quitting = true
	text := strings.Join(c.lines, "\n\n")
	c.lines = nil
	if text == "" {
		return tea.Quit
	}
	return tea.Sequence(tea.Println(chatColors(text, c.profile)), tea.Quit)
}

// tick redraws once a second while a turn runs, for its time.
func (c *chat) tick() tea.Cmd {
	if c.ticking || c.session.Status != protocol.SessionStatusRunning && c.stopAt.IsZero() {
		return nil
	}
	c.ticking = true
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return chatTick{} })
}

// do runs a call to the host beside the chat. When it fails, the chat says so and takes undo.
func (c *chat) do(what string, call func(ctx context.Context) error, undo func()) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), cmdutil.RequestTimeout)
		defer cancel()
		return chatDone{what: what, err: call(ctx), undo: undo}
	}
}

// press handles a key the message box does not get.
func (c *chat) press(k tea.KeyPressMsg) (quit, handled bool, cmd tea.Cmd) {
	name := k.String()
	if name != "esc" {
		c.stopAt = time.Time{}
	}
	switch name {
	case "ctrl+c":
		if c.input.Value() == "" {
			return true, true, nil
		}
		c.input.Reset()
		return false, true, nil
	case "ctrl+d":
		if c.input.Value() == "" {
			return true, true, nil
		}
		return false, false, nil
	case "enter":
		if c.lost {
			return false, true, nil // the message stays in its box
		}
	case "esc":
		if c.lost || c.session.Status != protocol.SessionStatusRunning {
			return false, true, nil
		}
		if c.stopAt.IsZero() || c.now().Sub(c.stopAt) > chatStopWindow {
			c.stopAt = c.now()
			return false, true, nil
		}
		c.stopAt = time.Time{}
		id := c.session.ID
		return false, true, c.do("Could not stop the session", func(ctx context.Context) error { return c.conn.AbortSession(ctx, id) }, nil)
	}
	if c.prompt != nil {
		if cmd, handled := c.pressPrompt(name); handled {
			return false, true, cmd
		}
	}
	if name == "enter" {
		return false, true, c.send()
	}
	return false, false, nil
}

// send sends what is in the message box. A session that works on something takes it when it is done.
func (c *chat) send() tea.Cmd {
	text := c.input.Value()
	if strings.TrimSpace(text) == "" {
		return nil
	}
	c.input.Reset()
	c.notice = ""
	req := protocol.SendSessionMessageRequest{SessionID: c.session.ID, Text: text, ClientMessageID: c.messageID(text)}
	return c.do("Could not send the message", func(ctx context.Context) error {
		_, err := c.conn.SendMessage(ctx, req)
		return err
	}, func() {
		c.unsure[text] = req.ClientMessageID
		if c.input.Value() == "" {
			c.input.SetValue(text)
		} else {
			// The next message is being written already, so this one stays where it can be copied from.
			c.print(c.styles.dim.Render("Not sent: " + chatText(text)))
		}
	})
}
