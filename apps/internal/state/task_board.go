package state

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// taskBoardAge is how old the board may become while it shows. A daemon tells of its own changes at once, and of those that another host's records bring when it reads them.
	taskBoardAge     = 30 * time.Second
	taskBoardTimeout = 20 * time.Second
	// taskBoardTyping is how long a filter stays as it is before the host is asked for its tasks.
	taskBoardTyping = 250 * time.Millisecond
	// taskBoardActor is who moved and accepted a task in the app, which knows no name of its user.
	taskBoardActor = "Kaji app"
)

// TaskBoardState is the task board as the active host keeps it, and the task that is open in its editor. The board is a view of the task ledger (protocol.TaskBoard); BoardsState has the boards of a project that start sessions.
type TaskBoardState struct {
	app *AppState
	// Board is the board as last read, and Loaded whether it was read from this host.
	Board   *core.Signal[protocol.TaskBoard]
	Loaded  *core.Signal[bool]
	Loading *core.Signal[bool]
	// Failed is why the board could not be read, "" when it was.
	Failed *core.Signal[string]
	// Column is the one column that a phone or a narrow window shows.
	Column *core.Signal[string]
	// Filters narrow the displayed board without altering what the host keeps.
	FilterPriority *core.Signal[string]
	FilterAssignee *core.Signal[string]
	FilterLabel    *core.Signal[string]
	FilterOverdue  *core.Signal[bool]
	// FilterSearch is what was typed into the search field, FilterHost the name of a host, FilterRepo a repository and FilterAttention why a task needs somebody.
	FilterSearch, FilterHost, FilterRepo, FilterAttention *core.Signal[string]
	Form                                                  *TaskForm
	// Selection is the tasks that were picked to be changed together.
	Selection *TaskSelection

	// OfferUndo has the editor offer to put a task back that it took off the board. The page that shows the editor sets it.
	OfferUndo bool

	// limits are the columns of which more than the usual number of tasks is read.
	limits *core.Signal[map[string]int]
	// wanted is what the filters and the limits ask for, and found the last answer to such a request. Board stays whole beside it.
	wanted *core.Memo[string]
	found  *core.Signal[taskFinding]
	// stopNarrow ends the wait before the board is read for a filter that is still being typed.
	stopNarrow func() bool
	// shown counts the pages that show the board.
	shown int

	seq   int
	again bool
	// changing counts the changes on their way: a board read before they arrived would take them back.
	changing int
	// sent is closed when the newest change has its answer.
	sent chan struct{}
}

// taskFinding is the part of the board that a request with filters or limits got.
type taskFinding struct {
	wanted string
	board  protocol.TaskBoard
}

// TaskForm is the editor of a task, new while ID is empty. Its fields stay as they are typed while the board changes under them.
type TaskForm struct {
	Open *core.Signal[bool]
	ID   *core.Signal[string]

	// Column is the starting column of a new task (backlog or todo).
	Column *core.Signal[string]

	Title, Body, Priority, Labels, Assignee, DueAt, Host, Provider *core.Signal[string]
	// Issues and PullRequests are addresses, separated by spaces or lines.
	Issues, PullRequests            *core.Signal[string]
	Blocked, FailureReason, Session *core.Signal[string]
	EvidenceText                    *core.Signal[string]
	EvidenceURL                     *core.Signal[string]
	RejectNote                      *core.Signal[string]

	Busy *core.Signal[bool]
	// Failed is why the last change was refused, and NeedsEvidence that it was for want of evidence.
	Failed        *core.Signal[string]
	NeedsEvidence *core.Signal[bool]

	// was is the task as the fields were filled from it.
	was protocol.TaskRecord
	// shown counts the openings, so that a late answer does not close the next one.
	shown int
}

func newTaskBoardState(cx *core.Scope, s *AppState) *TaskBoardState {
	text := func() *core.Signal[string] { return core.NewSignal(cx, "") }
	b := &TaskBoardState{
		app:            s,
		Board:          core.NewSignalFunc(cx, protocol.TaskBoard{}, nil),
		Loaded:         core.NewSignal(cx, false),
		Loading:        core.NewSignal(cx, false),
		Failed:         text(),
		Column:         core.NewSignal(cx, protocol.TaskColumnDoing),
		FilterPriority: text(),
		FilterAssignee: text(),
		FilterLabel:    text(),
		FilterOverdue:  core.NewSignal(cx, false),
		FilterSearch:   text(), FilterHost: text(), FilterRepo: text(), FilterAttention: text(),
		Selection: newTaskSelection(cx),
		limits:    core.NewSignalFunc(cx, map[string]int(nil), nil),
		found:     core.NewSignalFunc(cx, taskFinding{}, nil),
		Form: &TaskForm{
			Open: core.NewSignal(cx, false), ID: text(), Column: core.NewSignal(cx, protocol.TaskColumnBacklog),
			Title: text(), Body: text(), Priority: text(), Labels: text(), Assignee: text(), DueAt: text(),
			Host: text(), Provider: text(), Issues: text(), PullRequests: text(),
			Blocked: text(), FailureReason: text(), Session: text(),
			EvidenceText: text(), EvidenceURL: text(), RejectNote: text(),
			Busy: core.NewSignal(cx, false), Failed: text(), NeedsEvidence: core.NewSignal(cx, false),
		},
	}
	b.wanted = core.NewMemo(cx, func() string {
		req := b.request()
		if !req.Filters() && len(req.Hosts) == 0 && len(req.Limits) == 0 {
			return ""
		}
		key, _ := json.Marshal(req)
		return string(key)
	})
	cx.Effect(func() {
		if b.wanted.Get() != "" {
			cx.Untrack(b.narrow)
		}
	})
	first := true
	cx.Effect(func() {
		s.ActiveHostID.Get()
		if first {
			first = false
			return
		}
		cx.Untrack(b.forget)
	})
	return b
}

