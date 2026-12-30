package orders

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/apps/internal/ui/portraits"
	companydata "github.com/yldm-ai/kaji/apps/internal/ui/screens/company"

	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// workRecents is how many of the last recipients Compose remembers and shows first.
	workRecents = 6
	workAuto    = "auto"
	WorkAll     = "everyone"
)

// WorkTo is who new work goes to: a provider's session, someone of the company, a department, the least busy department (workAuto) or everyone (workAll). Its Key names it in test ids and among the recents.
type WorkTo struct {
	Key      string
	BotID    string
	Provider string
	Staff    string
	Room     string
	Level    int
}

func WorkAgent(provider string) WorkTo { return WorkTo{Key: "session-" + provider, Provider: provider} }

func workRoom(room string, level int) WorkTo {
	return WorkTo{Key: "room-" + strconv.Itoa(level+1) + "-" + room, Room: room, Level: level}
}

// order reports whether the work becomes a mission of the company.
func (t WorkTo) Order() bool { return t.Provider == "" && t.Key != "" && t.Key != WorkAll }

// WorkCompose is the page that starts work, whoever does it. A session's task is Home's dispatch, with its draft for each project; a mission is the office's own order form; what goes to everyone has a text of its own.
type WorkCompose struct {
	App  *state.AppState
	Form companydata.OrderForm
	Desk *ControlPhone

	To      *core.Signal[WorkTo]
	Recents *core.Persisted[[]string]
	// lined is the order of the recipients, which stays while the page is open.
	Lined *core.Signal[[]string]
	All   *core.Signal[string]
	// Unsent is who a text waits for that is neither a session's nor sent.
	Unsent *core.Persisted[UnsentWork]
	// filled is the verification command the page put in itself, from the project's last mission.
	filled string
	// found is the sessions' draft as the page came upon it, which nobody has typed into since.
	Found string

	Finding, Projects, Branches, Hosts, Checking, Options *core.Signal[bool]
	Text                                                  *core.Ref
	// whole waits for the word the keyboard composes before the text goes.
	whole      phone.WholeDraft
	generation uint64
}

func (w *WorkCompose) Close() { navigation.Of(w.App.Shell).ComposeOpen.Set(false) }

// UnsentWork is who a text on the page was for as the app closed, and the project it was about.
type UnsentWork struct {
	To      WorkTo `json:"to"`
	Project string `json:"project,omitempty"`
}

// KeepUnsent keeps what is written for the company until it is sent, with who it is for, so that the page opens with it again after the app was closed. Home keeps the tasks of sessions itself.
func (w *WorkCompose) KeepUnsent(cx *core.Scope) {
	w.App.Chat.KeepDraft(cx, func() string { return "everyone" }, w.All)
	cx.Effect(func() {
		to := w.To.Get()
		if to.Key == "" || to.Provider != "" {
			return
		}
		var now UnsentWork
		if strings.TrimSpace(w.Read(to)) != "" {
			now = UnsentWork{To: to, Project: w.project()}
		}
		cx.Untrack(func() {
			if w.Unsent.Get() == now {
				return
			}
			if err := w.Unsent.Set(now); err != nil {
				w.App.NotifyError(err.Error())
			}
		})
	})
}

// begin fills the page in as it opens: who target names, else who still has a text, else who was written to last.
func (w *WorkCompose) Begin(cx *core.Scope, target navigation.ComposeTarget) {
	w.generation++
	h := w.App.Home
	ordering := w.Form.Ordering.Get()
	if ordering || target.BotID != "" || target.Staff != "" || target.Provider != "" {
		// What waits for somebody else stays with them.
		w.To.Set(WorkTo{})
	}
	if target.Project != "" {
		w.setProject(target.Project)
	}
	if target.BotID != "" && h.Away() {
		h.SendTo(w.App.ServerInfo.GetUntracked().ServerID)
		h.ChooseBot(w.bot(target.BotID))
	}
	known := w.everyone()
	find := func(key string) (WorkTo, bool) {
		i := slices.IndexFunc(known, func(t WorkTo) bool { return t.Key == key })
		if i < 0 {
			return WorkTo{}, false
		}
		return known[i], true
	}
	to := w.To.Get()
	if !ordering && to.Key == "" && target == (navigation.ComposeTarget{}) {
		if left := w.Unsent.Get(); left.To.Key != "" {
			if t, ok := find(left.To.Key); ok {
				w.Choose(cx, t)
				w.setProject(left.Project)
				if to = w.To.Get(); strings.TrimSpace(w.Read(to)) != "" {
					w.Line()
					return
				}
			}
		}
	}
	switch {
	case ordering && w.Form.Continuing():
		w.To.Set(workRoom(w.Form.Room().ID, w.Form.Floor.Get()))
	case ordering:
		w.Choose(cx, workRoom(w.Form.Room().ID, w.Form.Floor.Get()))
	case target.BotID != "":
		if t, ok := find("bot-" + target.BotID); ok {
			w.Choose(cx, t)
		}
	case target.Staff != "":
		if t, ok := find("staff-" + target.Staff); ok {
			w.Choose(cx, t)
		}
	case target.Provider != "" && w.BotsLead():
		if b := w.App.Bots.SessionBot(); b != nil {
			w.Choose(cx, workBot(*b))
		}
	case target.Provider != "" && !w.BotsLead():
		w.Choose(cx, WorkAgent(target.Provider))
	case to.Key != "" && strings.TrimSpace(w.Read(to)) != "" && (to.Provider == "" || (to.BotID != "") == w.BotsLead()):
		w.Choose(cx, to)
	case w.BotsLead():
		w.To.Set(WorkTo{})
		if b := w.App.Bots.SessionBot(); b != nil {
			w.Choose(cx, workBot(*b))
		}
	default:
		var next WorkTo
		if p := h.Config.Get().Provider; p != "" {
			next = WorkAgent(p)
		}
		for _, key := range w.Recents.Get() {
			if t, ok := find(key); ok {
				next = t
				break
			}
		}
		if next.Key != "" {
			w.Choose(cx, next)
		}
	}
	w.Line()
}

