package workspace

import (
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// GoalStatusLabel names a goal's state on the chip.
func GoalStatusLabel(cx *core.Scope, status string) string {
	switch status {
	case protocol.GoalPaused:
		return locales.GoalStatusPaused(cx)
	case protocol.GoalBlocked:
		return locales.GoalStatusBlocked(cx)
	case protocol.GoalBudgetLimited:
		return locales.GoalStatusBudgetLimited(cx)
	case protocol.GoalUsageLimited:
		return locales.GoalStatusUsageLimited(cx)
	}
	return locales.GoalStatusActive(cx)
}

// GoalActionLabel names what opens a session's goal: to set one, or to change the one it has.
func GoalActionLabel(cx *core.Scope, a *protocol.SessionSnapshot) string {
	if a != nil && a.Goal != nil {
		return locales.GoalChange(cx)
	}
	return locales.GoalSet(cx)
}

// GoalProgress is the chip's turns and tokens, each against its limit when the goal has one, and the time since the start while the session works on it. now is the time on the host's clock (HostTime). A goal that stopped has no time: only its start is known, so the time would go on as if it still ran.
func GoalProgress(cx *core.Scope, g protocol.SessionGoal, now time.Time) string {
	turns := locales.GoalTurns(cx, strconv.Itoa(g.Turns))
	if g.MaxTurns > 0 {
		turns = locales.GoalTurnsOf(cx, strconv.Itoa(g.Turns), strconv.Itoa(g.MaxTurns))
	}
	parts := turns
	switch {
	case g.BudgetTokens > 0:
		parts += " · " + locales.GoalTokensOf(cx, CompactCount(g.TokensUsed), CompactCount(g.BudgetTokens))
	case g.TokensUsed > 0:
		parts += " · " + locales.GoalTokens(cx, CompactCount(g.TokensUsed))
	}
	if g.Status != protocol.GoalActive {
		return parts
	}
	return parts + " · " + FormatElapsed(now.Sub(g.StartedAt))
}

// GoalNote explains why a goal stopped: the session's reason or the failure for a blocked goal, the limit it reached, or when the usage limit resets.
func GoalNote(cx *core.Scope, g protocol.SessionGoal) string {
	switch g.Status {
	case protocol.GoalBlocked:
		return g.LastReason
	case protocol.GoalBudgetLimited:
		if g.MaxTurns > 0 && g.Turns >= g.MaxTurns {
			return locales.GoalTurnLimitReached(cx)
		}
		return locales.GoalTokenBudgetReached(cx)
	case protocol.GoalPaused:
		if g.NoProgressLimit > 0 && g.NoProgressStreak >= g.NoProgressLimit {
			return locales.GoalNoProgress(cx, g.NoProgressStreak)
		}
	case protocol.GoalUsageLimited:
		if g.ResetAt != nil {
			return locales.GoalResumesAt(cx, UsageResetClock(cx, *g.ResetAt, cx.WallTime()))
		}
	}
	return ""
}

// GoalCheck names the goal's check and how often it failed since the user last took part, empty for a goal without one.
func GoalCheck(cx *core.Scope, g protocol.SessionGoal) string {
	switch {
	case g.Check == "":
		return ""
	case g.CheckFailures > 0:
		return locales.GoalCheckFailed(cx, g.CheckFailures, g.Check)
	}
	return locales.GoalCheck(cx, g.Check)
}

// LastLines returns the last n lines of what a command printed.
func LastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.Join(lines[max(0, len(lines)-n):], "\n")
}

// GoalAchieved sums a reached goal up: its turns, the time it took and whether a check confirmed it.
func GoalAchieved(cx *core.Scope, g *protocol.TimelineGoal, took string) string {
	text := locales.GoalAchieved(cx, g.Turns, took)
	if g.Check != "" {
		text += " · " + locales.ArenaCheckPassed(cx)
	}
	return text
}

// CompactCount writes a token count as 950, 12.3k or 1.2M.
func CompactCount(n int) string {
	switch {
	case n >= 1_000_000:
		return strconv.FormatFloat(float64(n)/1_000_000, 'f', 1, 64) + "M"
	case n >= 1_000:
		return strconv.FormatFloat(float64(n)/1_000, 'f', 1, 64) + "k"
	}
	return strconv.Itoa(n)
}

// goalTurnRow is the activity row of a goal turn the daemon started; it shows the objective on the first turn and the turn number after, not the directive the session received.
func goalTurnRow(cx *core.Scope, itemFn func() protocol.TimelineRow) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "goal-turn-row",
		Style:  core.Style{Direction: core.Row, JustifyContent: core.JustifyCenter, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(4, 8)},
		Children: []core.Node{
			theme.Icon(lucide.Goal, 13, colors.Muted),
			core.Text{
				ContentFunc: func() string { return GoalTurnText(cx, itemFn().Item.Goal) },
				MaxLines:    2,
				Style:       core.Style{FontSize: 11.5, FlexShrink: core.Shrink(1)},
				StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
			},
		},
	}
}

// GoalTurnText names the goal turn a row starts.
func GoalTurnText(cx *core.Scope, g *protocol.TimelineGoal) string {
	switch {
	case g == nil:
		return ""
	case g.Turn <= 1:
		return locales.GoalStarted(cx, g.Objective)
	case g.MaxTurns > 0:
		return locales.GoalTurnRowOf(cx, strconv.Itoa(g.Turn), strconv.Itoa(g.MaxTurns))
	}
	return locales.GoalTurnRow(cx, strconv.Itoa(g.Turn))
}

// goalAchievedDivider is the persistent divider recorded when the session completed its goal: how many goal turns it took and how long.
func goalAchievedDivider(cx *core.Scope, itemFn func() protocol.TimelineRow) core.Node {
	colors := ui.ColorsOf(cx)
	success := func() core.Color { return theme.StatusSuccess(cx.Dark()) }
	rule := func() core.Node {
		return core.View{
			Style:     core.Style{Height: core.Pt(1), FlexGrow: 1, FlexShrink: core.Shrink(1)},
			StyleFunc: func() core.Style { return core.Style{Background: colors.Line()} },
		}
	}
	return core.View{
		TestID: "goal-achieved",
		Style:  core.Style{Gap: 4, Padding: core.Symmetric(8, 8)},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					rule(),
					theme.Icon(lucide.CircleCheckBig, 14, success),
					core.Text{
						TestID: "goal-achieved-summary",
						ContentFunc: func() string {
							g := itemFn().Item.Goal
							if g == nil {
								return ""
							}
							return GoalAchieved(cx, g, FormatElapsed(time.Duration(g.DurationMs)*time.Millisecond))
						},
						Style:     core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), TextAlign: core.TextAlignCenter},
						StyleFunc: func() core.Style { return core.Style{Color: success()} },
					},
					rule(),
				},
			},
			core.Text{
				ContentFunc: func() string {
					if g := itemFn().Item.Goal; g != nil {
						return g.Objective
					}
					return ""
				},
				MaxLines:  2,
				Style:     core.Style{FontSize: 11.5, TextAlign: core.TextAlignCenter},
				StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
			},
		},
	}
}
