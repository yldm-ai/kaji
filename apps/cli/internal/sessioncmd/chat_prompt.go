//go:build !js

package sessioncmd

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// chatPrompt is what the session waits for the user to decide: a permission, a plan, or the questions of a form one after the other.
type chatPrompt struct {
	id      string
	title   string
	body    string
	choices []chatChoice
	cursor  int
	since   time.Time
	// typed is whether what stands in the message box was begun before this was open long enough to be read. Such text stays a message.
	typed bool

	// A question with own takes the text of the message box as its answer, and with several more than one choice.
	question *protocol.SessionQuestionRequest
	item     int
	answers  map[string]string
	own      bool
	several  bool
	picked   map[int]bool
}

type chatChoice struct {
	label, detail string
	answer        func() tea.Cmd
}

// ask opens the first thing the session waits for, and closes the one that is settled.
func (c *chat) ask() {
	before := c.prompt
	defer func() {
		if c.prompt != nil && c.prompt != before {
			c.prompt.typed = c.writing()
		}
	}()
	if c.lost {
		c.prompt = nil // nothing can be answered now
		return
	}
	var id string
	for _, p := range c.session.PendingPermissions {
		if !c.settled[p.ID] {
			if id = p.ID; c.prompt == nil || c.prompt.id != id {
				c.prompt = c.permissionPrompt(p)
			}
			return
		}
	}
	for _, q := range c.session.PendingQuestions {
		if !c.settled[q.ID] {
			if id = q.ID; c.prompt == nil || c.prompt.id != id {
				c.prompt = c.questionPrompt(q)
			}
			return
		}
	}
	c.prompt = nil
}

// settle closes the prompt and tells the host. When that fails, the prompt opens again.
func (c *chat) settle(call func(ctx context.Context) error) tea.Cmd {
	id := c.prompt.id
	c.settled[id] = true
	c.notice = ""
	c.ask()
	return c.do("Could not answer", call, func() {
		delete(c.settled, id)
		c.ask()
	})
}

// writing reports whether the message box has text.
func (c *chat) writing() bool { return strings.TrimSpace(c.input.Value()) != "" }

func (c *chat) permissionPrompt(p protocol.SessionPermissionRequest) *chatPrompt {
	answer := func(d protocol.PermissionDecision, scope string) func() tea.Cmd {
		return func() tea.Cmd {
			return c.settle(func(ctx context.Context) error {
				return c.conn.ResolvePermission(ctx, protocol.PermissionResponseRequest{SessionID: c.session.ID, PermissionID: p.ID, Decision: d, Scope: scope})
			})
		}
	}
	tool := protocol.ToolLabel(p.ToolName)
	out := &chatPrompt{id: p.ID, since: c.now(), title: "Allow " + tool + "?", body: permissionBody(p)}
	if p.App != nil {
		out.title = "Let the session use " + p.ToolName + "?"
		out.choices = []chatChoice{
			{label: "Allow for this session", answer: answer(protocol.PermissionAllowOnce, "")},
			{label: "Always allow", answer: answer(protocol.PermissionAllowAlways, "")},
			{label: "Deny", answer: answer(protocol.PermissionDeny, "")},
		}
		return out
	}
	out.choices = []chatChoice{{label: "Allow once", answer: answer(protocol.PermissionAllowOnce, "")}}
	if len(p.AlwaysRules) > 0 {
		var commands []string
		for _, r := range p.AlwaysRules {
			commands = append(commands, r.Command)
		}
		out.choices = append(out.choices, chatChoice{label: "Allow in this session: " + strings.Join(commands, ", "), answer: answer(protocol.PermissionAllowAlways, protocol.PermissionScopeCommand)})
	}
	out.choices = append(out.choices,
		chatChoice{label: "Allow any " + tool + " in this session", answer: answer(protocol.PermissionAllowAlways, protocol.PermissionScopeTool)},
		chatChoice{label: "Deny", answer: answer(protocol.PermissionDeny, "")},
	)
	return out
}

// permissionBody is what the session wants to do. The agent writes the description itself, so a tool with neither command nor file shows what it is given too.
func permissionBody(p protocol.SessionPermissionRequest) string {
	if exact := cmp.Or(p.Command, p.FilePath); exact != "" || p.App != nil || len(p.Input) == 0 {
		return cmp.Or(exact, p.Description)
	}
	b, err := jsonv2.Marshal(p.Input, jsonv1.DefaultOptionsV1(), jsontext.EscapeForHTML(false))
	if err != nil {
		return p.Description
	}
	return strings.TrimSpace(p.Description + "\n" + string(b))
}