// line puts who is not in the line yet after those who are, so that nobody moves under a finger: the chosen one in front, the recent ones, the people with the least busy first, the providers, and everyone last.
func (w *WorkCompose) Line() {
	lined := w.Lined.Get()
	recents := w.Recents.Get()
	recentRank := make(map[string]int, len(recents))
	for i, k := range recents {
		if _, exists := recentRank[k]; !exists {
			recentRank[k] = i
		}
	}
	rankOf := func(k string) int {
		if i, ok := recentRank[k]; ok {
			return i
		}
		return workRecents
	}
	// A department shows once it was written to.
	depts := w.departments()
	var rooms []WorkTo
	for _, d := range depts {
		if _, ok := recentRank[d.Key]; ok {
			rooms = append(rooms, d)
		}
	}
	if _, ok := recentRank[workAuto]; ok {
		rooms = append(rooms, WorkTo{Key: workAuto})
	}
	people, sessions := w.People(), w.Sessions()
	known := make([]WorkTo, 0, len(rooms)+len(people)+len(sessions))
	if w.BotsLead() {
		known = append(known, sessions...)
		known = append(known, rooms...)
		known = append(known, people...)
	} else {
		known = append(known, rooms...)
		known = append(known, people...)
		known = append(known, sessions...)
	}
	if len(recents) > 0 && len(known) > 1 {
		slices.SortStableFunc(known, func(a, b WorkTo) int { return cmp.Compare(rankOf(a.Key), rankOf(b.Key)) })
	}

	keys := make([]string, 0, len(lined)+len(known)+2)
	seen := make(map[string]struct{}, len(lined)+len(known)+2)
	toKey := w.To.Get().Key
	toAlreadyLined := false
	for _, k := range lined {
		if k == WorkAll {
			continue
		}
		if k == toKey {
			toAlreadyLined = true
		}
	}
	if toKey != "" && toKey != WorkAll && !toAlreadyLined {
		keys = append(keys, toKey)
		seen[toKey] = struct{}{}
	}
	for _, k := range lined {
		if k == WorkAll {
			continue
		}
		keys = append(keys, k)
		seen[k] = struct{}{}
	}
	for _, t := range known {
		if _, ok := seen[t.Key]; !ok {
			seen[t.Key] = struct{}{}
			keys = append(keys, t.Key)
		}
	}
	w.Lined.Set(append(keys, WorkAll))
}

func workBot(b protocol.Bot) WorkTo {
	return WorkTo{Key: "bot-" + b.ID, BotID: b.ID, Provider: b.Provider}
}

func (w *WorkCompose) bot(id string) protocol.Bot {
	for _, b := range w.App.Bots.Bots.Get() {
		if b.ID == id {
			return b
		}
	}
	return protocol.Bot{}
}

// BotsLead reports whether a bot of the connected host leads the next session. Bots and their memory stay on their host, so a provider takes what runs on another one (tracked).
func (w *WorkCompose) BotsLead() bool { return w.App.Bots.BotSessions() && !w.App.Home.Away() }

// FollowHost changes who the session is with once it runs where the other kind leads: from a bot to a provider, or back to the primary bot.
func (w *WorkCompose) FollowHost(cx *core.Scope) {
	to, lead := w.To.Get(), w.BotsLead()
	if to.Provider == "" {
		return
	}
	if lead && to.BotID != "" {
		if b := w.App.Bots.SessionBot(); b != nil && b.ID != to.BotID {
			w.Choose(cx, workBot(*b))
			w.Line()
		}
		return
	}
	if !lead && to.BotID == "" {
		return
	}
	var next WorkTo
	if b := w.App.Bots.SessionBot(); lead && b != nil {
		// The agent picked for the other computer does not come along.
		w.App.Home.ChooseBot(*b)
		next = workBot(*b)
	} else if p := w.App.Home.Config.Get().Provider; !lead && p != "" {
		next = WorkAgent(p)
	}
	if next.Key == "" {
		w.To.Set(next)
		return
	}
	w.Choose(cx, next)
	w.Line()
}

// Sessions lists the bots of the connected host while they lead, else the providers.
func (w *WorkCompose) Sessions() []WorkTo {
	var out []WorkTo
	if w.BotsLead() {
		for _, b := range w.App.Bots.ProjectBots(w.App.Bots.HomeProjectID()) {
			out = append(out, workBot(b))
		}
		return out
	}
	for _, p := range w.App.Providers.Get() {
		if p.Enabled && p.Status != protocol.ProviderStatusUnavailable {
			out = append(out, WorkAgent(p.Provider))
		}
	}
	return out
}

