package company

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"

	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func CtrlGold() core.Color  { return core.RGB(0xffda88) }
func CtrlTeal() core.Color  { return core.RGB(0x77e6cc) }
func CtrlWhite() core.Color { return core.RGB(0xffffff) }
func CtrlMuted() core.Color { return core.RGB(0x9fb6d2) }

// questionReplies are the answers given so far to a request of several questions, by the key of each. The host gets them together.
type questionReplies struct {
	questionID string
	given      int
	answers    map[string]string
	// picked are the options chosen so far of a question that takes several.
	picked []string
}

// ControlDesk is the Central Control Room without its layout: the roster, the orders it sends and the parts of an employee's card. The desktop draws it over the 3D office (studioControlRoomOverlay) and the phone as a page (studioControlRoomPhone).
type ControlDesk struct {
	Deps ControlRoomDeps

	StatusFilter  *core.Signal[string]
	AllFloors     *core.Signal[bool]
	commandText   *core.Signal[string]
	replyText     *core.Signal[string]
	replies       *core.Signal[questionReplies]
	BottomTab     *core.Signal[string] // "dispatch" | "broadcast"
	dispatchRoom  *core.Signal[string]
	DispatchText  *core.Signal[string]
	BroadcastText *core.Signal[string]
	MoveLevel     *core.Signal[int]
	MoveRoom      *core.Signal[string]

	Roster             func() []ControlEmployee
	SelectEmployee     func(ControlEmployee)
	ClearSelection     func()
	sendInlineCommand  func(ControlEmployee)
	SendGlobalDispatch func()
	SendBroadcast      func(summonMeeting bool)
	// BroadcastEnded gets one result for the recipients together. With no recipients it keeps the draft until the meeting accepts it. The phone, which has a field of its own, puts another in its place.
	BroadcastEnded func(text string, taken bool)
	// dispatch gives order to its room in the chosen project, and runs sent once the host has it.
	Dispatch func(order protocol.StudioOrder, beamKind string, sent func())

	// permissionShown and questionShown are the requests on the card, which is built anew with every change of the roster.
	permissionShown, questionShown shownRequest
}

// shownRequest is a request on the card and when it came there.
type shownRequest struct {
	key string
	at  time.Time
}

// guard returns what makes the press of an answer to the request key: it does nothing until the request has been on the card for state.CardGuard, as it can take the place of an answered one under the pointer.
func (r *shownRequest) guard(cx *core.Scope, key string) func(press func()) func(core.PressEvent) {
	if r.key != key {
		*r = shownRequest{key, cx.Now()}
	}
	ready := r.at.Add(state.CardGuard)
	return func(press func()) func(core.PressEvent) {
		return func(core.PressEvent) {
			if !cx.Now().Before(ready) {
				press()
			}
		}
	}
}