// forget drops the board of a host that is no longer the active one.
func (b *TaskBoardState) forget() {
	b.seq++
	b.again = false
	b.app.Scope.Batch(func() {
		b.Board.Set(protocol.TaskBoard{})
		b.Loaded.Set(false)
		b.Loading.Set(false)
		b.Failed.Set("")
		b.found.Set(taskFinding{})
		b.limits.Set(nil)
		b.FilterHost.Set("")
		b.FilterRepo.Set("")
		b.Select(false)
		b.Close()
	})
}

// Has reports whether the active host has a task board (tracked).
func (b *TaskBoardState) Has() bool { return b.app.ServerInfo.Get().Features.TaskBoard }

// Follow keeps the board current while cx shows it.
func (b *TaskBoardState) Follow(cx *core.Scope) {
	b.shown++
	cx.Cleanup(func() { b.shown-- })
	cx.Effect(func() {
		if b.app.Connected() && b.Has() {
			cx.Untrack(b.Refresh)
		}
	})
	var arm func()
	arm = func() {
		cx.AfterFunc(taskBoardAge, func() {
			if b.app.ConnStatus.GetUntracked() == "connected" && core.Untracked(cx, b.Has) {
				b.Refresh()
			}
			arm()
		})
	}
	arm()
}

// Refresh reads the board. One that is asked for while another is being read is read after it.
func (b *TaskBoardState) Refresh() {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	if b.Loading.GetUntracked() || b.changing > 0 {
		b.again = true
		return
	}
	b.again = false
	b.seq++
	seq := b.seq
	b.Loading.Set(true)
	var req protocol.TaskBoardRequest
	found := taskFinding{}
	b.app.Scope.Untrack(func() { req, found.wanted = b.request(), b.wanted.Get() })
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), taskBoardTimeout)
		defer cancel()
		board, err := cl.TaskBoard(ctx, protocol.TaskBoardRequest{})
		if err == nil && found.wanted != "" {
			found.board, err = cl.TaskBoard(ctx, req)
		}
		b.app.Scope.Post(func() {
			if b.seq == seq {
				b.took(board, found, err)
			}
		})
	}()
}

// narrow reads the board for the filters once they stay as they are for a moment. What is here already is filtered at once.
func (b *TaskBoardState) narrow() {
	if b.stopNarrow != nil {
		b.stopNarrow()
	}
	b.stopNarrow = b.app.Scope.AfterFunc(taskBoardTyping, func() {
		if b.Loaded.GetUntracked() {
			b.Refresh()
		}
	})
}

func (b *TaskBoardState) took(board protocol.TaskBoard, found taskFinding, err error) {
	b.app.Scope.Batch(func() {
		b.Loading.Set(false)
		if err != nil {
			b.Failed.Set(b.app.UserError(err))
			return
		}
		b.Failed.Set("")
		b.Loaded.Set(true)
		if b.changing == 0 {
			b.Board.Set(board)
			b.found.Set(found)
		} else {
			b.again = true
		}
	})
	if b.again && b.changing == 0 {
		b.Refresh()
	}
}

// changed reads the board again after the host told of a change, if anything shows it. A page that opens later reads it anyway.
func (b *TaskBoardState) changed() {
	if b.shown > 0 && b.Loaded.GetUntracked() {
		b.Refresh()
	}
}

// HasFilters reports whether any filter is active (tracked).
func (b *TaskBoardState) HasFilters() bool {
	req := b.request()
	return req.Filters() || len(req.Hosts) > 0
}

// ClearFilters resets all board filters.
func (b *TaskBoardState) ClearFilters() {
	b.app.Scope.Batch(func() {
		for _, f := range []*core.Signal[string]{b.FilterPriority, b.FilterAssignee, b.FilterLabel, b.FilterSearch, b.FilterHost, b.FilterRepo, b.FilterAttention} {
			f.Set("")
		}
		b.FilterOverdue.Set(false)
	})
}

// request is what the filters and the limits ask the host for (tracked).
func (b *TaskBoardState) request() protocol.TaskBoardRequest {
	req := protocol.TaskBoardRequest{
		Assignee: b.FilterAssignee.Get(),
		Overdue:  b.FilterOverdue.Get(),
		Search:   strings.TrimSpace(b.FilterSearch.Get()),
		Limits:   b.limits.Get(),
	}
	one := func(to *[]string, f *core.Signal[string]) {
		if v := f.Get(); v != "" {
			*to = []string{v}
		}
	}
	one(&req.Priorities, b.FilterPriority)
	one(&req.Labels, b.FilterLabel)
	one(&req.Hosts, b.FilterHost)
	one(&req.Repos, b.FilterRepo)
	one(&req.Attention, b.FilterAttention)
	return req
}

// shownColumn is a column as the filters leave it. Until the host has answered, it is made of the tasks that are here (tracked).
func (b *TaskBoardState) shownColumn(name string) protocol.TaskColumn {
	board := b.Board.Get()
	col := board.Column(name)
	wanted := b.wanted.Get()
	if wanted == "" {
		return col
	}
	if f := b.found.Get(); f.wanted == wanted {
		return f.board.Column(name)
	}
	req := b.request()
	if !req.Filters() && len(req.Hosts) == 0 {
		return col
	}
	now := time.Now()
	tasks := []protocol.TaskRecord{}
	for _, t := range col.Tasks {
		if req.MatchesCard(&t, now) && (len(req.Hosts) == 0 || slices.Contains(req.Hosts, t.HostName)) {
			tasks = append(tasks, t)
		}
	}
	return protocol.TaskColumn{Name: name, Total: len(tasks), Tasks: tasks}
}

// Tasks are those of a column from top to bottom (tracked).
func (b *TaskBoardState) Tasks(column string) []protocol.TaskRecord {
	return b.shownColumn(column).Tasks
}