// people are the company's staff and bots, the least busy first (tracked).
func (w *WorkCompose) People() []WorkTo {
	now := w.Desk.Now()
	if len(now) == 0 {
		return nil
	}
	botSessions := w.App.Bots.BotSessions()
	type personKey struct {
		idx  int
		busy uint8
	}
	var stack [128]personKey
	keys := stack[:0]
	for i := range now {
		e := &now[i]
		if e.Standalone || botSessions && e.StaffRecord == nil && e.BotID != "" {
			continue
		}
		var b uint8
		switch {
		case e.OffDuty:
			b = 3
		case e.Status == companydata.CtrlWorking || e.Status == companydata.CtrlThinking:
			b = 1
		case e.Status == companydata.CtrlAttention || e.Status == companydata.CtrlError:
			b = 2
		}
		keys = append(keys, personKey{idx: i, busy: b})
	}
	if len(keys) == 0 {
		return nil
	}
	if len(keys) > 1 {
		slices.SortStableFunc(keys, func(a, b personKey) int { return cmp.Compare(a.busy, b.busy) })
	}
	out := make([]WorkTo, len(keys))
	for i, k := range keys {
		id := now[k.idx].ID
		out[i] = WorkTo{Key: "staff-" + id, Staff: id}
	}
	return out
}

// departments are the rooms that take orders, on every floor (tracked).
func (w *WorkCompose) departments() []WorkTo {
	var out []WorkTo
	for level := range w.Desk.Deps.Floors() {
		for _, r := range companydata.Rooms {
			if r.Assignable() {
				out = append(out, workRoom(r.ID, level))
			}
		}
	}
	return out
}

func (w *WorkCompose) everyone() []WorkTo {
	return slices.Concat(w.Sessions(), w.People(), []WorkTo{{Key: workAuto}}, w.departments(), []WorkTo{{Key: WorkAll}})
}

func (w *WorkCompose) name(cx *core.Scope, t WorkTo) string {
	switch {
	case t.BotID != "":
		return w.bot(t.BotID).Name
	case t.Provider != "":
		if p := w.App.ProviderByID(t.Provider); p != nil {
			return cmp.Or(p.Label, p.Provider)
		}
		return t.Provider
	case t.Staff != "":
		return w.Desk.ByID()[t.Staff].Name
	case t.Room != "":
		return w.Desk.Place(t.Room, t.Level)
	case t.Key == workAuto:
		return locales.StudioControlAutoRoom(cx)
	}
	return locales.PhoneEveryone(cx)
}

// WorkFace is the portrait of e, whom the company employs or whose bot works for it.
func WorkFace(e companydata.ControlEmployee) string {
	if e.StaffRecord != nil {
		return portraits.Face(*e.StaffRecord)
	}
	return portraits.LeadFace(e.Room, e.Name)
}

func (w *WorkCompose) itemWith(cx *core.Scope, t WorkTo, byID map[string]companydata.ControlEmployee) phone.StripItem {
	var name string
	switch {
	case t.BotID != "":
		name = w.bot(t.BotID).Name
	case t.Provider != "":
		if p := w.App.ProviderByID(t.Provider); p != nil {
			name = cmp.Or(p.Label, p.Provider)
		} else {
			name = t.Provider
		}
	case t.Staff != "":
		name = byID[t.Staff].Name
	case t.Room != "":
		name = w.Desk.Place(t.Room, t.Level)
	case t.Key == workAuto:
		name = locales.StudioControlAutoRoom(cx)
	default:
		name = locales.PhoneEveryone(cx)
	}
	out := phone.StripItem{ID: t.Key, Name: name}
	switch {
	case t.BotID != "":
		out.Face = portraits.BotFace(w.App, w.bot(t.BotID))
	case t.Provider != "":
		out.Provider, out.Extends = t.Provider, w.App.ProviderExtends(t.Provider)
	case t.Staff != "":
		out.Face = WorkFace(byID[t.Staff])
	case t.Room != "":
		out.Icon = companydata.StationIcon(w.Desk.Deps.Kind(), t.Room, t.Level)
	case t.Key == workAuto:
		out.Icon = lucide.Sparkles
	default:
		out.Icon = lucide.UsersRound
	}
	return out
}

func (w *WorkCompose) item(cx *core.Scope, t WorkTo) phone.StripItem {
	return w.itemWith(cx, t, w.Desk.ByID())
}

// workProvider is what runs e, "" while nobody knows (tracked).
func workProvider(app *state.AppState, e companydata.ControlEmployee) string {
	for _, b := range app.Bots.Bots.Get() {
		if b.ID == e.BotID && b.ID != "" {
			return b.Provider
		}
	}
	return ""
}

// strip are the recipients in line, with the chosen one in front when it is not among them (tracked).
func (w *WorkCompose) strip(cx *core.Scope) []phone.StripItem {
	all := w.everyone()
	known := make(map[string]WorkTo, len(all)+1)
	for _, t := range all {
		known[t.Key] = t
	}
	to := w.To.Get()
	known[to.Key] = to
	keys := w.Lined.Get()
	byID := w.Desk.ByID()
	out := make([]phone.StripItem, 0, len(keys)+1)
	if to.Key != "" && !slices.Contains(keys, to.Key) {
		if to.Staff == "" || byID[to.Staff].ID != "" {
			out = append(out, w.itemWith(cx, to, byID))
		}
	}
	for _, key := range keys {
		if t, ok := known[key]; ok && (t.Staff == "" || byID[t.Staff].ID != "") {
			out = append(out, w.itemWith(cx, t, byID))
		}
	}
	return out
}