func (c *chat) questionPrompt(q protocol.SessionQuestionRequest) *chatPrompt {
	out := &chatPrompt{id: q.ID, since: c.now(), question: &q, answers: map[string]string{}}
	send := func(req protocol.QuestionAnswerRequest) tea.Cmd {
		req.SessionID, req.QuestionID = c.session.ID, q.ID
		return c.settle(func(ctx context.Context) error { return c.conn.AnswerQuestion(ctx, req) })
	}
	if q.Kind == planQuestion {
		// A plan is as long as it needs to be, so it goes where the terminal scrolls.
		c.print(c.styles.title.Render(chatText(cmp.Or(q.Title, "Plan"))) + "\n" + c.ensureMarkdown().render(q.PlanText))
		out.title, out.own = "Go on with this plan?", true
		out.choices = []chatChoice{
			{label: "Approve", answer: func() tea.Cmd { return send(protocol.QuestionAnswerRequest{Approved: true}) }},
			{label: "Decline", answer: func() tea.Cmd { return send(protocol.QuestionAnswerRequest{}) }},
		}
		return out
	}
	c.questionItem(out)
	return out
}

// questionItem puts the form's current question into the prompt.
func (c *chat) questionItem(p *chatPrompt) {
	if p.item >= len(p.question.Questions) {
		return
	}
	item := p.question.Questions[p.item]
	p.title, p.body = item.Question, ""
	p.cursor, p.picked, p.several = 0, map[int]bool{}, item.MultiSelect
	p.own = !item.OptionsOnly || len(item.Options) == 0
	p.choices = nil
	for _, o := range item.Options {
		p.choices = append(p.choices, chatChoice{label: o.Label, detail: o.Description, answer: func() tea.Cmd { return c.answer(o.Label) }})
	}
}

// answer takes the answer to the current question and goes on to the next one, or sends the form.
func (c *chat) answer(text string) tea.Cmd {
	p := c.prompt
	c.notice = ""
	item := p.question.Questions[p.item]
	p.answers[cmp.Or(item.Header, item.Question)] = text
	if !item.Secret {
		c.print(c.styles.dim.Render(indent(ansi.Wrap(chatText(text), c.textWidth()-2, ""), "→ ", "  ")))
	}
	p.item++
	p.since = c.now()
	if p.item < len(p.question.Questions) {
		c.questionItem(p)
		return nil
	}
	req := protocol.QuestionAnswerRequest{SessionID: c.session.ID, QuestionID: p.question.ID, Approved: true, Answers: p.answers}
	return c.settle(func(ctx context.Context) error { return c.conn.AnswerQuestion(ctx, req) })
}

// pressPrompt handles a key for the open prompt. While something is typed, the keys belong to the message box, except that Enter gives the text as the answer where one is wanted and the text was begun for it.
func (c *chat) pressPrompt(name string) (tea.Cmd, bool) {
	p := c.prompt
	if text := strings.TrimSpace(c.input.Value()); text != "" {
		if name != "enter" || !p.own || p.typed {
			return nil, false
		}
		c.input.Reset()
		if p.question.Kind == planQuestion {
			req := protocol.QuestionAnswerRequest{SessionID: c.session.ID, QuestionID: p.id, Feedback: text}
			return c.settle(func(ctx context.Context) error { return c.conn.AnswerQuestion(ctx, req) }), true
		}
		answer, err := questionAnswer(p.question.Questions[p.item], text)
		if err != nil {
			c.notice = err.Error()
			c.input.SetValue(text)
			return nil, true
		}
		return c.answer(answer), true
	}
	early := c.now().Sub(p.since) < chatPromptGuard
	// The questions of a form follow the user's own answer, so only the first one can come as a surprise.
	p.typed = early && p.item == 0
	switch {
	case name == "up" || name == "shift+tab":
		p.cursor = max(0, p.cursor-1)
	case name == "down" || name == "tab":
		p.cursor = max(0, min(len(p.choices)-1, p.cursor+1))
	case len(p.choices) == 0:
		return nil, false
	case len(name) == 1 && name[0] >= '1' && name[0] <= '9':
		i := int(name[0] - '1')
		if i >= len(p.choices) || early {
			return nil, true
		}
		p.cursor = i
		if p.several {
			p.picked[i] = !p.picked[i]
			return nil, true
		}
		return p.choices[i].answer(), true
	case name == "space" && p.several:
		p.picked[p.cursor] = !p.picked[p.cursor]
	case name == "enter":
		if early {
			return nil, true
		}
		if !p.several {
			return p.choices[p.cursor].answer(), true
		}
		var labels []string
		for i, o := range p.choices {
			if p.picked[i] {
				labels = append(labels, o.label)
			}
		}
		if len(labels) == 0 {
			c.notice = "Choose with the space bar or a number first"
			return nil, true
		}
		return c.answer(strings.Join(slices.Compact(labels), ", ")), true
	default:
		return nil, false
	}
	return nil, true
}