func NewControlDesk(cx *core.Scope, deps ControlRoomDeps) *ControlDesk {
	d := &ControlDesk{
		Deps:          deps,
		StatusFilter:  core.NewSignal(cx, "all"),
		AllFloors:     core.NewSignal(cx, true),
		commandText:   core.NewSignal(cx, ""),
		replyText:     core.NewSignal(cx, ""),
		replies:       core.NewSignalFunc(cx, questionReplies{}, nil),
		BottomTab:     core.NewSignal(cx, "dispatch"),
		dispatchRoom:  core.NewSignal(cx, "auto"),
		DispatchText:  core.NewSignal(cx, ""),
		BroadcastText: core.NewSignal(cx, ""),
		MoveLevel:     core.NewSignal(cx, -1),
		MoveRoom:      core.NewSignal(cx, ""),
	}

	d.Roster = core.NewMemoFunc(cx, func() []ControlEmployee {
		now := time.Now()
		base := BuildControlRoster(
			deps.Game.Staff.Get(),
			deps.Items(),
			deps.Bots(),
			deps.App.Sessions.Get(),
			deps.House.Get(),
			deps.Floors(),
			now,
		)
		return MergeRemoteControlRoster(base, deps.App.RemoteHosts(), now)
	}, equalControlEmployees).Get

	// A reply stays in the field until the question it answers is gone, as the host may refuse it.
	asked := core.NewMemo(cx, func() string {
		id := deps.SelectedID.Get()
		for _, e := range d.Roster() {
			if e.ID == id && len(e.Questions) > 0 {
				return e.Questions[0].ID
			}
		}
		return ""
	})
	cx.Effect(func() {
		asked.Get()
		cx.Untrack(func() { d.replyText.Set("") })
	})

	d.SelectEmployee = func(e ControlEmployee) {
		if e.Level >= 0 && e.Level < deps.Floors() && e.Level != deps.FloorIndex.GetUntracked() {
			deps.FloorIndex.Set(e.Level)
		}
		if deps.SelectedID.GetUntracked() != e.ID {
			d.commandText.Set("")
		}
		deps.SelectedID.Set(e.ID)
		deps.FocusRoom.Set(e.Room)
		deps.FocusSeat.Set(e.Seat)
		d.MoveLevel.Set(e.Level)
		d.MoveRoom.Set(e.Room)
	}

	d.ClearSelection = func() {
		deps.SelectedID.Set("")
		deps.FocusRoom.Set("")
		deps.FocusSeat.Set(-1)
	}

	d.Dispatch = func(order protocol.StudioOrder, beamKind string, sent func()) {
		order.Brief = strings.TrimSpace(order.Brief)
		if order.Brief == "" {
			return
		}
		order.ProjectID, order.Upper, order.Seats = deps.ProjectID(), order.Level > 0, deps.SeatCount()
		starter := deps.DefaultStarter(order.Room, order.Level)
		deps.EmitBeam("@ceo", order.Room, -1, beamKind)
		deps.Game.Dispatch(order, starter, func(protocol.BotItem) {
			if sent != nil {
				sent()
			}
			deps.App.NotifyInfo(locales.StudioControlSent(cx))
		})
	}

	// taken empties the field of an order the host has taken, unless something else has been typed since.
	taken := func(field *core.Signal[string], text string) {
		if strings.TrimSpace(field.GetUntracked()) == text {
			field.Set("")
		}
	}

	d.sendInlineCommand = func(emp ControlEmployee) {
		text := strings.TrimSpace(d.commandText.GetUntracked())
		if text == "" {
			return
		}
		plan := PlanControlCommand(emp, text)
		deps.EmitBeam("@ceo", plan.Room, emp.Seat, plan.BeamKind)
		answered := func(ok bool) {
			if ok {
				deps.App.NotifyInfo(locales.StudioControlSent(cx))
			} else if deps.SelectedID.GetUntracked() == emp.ID && d.commandText.GetUntracked() == "" {
				// What the host did not take goes back into the field.
				d.commandText.Set(text)
			}
		}
		switch plan.Route {
		case RouteSteer, RouteSession:
			d.commandText.Set("")
			deps.Game.CommandSession(plan.SessionID, plan.Text, plan.Route == RouteSteer, answered)
		case RouteMissionNote:
			if it := deps.Find(plan.MissionID); it.ID != "" {
				d.commandText.Set("")
				deps.Game.NoteMission(it, plan.Text, answered)
			}
		default:
			d.Dispatch(protocol.StudioOrder{BotID: plan.BotID, Room: plan.Room, Level: plan.Level, Brief: plan.Text}, "dispatch", func() { taken(d.commandText, text) })
		}
	}

	d.SendGlobalDispatch = func() {
		brief := strings.TrimSpace(d.DispatchText.GetUntracked())
		if brief == "" {
			return
		}
		level := deps.FloorIndex.GetUntracked()
		target := d.dispatchRoom.GetUntracked()
		if target == "" || target == "auto" {
			target = PickAutoDispatchRoom(d.Roster(), level, deps.ProjectID() != "")
		}
		// The brief stays in the field until the host takes the order, so a dropped connection never loses it.
		d.Dispatch(protocol.StudioOrder{Room: target, Level: level, Brief: brief}, "dispatch", func() { taken(d.DispatchText, brief) })
	}

	// What not everyone took goes back into the field, unless something else has been typed since.
	d.BroadcastEnded = func(text string, ok bool) {
		if ok {
			taken(d.BroadcastText, text)
		} else if d.BroadcastText.GetUntracked() == "" {
			d.BroadcastText.Set(text)
		}
	}
	d.SendBroadcast = func(summonMeeting bool) {
		text := strings.TrimSpace(d.BroadcastText.GetUntracked())
		if text == "" && !summonMeeting {
			return
		}
		if text == "" && summonMeeting {
			text = locales.StudioControlSummon(cx)
		}
		level := deps.FloorIndex.GetUntracked()
		if summonMeeting {
			// Emit converging beams from active rooms into the meeting room.
			seenRooms := map[string]bool{}
			for _, e := range d.Roster() {
				if e.Level == level && e.Room != "" && e.Room != "meeting" && !seenRooms[e.Room] {
					seenRooms[e.Room] = true
					deps.EmitBeam(e.Room, "meeting", -1, "broadcast")
				}
			}
			deps.EmitBeam("@ceo", "meeting", -1, "broadcast")
			d.Dispatch(protocol.StudioOrder{Room: "meeting", Level: level, Brief: text}, "broadcast", func() { taken(d.BroadcastText, text) })
			return
		}
		d.BroadcastText.Set("")
		result := broadcastResult{done: func(taken bool) {
			d.BroadcastEnded(text, taken)
			if taken {
				deps.App.NotifyInfo(locales.StudioControlBroadcastSent(cx))
			}
		}}
		sent := 0
		seenMission := map[string]bool{}
		seenSession := map[string]bool{}
		for _, e := range d.Roster() {
			if e.Status == CtrlIdle && !e.HasMission {
				continue
			}
			if e.SessionID != "" && !seenSession[e.SessionID] {
				seenSession[e.SessionID] = true
				deps.Game.CommandSession(e.SessionID, text, e.Status == CtrlWorking || e.Status == CtrlThinking, result.finish)
				if e.Level == level {
					deps.EmitBeam("@ceo", e.Room, e.Seat, "broadcast")
				}
				sent++
			} else if e.HasMission && e.MissionID != "" && e.MissionStatus != protocol.BotItemClosed && !seenMission[e.MissionID] {
				seenMission[e.MissionID] = true
				if it := deps.Find(e.MissionID); it.ID != "" {
					deps.Game.NoteMission(it, text, result.finish)
					if e.Level == level {
						deps.EmitBeam("@ceo", e.Room, -1, "broadcast")
					}
					sent++
				}
			}
		}
		for _, g := range deps.App.Bots.Groups.GetUntracked() {
			if g.ID != "" {
				deps.Game.BroadcastGroup(g.ID, text, result.finish)
				sent++
			}
		}
		if sent == 0 {
			// No active room yet — dispatch to the meeting room as an all-hands kickoff.
			deps.EmitBeam("@ceo", "meeting", -1, "broadcast")
			d.BroadcastEnded(text, false)
			d.Dispatch(protocol.StudioOrder{Room: "meeting", Level: level, Brief: text}, "broadcast", func() { d.BroadcastEnded(text, true) })
			return
		}
		result.expect(sent)
	}
	return d
}