// read is the text for t (tracked).
func (w *WorkCompose) Read(t WorkTo) string {
	switch {
	case t.Order():
		return w.Form.Brief.Get()
	case t.Key == WorkAll:
		return w.All.Get()
	}
	return w.App.Home.Draft()
}

func (w *WorkCompose) Write(t WorkTo, text string) {
	switch {
	case t.Order():
		w.Form.Brief.Set(text)
	case t.Key == WorkAll:
		w.All.Set(text)
	default:
		w.App.Home.SetDraft(text)
	}
}

// project is the project the work happens in, "" for none (tracked).
func (w *WorkCompose) project() string {
	if w.To.Get().Order() {
		return w.Form.Project.Get()
	}
	if p := w.App.Home.Project(); p != nil {
		return p.ID
	}
	return ""
}

// setProject has the work happen in project id. The text on the page comes along unless a draft waits there.
func (w *WorkCompose) setProject(id string) {
	h, to := w.App.Home, w.To.Get()
	w.Desk.project.Set(cmp.Or(id, PracticeProject))
	if to.Order() {
		w.Unfill()
		w.aim(to, id)
		return
	}
	h.MoveTo(id)
}

// choose has the work go to t. The text on the page stays, and one that waited for t takes the place it came from.
func (w *WorkCompose) Choose(cx *core.Scope, t WorkTo) {
	from := w.To.Get()
	if from.Key != t.Key {
		w.generation++
	}
	typed, project := "", w.project()
	if from.Key != "" {
		typed = w.Read(from)
	}
	w.Unfill()
	if t.Order() {
		if !from.Order() || w.Form.Project.Get() != "" {
			w.Desk.project.Set(cmp.Or(project, PracticeProject))
		} else {
			project = ""
		}
		w.Form.Ordering.Set(true)
		w.aim(t, project)
	} else {
		w.To.Set(t)
		w.Form.Ordering.Set(false)
		if from.Order() && project != "" {
			w.App.Home.SetProject(project)
		}
		if t.BotID != "" {
			// The agent picked for the task stays while the same bot gets it.
			if b := w.App.Bots.SessionBot(); b == nil || b.ID != t.BotID {
				w.App.Home.ChooseBot(w.bot(t.BotID))
			}
		} else if t.Provider != "" && t.Provider != w.App.Home.Config.Get().Provider {
			w.App.Home.SetProvider(t.Provider)
		}
	}
	w.To.Set(t)
	// The order form and Home's draft each carry their own text along.
	same := from.Order() == t.Order() && (from.Key == WorkAll) == (t.Key == WorkAll)
	if from.Key != "" && !same && strings.TrimSpace(typed) != "" {
		waiting := w.Read(t)
		w.Write(t, typed)
		w.Write(from, waiting)
	}
	w.fill()
}

// aim points the order form at t in project id.
func (w *WorkCompose) aim(t WorkTo, id string) {
	d := w.Desk
	room, level, staff := t.Room, t.Level, d.ByID()[t.Staff]
	switch {
	case t.Key == workAuto:
		if !d.AllFloors.Get() {
			level = d.Deps.FloorIndex.Get()
		}
		room = companydata.PickAutoDispatchRoom(d.Roster(), level, id != "")
	case t.Staff != "":
		room, level = staff.Room, staff.Level
		if room == "" || room == "lobby" || room == "lounge" {
			room = "product"
		}
	}
	// The one who is asked leads it, else the department's own lead. The demo team only works in the practice folder.
	real := func(bot string) bool {
		p := workProvider(w.App, companydata.ControlEmployee{BotID: bot})
		return p != "" && (id == "" || p != "demo")
	}
	lead := "new"
	if id == "" {
		lead = "demo"
	}
	if real(staff.BotID) {
		lead = staff.BotID
	} else if team := w.App.Bots.ProjectTeam(id); team != nil && real(team.ProjectLead()) {
		lead = team.ProjectLead()
	} else if i := slices.IndexFunc(d.Roster(), func(e companydata.ControlEmployee) bool {
		return e.Room == room && e.Level == level && e.Seat == 0 && e.StaffRecord != nil && real(e.BotID)
	}); i >= 0 {
		lead = d.Roster()[i].BotID
	}
	w.Form.Aim(id, room, level, lead)
	w.fill()
}

// fill takes the verification command from the project's last mission that had one.
func (w *WorkCompose) fill() {
	if !w.To.Get().Order() || w.Form.Continuing() || w.Form.Check.Get() != "" {
		return
	}
	if checks := w.checks(); len(checks) > 0 {
		w.filled = checks[0]
		w.Form.Check.Set(w.filled)
	}
}

// unfill takes back a command the page filled in, which is no draft of the user's.
func (w *WorkCompose) Unfill() {
	if w.filled != "" && w.Form.Check.Get() == w.filled {
		w.Form.Check.Set("")
	}
	w.filled = ""
}