// Count is how many tasks a column has, with those that are not shown (tracked).
func (b *TaskBoardState) Count(column string) int { return b.shownColumn(column).Total }

// More reads another MaxTaskColumn tasks of a column.
func (b *TaskBoardState) More(column string) {
	limits := maps.Clone(b.limits.GetUntracked())
	if limits == nil {
		limits = map[string]int{}
	}
	limits[column] = cmp.Or(limits[column], protocol.MaxTaskColumn) + protocol.MaxTaskColumn
	b.limits.Set(limits)
}

// Missing are the hosts whose tasks can be missing or out of date on the board (tracked).
func (b *TaskBoardState) Missing() []string {
	var out []string
	for _, h := range b.Board.Get().Hosts {
		if !h.Online || h.Error != "" {
			out = append(out, h.Name)
		}
	}
	return out
}

// Overdue counts the overdue tasks on the board (tracked).
func (b *TaskBoardState) Overdue() int {
	return b.Board.Get().Overdue
}

// options are the values that the tasks of the board have, sorted (tracked).
func (b *TaskBoardState) options(of func(protocol.TaskRecord) []string) []TaskOption {
	var out []TaskOption
	for _, c := range b.Board.Get().Columns {
		for _, t := range c.Tasks {
			for _, v := range of(t) {
				if v != "" && !slices.ContainsFunc(out, func(o TaskOption) bool { return strings.EqualFold(o.Value, v) }) {
					out = append(out, TaskOption{Value: v, Label: v})
				}
			}
		}
	}
	slices.SortFunc(out, func(a, b TaskOption) int { return strings.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label)) })
	return out
}

// AssigneeOptions lists all assignees currently present on the board (tracked).
func (b *TaskBoardState) AssigneeOptions() []TaskOption {
	return b.options(func(t protocol.TaskRecord) []string {
		if t.Card == nil {
			return nil
		}
		return []string{t.Card.Assignee}
	})
}

// LabelOptions lists all labels currently present on the board (tracked).
func (b *TaskBoardState) LabelOptions() []TaskOption {
	return b.options(func(t protocol.TaskRecord) []string {
		if t.Card == nil {
			return nil
		}
		return t.Card.Labels
	})
}

// RepoOptions lists the repositories that the tasks of the board link to (tracked).
func (b *TaskBoardState) RepoOptions() []TaskOption {
	return b.options(func(t protocol.TaskRecord) []string { return t.Repos() })
}

// TaskHostOptions lists the hosts that have tasks on the board, also those that are gone (tracked).
func (b *TaskBoardState) TaskHostOptions() []TaskOption {
	return b.options(func(t protocol.TaskRecord) []string { return []string{t.HostName} })
}

// HasPriorities reports whether any task of the board has a priority (tracked).
func (b *TaskBoardState) HasPriorities() bool {
	return len(b.options(func(t protocol.TaskRecord) []string {
		if t.Card == nil {
			return nil
		}
		return []string{t.Card.Priority}
	})) > 0
}

// Waiting counts the tasks that failed, are blocked or need an answer (tracked).
func (b *TaskBoardState) Waiting() int {
	n := 0
	for _, c := range b.Board.Get().Attention {
		n += c
	}
	return n
}

// ColumnWaits reports whether a task of the column needs somebody (tracked).
func (b *TaskBoardState) ColumnWaits(column string) bool {
	return slices.ContainsFunc(b.Tasks(column), func(t protocol.TaskRecord) bool { return t.Attention() != "" })
}

// Task is a task of the board by its ID (tracked).
func (b *TaskBoardState) Task(id string) (protocol.TaskRecord, bool) {
	for _, board := range []protocol.TaskBoard{b.Board.Get(), b.found.Get().board} {
		for _, c := range board.Columns {
			for _, t := range c.Tasks {
				if t.ID == id {
					return t, true
				}
			}
		}
	}
	return protocol.TaskRecord{}, false
}

// Current is the task that is open (tracked). One that left the board while it was open stays as it was.
func (b *TaskBoardState) Current() (protocol.TaskRecord, bool) {
	id := b.Form.ID.Get()
	if id == "" {
		return protocol.TaskRecord{}, false
	}
	if t, ok := b.Task(id); ok {
		return t, true
	}
	return b.Form.was, b.Form.was.ID == id
}

// TaskColumnLabel is the name of a column in the language of the app.
func TaskColumnLabel(cx *core.Scope, column string) string {
	switch column {
	case protocol.TaskColumnBacklog:
		return locales.TaskBoardBacklog(cx)
	case protocol.TaskColumnToDo:
		return locales.TaskBoardToDo(cx)
	case protocol.TaskColumnDoing:
		return locales.TaskBoardDoing(cx)
	case protocol.TaskColumnReview:
		return locales.TaskBoardInReview(cx)
	case protocol.TaskColumnDone:
		return locales.TaskBoardDone(cx)
	case protocol.TaskColumnNone:
		return locales.TaskBoardOffBoard(cx)
	}
	return column
}

// TaskPriorityLabel is the name of a priority in the language of the app, or "" when unset.
func TaskPriorityLabel(cx *core.Scope, priority string) string {
	switch priority {
	case protocol.TaskPriorityUrgent:
		return locales.TaskBoardPriorityUrgent(cx)
	case protocol.TaskPriorityHigh:
		return locales.TaskBoardPriorityHigh(cx)
	case protocol.TaskPriorityMedium:
		return locales.TaskBoardPriorityMedium(cx)
	case protocol.TaskPriorityLow:
		return locales.TaskBoardPriorityLow(cx)
	}
	return ""
}

// TaskPriorityOptions returns the priority choices including unset.
func TaskPriorityOptions(cx *core.Scope, none string) []TaskOption {
	out := make([]TaskOption, 0, len(protocol.TaskPriorities)+1)
	out = append(out, TaskOption{Value: "", Label: none})
	for _, p := range protocol.TaskPriorities {
		out = append(out, TaskOption{Value: p, Label: TaskPriorityLabel(cx, p)})
	}
	return out
}

