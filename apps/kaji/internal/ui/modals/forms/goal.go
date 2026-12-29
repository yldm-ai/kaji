package forms

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// GoalForm is the dialog that gives a session a goal or changes the one it has: what to reach, the command that confirms it, and after how many turns or tokens to stop.
type GoalForm struct {
	App                             *state.AppState
	Objective, Check, Turns, Tokens *core.Signal[string]
	Sending                         *core.Signal[bool]
}

func NewGoalForm(cx *core.Scope, app *state.AppState) GoalForm {
	f := GoalForm{App: app, Objective: core.NewSignal(cx, ""), Check: core.NewSignal(cx, ""), Turns: core.NewSignal(cx, ""), Tokens: core.NewSignal(cx, ""), Sending: core.NewSignal(cx, false)}
	limit := func(n int) string {
		if n == 0 {
			return ""
		}
		return strconv.Itoa(n)
	}
	cx.Effect(func() {
		d := app.Shell.GoalDraft.Get()
		if d.SessionID == "" {
			return
		}
		f.Objective.Set(d.Objective)
		f.Check.Set(d.Check)
		f.Turns.Set(limit(d.MaxTurns))
		f.Tokens.Set(limit(d.BudgetTokens))
		f.Sending.Set(false)
	})
	return f
}

func (f GoalForm) Open() bool { return f.App.Shell.GoalDraft.Get().SessionID != "" }

// Changes reports whether the dialog changes a goal the session already has (tracked).
func (f GoalForm) Changes() bool { return f.App.Shell.GoalDraft.Get().Change }

// Verb is what the dialog's button does (tracked): set a goal, change it, or also go on with one that stopped at its limit.
func (f GoalForm) Verb(cx *core.Scope) string {
	switch g := f.Current(); {
	case !f.Changes():
		return locales.GoalStart(cx)
	case g != nil && g.Status == protocol.GoalBudgetLimited:
		return locales.GoalSaveAndResume(cx)
	}
	return locales.ActionSave(cx)
}

// Current is the goal the dialog changes as it stands now, nil when it sets a new one (tracked).
func (f GoalForm) Current() *protocol.SessionGoal {
	d := f.App.Shell.GoalDraft.Get()
	if a := f.App.Session(d.SessionID); d.Change && a != nil {
		return a.Goal
	}
	return nil
}

// goalLimit reads a limit; an empty field or 0 is no limit.
func goalLimit(text string, most int) (int, bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, true
	}
	n, err := strconv.Atoi(text)
	return n, err == nil && n >= 0 && (most == 0 || n <= most)
}

// TurnsValid and TokensValid report what the fields hold (tracked).
func (f GoalForm) TurnsValid() bool {
	_, ok := goalLimit(f.Turns.Get(), protocol.MaxGoalTurns)
	return ok
}

func (f GoalForm) TokensValid() bool {
	_, ok := goalLimit(f.Tokens.Get(), 0)
	return ok
}

// CheckValid reports whether the command can be sent (tracked).
func (f GoalForm) CheckValid() bool {
	_, err := protocol.NormalizeCheckCommand(f.Check.Get())
	return err == nil
}

// Ready reports whether the goal can be sent (tracked).
func (f GoalForm) Ready() bool {
	_, err := protocol.NormalizeGoalObjective(f.Objective.Get())
	return err == nil && f.CheckValid() && f.TurnsValid() && f.TokensValid() && !f.Sending.Get()
}

// Send sets or changes the goal; the dialog stays until the host took it.
func (f GoalForm) Send() {
	if !core.Untracked(f.App.Scope, f.Ready) {
		return
	}
	turns, _ := goalLimit(f.Turns.GetUntracked(), protocol.MaxGoalTurns)
	tokens, _ := goalLimit(f.Tokens.GetUntracked(), 0)
	f.Sending.Set(true)
	f.App.SendGoal(strings.TrimSpace(f.Objective.GetUntracked()), strings.TrimSpace(f.Check.GetUntracked()), turns, tokens, func() { f.Sending.Set(false) })
}