// moved follows the form to another department than the one asked, which then is who the work goes to.
func (w *WorkCompose) moved() {
	room, level := w.Form.Room().ID, w.Form.Floor.Get()
	if to := w.To.Get(); to.Staff != "" || to.Room != room || to.Level != level {
		w.To.Set(workRoom(room, level))
	}
	w.fill()
}

// planned goes on with an order saved for later, which the form has taken back.
func (w *WorkCompose) planned() {
	w.To.Set(workRoom(w.Form.Room().ID, w.Form.Floor.Get()))
	w.Options.Set(false)
}

// checks are the commands that verified the project's missions, the latest first (tracked).
func (w *WorkCompose) checks() []string {
	id := w.Form.Project.Get()
	if id == "" {
		return nil
	}
	list := slices.DeleteFunc(slices.Clone(w.Desk.Deps.Items()), func(it protocol.BotItem) bool {
		return it.Studio == nil || it.Studio.ProjectID != id || strings.TrimSpace(it.Studio.Check) == ""
	})
	slices.SortStableFunc(list, func(a, b protocol.BotItem) int { return b.CreatedAt.Compare(a.CreatedAt) })
	var out []string
	for _, it := range list {
		if c := strings.TrimSpace(it.Studio.Check); !slices.Contains(out, c) && len(out) < 5 {
			out = append(out, c)
		}
	}
	return out
}

// needsCheck reports whether the host refuses the order without a verification command (tracked).
func (w *WorkCompose) needsCheck() bool {
	room := w.Form.Room().ID
	return w.To.Get().Order() && w.Form.Project.Get() != "" && (room == "engineering" || room == "launch")
}

// sent remembers who the work went to, for the next time.
func (w *WorkCompose) sent(cx *core.Scope) {
	cx.PlayHaptic(core.HapticLight)
	key := w.To.GetUntracked().Key
	if key == "" || key == WorkAll {
		return
	}
	rest := slices.DeleteFunc(slices.Clone(w.Recents.GetUntracked()), func(k string) bool { return k == key })
	list := append([]string{key}, rest...)
	if err := w.Recents.Set(list[:min(len(list), workRecents)]); err != nil {
		w.App.NotifyError(err.Error())
	}
}

// ready reports whether the page can be sent (tracked).
func (w *WorkCompose) ready() bool {
	to, h := w.To.Get(), w.App.Home
	if to.Key == "" || !phone.Online(w.App) || strings.TrimSpace(w.Read(to)) == "" {
		return false
	}
	switch {
	case to.BotID != "":
		b := w.bot(to.BotID)
		return b.ID != "" && !b.Paused && w.BotsLead() && !h.Uploading() && (h.Project() != nil || h.DirectoryReady() && len(h.Attachments()) == 0)
	case !to.Order() && to.Key != WorkAll:
		return !w.BotsLead() && h.Project() != nil && !h.Uploading()
	case w.Desk.Deps.Game.Busy.Get() || !w.Desk.Deps.Game.Ready.Get():
		return false
	case to.Key == WorkAll:
		return true
	case w.cycling():
		return !w.Form.CannotCycle()
	}
	return !w.Form.CannotQueue()
}

func (w *WorkCompose) cycling() bool { return w.Form.CanCycle() && w.Form.Cycling.Get() }

// deliver sends the text with the word the keyboard still composes.
func (w *WorkCompose) deliver(cx *core.Scope) { w.whole.Take(w.Text, func() { w.send(cx) }) }

func (w *WorkCompose) send(cx *core.Scope) {
	if !core.Untracked(cx, w.ready) {
		return
	}
	app, to := w.App, w.To.GetUntracked()
	switch {
	case to.BotID != "" && core.Untracked(cx, app.Home.Project) == nil:
		text := core.Untracked(cx, app.Home.Draft)
		app.Home.SetDraft("")
		w.sent(cx)
		w.Close()
		app.Bots.ActiveTab.Set(state.BotTabMessages)
		app.Bots.SelectBot(to.BotID)
		app.Bots.ChatWithOptions(to.BotID, text, true)
	case to.Key == WorkAll:
		text := strings.TrimSpace(w.All.GetUntracked())
		w.Desk.BroadcastText.Set(text)
		w.All.Set("")
		w.Desk.SendBroadcast(false)
		w.sent(cx)
		w.Close()
	case to.Order():
		// The order's page opens once the host has it, which closes this one.
		w.sent(cx)
		cycle := core.Untracked(cx, w.cycling)
		cx.Untrack(func() { w.Form.Dispatch(false, cycle || w.Form.CannotDispatch(), cycle) })
	default:
		// The task's workspace opens over Home, and back from it returns to the tab the page was over.
		if !core.Untracked(cx, app.HomeShown) {
			app.ActiveNav.Set(state.NavHome)
		}
		if app.Home.DispatchBot(to.BotID) {
			w.sent(cx)
			w.Close()
		}
	}
}

func (w *WorkCompose) sameMeeting(generation uint64, text string) bool {
	return generation == w.generation && w.To.GetUntracked().Key == WorkAll && strings.TrimSpace(w.All.GetUntracked()) == text
}