// permission answers the employee's first pending permission in place, nil when none waits.
func (d *ControlDesk) Permission(cx *core.Scope, emp ControlEmployee) core.Node {
	if len(emp.Permissions) == 0 {
		return nil
	}
	perm := emp.Permissions[0]
	guarded := d.permissionShown.guard(cx, emp.SessionID+" "+perm.ID)
	permTitle := protocol.ToolLabel(NonEmptyStr(perm.Title, perm.ToolName))
	permDetail := NonEmptyStr(perm.Command, perm.FilePath, perm.Description)
	permKids := []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
			theme.Icon(lucide.ShieldCheck, 15, func() core.Color { return core.RGB(0xffb648) }),
			core.Text{Content: permTitle, MaxLines: 1, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold, FlexGrow: 1, MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(CtrlWhite)},
		}},
	}
	if permDetail != "" {
		permKids = append(permKids, core.Text{Content: permDetail, MaxLines: 2, Style: core.Style{FontSize: 11.5}, StyleFunc: theme.Colored(CtrlMuted)})
	}
	permKids = append(permKids, core.View{Style: core.Style{Direction: core.Row, Gap: 6}, Children: []core.Node{
		motion.Button{
			TestID:    "studio-ctrl-perm-allow",
			LabelFunc: func() string { return locales.PermissionAllowOnce(cx) },
			OnPress: guarded(func() {
				d.Deps.App.ResolvePermission(emp.SessionID, perm.ID, protocol.PermissionAllowOnce)
				d.Deps.EmitBeam("@ceo", emp.Room, emp.Seat, "approve")
			}),
			Style:    core.Style{FlexGrow: 1, Height: core.Pt(30), Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 4, CornerRadius: 9, Background: core.RGB(0x1f7a5c)},
			Children: []core.Node{theme.Icon(lucide.Check, 13, CtrlWhite), theme.Textf(func() string { return locales.PermissionAllowOnce(cx) }, 11.5, ui.Semibold, CtrlWhite)},
		},
		motion.Button{
			TestID:    "studio-ctrl-perm-always",
			LabelFunc: func() string { return locales.PermissionAllowAlways(cx) },
			OnPress: guarded(func() {
				d.Deps.App.ResolvePermission(emp.SessionID, perm.ID, protocol.PermissionAllowAlways)
				d.Deps.EmitBeam("@ceo", emp.Room, emp.Seat, "approve")
			}),
			Style:    core.Style{Height: core.Pt(30), Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.Symmetric(0, 9), CornerRadius: 9, Background: core.RGBA(0x46f0c8, .18)},
			Children: []core.Node{theme.Textf(func() string { return locales.PermissionAllowAlways(cx) }, 11.5, ui.Semibold, CtrlTeal)},
		},
		motion.Button{
			TestID:    "studio-ctrl-perm-deny",
			LabelFunc: func() string { return locales.PermissionDeny(cx) },
			OnPress: guarded(func() {
				d.Deps.App.DenyPermission(emp.SessionID, perm.ID, "")
			}),
			Style:    core.Style{Height: core.Pt(30), Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 4, Padding: core.Symmetric(0, 9), CornerRadius: 9, Background: core.RGBA(0xff6b60, .20)},
			Children: []core.Node{theme.Icon(lucide.Ban, 13, func() core.Color { return core.RGB(0xff8e85) }), theme.Textf(func() string { return locales.PermissionDeny(cx) }, 11.5, ui.Semibold, func() core.Color { return core.RGB(0xff8e85) })},
		},
	}})
	return controlCard("studio-ctrl-perm-card", perm.ID, core.View{
		TestID: "studio-ctrl-perm-card",
		Style: core.Style{
			Gap:          6,
			Padding:      core.All(10),
			CornerRadius: 12,
			Background:   core.RGBA(0xffb648, .10),
			BorderWidth:  1,
			BorderColor:  core.RGBA(0xffb648, .42),
		},
		Children: permKids,
	})
}

