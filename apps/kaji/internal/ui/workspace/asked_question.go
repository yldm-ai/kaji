package workspace

import (
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// AskedLine is a line of what a session asked the user: a question, or what came back.
type AskedLine struct {
	Text   string
	Answer bool
	// Given is false for an answer that says that there is none.
	Given bool
}

// AskedLines are what asked says once it is settled, none while the session waits, as the question is on its card then.
func AskedLines(cx *core.Scope, asked *protocol.AskedQuestion) []AskedLine {
	if asked == nil || asked.Outcome == "" {
		return nil
	}
	var out []AskedLine
	if len(asked.Items) == 0 && asked.Title != "" {
		out = append(out, AskedLine{Text: asked.Title})
	}
	answered := asked.Outcome == protocol.QuestionOutcomeAnswered
	for _, item := range asked.Items {
		out = append(out, AskedLine{Text: item.Question})
		switch {
		case !answered:
		case item.Secret:
			out = append(out, AskedLine{Text: locales.AskedSecret(cx), Answer: true})
		case item.Answer != "":
			out = append(out, AskedLine{Text: item.Answer, Answer: true, Given: true})
		case asked.Notes == "":
			out = append(out, AskedLine{Text: locales.AskedNone(cx), Answer: true})
		}
	}
	end := ""
	switch asked.Outcome {
	case protocol.QuestionOutcomeApproved:
		out = append(out, AskedLine{Text: locales.AskedApproved(cx), Answer: true, Given: true})
	case protocol.QuestionOutcomeDeclined:
		end = locales.AskedDeclined(cx)
		if asked.Kind == "plan" {
			end = locales.AskedRevised(cx)
		}
	case protocol.QuestionOutcomeUnanswered:
		end = locales.AskedUnanswered(cx)
	}
	if end != "" {
		out = append(out, AskedLine{Text: end, Answer: true})
	}
	if asked.Notes != "" {
		out = append(out, AskedLine{Text: asked.Notes, Answer: true, Given: true})
	}
	return out
}

// AskedText is AskedLines in one text.
func AskedText(cx *core.Scope, asked *protocol.AskedQuestion) string {
	var b strings.Builder
	for i, l := range AskedLines(cx, asked) {
		if i > 0 {
			b.WriteByte('\n')
		}
		if l.Answer {
			b.WriteString("→ ")
		}
		b.WriteString(l.Text)
	}
	return b.String()
}

// askedQuestionRow keeps what the session asked and what the user answered in the conversation.
func askedQuestionRow(cx *core.Scope, itemFn func() protocol.TimelineRow) core.Node {
	colors := ui.ColorsOf(cx)
	lines := core.NewMemoFunc(cx, func() []AskedLine { return AskedLines(cx, itemFn().Item.Asked) }, slices.Equal[[]AskedLine]).Get
	return core.Show{
		When: func() bool { return len(lines()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "asked-question-" + itemFn().Item.ID,
				Style:  core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 8, Padding: core.Symmetric(8, 10), CornerRadius: 8, BorderWidth: 1},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Surface(), BorderColor: colors.Line()}
				},
				Children: []core.Node{
					core.View{Style: core.Style{Padding: core.Symmetric(2, 0), FlexShrink: core.NoShrink}, Children: []core.Node{theme.Icon(lucide.MessageCircleQuestionMark, 14, colors.Muted)}},
					core.View{
						Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 3},
						Children: []core.Node{core.Dynamic(func(*core.Scope) core.Node {
							var out core.Group
							for i, l := range lines() {
								weight, color := core.FontWeight(ui.Medium), colors.Text
								gap := core.Points(0)
								switch {
								case !l.Answer:
									weight, color = ui.Regular, colors.Muted
									if i > 0 {
										gap = 5
									}
								case !l.Given:
									weight, color = ui.Regular, colors.Muted
								}
								t := theme.Text(l.Text, 12.5, weight, color)
								t.Selectable = core.SelectableOn
								t.Style.Margin = core.Edges{Top: gap}
								out = append(out, t)
							}
							return out
						})},
					},
				},
			}
		},
	}
}