// meet calls everyone into the meeting room, about the text when there is one.
func (w *WorkCompose) meet(cx *core.Scope) {
	generation := w.generation
	text, level := strings.TrimSpace(w.All.GetUntracked()), 0
	if !w.Desk.AllFloors.GetUntracked() {
		level = w.Desk.Deps.FloorIndex.GetUntracked()
	}
	cx.PlayHaptic(core.HapticLight)
	w.Desk.Dispatch(protocol.StudioOrder{Room: "meeting", Level: level, Brief: cmp.Or(text, locales.PhoneMeeting(cx))}, "broadcast", func() {
		if !cx.Disposed() && w.sameMeeting(generation, text) {
			w.All.Set("")
			w.Close()
		}
	})
}

func (w *WorkCompose) Page(cx *core.Scope) core.Node {
	colors := phone.ColorsOf(cx)
	title := func() string {
		if w.To.Get().Order() && w.Form.Continuing() {
			return locales.StudioContinue(cx)
		}
		return locales.PhoneNewConversation(cx)
	}
	header := core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinHeight: core.Pt(56), Padding: core.Symmetric(0, 4), FlexShrink: core.NoShrink}, Children: []core.Node{
		phone.IconButton{TestID: "compose-close", Icon: lucide.X, Size: 24, Tint: colors.Text, Label: func() string { return locales.ActionClose(cx) }, OnPress: w.Close},
		core.Text{Role: core.RoleHeader, ContentFunc: title, MaxLines: 1, Style: phone.TypeNavTitle.Merge(core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), TextAlign: core.TextAlignCenter}), StyleFunc: theme.Colored(colors.Text)},
		phone.IconButton{TestID: "compose-find", Icon: lucide.Search, Tint: colors.Text, Label: func() string { return locales.PhWorkFind(cx) }, OnPress: func() { w.Finding.Set(true) }},
	}}
	// On a phone on its side the keyboard leaves room for the header, the text and the page's foot. The rest comes back when the keyboard goes.
	env := cx.Env()
	tight := core.NewMemo(cx, func() bool {
		keyboard := env.KeyboardHeight()
		return keyboard > 0 && env.Window().Height-env.SafeArea().Top-keyboard < 280+40*core.Points(env.FontScale())
	}).Get
	roomy := func(kids ...core.Node) core.Node {
		return core.View{Style: core.Style{FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
			if tight() {
				return core.Style{Display: core.DisplayNone}
			}
			return core.Style{}
		}, Children: kids}
	}
	return core.View{TestID: "home-dispatch", OnFileDrop: w.App.Home.DropFiles, Style: phone.Fill.Merge(core.Style{Width: core.Pct(100), MaxWidth: core.Pt(phone.MaxWidth), AlignSelf: core.AlignCenter}), Children: []core.Node{
		core.Show{When: w.Finding.Get, Then: w.find, Else: func(*core.Scope) core.Node { return header }},
		// The text and its place stay while the search lies over them.
		core.View{Style: phone.Fill, StyleFunc: func() core.Style {
			if w.Finding.Get() {
				return core.Style{Display: core.DisplayNone}
			}
			return core.Style{}
		}, Children: []core.Node{
			roomy(phone.Strip{TestID: "compose-to", Small: true, Items: func() []phone.StripItem { return w.strip(cx) }, Selected: func(id string) bool { return w.To.Get().Key == id }, OnPress: func(id string) { w.pick(cx, id) }},
				phone.Hairline(cx, 0)),
			workText(cx, w),
			w.foot(cx, roomy(phoneAttachments(cx, w.App.Home, w.App.Chat), core.Show{When: func() bool { return w.To.Get().Provider != "" && w.App.Home.HasUnassigned() }, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{AlignItems: core.AlignStart, Padding: core.Edges{Left: 8}}, Children: []core.Node{phone.TextAction(cx, "home-carry", func() string { return locales.ComposerRestorePrompt(cx) }, w.App.Home.CarryUnassigned)}}
			}},
				core.Show{When: func() bool { return w.To.Get().Order() && w.Form.Blocked() != "" }, Then: func(cx *core.Scope) core.Node {
					return base.Button{TestID: "compose-blocked", LabelFunc: w.Form.Blocked, OnPress: func(core.PressEvent) { w.Options.Set(true) }, Style: core.Style{MinHeight: core.Pt(phone.Target), JustifyContent: core.JustifyCenter, Padding: core.Symmetric(0, phone.Inset), FlexShrink: core.NoShrink}, Children: []core.Node{phone.Label(w.Form.Blocked, phone.TypeBody, colors.Waiting, 2)}}
				}},
				w.chips(cx)),
				w.tools(cx, tight)),
		}},
	}}
}

// foot holds what stands under the text, and keeps the notices above it.
func (w *WorkCompose) foot(cx *core.Scope, kids ...core.Node) core.Node {
	covered, height := navigation.Of(w.App.Shell).ComposeFoot, core.NewSignal(cx, core.Points(0))
	cx.Effect(func() {
		if h := height.Get(); h > 0 {
			covered.Set(h + max(cx.Env().KeyboardHeight(), cx.Env().SafeArea().Bottom))
		}
	})
	cx.Cleanup(func() { covered.Set(0) })
	return core.View{Style: core.Style{FlexShrink: core.NoShrink}, OnLayout: func(b core.Bounds) { height.Set(b.Size.Height) }, Children: kids}
}

// pick chooses the recipient with key and goes on with the text.
func (w *WorkCompose) pick(cx *core.Scope, key string) {
	cx.Untrack(func() {
		all := w.everyone()
		if i := slices.IndexFunc(all, func(t WorkTo) bool { return t.Key == key }); i >= 0 && key != w.To.Get().Key {
			cx.PlayHaptic(core.HapticSelection)
			w.Choose(cx, all[i])
		}
	})
	w.Finding.Set(false)
	cx.Post(w.Text.Focus)
}