// controlCard names a card after what it asks for: the next request takes its place, and the focus on a button of the last one must not stay on the same button of this one, where a second Enter would answer it.
func controlCard(kind, asked string, card core.View) core.Node {
	return core.View{TestID: kind + "-" + asked, Children: []core.Node{card}}
}

// question answers the employee's first pending request or plan in place, one question of it after the other, nil when none waits.
func (d *ControlDesk) Question(cx *core.Scope, emp ControlEmployee) core.Node {
	if len(emp.Questions) == 0 {
		return nil
	}
	q := emp.Questions[0]
	qHeader := NonEmptyStr(q.Title, locales.StudioApprovals(cx))
	qBody := q.PlanText
	qKey := qHeader
	var opts []protocol.SessionQuestionOption
	replies := d.replies.Get()
	if replies.questionID != q.ID {
		replies = questionReplies{questionID: q.ID, answers: map[string]string{}}
	}
	last, several := true, false
	if len(q.Questions) > 0 {
		at := min(replies.given, len(q.Questions)-1)
		last = at == len(q.Questions)-1
		qBody = q.Questions[at].Question
		qKey = NonEmptyStr(q.Questions[at].Header, q.Questions[at].Question)
		opts = q.Questions[at].Options
		several = q.Questions[at].MultiSelect
	}
	guarded := d.questionShown.guard(cx, fmt.Sprint(emp.SessionID, " ", q.ID, " ", replies.given))
	answer := func(text, feedback string) {
		answers := maps.Clone(replies.answers)
		if text != "" {
			answers[qKey] = text
		}
		if !last {
			d.replyText.Set("")
			d.replies.Set(questionReplies{questionID: q.ID, given: replies.given + 1, answers: answers})
			return
		}
		d.Deps.App.AnswerQuestion(protocol.QuestionAnswerRequest{SessionID: emp.SessionID, QuestionID: q.ID, Approved: true, Answers: answers, Feedback: feedback})
		d.Deps.EmitBeam("@ceo", emp.Room, emp.Seat, "approve")
	}
	qKids := []core.Node{
		core.Text{Content: qHeader, MaxLines: 1, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(CtrlGold)},
	}
	if qBody != "" {
		qKids = append(qKids, core.Text{Content: qBody, MaxLines: 3, Style: core.Style{FontSize: 11.5}, StyleFunc: theme.Colored(CtrlWhite)})
	}
	if q.Kind == "plan" {
		qKids = append(qKids, core.View{Style: core.Style{Direction: core.Row, Gap: 6}, Children: []core.Node{
			motion.Button{
				TestID:    "studio-ctrl-plan-approve",
				LabelFunc: func() string { return locales.StudioControlApprovePlan(cx) },
				OnPress: guarded(func() {
					d.Deps.App.AnswerQuestion(protocol.QuestionAnswerRequest{SessionID: emp.SessionID, QuestionID: q.ID, Approved: true})
					d.Deps.EmitBeam("@ceo", emp.Room, emp.Seat, "approve")
				}),
				Style:    core.Style{FlexGrow: 1, Height: core.Pt(30), Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 5, CornerRadius: 9, Background: core.RGB(0x1f7a5c)},
				Children: []core.Node{theme.Icon(lucide.CheckCheck, 14, CtrlWhite), theme.Textf(func() string { return locales.StudioControlApprovePlan(cx) }, 12, ui.Semibold, CtrlWhite)},
			},
		}})
	} else if len(opts) > 0 {
		var optNodes []core.Node
		for oi, o := range opts {
			opt := o
			button := motion.Button{
				TestID:    fmt.Sprintf("studio-ctrl-qopt-%d", oi),
				LabelFunc: func() string { return opt.Label },
				OnPress:   guarded(func() { answer(opt.Label, "") }),
				Style:     core.Style{Padding: core.Symmetric(5, 10), MinHeight: core.Pt(26), JustifyContent: core.JustifyCenter, CornerRadius: 9, Background: core.RGBA(0x77e6cc, .18)},
				Children:  []core.Node{theme.Text(opt.Label, 11.5, ui.Semibold, CtrlTeal)},
			}
			if several {
				at := slices.Index(replies.picked, opt.Label)
				button.Selected = func() bool { return at >= 0 }
				button.OnPress = guarded(func() {
					next := replies
					if at >= 0 {
						next.picked = slices.Delete(slices.Clone(replies.picked), at, at+1)
					} else {
						next.picked = append(slices.Clone(replies.picked), opt.Label)
					}
					d.replies.Set(next)
				})
				if at >= 0 {
					button.Style.Background = CtrlTeal()
					button.Children = []core.Node{theme.Text(opt.Label, 11.5, ui.Semibold, func() core.Color { return core.RGB(0x0b1a31) })}
				}
			}
			optNodes = append(optNodes, button)
		}
		if several {
			// None of the options is an answer too, as in the chat.
			optNodes = append(optNodes, motion.Button{TestID: "studio-ctrl-qopt-send", LabelFunc: func() string { return locales.StudioControlReply(cx) }, OnPress: guarded(func() { answer(strings.Join(replies.picked, ", "), "") }), Style: core.Style{Padding: core.Symmetric(5, 10), MinHeight: core.Pt(26), JustifyContent: core.JustifyCenter, CornerRadius: 9, Background: CtrlGold()}, Children: []core.Node{theme.Textf(func() string { return locales.StudioControlReply(cx) }, 11.5, ui.Semibold, func() core.Color { return core.RGB(0x0b1a31) })}})
		}
		qKids = append(qKids, core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 5}, Children: optNodes})
	} else {
		submitReply := func() {
			if ans := strings.TrimSpace(d.replyText.GetUntracked()); ans != "" {
				answer(ans, ans)
			}
		}
		qKids = append(qKids, core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
			motion.Input{TestID: "studio-ctrl-reply-input", Value: d.replyText.Get, OnChange: d.replyText.Set, OnSubmit: func(string) { submitReply() }, PlaceholderFunc: func() string { return locales.StudioControlReplyPlaceholder(cx) }, Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}},
			motion.Button{TestID: "studio-ctrl-reply-send", LabelFunc: func() string { return locales.StudioControlReply(cx) }, OnPress: guarded(submitReply), Style: core.Style{Height: core.Pt(32), Padding: core.Symmetric(0, 10), CornerRadius: 9, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Background: CtrlGold()}, Children: []core.Node{theme.Textf(func() string { return locales.StudioControlReply(cx) }, 11.5, ui.Semibold, func() core.Color { return core.RGB(0x0b1a31) })}},
		}})
	}
	return controlCard("studio-ctrl-question-card", q.ID+"-"+strconv.Itoa(replies.given), core.View{
		TestID: "studio-ctrl-question-card",
		Style: core.Style{
			Gap:          6,
			Padding:      core.All(10),
			CornerRadius: 12,
			Background:   core.RGBA(0xb995ff, .12),
			BorderWidth:  1,
			BorderColor:  core.RGBA(0xb995ff, .42),
		},
		Children: qKids,
	})
}