// TaskNewColumnOptions returns the valid starting columns for a new task.
func TaskNewColumnOptions(cx *core.Scope) []TaskOption {
	return []TaskOption{
		{Value: protocol.TaskColumnBacklog, Label: TaskColumnLabel(cx, protocol.TaskColumnBacklog)},
		{Value: protocol.TaskColumnToDo, Label: TaskColumnLabel(cx, protocol.TaskColumnToDo)},
	}
}

// TaskDueLabel formats a task's due date in local time, noting when it is overdue.
func TaskDueLabel(cx *core.Scope, t protocol.TaskRecord) string {
	due := t.DueAt()
	if due == nil {
		return ""
	}
	local := due.Local()
	formatted := local.Format("2006-01-02 15:04")
	if local.Hour() == 23 && local.Minute() == 59 && local.Second() == 59 {
		formatted = local.Format("2006-01-02")
	}
	if t.IsOverdue(time.Now()) {
		return formatted + " · " + locales.TaskBoardOverdue(cx)
	}
	return formatted
}

// TaskMetaLine summarizes priority, assignee, due date, labels and valid evidence count on one compact line.
func TaskMetaLine(cx *core.Scope, t protocol.TaskRecord) string {
	if t.Card == nil {
		return ""
	}
	var parts []string
	if p := TaskPriorityLabel(cx, t.Card.Priority); p != "" {
		parts = append(parts, p)
	}
	if t.Card.Assignee != "" {
		parts = append(parts, "@"+t.Card.Assignee)
	}
	if due := TaskDueLabel(cx, t); due != "" {
		parts = append(parts, due)
	}
	for _, label := range t.Card.Labels {
		parts = append(parts, "#"+label)
	}
	if n := len(t.ValidEvidence()); n > 0 {
		parts = append(parts, locales.TaskBoardEvidenceCount(cx, n))
	}
	return strings.Join(parts, " · ")
}

// TaskAcceptanceLabel summarizes the latest acceptance check in plain words.
func TaskAcceptanceLabel(cx *core.Scope, t protocol.TaskRecord) string {
	a := t.Acceptance
	if a == nil {
		return ""
	}
	status := locales.TaskBoardAccepted(cx)
	if a.Status == protocol.TaskRejected {
		status = locales.TaskBoardRejected(cx)
	}
	text := status + " · " + a.By + " · " + a.At.Local().Format("2006-01-02 15:04")
	if a.Note != "" {
		text += ": " + a.Note
	}
	return text
}

// TaskEvidenceDetail formats an evidence item with author, time and staleness after rejection.
func TaskEvidenceDetail(cx *core.Scope, t protocol.TaskRecord, e protocol.TaskEvidence) string {
	main := TaskEvidenceText(e)
	meta := strings.TrimSpace(cmp.Or(e.By, ""))
	if !e.At.IsZero() {
		at := e.At.Local().Format("2006-01-02 15:04")
		if meta != "" {
			meta += ", " + at
		} else {
			meta = at
		}
	}
	if !t.EvidenceCounts(e) {
		stale := locales.TaskBoardStaleEvidence(cx)
		if meta != "" {
			meta = stale + " · " + meta
		} else {
			meta = stale
		}
	}
	if meta == "" {
		return main
	}
	return main + " (" + meta + ")"
}

func formatTaskDueInput(due *time.Time) string {
	if due == nil {
		return ""
	}
	local := due.Local()
	if local.Hour() == 23 && local.Minute() == 59 && local.Second() == 59 {
		return local.Format("2006-01-02")
	}
	return local.Format("2006-01-02 15:04")
}

func taskLabels(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		for _, part := range strings.Split(line, ",") {
			if part = strings.TrimSpace(part); part != "" {
				out = append(out, part)
			}
		}
	}
	return out
}

// TaskAttention is why a task needs somebody, or "".
func TaskAttention(t protocol.TaskRecord) string { return t.Attention() }

// TaskAttentionLabel says in plain words why a task needs somebody, with what stops it, or what its session left open; "" when there is nothing to say.
func TaskAttentionLabel(cx *core.Scope, t protocol.TaskRecord) string {
	label := ""
	switch t.Attention() {
	case protocol.TaskAttentionFailed:
		label = locales.TaskBoardFailed(cx)
	case protocol.TaskAttentionBlocked:
		label = locales.TaskBoardBlocked(cx)
	case protocol.TaskAttentionNeedsInput:
		label = locales.TaskBoardNeedsInput(cx)
	default:
		if open := t.LeftOpen(); open != "" {
			return locales.TaskBoardLeftOpen(cx) + ": " + open
		}
		return ""
	}
	if why := t.AttentionText(); why != "" {
		label += ": " + why
	}
	return label
}

// TaskStateLine is TaskAttentionLabel, and says of a task that was rejected and waits to be done again why it was.
func TaskStateLine(cx *core.Scope, t protocol.TaskRecord) string {
	note, rejected := t.Rejection()
	if !rejected {
		return TaskAttentionLabel(cx, t)
	}
	if note == "" {
		return locales.TaskBoardRejected(cx)
	}
	return locales.TaskBoardRejected(cx) + ": " + note
}

// TaskHostGone says that the session of a task cannot be opened because its computer is offline or left the fleet, and is empty while it can (tracked).
func (b *TaskBoardState) TaskHostGone(cx *core.Scope, t protocol.TaskRecord) string {
	if t.SessionID == "" || !t.HostOffline {
		return ""
	}
	name := cmp.Or(t.HostName, t.ServerID)
	if slices.ContainsFunc(b.Board.Get().Hosts, func(h protocol.TaskHost) bool { return h.ServerID == t.ServerID }) {
		return locales.WorkspaceMirrorPauseSourceOffline(cx, name)
	}
	return locales.TaskBoardHostGone(cx, name)
}