// chips are the choices most work needs, over the keyboard: where it happens and how it is verified.
func (w *WorkCompose) chips(cx *core.Scope) core.Node {
	colors := phone.ColorsOf(cx)
	chip := func(id string, label func() string, press func(), children ...core.Node) core.Node {
		return base.Button{TestID: id, LabelFunc: label, OnPress: func(core.PressEvent) { press() }, Style: core.Style{MinWidth: core.Pt(phone.Target), Height: core.Pt(phone.Target), JustifyContent: core.JustifyCenter}, StyleFunc: func() core.Style {
			return core.Style{Active: &core.Style{Opacity: core.Alpha(.7)}, FocusVisible: ui.FocusRing(-2)}
		}, Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 6, Height: core.Pt(36), Padding: core.Symmetric(0, 11)}.Merge(phone.Rounded(phone.RadiusBox)), StyleFunc: theme.Filled(colors.Surface2), Children: children},
		}}
	}
	small := phone.TypeBody.Merge(core.Style{FontSize: 14, LineHeight: 20, FontWeight: ui.Medium, MaxWidth: core.Pt(180)})
	missing := func() bool { return w.To.Get().BotID == "" && !w.To.Get().Order() && w.project() == "" }
	project := func() string {
		id := w.project()
		if name := phone.ProjectName(w.App, id); name != "" {
			return name
		}
		for _, p := range w.App.Projects.Get() {
			if p.ID == id && id != "" {
				return companydata.FolderName(p.Path)
			}
		}
		if w.To.Get().Order() {
			return locales.StudioPractice(cx)
		}
		return locales.PhWorkPickProject(cx)
	}
	branched := func() bool {
		p := w.App.Home.Project()
		return w.To.Get().Provider != "" && p != nil && p.IsGitRepo
	}
	unchecked := func() bool { return w.needsCheck() && strings.TrimSpace(w.Form.Check.Get()) == "" }
	unless := func(bad func() bool) func() core.Color {
		return func() core.Color {
			if bad() {
				return colors.Waiting()
			}
			return colors.Text()
		}
	}
	return core.Show{When: func() bool { return w.To.Get().Key != WorkAll }, Then: func(cx *core.Scope) core.Node {
		// The options stay at the end while the others scroll.
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Edges{Right: 12}, FlexShrink: core.NoShrink}, Children: []core.Node{core.Scroll{Behavior: phone.Typing, TestID: "compose-chips", Horizontal: true, HideIndicator: true, Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Edges{Left: phone.Inset, Right: 8}}, Children: []core.Node{
			chip("home-project", func() string { return locales.HomeProject(cx) + ", " + project() }, func() { w.Projects.Set(true) },
				core.Show{When: func() bool { return w.project() != "" }, Then: func(cx *core.Scope) core.Node { return workProjectTile(cx, w.project, project) }, Else: func(*core.Scope) core.Node { return theme.Icon(lucide.Folder, 17, unless(missing)) }},
				phone.Label(project, small, unless(missing), 1)),
			core.Show{When: branched, Then: func(cx *core.Scope) core.Node {
				text := func() string { return w.branch(cx) }
				return chip("home-branch", func() string { return locales.PhWorkBranch(cx) + ", " + text() }, func() { w.Branches.Set(true) }, theme.Icon(lucide.GitBranch, 16, colors.Text), phone.Label(text, small, colors.Text, 1))
			}},
			core.Show{When: func() bool {
				return w.To.Get().Provider != "" && w.App.Home.Project() != nil && len(w.App.Computers()) > 1
			}, Then: func(cx *core.Scope) core.Node {
				text := func() string { return workHost(cx, w.App) }
				return chip("compose-host", func() string { return locales.PhWorkHost(cx) + ", " + text() }, func() { w.Hosts.Set(true) }, theme.Icon(lucide.Server, 16, colors.Text), phone.Label(text, small, colors.Text, 1))
			}},
			core.Show{When: func() bool { return w.To.Get().Order() && w.Form.Project.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				icon := lucide.CircleCheck
				return core.Show{When: func() bool { return strings.TrimSpace(w.Form.Check.Get()) != "" }, Then: func(cx *core.Scope) core.Node {
					return chip("compose-check", func() string { return locales.StudioCheck(cx) + ", " + w.Form.Check.Get() }, func() { w.Checking.Set(true) }, theme.Icon(icon, 16, colors.Text), phone.Label(w.Form.Check.Get, phone.TypeMono.Merge(core.Style{FontSize: 13.5, MaxWidth: core.Pt(190)}), colors.Text, 1))
				}, Else: func(cx *core.Scope) core.Node {
					label := func() string { return locales.StudioCheck(cx) }
					return chip("compose-check", label, func() { w.Checking.Set(true) }, theme.Icon(icon, 16, unless(unchecked)), phone.Label(label, small, unless(unchecked), 1))
				}}
			}},
		}}}}, chip("compose-options", func() string { return locales.PhWorkOptions(cx) }, func() { w.Options.Set(true) }, theme.Icon(lucide.SlidersHorizontal, 17, colors.Text))}}
	}}
}