// command is the direct command and steer input.
func (d *ControlDesk) Command(cx *core.Scope, emp ControlEmployee) core.Node {
	if emp.HostID != "" && emp.SessionID == "" {
		return nil
	}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
		motion.Input{
			TestID:          "studio-ctrl-cmd-input",
			Value:           d.commandText.Get,
			OnChange:        d.commandText.Set,
			OnSubmit:        func(string) { d.sendInlineCommand(emp) },
			PlaceholderFunc: func() string { return locales.StudioControlCommandPlaceholder(cx) },
			Style:           core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
		},
		motion.Button{
			TestID:    "studio-ctrl-cmd-send",
			LabelFunc: func() string { return locales.SessionSend(cx) },
			OnPress:   func(core.PressEvent) { d.sendInlineCommand(emp) },
			Style:     core.Style{Height: core.Pt(34), Padding: core.Symmetric(0, 11), Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, CornerRadius: 10, Background: CtrlTeal()},
			Children:  []core.Node{theme.Icon(lucide.Send, 14, func() core.Color { return core.RGB(0x0b1a31) })},
		},
	}}
}

// actions are the mission and session controls that apply to the employee, nil when none does.
func (d *ControlDesk) Actions(cx *core.Scope, emp ControlEmployee) core.Node {
	quickBtn := func(id string, icon func() *core.SVG, label string, tint core.Color, onPress func()) core.Node {
		return motion.Button{
			TestID:    id,
			LabelFunc: func() string { return label },
			OnPress:   func(core.PressEvent) { onPress() },
			Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Height: core.Pt(28), Padding: core.Symmetric(0, 9), CornerRadius: 9, Background: ui.Alpha(tint, .16)},
			Children:  []core.Node{theme.Icon(icon, 13, func() core.Color { return tint }), theme.Text(label, 11.5, ui.Semibold, func() core.Color { return tint })},
		}
	}
	var quickActions []core.Node
	if emp.HasMission && emp.MissionPhase == "review" && emp.MissionStatus == protocol.BotItemNeedsYou {
		quickActions = append(quickActions, quickBtn("studio-ctrl-accept", lucide.CheckCheck, locales.StudioControlApprovePlan(cx), core.RGB(0x4ee89d), func() {
			if it := d.Deps.Find(emp.MissionID); it.ID != "" {
				d.Deps.Game.Accept(it)
				d.Deps.EmitBeam("@ceo", emp.Room, emp.Seat, "approve")
			}
		}))
	}
	if emp.Status == CtrlWorking || emp.Status == CtrlThinking {
		quickActions = append(quickActions, quickBtn("studio-ctrl-stop", lucide.Square, locales.SessionStop(cx), core.RGB(0xff8e85), func() {
			if emp.SessionID != "" {
				d.Deps.App.Bots.StopSession(emp.SessionID)
			} else if emp.HasMission {
				if it := d.Deps.Find(emp.MissionID); it.ID != "" {
					d.Deps.Game.Control(it, "stop", "")
				}
			}
		}))
	}
	if emp.HasMission && (emp.MissionPhase == "stopped" || emp.MissionPhase == "queue-error" || emp.Status == CtrlError) {
		quickActions = append(quickActions, quickBtn("studio-ctrl-resume", lucide.Play, locales.BotsResume(cx), core.RGB(0x77e6cc), func() {
			if it := d.Deps.Find(emp.MissionID); it.ID != "" {
				d.Deps.Game.Control(it, "resume", "")
				d.Deps.EmitBeam("@ceo", emp.Room, emp.Seat, "command")
			}
		}))
	}
	if emp.HasMission && emp.MissionCheck != "" {
		quickActions = append(quickActions, quickBtn("studio-ctrl-recheck", lucide.RefreshCw, locales.StudioControlRecheck(cx), core.RGB(0xffda88), func() {
			if it := d.Deps.Find(emp.MissionID); it.ID != "" {
				d.Deps.Game.Control(it, "recheck", emp.MissionCheck)
				d.Deps.EmitBeam("@ceo", emp.Room, emp.Seat, "command")
			}
		}))
	}
	if emp.SessionID != "" {
		quickActions = append(quickActions, quickBtn("studio-ctrl-open-chat", lucide.MessageCircle, locales.StudioControlOpenChat(cx), core.RGB(0x9fb6d2), func() {
			d.Deps.App.OpenSession(emp.SessionID)
		}))
	} else if emp.HostID != "" && emp.BotID != "" {
		quickActions = append(quickActions, quickBtn("studio-ctrl-open-chat", lucide.MessageCircle, locales.StudioControlOpenChat(cx), core.RGB(0x9fb6d2), func() {
			d.Deps.App.Bots.OpenHostBot(emp.HostID, emp.BotID)
		}))
	}
	if len(quickActions) == 0 {
		return nil
	}
	return core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6}, Children: quickActions}
}