// TaskPullRequestLabel names a pull request of a task with its state and that of its checks, as far as they are known.
func TaskPullRequestLabel(cx *core.Scope, p protocol.TaskPullRequest) string {
	parts := []string{taskLinkName("PR", p.URL, p.Number)}
	switch p.State {
	case "open":
		parts = append(parts, locales.TaskBoardPullRequestOpen(cx))
		switch p.Checks {
		case "failed":
			parts = append(parts, locales.SessionPRChecksFailed(cx))
		case "pending":
			parts = append(parts, locales.PhThreadChecksRunning(cx))
		case "passed":
			parts = append(parts, locales.TaskBoardChecksPassed(cx))
		}
	case "merged":
		parts = append(parts, locales.PullsStateMerged(cx))
	case "closed":
		parts = append(parts, locales.PullsStateClosed(cx))
	}
	return strings.Join(parts, " · ")
}

// TaskPullRequestFailure is why the state of a pull request is not known, or from before.
func TaskPullRequestFailure(cx *core.Scope, p protocol.TaskPullRequest) string {
	link, _ := protocol.ParseChangeRequestURL(p.URL)
	def := protocol.LookupForgeDefinition(link.Forge)
	switch p.Failure {
	case "":
		return ""
	case protocol.ForgeFailureCLIMissing:
		return locales.SessionPRFailureCLIMissing(cx, def.CLI)
	case protocol.ForgeFailureNotAuthenticated:
		return locales.SessionPRFailureNotAuthenticated(cx, def.SignInCommand)
	case protocol.ForgeFailureNotFound:
		return locales.SessionPRFailureNotFound(cx)
	}
	return locales.SessionPRFailureError(cx)
}

// TaskTitle is what the board calls a task: its title, else the beginning of its prompt.
func TaskTitle(cx *core.Scope, t protocol.TaskRecord) string {
	return cmp.Or(t.Title, t.Prompt, locales.TaskBoardUntitled(cx))
}

// TaskHostName is where a task runs, or where it is meant to.
func TaskHostName(t protocol.TaskRecord) string {
	if t.SessionID == "" && t.Card != nil && t.Card.Host != "" {
		return t.Card.Host
	}
	if t.SessionID == "" {
		return ""
	}
	return t.HostName
}

// TaskPlace is the line under a task: its host, its provider and its links.
func TaskPlace(t protocol.TaskRecord) string {
	parts := []string{TaskHostName(t), t.Provider}
	for _, p := range t.PullRequests {
		parts = append(parts, taskLinkName("PR", p.URL, p.Number))
	}
	if t.Card != nil {
		for _, l := range t.Card.Issues {
			parts = append(parts, taskLinkName("Issue", l, 0))
		}
	}
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), " · ")
}

// TaskLinkLabel names a link of a task, such as "PR #12".
func TaskLinkLabel(kind, link string) string { return taskLinkName(kind, link, 0) }

func taskLinkName(kind, link string, number int) string {
	if number == 0 {
		number = protocol.TaskLinkNumber(link)
	}
	if number == 0 {
		return kind
	}
	return kind + " #" + strconv.Itoa(number)
}

// New opens the editor for a task that is not on the board yet.
func (b *TaskBoardState) New() { b.edit(protocol.TaskRecord{}) }

// Show opens the editor of a task.
func (b *TaskBoardState) Show(t protocol.TaskRecord) { b.edit(t) }

func (b *TaskBoardState) edit(t protocol.TaskRecord) {
	f := b.Form
	f.shown++
	f.was = t
	var card protocol.TaskCard
	if t.Card != nil {
		card = *t.Card
	}
	b.app.Scope.Batch(func() {
		f.ID.Set(t.ID)
		if t.ID == "" {
			f.Column.Set(protocol.TaskColumnBacklog)
		} else {
			f.Column.Set(card.Column)
		}
		f.Title.Set(t.Title)
		f.Body.Set(card.Body)
		f.Priority.Set(card.Priority)
		f.Labels.Set(strings.Join(card.Labels, ", "))
		f.Assignee.Set(card.Assignee)
		f.DueAt.Set(formatTaskDueInput(card.DueAt))
		f.Host.Set(card.Host)
		f.Provider.Set(t.Provider)
		f.Issues.Set(strings.Join(card.Issues, "\n"))
		f.PullRequests.Set("")
		f.Blocked.Set(card.Blocked)
		f.FailureReason.Set(card.FailureReason)
		f.Session.Set("")
		f.EvidenceText.Set("")
		f.EvidenceURL.Set("")
		f.RejectNote.Set("")
		f.Busy.Set(false)
		f.refuse("", false)
		f.Open.Set(true)
	})
}

// Close closes the editor.
func (b *TaskBoardState) Close() {
	b.Form.shown++
	b.app.Scope.Batch(func() {
		b.Form.Open.Set(false)
		b.Form.Busy.Set(false)
	})
}

func (f *TaskForm) refuse(why string, evidence bool) {
	f.Failed.Set(why)
	f.NeedsEvidence.Set(evidence)
}

// taskLinks are the addresses in a field, separated by spaces, lines or commas.
func taskLinks(text string) []string {
	list := strings.Fields(text)
	for i := range list {
		list[i] = strings.TrimRight(list[i], ",")
	}
	return slices.DeleteFunc(list, func(l string) bool { return l == "" })
}