// workProjectTile is a project as a letter on its color.
func workProjectTile(cx *core.Scope, id, name func() string) core.Node {
	letter := phone.Label(func() string { return phone.Initial(name()) }, core.Style{FontSize: 11, LineHeight: 14, FontWeight: ui.Bold}, func() core.Color { return core.RGB(0xFFFFFF) }, 1)
	letter.NoFontScaling = true
	return core.View{Style: core.Style{Width: core.Pt(18), Height: core.Pt(18), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink}.Merge(phone.Rounded(5)), StyleFunc: func() core.Style {
		return core.Style{Background: theme.IdentityFill(theme.DeriveIdentityName(id()))}
	}, Children: []core.Node{letter}}
}

// branch is where a session's changes go: a branch of its own, named by what it starts from when that is no default, or the one that is checked out.
func (w *WorkCompose) branch(cx *core.Scope) string {
	h := w.App.Home
	p := h.Project()
	if p == nil {
		return ""
	}
	if h.Worktree.Get() || h.Count.Get() > 1 {
		if b := h.BaseBranch(); b != "" && b != p.DefaultBranch {
			return b
		}
		return locales.PhoneNewBranch(cx)
	}
	for _, c := range h.ProjectChoices("") {
		if c.Project.ID == p.ID && c.Branch != "" {
			return c.Branch
		}
	}
	return cmp.Or(p.DefaultBranch, locales.HomeBranchDefault(cx))
}

// tools are the page's foot: what goes in by other means than the keyboard, and what sends it.
func (w *WorkCompose) tools(cx *core.Scope, tight func() bool) core.Node {
	colors, h := phone.ColorsOf(cx), w.App.Home
	everyone := func() bool { return w.To.Get().Key == WorkAll }
	offline := func() bool { return !phone.Online(w.App) }
	idle := func() bool { return !w.ready() }
	name := func() string { return w.name(cx, w.To.Get()) }
	label := func() string {
		to := w.To.Get()
		switch {
		case offline():
			return locales.PhWorkOffline(cx)
		case everyone():
			return locales.PhWorkSendAll(cx)
		case !to.Order():
			return locales.PhWorkStart(cx)
		case w.cycling():
			return locales.StudioCycleStart(cx)
		case w.Form.Native.Get() || w.Form.Swarm():
			return locales.StudioSwarmRun(cx)
		case w.Form.Continuing() && w.Form.CannotDispatch() && !w.Form.CannotQueue():
			return locales.StudioAddQueue(cx)
		case to.Key == workAuto:
			return locales.StudioControlDispatch(cx)
		case to.Staff != "" && w.Desk.ByID()[to.Staff].BotID != w.Form.Lead.Get():
			// The host takes a lead and no other name, so somebody without a bot gets it through their department.
			return locales.PhWorkAssign(cx, w.Desk.Place(w.Form.Room().ID, w.Form.Floor.Get()))
		}
		return locales.PhWorkAssign(cx, name())
	}
	return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, MinHeight: core.Pt(58), Padding: core.Edges{Top: 4, Left: 6, Right: 10, Bottom: 8}, FlexShrink: core.NoShrink}, Children: []core.Node{
		core.Show{When: func() bool { return w.To.Get().Provider != "" }, Then: func(cx *core.Scope) core.Node {
			add := func() string { return locales.ComposerAttach(cx) }
			return phone.IconButton{TestID: "compose-attach", Icon: lucide.Plus, Size: 25, Tint: colors.Text, Label: add, Disabled: func() bool { return h.Project() == nil || offline() }, OnPress: func() {
				cx.PickFiles(core.PickFilesOptions{Multiple: true, Title: add()}, func(files []core.File, err error) {
					if err != nil {
						w.App.NotifyError(err.Error())
						return
					}
					h.AttachFiles(state.CardFilesOf(files))
				})
			}}
		}},
		workMic(cx, w),
		// An iPhone's keyboard has no key that puts it away, and what a tap beside the text would do that on is hidden with the rest.
		core.Show{When: tight, Then: func(cx *core.Scope) core.Node {
			return phone.IconButton{TestID: "compose-keyboard-hide", Icon: lucide.ChevronDown, Tint: colors.Text, Label: func() string { return locales.PhThreadKeyboard(cx) }, OnPress: cx.DismissKeyboard}
		}},
		core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}},
		core.Show{When: everyone, Then: func(cx *core.Scope) core.Node {
			return phone.Button{TestID: "compose-meet", Icon: lucide.Presentation, Text: func() string { return locales.PhWorkMeeting(cx) }, Disabled: func() bool {
				return offline() || w.Desk.Deps.Game.Busy.Get() || !w.Desk.Deps.Game.Ready.Get()
			}, OnPress: func() { w.whole.Take(w.Text, func() { w.meet(cx) }) }}
		}},
		core.View{Style: core.Style{MinWidth: core.Pt(112), MaxWidth: core.Pct(70), FlexShrink: core.Shrink(1), Margin: core.Edges{Left: 4}}, Children: []core.Node{
			phone.Button{TestID: "home-dispatch-send", Kind: phone.Primary, Text: label, Disabled: idle, Busy: func() bool { return w.To.Get().Provider == "" && w.Desk.Deps.Game.Busy.Get() }, OnPress: func() { w.deliver(cx) }},
		}},
	}}
}