// reassign moves a permanent employee to another room or floor, nil for anyone else.
func (d *ControlDesk) Reassign(cx *core.Scope, emp ControlEmployee) core.Node {
	if emp.StaffRecord == nil {
		return nil
	}
	targetLvl := d.MoveLevel.Get()
	if targetLvl < 0 || targetLvl >= d.Deps.Floors() {
		targetLvl = emp.Level
	}
	targetRm := d.MoveRoom.Get()
	if targetRm == "" {
		targetRm = emp.Room
	}
	roomMenuOpen := core.NewSignal(cx, false)
	var roomMenuItems []core.Node
	for _, r := range Rooms {
		if !r.Assignable() {
			continue
		}
		rm := r
		roomMenuItems = append(roomMenuItems, motion.MenuItem{
			TestID:   "studio-ctrl-move-room-" + rm.ID,
			Icon:     StationIcon(d.Deps.Kind(), rm.ID, targetLvl),
			TextFunc: func() string { return d.Deps.RoomName(rm.ID, targetLvl) },
			OnSelect: func() { d.MoveRoom.Set(rm.ID) },
		})
	}
	var lvlBtns []core.Node
	for l := range d.Deps.Floors() {
		lv := l
		active := lv == targetLvl
		bg := core.RGBA(0xffffff, .07)
		fg := CtrlMuted
		if active {
			bg = core.RGBA(0xb995ff, .28)
			fg = func() core.Color { return core.RGB(0xd9c2ff) }
		}
		lvlBtns = append(lvlBtns, motion.Button{
			TestID:    fmt.Sprintf("studio-ctrl-move-floor-%d", lv+1),
			LabelFunc: func() string { return fmt.Sprintf("%dF", lv+1) },
			OnPress:   func(core.PressEvent) { d.MoveLevel.Set(lv) },
			Style:     core.Style{Height: core.Pt(24), Padding: core.Symmetric(0, 7), CornerRadius: 7, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Background: bg},
			Children:  []core.Node{theme.Text(fmt.Sprintf("%dF", lv+1), 11, ui.Semibold, fg)},
		})
	}
	canMove := targetLvl != emp.Level || targetRm != emp.Room
	return core.View{
		TestID: "studio-ctrl-reassign",
		Style:  core.Style{Gap: 6, Padding: core.Symmetric(8, 10), CornerRadius: 12, Background: core.RGBA(0xffffff, .04), Borders: core.Edges{Top: 1}, BorderColors: core.EdgeColors{Top: core.RGBA(0xffffff, .08)}},
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4}, Children: append([]core.Node{
				theme.Icon(lucide.ArrowRightLeft, 13, func() core.Color { return core.RGB(0xb995ff) }),
			}, lvlBtns...)},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
				motion.Menu{
					TestID:       "studio-ctrl-move-picker",
					Open:         roomMenuOpen.Get,
					OnOpenChange: func(v bool, _ base.Reason) { roomMenuOpen.Set(v) },
					LabelFunc:    func() string { return d.Deps.RoomName(targetRm, targetLvl) },
					Trigger:      ui.Button{Icon: StationIcon(d.Deps.Kind(), targetRm, targetLvl), TextFunc: func() string { return d.Deps.RoomName(targetRm, targetLvl) }, Variant: ui.ButtonOutline, Size: ui.SizeSmall},
					Children:     roomMenuItems,
				},
				motion.Button{
					TestID:    "studio-ctrl-move-apply",
					LabelFunc: func() string { return locales.StudioControlReassign(cx) },
					Disabled:  func() bool { return !canMove || d.Deps.Game.Busy.Get() },
					OnPress: func(core.PressEvent) {
						updated, beam, ok := ReassignEmployeePayload(emp, targetLvl, targetRm, NewBeamID())
						if !ok {
							return
						}
						d.Deps.EmitBeam(beam.FromRoom, beam.ToRoom, beam.ToSeat, beam.Kind)
						floor, chosen := d.Deps.FloorIndex.GetUntracked(), d.Deps.SelectedID.GetUntracked()
						d.Deps.Game.Employ(updated, func(saved protocol.StudioEmployee) {
							d.Deps.App.NotifyInfo(locales.StudioControlMoved(cx))
							// The room follows the employee only while the user still looks at them.
							if d.Deps.FloorIndex.GetUntracked() != floor || d.Deps.SelectedID.GetUntracked() != chosen {
								return
							}
							if saved.Level != d.Deps.FloorIndex.GetUntracked() {
								d.Deps.FloorIndex.Set(saved.Level)
							}
							d.Deps.FocusRoom.Set(saved.Room)
							d.Deps.FocusSeat.Set(saved.Seat)
						})
					},
					Style: core.Style{
						Height:         core.Pt(30),
						Padding:        core.Symmetric(0, 12),
						CornerRadius:   9,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Background:     core.RGB(0x7c5ce6),
					},
					Children: []core.Node{theme.Textf(func() string { return locales.StudioControlReassign(cx) }, 11.5, ui.Semibold, CtrlWhite)},
				},
			}},
		},
	}
}