// changes is what the fields say that the task does not, and whether that is anything.
func (f *TaskForm) changes() (req protocol.TaskUpdateRequest, any bool) {
	var card protocol.TaskCard
	if f.was.Card != nil {
		card = *f.was.Card
	}
	req.ID, req.By = f.was.ID, taskBoardActor
	set := func(to **string, was string, field *core.Signal[string]) {
		if now := strings.TrimSpace(field.GetUntracked()); now != was {
			*to, any = &now, true
		}
	}
	set(&req.Title, f.was.Title, f.Title)
	set(&req.Body, card.Body, f.Body)
	set(&req.Priority, card.Priority, f.Priority)
	set(&req.Assignee, card.Assignee, f.Assignee)
	set(&req.Blocked, card.Blocked, f.Blocked)
	set(&req.FailureReason, card.FailureReason, f.FailureReason)
	if f.was.SessionID == "" {
		set(&req.Host, card.Host, f.Host)
		set(&req.Provider, f.was.Provider, f.Provider)
	}
	if labels := taskLabels(f.Labels.GetUntracked()); !slices.Equal(labels, card.Labels) {
		if labels == nil {
			labels = []string{}
		}
		req.Labels, any = &labels, true
	}
	if dueRaw := strings.TrimSpace(f.DueAt.GetUntracked()); dueRaw != formatTaskDueInput(card.DueAt) {
		if dueRaw == "" {
			req.ClearDueAt, any = true, true
		} else if parsed, err := protocol.ParseTaskDueAt(dueRaw, time.Now(), time.Local); err == nil {
			req.DueAt, any = parsed, true
		}
	}
	if issues := taskLinks(f.Issues.GetUntracked()); !slices.Equal(issues, card.Issues) {
		if issues == nil {
			issues = []string{}
		}
		req.Issues, any = &issues, true
	}
	if prs := taskLinks(f.PullRequests.GetUntracked()); len(prs) > 0 {
		req.PullRequests, any = prs, true
	}
	if e := (protocol.TaskEvidence{Text: strings.TrimSpace(f.EvidenceText.GetUntracked()), URL: strings.TrimSpace(f.EvidenceURL.GetUntracked())}); e.Text != "" || e.URL != "" {
		req.Evidence, any = []protocol.TaskEvidence{e}, true
	}
	return req, any
}

func (f *TaskForm) parseDue() (*time.Time, error) {
	raw := strings.TrimSpace(f.DueAt.GetUntracked())
	if raw == "" {
		return nil, nil
	}
	return protocol.ParseTaskDueAt(raw, time.Now(), time.Local)
}

// wrote has the fields start from t, the task as the host keeps it since a change of which only the last part was refused. What adds to the task would be added again with the next try.
func (f *TaskForm) wrote(t protocol.TaskRecord) {
	f.was = t
	f.PullRequests.Set("")
	f.EvidenceText.Set("")
	f.EvidenceURL.Set("")
}

// Save writes what was typed, and closes the editor once the host has it.
func (b *TaskBoardState) Save() {
	f := b.Form
	dueAt, err := f.parseDue()
	if err != nil {
		f.refuse(locales.TaskBoardInvalidDue(b.app.Scope), false)
		return
	}
	if f.was.ID == "" {
		req := protocol.TaskCreateRequest{
			Title:         strings.TrimSpace(f.Title.GetUntracked()),
			Body:          f.Body.GetUntracked(),
			Column:        cmp.Or(f.Column.GetUntracked(), protocol.TaskColumnBacklog),
			Priority:      f.Priority.GetUntracked(),
			Labels:        taskLabels(f.Labels.GetUntracked()),
			Assignee:      strings.TrimSpace(f.Assignee.GetUntracked()),
			DueAt:         dueAt,
			FailureReason: strings.TrimSpace(f.FailureReason.GetUntracked()),
			Host:          f.Host.GetUntracked(),
			Provider:      f.Provider.GetUntracked(),
			Issues:        taskLinks(f.Issues.GetUntracked()),
			PullRequests:  taskLinks(f.PullRequests.GetUntracked()),
			By:            taskBoardActor,
		}
		if req.Title == "" {
			f.refuse(locales.TaskBoardNeedsTitle(b.app.Scope), false)
			return
		}
		b.send(func(ctx context.Context, cl *client.Client) (protocol.TaskRecord, error) {
			return cl.CreateTask(ctx, req)
		}, func(t protocol.TaskRecord) {
			if t.Card != nil {
				b.Column.Set(t.Card.Column)
			}
			b.Close()
		})
		return
	}
	req, edited := f.changes()
	session := strings.TrimSpace(f.Session.GetUntracked())
	if !edited && session == "" {
		b.Close()
		return
	}
	b.send(func(ctx context.Context, cl *client.Client) (t protocol.TaskRecord, err error) {
		if edited {
			if t, err = cl.UpdateTask(ctx, req); err != nil {
				return t, err
			}
		}
		if session != "" {
			linked, err := cl.LinkTask(ctx, protocol.TaskLinkRequest{ID: req.ID, SessionID: session, By: taskBoardActor})
			if err != nil {
				return t, err
			}
			t = linked
		}
		return t, nil
	}, func(protocol.TaskRecord) { b.Close() })
}

// MoveCurrent moves the open task with everything that was typed: to Done only with evidence.
func (b *TaskBoardState) MoveCurrent(column string) {
	f := b.Form
	if _, err := f.parseDue(); err != nil {
		f.refuse(locales.TaskBoardInvalidDue(b.app.Scope), false)
		return
	}
	req, _ := f.changes()
	req.Column = column
	now, ok := protocol.TaskRecord{}, false
	b.app.Scope.Untrack(func() { now, ok = b.Current() })
	if !ok || now.Card == nil || now.Card.Column == column {
		return
	}
	if column == protocol.TaskColumnDone && len(req.Evidence) == 0 && !now.HasEvidence() {
		f.refuse(locales.TaskBoardNeedsEvidence(b.app.Scope), true)
		return
	}
	session := strings.TrimSpace(f.Session.GetUntracked())
	b.send(func(ctx context.Context, cl *client.Client) (protocol.TaskRecord, error) {
		// A session that is refused leaves the task where it is, with all that was typed still in the fields.
		if session != "" {
			if _, err := cl.LinkTask(ctx, protocol.TaskLinkRequest{ID: req.ID, SessionID: session, By: taskBoardActor}); err != nil {
				return protocol.TaskRecord{}, err
			}
		}
		return cl.UpdateTask(ctx, req)
	}, func(protocol.TaskRecord) {
		switch {
		case column != protocol.TaskColumnNone:
			b.Column.Set(column)
		case b.OfferUndo:
			b.offerBack([]protocol.TaskRecord{now})
		}
		b.Close()
	})
}

