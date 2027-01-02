package pages

import (
	"cmp"
	"maps"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/apps/internal/ui/office"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	companydata "github.com/yldm-ai/kaji/apps/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// controlFollowed is how many rows from the top say what their session does right now, which takes a subscription to each.
const controlFollowed = 12

// controlRowState is a mounted row of the list.
type controlRowState struct {
	*controlPage
	cx  *core.Scope
	row func() state.ControlRow
}

// live reports whether the row's host answers, so that what it says is so now.
func (r controlRowState) live() bool { return r.answers(r.row()) }

// answers reports whether row's host is there.
func (c *controlPage) answers(row state.ControlRow) bool {
	if row.HostID != "" {
		return !row.Offline
	}
	return phone.Online(c.app)
}

// runs reports whether the row's work can be stopped from here.
func (r controlRowState) runs() bool {
	return r.row().Kind == state.AttentionWorking && r.live() && (r.row().Session.ID != "" || r.row().Owner == state.ControlMission)
}

// project is the project of the row's session. The status line has the name of its host.
func (r controlRowState) project() string {
	row := r.row()
	id := row.Workspace.ProjectID
	if row.HostID != "" && id != "" {
		id = state.RemoteHostKey(row.HostID, id)
	}
	return phone.ProjectName(r.app, id)
}

func (r controlRowState) openMission() bool {
	row := r.row()
	return row.Owner == state.ControlMission && row.Mission.Status != protocol.BotItemClosed
}

func (r controlRowState) completes() bool {
	ws := r.row().Workspace.ID
	return ws != "" && !r.openMission() && phone.Online(r.app) && r.app.Shell.CanComplete(ws)
}

// showStatus reports whether the row's status word adds information not already shown by its badge, preview or active filter.
func (r controlRowState) showStatus() bool {
	row := r.row()
	if !r.searching.Get() {
		if f := r.filter(); f != state.ControlActive && f != state.ControlAll && f != controlQueued && f != state.ControlSnoozed {
			return false
		}
	}
	switch row.Status {
	case protocol.TaskRunning, protocol.TaskDone:
		return false
	case protocol.TaskNeedsInput:
		return row.Kind != state.AttentionPermission && row.Kind != state.AttentionQuestion
	case protocol.TaskFailed:
		return row.Kind != state.AttentionFailed
	case state.StatusBlocked:
		return true
	case protocol.TaskArchived:
		return true
	}
	return false
}

// thread is one conversation of the list.
func (c *controlPage) thread(cx *core.Scope, item func() state.ControlRow) core.Node {
	built := core.Untracked(cx, item)
	key, app := built.Key, c.app
	r := controlRowState{controlPage: c, cx: cx, row: item}
	// Everything that builds a part of the row is a memo: news of the row must not take it from under the finger.
	memo := func(f func() bool) func() bool { return core.NewMemo(cx, f).Get }
	runs, completes, showStatus := memo(r.runs), memo(r.completes), memo(r.showStatus)
	here := memo(func() bool { return phone.Online(app) && item().Workspace.ID != "" })
	action := core.NewMemo(cx, r.action).Get
	name := func() string { return phone.RowName(item()) }
	status := phone.StatusLine{TestID: "control-status-" + key, Status: func() string { return item().Status }, Host: func() string { return phone.RowHost(cx, app, item()) }, ID: func() string { return item().Session.ID }, ShowStatus: showStatus}
	row := phone.ThreadRow{
		TestID: "control-row-" + key,
		LabelFunc: func() string {
			return phone.Spoken(name(), cmp.Or(phone.RowWork(item()), r.project()), status.Spoken(cx), r.preview())
		},
		Avatar: phone.RowAvatar(cx, app, func() state.ControlRow {
			row := item()
			if row.Kind == state.AttentionWorking && !r.live() {
				row.Kind = state.AttentionIdle
			}
			return row
		}, phone.AvatarRow, nil),
		Name:    name,
		Time:    func() string { return controlWhen(cx, item().At, c.clock.Get()) },
		Tone:    r.tone,
		Preview: r.preview,
		Status:  status,
		Lines: func() int {
			switch {
			case c.view().Dense:
				return 1
			case r.tone() == phone.ToneUnread:
				return 3
			}
			return 2
		},
		Action: &phone.RowAction{TestID: "control-act-" + key, Shown: func() bool { return action() != controlNoAction }, Text: func() string {
			if action() == controlRetry {
				return locales.SessionMoveRetry(cx)
			}
			return locales.BotsResume(cx)
		}, OnPress: c.steady(key, r.act)},
		Shown:   memo(func() bool { return navigation.Of(app.Shell).PhoneShows(navigation.PhoneThread, item().Workspace.ID) }),
		OnPress: c.steady(key, func() { app.Control.Open(core.Untracked(cx, item)) }),
	}
	if phone.RowWork(built) != "" {
		row.Work = func() string { return phone.RowWork(item()) }
	} else {
		row.Project = r.project
	}
	if built.HostID != "" || built.Status == protocol.TaskArchived {
		return row
	}
	later := func() { c.later.Set(core.Untracked(cx, item).Workspace.ID) }
	row.Group = c.swipes
	row.Swipe = func() []phone.SwipeAction {
		var acts []phone.SwipeAction
		switch {
		case runs():
			acts = append(acts, phone.SwipeAction{TestID: "control-stop-" + key, Text: func() string { return locales.SessionStop(cx) }, Icon: lucide.Square, Stops: true, OnPress: c.steady(key, r.stop)})
		case completes():
			acts = append(acts, phone.SwipeAction{TestID: "control-done-" + key, Text: func() string { return locales.PhControlDone(cx) }, Icon: lucide.Check, Full: true, OnPress: c.steady(key, r.complete)})
		}
		if here() {
			acts = append(acts, phone.SwipeAction{TestID: "control-snooze-" + key, Text: func() string { return locales.PhControlLater(cx) }, Icon: lucide.AlarmClock, OnPress: c.steady(key, later)})
		}
		return acts
	}
	row.Menu = r.menu(key, runs, completes, here)
	return row
}

// menu is what holding the row offers.
func (r controlRowState) menu(key string, runs, completes, here func() bool) []core.Node {
	app, row := r.app, r.row
	when := func(shown func() bool, icon phone.Icon, id string, text func(*core.Scope) string, press func()) core.Node {
		return core.Show{When: shown, Then: func(cx *core.Scope) core.Node {
			return motion.MenuItem{TestID: "control-menu-" + id + "-" + key, Icon: icon, TextFunc: func() string { return text(cx) }, OnSelect: press}
		}}
	}
	ws := func() string { return core.Untracked(r.cx, row).Workspace.ID }
	return []core.Node{
		motion.MenuItem{TestID: "control-menu-open-" + key, Icon: lucide.MessageCircle, TextFunc: func() string { return locales.ShellOpen(r.cx) }, OnSelect: func() { app.Control.Open(core.Untracked(r.cx, row)) }},
		when(func() bool {
			k := row().Kind
			return here() && (k == state.AttentionReady || k == state.AttentionFailed && !r.openMission())
		}, lucide.CheckCheck, "read", locales.WorkspaceMarkRead, func() { app.MarkWorkspaceRead(ws()) }),
		when(here, lucide.Pin, "pin", func(cx *core.Scope) string {
			if row().Workspace.Pinned {
				return locales.ActionUnpin(cx)
			}
			return locales.PhControlPin(cx)
		}, func() { app.Shell.TogglePin(ws()) }),
		core.Show{When: here, Then: func(cx *core.Scope) core.Node {
			return motion.Submenu{TestID: "control-menu-later-" + key, Icon: lucide.AlarmClock, TextFunc: func() string { return locales.PhControlLater(cx) }, BackFunc: func() string { return locales.ShellBack(cx) }, Children: []core.Node{
				shellkit.SnoozeItems(cx, app, func() protocol.Workspace { return row().Workspace }, nil, nil),
			}}
		}},
		when(runs, lucide.Square, "stop", locales.SessionStop, r.stop),
		when(completes, lucide.Check, "done", locales.PhControlDone, r.complete),
	}
}

func (r controlRowState) stop() {
	row := core.Untracked(r.cx, r.row)
	r.cx.PlayHaptic(core.HapticLight)
	if row.Owner == state.ControlMission && row.Mission.Status != protocol.BotItemClosed {
		if studio := r.app.Shell.Studio.GetUntracked(); studio != nil {
			studio.Control(row.Mission, "stop", "")
		}
		return
	}
	r.app.Bots.StopSession(row.Session.ID)
}

func (r controlRowState) complete() {
	r.app.Shell.DoneWorkspaces([]string{core.Untracked(r.cx, r.row).Workspace.ID})
}

// controlAct is the one thing to do about failed work from its row.
type controlAct uint8

const (
	controlNoAction controlAct = iota
	// controlResume goes on with a mission that stopped, controlRenew with a turn the account's limit stopped, and controlRetry sends a session its last message again.
	controlResume
	controlRenew
	controlRetry
)

func (r controlRowState) action() controlAct {
	row := r.row()
	if row.HostID != "" || !phone.Online(r.app) || row.Kind != state.AttentionFailed && row.Kind != state.AttentionUsageLimited {
		return controlNoAction
	}
	switch {
	case r.openMission():
		// One that used up its budget asks for more on its own page.
		if row.Mission.Studio.BudgetReached() {
			return controlNoAction
		}
		return controlResume
	case row.Session.UsageLimit != nil:
		return controlRenew
	case state.SessionAttention(row.Session) != state.AttentionFailed || r.retrying.Get()[row.Session.ID]:
		// A sub-agent of it failed, which its own last message does not start again, or the message is already on its way.
		return controlNoAction
	case r.lastPrompt() != "" && r.app.Shell.Studio.Get() != nil:
		return controlRetry
	}
	return controlNoAction
}

func (r controlRowState) act() {
	app, row := r.app, core.Untracked(r.cx, r.row)
	studio := app.Shell.Studio.GetUntracked()
	r.cx.PlayHaptic(core.HapticLight)
	switch core.Untracked(r.cx, r.action) {
	case controlResume:
		if studio != nil {
			studio.Control(row.Mission, "resume", "")
		}
	case controlRenew:
		app.SetSessionUsageLimit(row.Session.ID, row.Session.UsageLimit.RunID, nil, true)
	case controlRetry:
		id, prompt := row.Session.ID, core.Untracked(r.cx, r.lastPrompt)
		r.retry(id, true)
		studio.CommandSession(id, prompt, false, func(bool) { r.retry(id, false) })
	}
}

func (c *controlPage) retry(session string, on bool) {
	next := maps.Clone(c.retrying.GetUntracked())
	if on {
		next[session] = true
	} else {
		delete(next, session)
	}
	c.retrying.Set(next)
}

// lastPrompt is the user's last message to the row's session in full, "" while it is not known or had files, which go with a message from the conversation only.
func (r controlRowState) lastPrompt() string {
	rows := r.app.TimelineSignal(r.row().Session.ID).Get()
	for i := len(rows) - 1; i >= 0; i-- {
		if it := rows[i].Item; it.Type == protocol.TimelineUserMessage && !rows[i].Retired {
			if len(it.Attachments) > 0 {
				return ""
			}
			return strings.TrimSpace(it.Text)
		}
	}
	return ""
}

type outboxHit struct {
	order   int
	summary string
}

type hostUnsentIndex struct {
	bySession   map[string]outboxHit
	byWorkspace map[string]outboxHit
}

func (h *hostUnsentIndex) lookup(sessionID, workspaceID string) string {
	if h == nil {
		return ""
	}
	var sHit, wHit outboxHit
	var hasS, hasW bool
	if sessionID != "" {
		sHit, hasS = h.bySession[sessionID]
	}
	if workspaceID != "" {
		wHit, hasW = h.byWorkspace[workspaceID]
	}
	switch {
	case hasS && hasW:
		if sHit.order <= wHit.order {
			return sHit.summary
		}
		return wHit.summary
	case hasS:
		return sHit.summary
	case hasW:
		return wHit.summary
	}
	return ""
}

// unsentScanner caches per-host outbox indexes for a single scan over Control.Rows,
// avoiding O(rows * entries * sessions) linear scans and staying zero-allocation when the outbox is empty.
type unsentScanner struct {
	app           *state.AppState
	activeHost    string
	activeChecked bool
	activeIdx     *hostUnsentIndex
	remoteIdx     map[string]*hostUnsentIndex
}

func (c *controlPage) buildUnsentScanner() unsentScanner {
	return unsentScanner{
		app:        c.app,
		activeHost: c.app.ActiveHostID.Get(),
	}
}

func buildHostUnsentIndex(app *state.AppState, rowHostID string, entries []state.OutboxEntry) *hostUnsentIndex {
	if len(entries) == 0 {
		return nil
	}
	idx := &hostUnsentIndex{}
	var sessWS map[string]string
	for order := range entries {
		e := &entries[order]
		ws := e.WorkspaceID
		if e.SessionID != "" {
			if sessWS == nil {
				sessions := app.HostSessions(rowHostID)
				sessWS = make(map[string]string, len(sessions))
				for i := range sessions {
					sessWS[sessions[i].ID] = sessions[i].WorkspaceID
				}
			}
			if mapped, ok := sessWS[e.SessionID]; ok {
				ws = mapped
			}
			if idx.bySession == nil {
				idx.bySession = make(map[string]outboxHit, len(entries))
			}
			if _, exists := idx.bySession[e.SessionID]; !exists {
				idx.bySession[e.SessionID] = outboxHit{order: order, summary: e.Summary()}
			}
		}
		if ws != "" {
			if idx.byWorkspace == nil {
				idx.byWorkspace = make(map[string]outboxHit, len(entries))
			}
			if _, exists := idx.byWorkspace[ws]; !exists {
				idx.byWorkspace[ws] = outboxHit{order: order, summary: e.Summary()}
			}
		}
	}
	return idx
}

func (u *unsentScanner) lookup(row *state.ControlRow) string {
	if row.HostID == "" {
		if !u.activeChecked {
			u.activeChecked = true
			if entries := u.app.Outbox.EntriesOf(u.activeHost); len(entries) > 0 {
				u.activeIdx = buildHostUnsentIndex(u.app, "", entries)
			}
		}
		return u.activeIdx.lookup(row.Session.ID, row.Workspace.ID)
	}
	idx, seen := u.remoteIdx[row.HostID]
	if !seen {
		if u.remoteIdx == nil {
			u.remoteIdx = make(map[string]*hostUnsentIndex, 4)
		}
		if entries := u.app.Outbox.EntriesOf(row.HostID); len(entries) > 0 {
			idx = buildHostUnsentIndex(u.app, row.HostID, entries)
		}
		u.remoteIdx[row.HostID] = idx
	}
	return idx.lookup(row.Session.ID, row.Workspace.ID)
}

// unsent is the oldest message of the user's to row that has not left the phone.
func (c *controlPage) unsent(row state.ControlRow) string {
	entries := c.app.Outbox.EntriesOf(cmp.Or(row.HostID, c.app.ActiveHostID.Get()))
	if len(entries) == 0 {
		return ""
	}
	var sessions []protocol.SessionSnapshot
	var loadedSessions bool
	for i := range entries {
		e := &entries[i]
		ws := e.WorkspaceID
		if e.SessionID != "" {
			if e.SessionID == row.Session.ID {
				return e.Summary()
			}
			if !loadedSessions {
				sessions = c.app.HostSessions(row.HostID)
				loadedSessions = true
			}
			for j := range sessions {
				if sessions[j].ID == e.SessionID {
					ws = sessions[j].WorkspaceID
					break
				}
			}
		}
		if ws != "" && ws == row.Workspace.ID {
			return e.Summary()
		}
	}
	return ""
}

func (r controlRowState) tone() phone.Tone {
	switch row := r.row(); {
	case row.NeedsSomebody():
		return phone.ToneWaiting
	case r.unsent(r.row()) != "":
		return phone.ToneQueued
	case row.Kind == state.AttentionFailed:
		return phone.ToneFailed
	case (row.Kind == state.AttentionWorking || row.Kind == state.AttentionUsageLimited) && r.live():
		return phone.ToneRunning
	case row.Kind == state.AttentionReady:
		return phone.ToneUnread
	}
	return phone.ToneRead
}

// preview is what the row says: what it asks, why it failed, what it does or what came of it.
func (r controlRowState) preview() string {
	cx, row := r.cx, r.row()
	said := cmp.Or(row.Session.LastAssistantText, row.Session.LastUserText)
	switch r.tone() {
	case phone.ToneWaiting:
		if len(row.Requests) > 0 {
			req := row.Requests[0]
			if req.Kind == state.ControlQuestion || req.Kind == state.ControlPlan {
				if q := req.Card.Question.Questions; len(q) > 0 {
					if text := cmp.Or(strings.TrimSpace(q[0].Question), strings.TrimSpace(q[0].Header)); text != "" {
						return protocol.PlainMarkdown(text)
					}
				}
				if title := strings.TrimSpace(req.Card.Question.Title); title != "" {
					return protocol.PlainMarkdown(title)
				}
			}
			if req.Kind == state.ControlAccept && strings.TrimSpace(req.Mission.Title) != "" {
				return protocol.PlainMarkdown(req.Mission.Title)
			}
			return phone.RequestKind(cx, req)
		}
		if row.Session.Progress != nil {
			for _, n := range row.Session.Progress.Needs {
				if text := strings.TrimSpace(n.Text); text != "" {
					return protocol.PlainMarkdown(text)
				}
			}
		}
		return cmp.Or(
			office.ControlWaitText(cx, row.Mission.WaitReason),
			protocol.PlainMarkdown(said),
			controlWaitingTaskTitle(row),
			theme.AttentionLabel(cx, row.Kind),
			phone.StatusLabel(cx, row.Status),
		)
	case phone.ToneQueued:
		return locales.PhControlToSend(cx, protocol.PreviewText(r.unsent(r.row())))
	case phone.ToneFailed:
		if r.openMission() {
			return protocol.PreviewText(cmp.Or(office.ControlWaitText(cx, row.Mission.WaitReason), state.ErrorText(cx, row.Session.LastError), companydata.StudioPhase(cx, row.Mission)))
		}
		return protocol.PreviewText(cmp.Or(state.ErrorText(cx, row.Session.LastError), theme.AttentionLabel(cx, row.Kind)))
	}
	if row.Kind == state.AttentionUsageLimited {
		return protocol.PreviewText(cmp.Or(state.ErrorText(cx, row.Session.LastError), theme.AttentionLabel(cx, row.Kind)))
	}
	if row.Status == protocol.TaskArchived && row.Session.LastError != "" {
		return protocol.PreviewText(state.ErrorText(cx, row.Session.LastError))
	}
	if row.Kind == state.AttentionWorking {
		if waits := theme.WaitingLabel(cx, row.Session); waits != "" && r.live() {
			return waits
		}
		if row.HostID == "" {
			if text := controlDoing(cx, r.app.TimelineSignal(row.Session.ID).Get(), r.live()); text != "" {
				return text
			}
		}
		if !r.live() {
			return locales.PhControlWasWorking(cx)
		}
		if r.openMission() {
			return companydata.StudioPhase(cx, row.Mission)
		}
		return theme.ActivityLabel(cx, protocol.SessionActivity(row.Session))
	}
	if said == "" && row.Owner == state.ControlMission {
		return companydata.StudioPhase(cx, row.Mission)
	}
	said = protocol.PlainMarkdown(said)
	if row.Owner == state.ControlMission && strings.HasPrefix(said, "{") {
		return controlDecided(cx, row.Mission)
	}
	if r.view().Dense {
		return controlFirstSentence(said)
	}
	return said
}

// controlWaitingTaskTitle returns a plain human-readable task title for a waiting row when no question text is present, avoiding raw session or workspace IDs.
func controlWaitingTaskTitle(row state.ControlRow) string {
	for _, candidate := range []string{row.Mission.Title, state.WorkTitle(row.Workspace, row.Session.Title), row.Session.Title} {
		text := strings.TrimSpace(protocol.PlainMarkdown(candidate))
		if text == "" || text == row.Session.ID || text == row.Workspace.ID || protocol.IsDefaultSessionTitle(text) {
			continue
		}
		if text == phone.RowName(row) || text == phone.RowWork(row) {
			continue
		}
		return text
	}
	return ""
}

// controlDecided says what a mission's lead decided, whose own words are JSON for the host to read.
func controlDecided(cx *core.Scope, m protocol.BotItem) string {
	if m.Studio == nil || m.Studio.Strategy == nil || m.Studio.NextCycle != "" {
		return companydata.StudioPhase(cx, m)
	}
	next := m.Studio.Strategy
	text := protocol.PlainMarkdown(cmp.Or(next.Brief, next.Reason))
	if text == "" {
		return office.StrategyAction(cx, next.Action)
	}
	return office.StrategyAction(cx, next.Action) + " · " + text
}

// controlDoing says what the session of rows does, the tool it called last, and what it did last once its host is gone. It is empty while the session thinks or writes.
func controlDoing(cx *core.Scope, rows []protocol.TimelineRow, now bool) string {
	i := len(rows) - 1
	for i >= 0 && (rows[i].Retired || rows[i].Item.Type == protocol.TimelineTodo || rows[i].Item.Type == protocol.TimelineNotification || rows[i].Item.Type == protocol.TimelineAutoReview || rows[i].Item.Type == protocol.TimelineQuestion) {
		i--
	}
	if i < 0 || rows[i].Item.Type != protocol.TimelineToolCall || rows[i].Item.Detail == nil {
		return ""
	}
	say := func(is, was func(*core.Scope, string) string, of string) string {
		of = protocol.PreviewText(of)
		if of == "" {
			return ""
		}
		if now {
			return is(cx, of)
		}
		return was(cx, of)
	}
	// Paths come from the host, which may be Windows.
	base := func(p string) string {
		if p == "" {
			return ""
		}
		return path.Base(strings.ReplaceAll(p, `\`, "/"))
	}
	switch d := rows[i].Item.Detail; d.Type {
	case protocol.ToolDetailShell:
		return say(locales.PhControlRunningCommand, locales.PhControlWasRunning, d.Command)
	case protocol.ToolDetailEdit, protocol.ToolDetailWrite:
		return say(locales.PhControlEditing, locales.PhControlWasEditing, base(d.FilePath))
	case protocol.ToolDetailRead:
		return say(locales.PhControlReading, locales.PhControlWasReading, base(d.FilePath))
	case protocol.ToolDetailSearch:
		return say(locales.PhControlSearching, locales.PhControlWasSearching, d.Query)
	case protocol.ToolDetailFetch:
		site := d.URL
		if u, err := url.Parse(d.URL); err == nil && u.Host != "" {
			site = u.Host
		}
		return say(locales.PhControlReading, locales.PhControlWasReading, site)
	}
	return ""
}

// controlFirstSentence is text up to the end of its first sentence, past an opening too short to say anything.
func controlFirstSentence(text string) string {
	const short = 6
	for i, r := range text {
		end := i + utf8.RuneLen(r)
		switch r {
		case '。', '！', '？':
		case '.', '!', '?':
			if end < len(text) && text[end] != ' ' {
				continue
			}
		default:
			continue
		}
		if utf8.RuneCountInString(text[:i]) >= short {
			return text[:end]
		}
	}
	return text
}

// controlWhen is when at was, as short as it can be said at now: the time today, yesterday, the weekday in the week before, then the date.
func controlWhen(cx *core.Scope, at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	at, now = at.In(time.Local), now.In(time.Local)
	ay, am, ad := at.Date()
	ny, nm, nd := now.Date()
	atDay := time.Date(ay, am, ad, 12, 0, 0, 0, time.UTC)
	nowDay := time.Date(ny, nm, nd, 12, 0, 0, 0, time.UTC)
	switch days := int(nowDay.Sub(atDay) / (24 * time.Hour)); {
	case days <= 0:
		h, m, _ := at.Clock()
		var buf [5]byte
		b := strconv.AppendInt(buf[:0], int64(h), 10)
		b = append(b, ':')
		if m < 10 {
			b = append(b, '0')
		}
		b = strconv.AppendInt(b, int64(m), 10)
		return string(b)
	case days == 1:
		return locales.PhControlYesterday(cx)
	case days < 7:
		return [...]func(*core.Scope) string{locales.PhControlSun, locales.PhControlMon, locales.PhControlTue, locales.PhControlWed, locales.PhControlThu, locales.PhControlFri, locales.PhControlSat}[at.Weekday()](cx)
	}
	return locales.PhControlDate(cx, strconv.Itoa(int(am)), strconv.Itoa(ad))
}

// matches are the rows that answer the search, in the order of the list.
func (c *controlPage) matches() []state.ControlRow {
	query := strings.ToLower(strings.TrimSpace(c.query.Get()))
	active := c.app.Control.Rows.Get()
	archived := c.app.Control.Archive.Get()
	if query == "" {
		out := make([]state.ControlRow, 0, len(active)+len(archived))
		out = append(out, active...)
		out = append(out, archived...)
		return out
	}
	fq := workspace.NewFoldQuery(query)
	activeHost := phone.HostLine(c.cx, c.app, "", "", false)
	activeHostMatched := fq.Matches(activeHost)
	matchRow := func(r *state.ControlRow) bool {
		if r.HostID == "" && activeHostMatched {
			return true
		}
		if fq.Matches(phone.RowNamePtr(r)) ||
			fq.Matches(phone.RowWorkPtr(r)) ||
			fq.Matches(r.Session.Title) ||
			fq.Matches(r.Session.ID) ||
			fq.Matches(phone.RowPlacePtr(c.app, r)) {
			return true
		}
		if r.HostID != "" && fq.Matches(phone.HostLine(c.cx, c.app, r.HostID, r.HostName, r.Offline)) {
			return true
		}
		return fq.Matches(r.Session.LastUserText) || fq.Matches(r.Session.LastAssistantText)
	}
	var out []state.ControlRow
	for i := range active {
		if matchRow(&active[i]) {
			out = append(out, active[i])
		}
	}
	for i := range archived {
		if matchRow(&archived[i]) {
			out = append(out, archived[i])
		}
	}
	return out
}

// followTurns reads the timeline of the sessions at work near the top, which has what they do, and of those that failed, which has what to send again.
func (c *controlPage) followTurns() {
	c.cx.Effect(func() {
		var ids []string
		rows := c.view().Rows
		for i := range rows {
			if len(ids) == controlFollowed {
				break
			}
			r := &rows[i]
			if r.HostID == "" && r.Session.ID != "" && (r.Kind == state.AttentionWorking || r.Kind == state.AttentionFailed) {
				ids = append(ids, r.Session.ID)
			}
		}
		c.cx.Untrack(func() {
			for _, id := range ids {
				if !c.followed[id] {
					c.followed[id] = true
					c.app.LoadTimeline(id)
				}
			}
		})
	})
}