// dispatchTarget picks the department the next order goes to on the current floor, or leaves the choice to the least busy one.
func (d *ControlDesk) DispatchTarget(cx *core.Scope) core.Node {
	open := core.NewSignal(cx, false)
	floor := d.Deps.FloorIndex.Get
	label := func() string {
		if id := d.dispatchRoom.Get(); id != "auto" {
			return d.Deps.RoomName(id, floor())
		}
		return locales.StudioControlAutoRoom(cx)
	}
	items := []core.Node{
		motion.MenuItem{TestID: "studio-ctrl-dispatch-auto", Icon: lucide.Sparkles, TextFunc: func() string { return locales.StudioControlAutoRoom(cx) }, OnSelect: func() { d.dispatchRoom.Set("auto") }},
	}
	for _, r := range Rooms {
		if !r.Assignable() {
			continue
		}
		items = append(items, motion.MenuItem{
			TestID:   "studio-ctrl-dispatch-" + r.ID,
			Icon:     func() *core.SVG { return StationIcon(d.Deps.Kind(), r.ID, floor())() },
			TextFunc: func() string { return d.Deps.RoomName(r.ID, floor()) },
			OnSelect: func() { d.dispatchRoom.Set(r.ID) },
		})
	}
	return motion.Menu{
		TestID:       "studio-ctrl-dispatch-target",
		Open:         open.Get,
		OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) },
		LabelFunc:    label,
		Trigger:      ui.Button{Icon: lucide.Compass, TextFunc: label, Variant: ui.ButtonOutline, Size: ui.SizeSmall},
		Children:     items,
	}
}

// Some commands fail synchronously, before the roster has been fully visited.
type broadcastResult struct {
	total, replies int
	failed         bool
	done           func(bool)
}

func (b *broadcastResult) finish(ok bool) {
	b.replies++
	b.failed = b.failed || !ok
	b.report()
}

func (b *broadcastResult) expect(total int) {
	b.total = total
	b.report()
}

func (b *broadcastResult) report() {
	if b.total > 0 && b.replies == b.total {
		b.done(!b.failed)
	}
}