// CanStart reports whether a new session can work on the task, which one that ended may have worked on before (tracked).
func (b *TaskBoardState) CanStart(t protocol.TaskRecord) bool {
	return t.ID != "" && t.CheckAgain() == nil && (!needsAgain(t) || b.app.ServerInfo.Get().Features.TaskAgain)
}

// needsAgain reports whether the task has to be taken from what worked on it first.
func needsAgain(t protocol.TaskRecord) bool {
	return t.SessionID != "" || t.Status == protocol.TaskArchived
}

// taskRejectedToast offers to start the task that was rejected last again.
const taskRejectedToast = "task-rejected"

// StartCurrent saves the open task and opens what starts a conversation with it.
func (b *TaskBoardState) StartCurrent() {
	f := b.Form
	if f.was.ID == "" {
		return
	}
	if _, err := f.parseDue(); err != nil {
		f.refuse(locales.TaskBoardInvalidDue(b.app.Scope), false)
		return
	}
	req, edited := f.changes()
	task := f.was
	b.app.Scope.Untrack(func() {
		if t, ok := b.Current(); ok {
			task = t
		}
	})
	b.send(func(ctx context.Context, cl *client.Client) (t protocol.TaskRecord, err error) {
		t = task
		if edited {
			if t, err = cl.UpdateTask(ctx, req); err != nil {
				return protocol.TaskRecord{}, err
			}
		}
		if needsAgain(t) {
			again, err := cl.StartTaskAgain(ctx, protocol.TaskAgainRequest{ID: t.ID, By: taskBoardActor})
			if err != nil {
				return t, err
			}
			t = again
		}
		return t, nil
	}, func(t protocol.TaskRecord) {
		b.Close()
		b.app.Toasts.Dismiss(taskRejectedToast)
		b.app.Home.StartTask(t)
	})
}

// startAgain is StartCurrent for a task that is not open.
func (b *TaskBoardState) startAgain(t protocol.TaskRecord) {
	b.Show(t)
	b.StartCurrent()
}

// RejectCurrent rejects the open task with the optional rejection note and sends it back to To Do.
func (b *TaskBoardState) RejectCurrent() {
	f := b.Form
	if f.was.ID == "" {
		return
	}
	if _, err := f.parseDue(); err != nil {
		f.refuse(locales.TaskBoardInvalidDue(b.app.Scope), false)
		return
	}
	req, edited := f.changes()
	note, session := strings.TrimSpace(f.RejectNote.GetUntracked()), strings.TrimSpace(f.Session.GetUntracked())
	b.send(func(ctx context.Context, cl *client.Client) (t protocol.TaskRecord, err error) {
		if session != "" {
			if t, err = cl.LinkTask(ctx, protocol.TaskLinkRequest{ID: req.ID, SessionID: session, By: taskBoardActor}); err != nil {
				return protocol.TaskRecord{}, err
			}
		}
		if edited {
			if t, err = cl.UpdateTask(ctx, req); err != nil {
				return t, err
			}
		}
		rejected, err := cl.AcceptTask(ctx, protocol.TaskAcceptRequest{
			ID:     req.ID,
			Status: protocol.TaskRejected,
			By:     taskBoardActor,
			Note:   note,
		})
		if err != nil {
			return t, err
		}
		return rejected, nil
	}, func(t protocol.TaskRecord) {
		b.Column.Set(protocol.TaskColumnToDo)
		b.Close()
		if b.OfferUndo && core.Untracked(b.app.Scope, func() bool { return b.CanStart(t) }) {
			b.app.Toasts.Show(ui.ToastContent{ID: taskRejectedToast, Title: locales.TaskBoardManyRejected(b.app.Scope, 1), Action: locales.BoardCardStartAgain(b.app.Scope), OnAction: func() { b.startAgain(t) }})
		}
	})
}

// send runs one change of the editor. A refusal stays beside the fields; with a task, call says that the host kept what came before the part it refused.
func (b *TaskBoardState) send(call func(context.Context, *client.Client) (protocol.TaskRecord, error), done func(protocol.TaskRecord)) {
	f := b.Form
	if f.Busy.GetUntracked() {
		return
	}
	cl := b.app.Client()
	if cl == nil {
		f.refuse(locales.DaemonNotConnected(b.app.Scope), false)
		return
	}
	f.Busy.Set(true)
	f.refuse("", false)
	shown := f.shown
	b.change(cl, call, func(t protocol.TaskRecord, err error) {
		if f.shown != shown {
			if err != nil {
				b.app.NotifyError(err.Error())
			}
			return
		}
		f.Busy.Set(false)
		if err != nil {
			if t.ID != "" {
				f.wrote(t)
			}
			b.refused(err)
			return
		}
		done(t)
	})
}

func (b *TaskBoardState) refused(err error) {
	if strings.Contains(err.Error(), protocol.ErrTaskEvidence.Error()) {
		b.Form.refuse(locales.TaskBoardNeedsEvidence(b.app.Scope), true)
		return
	}
	b.Form.refuse(b.app.UserError(err), false)
}

// change sends a change after the ones before it, so that the last of two quick moves is the one that stays, and reads the board after it.
func (b *TaskBoardState) change(cl *client.Client, call func(context.Context, *client.Client) (protocol.TaskRecord, error), done func(protocol.TaskRecord, error)) {
	b.changing++
	before, sent := b.sent, make(chan struct{})
	b.sent = sent
	go func() {
		if before != nil {
			<-before
		}
		ctx, cancel := context.WithTimeout(context.Background(), taskBoardTimeout)
		defer cancel()
		t, err := call(ctx, cl)
		close(sent)
		b.app.Scope.Post(func() {
			b.changing--
			b.app.Scope.Batch(func() { done(t, err) })
			b.Refresh()
		})
	}()
}

// Move puts a task into another column at once. One that nothing shows to be done opens instead of moving to Done, where its evidence goes.
func (b *TaskBoardState) Move(t protocol.TaskRecord, column string) {
	if t.Card == nil || t.Card.Column == column {
		return
	}
	if column == protocol.TaskColumnDone && !t.HasEvidence() {
		b.Show(t)
		b.Form.refuse(locales.TaskBoardNeedsEvidence(b.app.Scope), true)
		return
	}
	cl := b.app.Client()
	if cl == nil {
		b.app.NotifyError(locales.DaemonNotConnected(b.app.Scope))
		return
	}
	b.app.Scope.Batch(func() {
		b.Board.Set(movedTask(b.Board.GetUntracked(), t.ID, column))
		if f := b.found.GetUntracked(); f.wanted != "" {
			f.board = movedTask(f.board, t.ID, column)
			b.found.Set(f)
		}
	})
	b.change(cl, func(ctx context.Context, cl *client.Client) (protocol.TaskRecord, error) {
		return cl.UpdateTask(ctx, protocol.TaskUpdateRequest{ID: t.ID, Column: column, By: taskBoardActor})
	}, func(_ protocol.TaskRecord, err error) {
		if err != nil {
			b.app.NotifyError(err.Error())
		}
	})
}

// movedTask is the board with a task in another column, before those that are as urgent, until the host says where it is.
func movedTask(board protocol.TaskBoard, id, column string) protocol.TaskBoard {
	board.Columns = slices.Clone(board.Columns)
	var moved *protocol.TaskRecord
	for i := range board.Columns {
		c := &board.Columns[i]
		at := slices.IndexFunc(c.Tasks, func(t protocol.TaskRecord) bool { return t.ID == id })
		if at < 0 {
			continue
		}
		t := c.Tasks[at]
		card := *t.Card
		card.Column = column
		t.Card = &card
		moved = &t
		c.Tasks = slices.Delete(slices.Clone(c.Tasks), at, at+1)
		c.Total--
	}
	if moved == nil {
		return board
	}
	for i := range board.Columns {
		if c := &board.Columns[i]; c.Name == column {
			for _, t := range c.Tasks {
				moved.Card.Order = min(moved.Card.Order, t.Card.Order-1)
			}
			c.Tasks = append([]protocol.TaskRecord{*moved}, c.Tasks...)
			protocol.SortTasks(column, c.Tasks)
			c.Total++
		}
	}
	board.Attention = map[string]int{}
	board.Overdue = 0
	now := time.Now()
	for i := range board.Columns {
		for j := range board.Columns[i].Tasks {
			t := &board.Columns[i].Tasks[j]
			if a := t.Attention(); a != "" {
				board.Attention[a]++
			}
			if t.IsOverdue(now) {
				board.Overdue++
			}
		}
	}
	return board
}

// OpenSession opens the session that works on a task, on the host that has it.
func (b *TaskBoardState) OpenSession(t protocol.TaskRecord) {
	if t.SessionID == "" {
		return
	}
	b.Close()
	s := b.app
	if own := core.Untracked(s.Scope, func() string { return s.ServerInfo.Get().ServerID }); t.ServerID == "" || t.ServerID == own {
		s.showArchived(t.WorkspaceID, t.SessionID)
		return
	}
	for _, h := range core.Untracked(s.Scope, s.RemoteHosts) {
		if h.ServerID == t.ServerID {
			s.openOnRemoteHost(h.ID, t.WorkspaceID, func(ws string) { s.showArchived(ws, t.SessionID) })
			return
		}
	}
	s.NotifyInfo(locales.NotifyTargetNotFound(s.Scope, cmp.Or(t.HostName, t.ServerID)))
}

// TaskOption is a host or a provider that a task can be meant for.
type TaskOption = ui.Option[string]

// TaskOptions are the choices of a field, with none for no choice, and what the task already has when that is no longer among them.
func TaskOptions(none, chosen string, options []TaskOption) []TaskOption {
	out := append([]TaskOption{{Label: none}}, options...)
	if !slices.ContainsFunc(out, func(o TaskOption) bool { return o.Value == chosen }) {
		out = append(out, TaskOption{Value: chosen, Label: chosen})
	}
	return out
}

// HostOptions are the hosts a task can be meant for (tracked).
func (b *TaskBoardState) HostOptions() []TaskOption {
	var out []TaskOption
	for _, h := range b.Board.Get().Hosts {
		if h.Name != "" && !slices.ContainsFunc(out, func(o TaskOption) bool { return o.Value == h.Name }) {
			out = append(out, TaskOption{Value: h.Name, Label: h.Name})
		}
	}
	return out
}

// ProviderOptions are the providers that are on (tracked).
func (b *TaskBoardState) ProviderOptions() []TaskOption {
	var out []TaskOption
	for _, p := range b.app.Providers.Get() {
		if p.Enabled {
			out = append(out, TaskOption{Value: p.Provider, Label: cmp.Or(p.Label, p.Provider)})
		}
	}
	return out
}

// TaskEvidenceOf is what shows that the open task is done (tracked).
func TaskEvidenceOf(b *TaskBoardState) []protocol.TaskEvidence {
	if t, _ := b.Current(); t.Card != nil {
		return t.Card.Evidence
	}
	return nil
}

// TaskEvidenceText is a piece of evidence in words.
func TaskEvidenceText(e protocol.TaskEvidence) string {
	return strings.TrimSpace(e.Text + " " + e.URL)
}
