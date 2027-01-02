package protocol

import (
	"cmp"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Task board: the task ledger in five columns. Where a task stands, and what people wrote about it, is part of its record (TaskRecord.Card), so the board has no tasks of its own, survives what the ledger survives, and shows the whole fleet. The Kanban boards of a project (boards.go) are something else: they start sessions for their cards, whose tasks are on this board like all others.

const (
	// MsgTaskBoardReq reads the board, and has the caller told of later changes (MsgTasksChangedEvent).
	MsgTaskBoardReq  = "task.board.request"
	MsgTaskBoardResp = "task.board.response"
	// MsgTaskCreateReq puts a task on the board that no session works on yet.
	MsgTaskCreateReq  = "task.create.request"
	MsgTaskCreateResp = "task.create.response"
	// MsgTaskUpdateReq edits or moves a task.
	MsgTaskUpdateReq  = "task.update.request"
	MsgTaskUpdateResp = "task.update.response"
	// MsgTaskLinkReq has a session that exists work on a task of the board.
	MsgTaskLinkReq  = "task.link.request"
	MsgTaskLinkResp = "task.link.response"
	// MsgTaskAgainReq makes a task that ended ready for another session (TaskAgainRequest). The answer is the TaskRecord to start.
	MsgTaskAgainReq  = "task.again.request"
	MsgTaskAgainResp = "task.again.response"
)

// Columns of the board.
const (
	TaskColumnBacklog = "backlog" // noted, not decided yet
	TaskColumnToDo    = "todo"    // to be done next
	TaskColumnDoing   = "doing"   // a session works on it or waits for an answer
	TaskColumnReview  = "review"  // the work ended, failed, was merged or was rolled out, and nobody accepted it yet
	TaskColumnDone    = "done"    // accepted, with evidence
	// TaskColumnNone takes a task off the board. Its record stays in the ledger.
	TaskColumnNone = "none"
)

// TaskColumns lists the columns from left to right.
var TaskColumns = []string{TaskColumnBacklog, TaskColumnToDo, TaskColumnDoing, TaskColumnReview, TaskColumnDone}

// ParseTaskColumn reads a column as a person types it.
func ParseTaskColumn(s string) (string, error) {
	switch strings.NewReplacer(" ", "", "-", "", "_", "").Replace(strings.ToLower(s)) {
	case "backlog":
		return TaskColumnBacklog, nil
	case "todo":
		return TaskColumnToDo, nil
	case "doing", "inprogress":
		return TaskColumnDoing, nil
	case "review", "inreview":
		return TaskColumnReview, nil
	case "done":
		return TaskColumnDone, nil
	case "none":
		return TaskColumnNone, nil
	}
	return "", fmt.Errorf("unknown column %q (expected %s)", s, strings.Join(TaskColumns, ", "))
}

// Priorities of a task on the board, from most to least urgent.
const (
	TaskPriorityUrgent = "urgent"
	TaskPriorityHigh   = "high"
	TaskPriorityMedium = "medium"
	TaskPriorityLow    = "low"
)

// TaskPriorities lists the priorities from most to least urgent.
var TaskPriorities = []string{TaskPriorityUrgent, TaskPriorityHigh, TaskPriorityMedium, TaskPriorityLow}

// ParseTaskPriority reads a priority as a person types it; empty, none or "-" clears it.
func ParseTaskPriority(s string) (string, error) {
	switch strings.NewReplacer(" ", "", "-", "", "_", "").Replace(strings.ToLower(strings.TrimSpace(s))) {
	case "", "none":
		return "", nil
	case "urgent", "p0", "critical":
		return TaskPriorityUrgent, nil
	case "high", "p1":
		return TaskPriorityHigh, nil
	case "medium", "normal", "p2":
		return TaskPriorityMedium, nil
	case "low", "p3":
		return TaskPriorityLow, nil
	}
	return "", fmt.Errorf("unknown priority %q (expected %s, or none)", s, strings.Join(TaskPriorities, ", "))
}

// TaskPriorityName is the English name of a priority, or "" when unset.
func TaskPriorityName(priority string) string {
	switch priority {
	case TaskPriorityUrgent:
		return "Urgent"
	case TaskPriorityHigh:
		return "High"
	case TaskPriorityMedium:
		return "Medium"
	case TaskPriorityLow:
		return "Low"
	}
	return priority
}

// ParseTaskDueAt reads a due date or time: RFC 3339, "YYYY-MM-DD HH:MM", "YYYY-MM-DD" (end of day in loc), or a positive duration from now such as 2h or 3d. Empty returns nil.
func ParseTaskDueAt(raw string, now time.Time, loc *time.Location) (*time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if loc == nil {
		loc = time.UTC
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		u := t.UTC()
		return &u, nil
	}
	for _, layout := range []string{"2006-01-02 15:04", "2006-01-02T15:04"} {
		if t, err := time.ParseInLocation(layout, raw, loc); err == nil {
			u := t.UTC()
			return &u, nil
		}
	}
	if t, err := time.ParseInLocation(time.DateOnly, raw, loc); err == nil {
		u := time.Date(t.Year(), t.Month(), t.Day(), 23, 59, 59, 0, loc).UTC()
		return &u, nil
	}
	durRaw := strings.TrimPrefix(raw, "+")
	if d, err := ParseDuration(durRaw); err == nil {
		if d <= 0 {
			return nil, fmt.Errorf("due time %q must be in the future", raw)
		}
		u := now.Add(d).UTC().Truncate(time.Second)
		return &u, nil
	}
	return nil, fmt.Errorf("invalid due time %q (use YYYY-MM-DD, YYYY-MM-DD HH:MM, RFC 3339, or a duration like 24h or 3d)", raw)
}

// Reasons why a task on the board needs somebody (TaskRecord.Attention).
const (
	TaskAttentionFailed     = "failed"
	TaskAttentionBlocked    = "blocked"
	TaskAttentionNeedsInput = "needs-input"
)

// taskAttentions lists the reasons, the most pressing first.
var taskAttentions = []string{TaskAttentionFailed, TaskAttentionBlocked, TaskAttentionNeedsInput}

// ErrTaskEvidence refuses to call a task done that nothing shows to be.
var ErrTaskEvidence = errors.New("a task is done only with acceptance evidence: say what was checked and what it showed, or give the address of a screenshot or a report")

// TaskCard is what the board knows of a task besides its record. It is replaced, never changed in place.
type TaskCard struct {
	Column string `json:"column"`
	// Order sorts the tasks of a column that are equally urgent (SortTasks), the lowest first. A task that enters a column gets the lowest.
	Order float64 `json:"order"`
	// Title is what a person called the task; empty while the title of its session stands.
	Title string `json:"title,omitempty"`
	Body  string `json:"body,omitempty"`
	// Priority is urgent, high, medium, low or empty.
	Priority string `json:"priority,omitempty"`
	// Labels are short tags on the task.
	Labels []string `json:"labels,omitempty"`
	// Assignee is who owns the task.
	Assignee string `json:"assignee,omitempty"`
	// DueAt is when the task is due, in UTC.
	DueAt *time.Time `json:"dueAt,omitempty"`
	// Host is the computer the task is meant for, before a session says where it runs.
	Host string `json:"host,omitempty"`
	// Issues are the addresses of the issues it is about.
	Issues []string `json:"issues,omitempty"`
	// Blocked says what stops the task, as a person wrote it.
	Blocked string `json:"blocked,omitempty"`
	// FailureReason says why the task failed, as a person wrote it on the board.
	FailureReason string         `json:"failureReason,omitempty"`
	Evidence      []TaskEvidence `json:"evidence,omitempty"`
	// RejectedAt is when the task was last rejected, kept from an acceptance that ended when the card was taken out of Done. Evidence from before it does not count.
	RejectedAt time.Time `json:"rejectedAt,omitzero"`
	MovedAt    time.Time `json:"movedAt"`
	// EditedAt is when somebody last wrote or moved it; nil for a task that is here only because a session works on it.
	EditedAt *time.Time `json:"editedAt,omitempty"`
}

// TaskEvidence is something that shows that a task does what was asked.
type TaskEvidence struct {
	Text string    `json:"text,omitempty"`
	URL  string    `json:"url,omitempty"`
	By   string    `json:"by,omitempty"`
	At   time.Time `json:"at"`
}

// taskColumnOf is the column a task enters the board in when only its status is known.
func taskColumnOf(status string) string {
	switch status {
	case TaskPlanned:
		return TaskColumnBacklog
	case TaskQueued:
		return TaskColumnToDo
	case TaskDone, TaskFailed, TaskArchived:
		return TaskColumnReview
	}
	return TaskColumnDoing
}

// PutOnBoard gives a record that has no card one, in the column of its status.
func (r *TaskRecord) PutOnBoard(at time.Time) {
	if r.Card == nil {
		r.Card = &TaskCard{Column: taskColumnOf(r.Status), Order: taskOrderTop(at), MovedAt: at}
	}
}

// taskOrderTop sorts a task that enters a column at the time above those that are there.
func taskOrderTop(at time.Time) float64 { return -float64(at.UnixMilli()) }

// moveCard puts the card into another column.
func (r *TaskRecord) moveCard(column string, at time.Time) {
	if r.Card == nil || r.Card.Column == column {
		return
	}
	c := *r.Card
	c.Column, c.Order, c.MovedAt = column, taskOrderTop(at), at
	r.Card = &c
}

// followStatus moves the card after a change of the status. Nothing but an acceptance makes a task done, and nothing but a person takes it out of there.
func (r *TaskRecord) followStatus(at time.Time) {
	if r.Card == nil || r.Card.Column == TaskColumnDone || r.Card.Column == TaskColumnNone {
		return
	}
	switch r.Status {
	case TaskQueued:
		if r.Card.Column == TaskColumnBacklog {
			r.moveCard(TaskColumnToDo, at)
		}
	case TaskRunning, TaskNeedsInput:
		r.moveCard(TaskColumnDoing, at)
	case TaskDone:
		r.moveCard(TaskColumnReview, at)
	case TaskFailed:
		// A task that failed before it had a session is still to be done.
		if r.SessionID != "" || r.Card.Column == TaskColumnDoing {
			r.moveCard(TaskColumnReview, at)
		}
	case TaskArchived:
		// What ended before stands where that or somebody put it: a rejected task stays in To Do.
		if r.Card.Column == TaskColumnDoing {
			r.moveCard(TaskColumnReview, at)
		}
	}
}

// LeaveDoing moves a task into review that ended while an older version kept it in Doing, and reports whether it did. One that somebody put there after it ended stays.
func (r *TaskRecord) LeaveDoing(at time.Time) bool {
	if r.Card == nil || r.Card.Column != TaskColumnDoing || !TaskStatusEnded(r.Status) || r.FinishedAt == nil || r.Card.MovedAt.After(*r.FinishedAt) {
		return false
	}
	r.moveCard(TaskColumnReview, at)
	return true
}

// FollowBoard puts the card where the record says that the task is now, after a change that did not move it.
func (r *TaskRecord) FollowBoard(at time.Time) {
	r.followStatus(at)
	r.FollowMerge(at)
	r.FollowAcceptance(at)
}

// FollowMerge moves a task whose pull requests were merged into review: it is not accepted yet. One that a session still works on stays until that ends. A rejected one was reviewed with them, and is to be done again. Where somebody put a task after it ended, it stays.
func (r *TaskRecord) FollowMerge(at time.Time) {
	switch r.Status {
	case TaskQueued, TaskRunning, TaskNeedsInput:
		return
	}
	if r.Card == nil || !r.Merged() || r.Card.Column == TaskColumnDone || r.Card.Column == TaskColumnNone || r.Acceptance != nil && r.Acceptance.Status == TaskRejected {
		return
	}
	if e := r.Card.EditedAt; e != nil && r.FinishedAt != nil && e.After(*r.FinishedAt) {
		return
	}
	r.moveCard(TaskColumnReview, at)
}

// LeaveBoard takes the card of a task that somebody puts away off the board. What is done stays in Done.
func (r *TaskRecord) LeaveBoard(at time.Time) {
	if r.Card != nil && r.Card.Column != TaskColumnDone {
		r.moveCard(TaskColumnNone, at)
	}
}

// Merged reports whether the pull requests of the task prove that its work is done.
func (r *TaskRecord) Merged() bool {
	merged := false
	for _, p := range r.PullRequests {
		if p.State != "merged" && p.State != "closed" {
			return false
		}
		merged = merged || p.State == "merged"
	}
	return merged
}

// EditedAt is when somebody last wrote on the task, moved it or checked it; zero if nobody did.
func (r *TaskRecord) EditedAt() time.Time {
	var at time.Time
	if r.Card != nil && r.Card.EditedAt != nil {
		at = *r.Card.EditedAt
	}
	if r.Acceptance != nil && r.Acceptance.At.After(at) {
		at = r.Acceptance.At
	}
	return at
}

// dispatched reports whether the task was given out as work, and is not a conversation that somebody began in an app.
func (r *TaskRecord) dispatched() bool {
	switch r.DispatchedBy.Kind {
	case TaskBySession, TaskByBoard, string(ProvenanceCLI), string(ProvenanceMCPSession):
		return true
	}
	return false
}

// LeftOpen is what stopped the task when its session ended, or "". Nobody can answer the session any more, so it does not count as blocked.
func (r *TaskRecord) LeftOpen() string {
	if !TaskStatusEnded(r.Status) || r.Card != nil && r.Card.Column == TaskColumnDone {
		return ""
	}
	return r.Blocked
}

// OnBoard reports whether the board shows the task. One whose session was archived stays when somebody wrote it, checked it, registered it or opened a pull request for it, and when it is work that failed or was stopped by something; a conversation that is put away leaves with its session.
func (r *TaskRecord) OnBoard() bool {
	c := r.Card
	if c == nil || c.Column == TaskColumnNone || r.MergedInto != "" {
		return false
	}
	if r.Status != TaskArchived || c.Column == TaskColumnDone {
		return true
	}
	if r.SessionID != "" && (!r.EditedAt().IsZero() || r.Key != "" || len(r.PullRequests) > 0) {
		return true
	}
	return r.dispatched() && (r.Outcome == TaskFailed && !r.Merged() || r.Blocked != "")
}

// FailureText is why the task failed: what somebody wrote on the board, else what its session reported.
func (r *TaskRecord) FailureText() string {
	if r.Card != nil && r.Card.FailureReason != "" {
		return r.Card.FailureReason
	}
	return r.Failure
}

// DueAt is when the task is due, or nil without one.
func (r *TaskRecord) DueAt() *time.Time {
	if r.Card == nil {
		return nil
	}
	return r.Card.DueAt
}

// IsOverdue reports whether the task has passed its due date without being done or off the board.
func (r *TaskRecord) IsOverdue(now time.Time) bool {
	if r.Card == nil || r.Card.DueAt == nil || r.Card.Column == TaskColumnDone || r.Card.Column == TaskColumnNone {
		return false
	}
	return now.After(*r.Card.DueAt)
}

// Attention says why the task needs somebody, or "" when it does not. One that was accepted does again when its session went on since and failed or waits. A failure whose work was merged needs nobody once its session cannot go on.
func (r *TaskRecord) Attention() string {
	switch {
	case r.Card != nil && r.Card.Column == TaskColumnDone:
		switch a := r.Acceptance; {
		case a == nil:
		case r.Status == TaskFailed && r.FinishedAt != nil && r.FinishedAt.After(a.At):
			return TaskAttentionFailed
		case r.Status == TaskNeedsInput && r.StatusAt.After(a.At):
			return TaskAttentionNeedsInput
		}
		return ""
	case r.Status == TaskFailed && !(r.HostOffline && r.Merged()), r.Status == TaskArchived && r.Outcome == TaskFailed && !r.Merged(), r.Card != nil && r.Card.FailureReason != "":
		return TaskAttentionFailed
	case r.Card != nil && r.Card.Blocked != "", r.Blocked != "" && !TaskStatusEnded(r.Status):
		return TaskAttentionBlocked
	case r.Status == TaskNeedsInput:
		return TaskAttentionNeedsInput
	}
	return ""
}

// AttentionText says in one line what stops the task.
func (r *TaskRecord) AttentionText() string {
	switch r.Attention() {
	case TaskAttentionFailed:
		return r.FailureText()
	case TaskAttentionBlocked:
		if r.Card != nil && r.Card.Blocked != "" {
			return r.Card.Blocked
		}
		return r.Blocked
	case TaskAttentionNeedsInput:
		if len(r.Needs) > 0 {
			return r.Needs[0].Text
		}
		return r.Blocked
	}
	return ""
}

// Rejection reports whether the task was rejected and nothing works on it since, and why it was. A reason that somebody wrote for it to wait comes first.
func (r *TaskRecord) Rejection() (note string, rejected bool) {
	a := r.Acceptance
	if a == nil || a.Status != TaskRejected || r.Status != TaskPlanned && !TaskStatusEnded(r.Status) || r.Card != nil && r.Card.Blocked != "" {
		return "", false
	}
	return a.Note, true
}

// Question is the oldest question or plan that the session waits to have answered, in one line; empty when it asks nothing.
func (r *TaskRecord) Question() string {
	if r.Status != TaskNeedsInput {
		return ""
	}
	for _, n := range r.Needs {
		if n.Kind != TaskNeedPermission {
			return n.Text
		}
	}
	return ""
}

// HasEvidence reports whether something shows that the task is done. What was brought before the task was last rejected does not count any more.
func (r *TaskRecord) HasEvidence() bool {
	return r.Card != nil && slices.ContainsFunc(r.Card.Evidence, r.EvidenceCounts)
}

// EvidenceCounts reports whether e still counts toward acceptance (was not brought before the last rejection).
func (r *TaskRecord) EvidenceCounts(e TaskEvidence) bool {
	rejected := r.lastRejected()
	return rejected.IsZero() || e.At.After(rejected)
}

// AwaitsAcceptance reports whether the task was done and is not accepted: it is In Review, or was rejected and is to be repaired.
func (r *TaskRecord) AwaitsAcceptance() bool {
	return r.OnBoard() && (r.Card.Column == TaskColumnReview || r.Card.Column != TaskColumnDone && r.Acceptance != nil && r.Acceptance.Status == TaskRejected)
}

// lastRejected is when the task was last rejected, also if it was accepted or taken out of Done since; zero if it never was.
func (r *TaskRecord) lastRejected() time.Time {
	var at time.Time
	if r.Card != nil {
		at = r.Card.RejectedAt
	}
	if a := r.Acceptance; a != nil {
		rejected := a.RejectedAt
		if a.Status == TaskRejected {
			rejected = a.At
		}
		if rejected.After(at) {
			at = rejected
		}
	}
	return at
}

// SetAcceptance records the outcome of a check. An acceptance remembers the rejection it takes the place of, so that the evidence from before it does not count again.
func (r *TaskRecord) SetAcceptance(a TaskAcceptance) {
	if a.Status == TaskAccepted {
		a.RejectedAt = r.lastRejected()
	}
	r.Acceptance = &a
}

// ValidEvidence returns the acceptance evidence that counts since the last rejection.
func (r *TaskRecord) ValidEvidence() []TaskEvidence {
	if r.Card == nil || len(r.Card.Evidence) == 0 {
		return nil
	}
	var out []TaskEvidence
	for _, e := range r.Card.Evidence {
		if r.EvidenceCounts(e) {
			out = append(out, e)
		}
	}
	return out
}

// FollowAcceptance moves the card after an acceptance check: to Done with evidence, and back to To Do when the task was rejected.
func (r *TaskRecord) FollowAcceptance(at time.Time) {
	switch {
	case r.Card == nil || r.Acceptance == nil:
	case r.Acceptance.Status == TaskRejected:
		if r.Card.Column == TaskColumnReview || r.Card.Column == TaskColumnDone {
			r.moveCard(TaskColumnToDo, at)
		}
	case r.HasEvidence():
		r.moveCard(TaskColumnDone, at)
	}
}

const (
	maxTaskTitle    = 200
	maxTaskBody     = 20000
	maxTaskLinks    = 20
	maxTaskLabels   = 20
	maxTaskLabel    = 50
	maxTaskEvidence = 50
)

// NormalizeTaskLabels trims, deduplicates (case-insensitively) and bounds a list of labels.
func NormalizeTaskLabels(labels []string) ([]string, error) {
	out := []string{} // not nil, as in taskLinks
	var seen []string
	for _, raw := range labels {
		label := clipLine(raw, maxTaskLabel+1)
		if label == "" {
			continue
		}
		if utf8.RuneCountInString(label) > maxTaskLabel {
			return nil, fmt.Errorf("a task label has at most %d characters", maxTaskLabel)
		}
		low := strings.ToLower(label)
		if slices.Contains(seen, low) {
			continue
		}
		seen = append(seen, low)
		out = append(out, label)
	}
	if len(out) > maxTaskLabels {
		return nil, fmt.Errorf("a task has at most %d labels", maxTaskLabels)
	}
	return out, nil
}

// TaskCreateRequest puts a task on the board. A key that a task has already returns that one, so a create can be sent again.
type TaskCreateRequest struct {
	Title string `json:"title"`
	Body  string `json:"body,omitempty"`
	// Column is TaskColumnBacklog or TaskColumnToDo; empty is the backlog. The others say that work was done, which only a session or a move can.
	Column   string     `json:"column,omitempty"`
	Key      string     `json:"key,omitempty"`
	Priority string     `json:"priority,omitempty"`
	Labels   []string   `json:"labels,omitempty"`
	Assignee string     `json:"assignee,omitempty"`
	DueAt    *time.Time `json:"dueAt,omitempty"`
	// Provider, Model and Host are what the task is meant for.
	Provider      string   `json:"provider,omitempty"`
	Model         string   `json:"model,omitempty"`
	Host          string   `json:"host,omitempty"`
	FailureReason string   `json:"failureReason,omitempty"`
	Issues        []string `json:"issues,omitempty"`
	PullRequests  []string `json:"pullRequests,omitempty"`
	By            string   `json:"by,omitempty"`
}

// Normalize trims the request and rejects one that is not a task.
func (r *TaskCreateRequest) Normalize() (err error) {
	r.Title, r.Body = clipLine(r.Title, maxTaskTitle), strings.TrimSpace(r.Body)
	r.Provider, r.Model, r.Host, r.By = strings.TrimSpace(r.Provider), strings.TrimSpace(r.Model), strings.TrimSpace(r.Host), clipLine(r.By, maxTaskTitle)
	r.Assignee, r.FailureReason = clipLine(r.Assignee, maxTaskTitle), clipLine(r.FailureReason, maxTaskNote)
	if r.Title == "" {
		return errors.New("a task needs a title")
	}
	if err := checkTaskBody(r.Body); err != nil {
		return err
	}
	if r.Column, err = ParseTaskColumn(cmp.Or(r.Column, TaskColumnBacklog)); err != nil {
		return err
	}
	if r.Column != TaskColumnBacklog && r.Column != TaskColumnToDo {
		return fmt.Errorf("a new task starts in %s or %s", TaskColumnBacklog, TaskColumnToDo)
	}
	if r.Priority, err = ParseTaskPriority(r.Priority); err != nil {
		return err
	}
	if r.Labels, err = NormalizeTaskLabels(r.Labels); err != nil {
		return err
	}
	if r.DueAt != nil {
		if r.DueAt.IsZero() {
			r.DueAt = nil
		} else {
			u := r.DueAt.UTC()
			r.DueAt = &u
		}
	}
	if r.Key != "" {
		if r.Key, err = NormalizeControlTaskKey(r.Key); err != nil {
			return err
		}
	}
	if r.Issues, err = taskLinks(r.Issues); err != nil {
		return err
	}
	r.PullRequests, err = taskLinks(r.PullRequests)
	return err
}

// TaskUpdateRequest edits or moves a task; what is nil or empty stays.
type TaskUpdateRequest struct {
	ID string `json:"id"`
	// ServerID is set between daemons, as TaskAcceptRequest's.
	ServerID string  `json:"serverId,omitempty"`
	By       string  `json:"by,omitempty"`
	Title    *string `json:"title,omitempty"`
	Body     *string `json:"body,omitempty"`
	// Priority sets urgent, high, medium, low, or "" to clear.
	Priority *string `json:"priority,omitempty"`
	// Labels replaces the task labels; an empty slice clears them.
	Labels *[]string `json:"labels,omitempty"`
	// Assignee sets who owns the task; "" clears it.
	Assignee *string `json:"assignee,omitempty"`
	// DueAt sets the due date in UTC; a zero time or ClearDueAt clears it.
	DueAt      *time.Time `json:"dueAt,omitempty"`
	ClearDueAt bool       `json:"clearDueAt,omitempty"`
	// Column moves the task, to TaskColumnDone only with evidence, in Evidence or given before. It records that By accepted the task.
	Column string `json:"column,omitempty"`
	// Order is the place in the column; without one a moved task comes first.
	Order *float64 `json:"order,omitempty"`
	// Provider, Model and Host can be set until a session works on the task.
	Provider *string `json:"provider,omitempty"`
	Model    *string `json:"model,omitempty"`
	Host     *string `json:"host,omitempty"`
	// Blocked says what stops the task; an empty text ends that, also for what its session reported.
	Blocked *string `json:"blocked,omitempty"`
	// FailureReason says why the task failed on the board; an empty text clears it.
	FailureReason *string `json:"failureReason,omitempty"`
	// Issues replaces the linked issues.
	Issues *[]string `json:"issues,omitempty"`
	// PullRequests are added to those that the session opened.
	PullRequests []string       `json:"pullRequests,omitempty"`
	Evidence     []TaskEvidence `json:"evidence,omitempty"`
}

// Normalize trims the request and rejects what a task cannot have.
func (r *TaskUpdateRequest) Normalize() (err error) {
	if r.ID, r.By = strings.TrimSpace(r.ID), clipLine(r.By, maxTaskTitle); r.ID == "" {
		return errors.New("a task ID is required")
	}
	line := func(p **string, limit int) {
		if *p != nil {
			*p = new(clipLine(**p, limit))
		}
	}
	line(&r.Title, maxTaskTitle)
	line(&r.Assignee, maxTaskTitle)
	line(&r.Provider, maxTaskTitle)
	line(&r.Model, maxTaskTitle)
	line(&r.Host, maxTaskTitle)
	line(&r.Blocked, maxTaskNote)
	line(&r.FailureReason, maxTaskNote)
	if r.Title != nil && *r.Title == "" {
		return errors.New("a task needs a title")
	}
	if r.Priority != nil {
		p, err := ParseTaskPriority(*r.Priority)
		if err != nil {
			return err
		}
		r.Priority = &p
	}
	if r.Labels != nil {
		labels, err := NormalizeTaskLabels(*r.Labels)
		if err != nil {
			return err
		}
		r.Labels = &labels
	}
	if r.DueAt != nil {
		if r.DueAt.IsZero() {
			r.DueAt, r.ClearDueAt = nil, true
		} else {
			u := r.DueAt.UTC()
			r.DueAt = &u
		}
	}
	if r.Body != nil {
		r.Body = new(strings.TrimSpace(*r.Body))
		if err := checkTaskBody(*r.Body); err != nil {
			return err
		}
	}
	if r.Column != "" {
		if r.Column, err = ParseTaskColumn(r.Column); err != nil {
			return err
		}
	}
	if r.Issues != nil {
		links, err := taskLinks(*r.Issues)
		if err != nil {
			return err
		}
		r.Issues = &links
	}
	if r.PullRequests, err = taskLinks(r.PullRequests); err != nil {
		return err
	}
	r.Evidence, err = normalizeEvidence(r.Evidence)
	return err
}

func normalizeEvidence(list []TaskEvidence) ([]TaskEvidence, error) {
	out := slices.Clone(list)
	for i := range out {
		e := &out[i]
		e.Text, e.URL = clipLine(e.Text, maxTaskNote), strings.TrimSpace(e.URL)
		if e.URL == "" && e.Text == "" {
			return nil, ErrTaskEvidence
		}
		if e.URL != "" {
			if err := checkTaskLink(e.URL); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// TaskBody is the beginning of text that fits into the description of a task.
func TaskBody(text string) string {
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) <= maxTaskBody {
		return text
	}
	return string([]rune(text)[:maxTaskBody])
}

func checkTaskBody(body string) error {
	if utf8.RuneCountInString(body) > maxTaskBody {
		return fmt.Errorf("the description of a task has at most %d characters", maxTaskBody)
	}
	return nil
}

func checkTaskLink(link string) error {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" {
		return fmt.Errorf("%q is not a web address", link)
	}
	return nil
}

func taskLinks(links []string) ([]string, error) {
	out := []string{} // not nil: in a TaskUpdateRequest that goes on to another daemon, null would leave the links as they are
	for _, l := range links {
		if l = strings.TrimSpace(l); l == "" || slices.Contains(out, l) {
			continue
		}
		if err := checkTaskLink(l); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	if len(out) > maxTaskLinks {
		return nil, fmt.Errorf("a task has at most %d links of a kind", maxTaskLinks)
	}
	return out, nil
}

// TaskLinkNumber is the number at the end of the address of an issue or a pull request, 0 without one.
func TaskLinkNumber(link string) int {
	u, err := url.Parse(link)
	if err != nil {
		return 0
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	for i := len(parts) - 1; i >= 0; i-- {
		if n, err := strconv.Atoi(parts[i]); err == nil && n > 0 {
			return n
		}
	}
	return 0
}

// TaskLinkRepo is the repository in the address of an issue or a pull request, such as owner/name, or "" when it has none.
func TaskLinkRepo(link string) string {
	u, err := url.Parse(link)
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	end := slices.IndexFunc(parts, func(p string) bool {
		switch p {
		case "-", "pull", "pulls", "issues", "merge_requests":
			return true
		}
		return false
	})
	if end < 2 {
		return ""
	}
	return strings.Join(parts[:end], "/")
}

// AddPullRequests links pull requests that the session did not open itself.
func (r *TaskRecord) AddPullRequests(links []string) {
	for _, l := range links {
		if !slices.ContainsFunc(r.PullRequests, func(p TaskPullRequest) bool { return p.URL == l }) {
			r.PullRequests = append(slices.Clip(r.PullRequests), TaskPullRequest{URL: l, Number: TaskLinkNumber(l)})
		}
	}
}

// AddEvidence notes what shows that the task is done; the first and the newest stay.
func (r *TaskRecord) AddEvidence(list []TaskEvidence, by string, at time.Time) {
	if len(list) == 0 {
		return
	}
	r.PutOnBoard(at)
	c := *r.Card
	c.Evidence = slices.Clone(c.Evidence)
	for _, e := range list {
		e.By, e.At = cmp.Or(by, e.By), at
		c.Evidence = append(c.Evidence, e)
		r.AddEvent(TaskEvent{At: at, Type: TaskEventEvidence, Detail: strings.TrimSpace(e.Text + " " + e.URL)})
	}
	if n := len(c.Evidence); n > maxTaskEvidence {
		c.Evidence = slices.Delete(c.Evidence, 1, 1+n-maxTaskEvidence)
	}
	r.Card = &c
}

// Apply edits and moves the record as a normalized request says. It leaves r unchanged when it returns an error.
func (r *TaskRecord) Apply(req TaskUpdateRequest, at time.Time) error {
	if r.SessionID != "" && (req.Provider != nil || req.Model != nil || req.Host != nil) {
		return fmt.Errorf("the session %s works on the task, and it has a provider and a host already", r.SessionID)
	}
	curCol := taskColumnOf(r.Status)
	if r.Card != nil {
		curCol = r.Card.Column
	}
	if req.Column == TaskColumnDone && req.Column != curCol {
		hasNew := slices.ContainsFunc(req.Evidence, func(e TaskEvidence) bool {
			e.At = at
			return r.EvidenceCounts(e)
		})
		if !r.HasEvidence() && !hasNew {
			return ErrTaskEvidence
		}
	}
	r.PutOnBoard(at)
	before := *r
	// Somebody accepted the task already, and only evidence was missing.
	proves := req.Column == "" && r.Card.Column == TaskColumnReview && r.Acceptance != nil && r.Acceptance.Status == TaskAccepted && !r.HasEvidence()
	r.AddEvidence(req.Evidence, req.By, at)
	c := *r.Card
	c.EditedAt = &at
	if req.Title != nil {
		c.Title, r.Title = *req.Title, *req.Title
	}
	set := func(to *string, v *string) {
		if v != nil {
			*to = *v
		}
	}
	set(&c.Body, req.Body)
	set(&c.Priority, req.Priority)
	set(&c.Assignee, req.Assignee)
	set(&c.Host, req.Host)
	set(&c.Blocked, req.Blocked)
	if req.Blocked != nil && *req.Blocked == "" {
		r.Blocked = ""
	}
	set(&c.FailureReason, req.FailureReason)
	set(&r.Provider, req.Provider)
	set(&r.Model, req.Model)
	if req.Labels != nil {
		c.Labels = slices.Clone(*req.Labels)
	}
	if req.ClearDueAt {
		c.DueAt = nil
	} else if req.DueAt != nil {
		u := req.DueAt.UTC()
		c.DueAt = &u
	}
	if req.Issues != nil {
		c.Issues = slices.Clone(*req.Issues)
	}
	r.Card = &c
	r.AddPullRequests(req.PullRequests)
	if (req.Column == TaskColumnBacklog || req.Column == TaskColumnToDo) && r.Status == TaskArchived && r.SessionID == "" {
		// Nothing works on it, and somebody wants it done after all.
		detail := "planned again"
		if req.By != "" {
			detail += " by " + req.By
		}
		r.SetStatus(TaskPlanned, TaskEventMoved, detail, at)
	}
	if req.Column != "" && req.Column != c.Column {
		if req.Column == TaskColumnDone {
			if r.Acceptance == nil || r.Acceptance.Status != TaskAccepted {
				r.SetAcceptance(TaskAcceptance{Status: TaskAccepted, By: cmp.Or(req.By, "somebody"), At: at})
				r.AddEvent(TaskEvent{At: at, Type: TaskEventAccepted, Detail: "by " + r.Acceptance.By})
			}
		} else if c.Column == TaskColumnDone {
			// Taken out of Done, it is to be checked again. What was seen before it was rejected still does not count.
			c := *r.Card
			c.RejectedAt = r.lastRejected()
			r.Card, r.Acceptance = &c, nil
		}
		detail := c.Column + " to " + req.Column
		if req.By != "" {
			detail += " by " + req.By
		}
		r.moveCard(req.Column, at)
		r.AddEvent(TaskEvent{At: at, Type: TaskEventMoved, Detail: detail})
	}
	if proves {
		r.FollowAcceptance(at)
	}
	if req.Order != nil {
		c := *r.Card
		c.Order = *req.Order
		r.Card = &c
	}
	if fields := before.editedTo(r); len(fields) > 0 {
		detail := strings.Join(fields, ", ")
		if req.By != "" {
			detail += " by " + req.By
		}
		r.AddEvent(TaskEvent{At: at, Type: TaskEventEdited, Detail: detail})
	}
	return nil
}

// editedTo names the fields that people write and that differ in to. Moves, checks and evidence have events of their own.
func (r *TaskRecord) editedTo(to *TaskRecord) (fields []string) {
	a, b := r.Card, to.Card
	due := func(c *TaskCard) time.Time {
		if c.DueAt == nil {
			return time.Time{}
		}
		return *c.DueAt
	}
	for _, f := range []struct {
		name string
		same bool
	}{
		{"title", a.Title == b.Title},
		{"description", a.Body == b.Body},
		{"priority", a.Priority == b.Priority},
		{"assignee", a.Assignee == b.Assignee},
		{"due", due(a).Equal(due(b))},
		{"labels", slices.Equal(a.Labels, b.Labels)},
		{"host", a.Host == b.Host},
		{"provider", r.Provider == to.Provider},
		{"model", r.Model == to.Model},
		{"blocked", a.Blocked == b.Blocked},
		{"failure", a.FailureReason == b.FailureReason},
		{"issues", slices.Equal(a.Issues, b.Issues)},
		{"pull requests", len(r.PullRequests) == len(to.PullRequests)},
	} {
		if !f.same {
			fields = append(fields, f.name)
		}
	}
	return fields
}

// CheckKept reports an error when the card lacks a field that the request gave it: a daemon from before these fields leaves them out without a word.
func (r *TaskUpdateRequest) CheckKept(c *TaskCard) error {
	if c == nil {
		c = &TaskCard{}
	}
	lost := func(want *string, have string) bool { return want != nil && *want != have }
	if lost(r.Priority, c.Priority) || lost(r.Assignee, c.Assignee) || lost(r.FailureReason, c.FailureReason) ||
		r.Labels != nil && !slices.Equal(*r.Labels, c.Labels) || r.DueAt != nil && !r.ClearDueAt && (c.DueAt == nil || !c.DueAt.Equal(*r.DueAt)) {
		return errors.New("the daemon of this task's host is too old to keep a priority, labels, an assignee, a due date or a failure reason; update it first")
	}
	return nil
}

// SortTasks puts the tasks of a column in their order: the most urgent first and then by TaskCard.Order, except in Done, where what was accepted last is first. A task without a priority stands with the medium ones.
func SortTasks(column string, tasks []TaskRecord) {
	rank := func(t *TaskRecord) int {
		if i := slices.Index(TaskPriorities, t.Card.Priority); i >= 0 {
			return i
		}
		return slices.Index(TaskPriorities, TaskPriorityMedium)
	}
	slices.SortFunc(tasks, func(a, b TaskRecord) int {
		urgent := 0
		if column != TaskColumnDone {
			urgent = cmp.Compare(rank(&a), rank(&b))
		}
		return cmp.Or(urgent, cmp.Compare(a.Card.Order, b.Card.Order), cmp.Compare(a.ID, b.ID), cmp.Compare(a.ServerID, b.ServerID))
	})
}

// TaskAgainRequest makes a task ready for another session once the one that worked on it ended.
type TaskAgainRequest struct {
	// ID is the task, by what TaskGetRequest takes.
	ID string `json:"id"`
	By string `json:"by,omitempty"`
}

// CheckAgain says why no other session can take the task over, nil when one can.
func (r *TaskRecord) CheckAgain() error {
	switch {
	case r.Card != nil && r.Card.Column == TaskColumnDone:
		return fmt.Errorf("the task %s is accepted; reject it first if it is to be done again", r.ID)
	case TaskStatusEnded(r.Status), r.Status == TaskPlanned:
		return nil
	case r.HostOffline:
		return fmt.Errorf("the task %s runs on %s, which is offline; put it away with kaji tasks archive if that will not come back", r.ID, cmp.Or(r.HostName, "another computer"))
	case r.SessionID == "":
		return fmt.Errorf("the task %s is about to start", r.ID)
	}
	return fmt.Errorf("the session %s works on the task %s already; write to it with kaji session send", r.SessionID, r.ID)
}

// PlanAgain takes the task away from the session that ended, so that another one can work on it. What people wrote, the links and the last check stay.
func (r *TaskRecord) PlanAgain(who string, at time.Time) {
	r.PutOnBoard(at)
	c := *r.Card
	c.Body, c.Host, c.Blocked, c.FailureReason, c.EditedAt = cmp.Or(c.Body, r.Prompt), "", "", "", &at
	r.Card = &c
	r.SessionID, r.WorkspaceID, r.Branch, r.Worktree, r.Checkpoint, r.ContinuedOn, r.Blocked, r.Failure = "", "", "", "", "", "", "", ""
	r.DispatchedBy, r.Progress = TaskDispatcher{}, nil
	if r.Acceptance != nil && r.Acceptance.Status == TaskAccepted {
		r.Acceptance = nil
	}
	detail := "to be started again"
	if who != "" {
		detail += " by " + who
	}
	r.SetStatus(TaskPlanned, TaskEventMoved, detail, at)
	r.moveCard(TaskColumnToDo, at)
}

// StartPrompt is what a new session is told to do: the task, what it is linked to, and why it was rejected.
func (r *TaskRecord) StartPrompt() string {
	title, body := r.Title, r.Prompt
	if r.Card != nil {
		title, body = r.Card.Title, cmp.Or(r.Card.Body, body)
	}
	title, body = strings.TrimSpace(title), strings.TrimSpace(body)
	var parts []string
	if title != "" && !strings.HasPrefix(body, title) {
		parts = append(parts, title)
	}
	if body != "" {
		parts = append(parts, body)
	}
	if len(parts) == 0 {
		parts = append(parts, strings.TrimSpace(r.Title))
	}
	var links []string
	if r.Card != nil {
		for _, l := range r.Card.Issues {
			links = append(links, "Issue: "+l)
		}
	}
	for _, p := range r.PullRequests {
		l := "Pull request: " + p.URL
		if p.State != "" {
			l += " (" + p.State + ")"
		}
		links = append(links, l)
	}
	if len(links) > 0 {
		parts = append(parts, strings.Join(links, "\n"))
	}
	if a := r.Acceptance; a != nil && a.Status == TaskRejected && a.Note != "" {
		parts = append(parts, "The work so far was rejected: "+a.Note)
	}
	return strings.Join(parts, "\n\n")
}

// TaskLinkRequest has a session work on a task of the board. The record of the session goes on under the ID of the task.
type TaskLinkRequest struct {
	ID        string `json:"id"`
	SessionID string `json:"sessionId"`
	By        string `json:"by,omitempty"`
	// ServerID and Task are set between daemons: the session is one of that daemon, and Task is what the board knows of the task.
	ServerID string      `json:"serverId,omitempty"`
	Task     *TaskRecord `json:"task,omitempty"`
}

// TaskBoardRequest reads the board.
type TaskBoardRequest struct {
	// Hosts are names, connected host IDs or serverIds; empty is every host.
	Hosts []string `json:"hosts,omitempty"`
	// Priorities filters to tasks with one of these priorities.
	Priorities []string `json:"priorities,omitempty"`
	// Labels filters to tasks carrying at least one of these labels (case-insensitive).
	Labels []string `json:"labels,omitempty"`
	// Assignee filters to tasks assigned to this owner (case-insensitive).
	Assignee string `json:"assignee,omitempty"`
	// Overdue filters to tasks past their due date.
	Overdue bool `json:"overdue,omitempty"`
	// Search filters to tasks that have every one of its words in their title, description, prompt, ID, key, branch, or the number of an issue or a pull request (case-insensitive).
	Search string `json:"search,omitempty"`
	// Attention filters to tasks that need somebody for one of these reasons (TaskAttentionFailed and the others).
	Attention []string `json:"attention,omitempty"`
	// Repos filters to tasks with an issue or a pull request in one of these repositories, such as owner/name (case-insensitive).
	Repos []string `json:"repos,omitempty"`
	// Limits says how many tasks of a column to return, by its name, in place of MaxTaskColumn.
	Limits map[string]int `json:"limits,omitempty"`
}

// Filters reports whether the request leaves out tasks for what their records say.
func (r *TaskBoardRequest) Filters() bool {
	return len(r.Priorities) > 0 || len(r.Labels) > 0 || r.Assignee != "" || r.Overdue || r.Search != "" || len(r.Attention) > 0 || len(r.Repos) > 0
}

// Normalize validates the filters of a TaskBoardRequest.
func (r *TaskBoardRequest) Normalize() error {
	for i, a := range r.Attention {
		if a = strings.ReplaceAll(strings.ToLower(strings.TrimSpace(a)), "_", "-"); !slices.Contains(taskAttentions, a) {
			return fmt.Errorf("unknown attention %q (expected %s)", r.Attention[i], strings.Join(taskAttentions, ", "))
		}
		r.Attention[i] = a
	}
	for column, n := range r.Limits {
		if !slices.Contains(TaskColumns, column) {
			return fmt.Errorf("unknown column %q (expected %s)", column, strings.Join(TaskColumns, ", "))
		}
		if n < 0 {
			return fmt.Errorf("the limit of the column %s is below 0", column)
		}
	}
	r.Search = strings.TrimSpace(r.Search)
	for i, p := range r.Priorities {
		parsed, err := ParseTaskPriority(p)
		if err != nil {
			return err
		}
		if parsed == "" {
			return fmt.Errorf("unknown priority %q (expected %s)", p, strings.Join(TaskPriorities, ", "))
		}
		r.Priorities[i] = parsed
	}
	labels, err := NormalizeTaskLabels(r.Labels)
	if err != nil {
		return err
	}
	r.Labels = labels
	r.Assignee = strings.TrimSpace(r.Assignee)
	return nil
}

// MatchesCard reports whether rec satisfies the card-level filters (priority, label, assignee, overdue) of r.
func (r *TaskBoardRequest) MatchesCard(rec *TaskRecord, now time.Time) bool {
	if !rec.OnBoard() {
		return false
	}
	c := rec.Card
	if len(r.Priorities) > 0 && !slices.Contains(r.Priorities, c.Priority) {
		return false
	}
	if len(r.Labels) > 0 {
		matched := false
		for _, want := range r.Labels {
			if slices.ContainsFunc(c.Labels, func(have string) bool { return strings.EqualFold(have, want) }) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	if r.Assignee != "" && !strings.EqualFold(c.Assignee, r.Assignee) {
		return false
	}
	if r.Overdue && !rec.IsOverdue(now) {
		return false
	}
	if len(r.Attention) > 0 && !slices.Contains(r.Attention, rec.Attention()) {
		return false
	}
	if len(r.Repos) > 0 && !slices.ContainsFunc(rec.Repos(), func(have string) bool {
		return slices.ContainsFunc(r.Repos, func(want string) bool { return strings.EqualFold(have, want) })
	}) {
		return false
	}
	return rec.found(r.Search)
}

// found reports whether the record has every word of search in what a person knows a task by.
func (r *TaskRecord) found(search string) bool {
	words := strings.Fields(strings.ToLower(search))
	if len(words) == 0 {
		return true
	}
	in := []string{r.ID, r.Key, r.Title, r.Prompt, r.Branch, r.SessionID}
	for _, p := range r.PullRequests {
		in = append(in, "#"+strconv.Itoa(cmp.Or(p.Number, TaskLinkNumber(p.URL))), p.URL, p.Title)
	}
	if r.Card != nil {
		in = append(in, r.Card.Title, r.Card.Body)
		for _, l := range r.Card.Issues {
			in = append(in, "#"+strconv.Itoa(TaskLinkNumber(l)), l)
		}
	}
	text := strings.ToLower(strings.Join(in, "\n"))
	return !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) })
}

// Repos are the repositories of the issues and pull requests of the task, such as owner/name.
func (r *TaskRecord) Repos() []string {
	var out []string
	add := func(link string) {
		if repo := TaskLinkRepo(link); repo != "" && !slices.Contains(out, repo) {
			out = append(out, repo)
		}
	}
	for _, p := range r.PullRequests {
		add(p.URL)
	}
	if r.Card != nil {
		for _, l := range r.Card.Issues {
			add(l)
		}
	}
	return out
}

// MergeTaskEvidence combines two evidence lists, deduplicating exact matches and capping at maxTaskEvidence.
func MergeTaskEvidence(a, b []TaskEvidence) []TaskEvidence {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	out := make([]TaskEvidence, 0, len(a)+len(b))
	add := func(list []TaskEvidence) {
		for _, e := range list {
			if !slices.ContainsFunc(out, func(x TaskEvidence) bool {
				return x.Text == e.Text && x.URL == e.URL && x.By == e.By && x.At.Equal(e.At)
			}) {
				out = append(out, e)
			}
		}
	}
	add(a)
	add(b)
	slices.SortStableFunc(out, func(x, y TaskEvidence) int { return x.At.Compare(y.At) })
	if n := len(out); n > maxTaskEvidence {
		out = slices.Delete(out, 1, 1+n-maxTaskEvidence)
	}
	return out
}

// MaxTaskColumn bounds the tasks of a column in TaskBoard, unless TaskBoardRequest.Limits says otherwise. TaskColumn.Total counts them all.
const MaxTaskColumn = 200

// TaskColumn is a column of the board with its tasks from top to bottom, without their history.
type TaskColumn struct {
	Name  string       `json:"name"`
	Total int          `json:"total"`
	Tasks []TaskRecord `json:"tasks"`
}

// TaskBoard is the whole board. The columns are those of TaskColumns, in that order.
type TaskBoard struct {
	Columns []TaskColumn `json:"columns"`
	// Attention counts the tasks by why they need somebody.
	Attention map[string]int `json:"attention"`
	// Overdue counts the tasks on the board that passed their due date.
	Overdue int `json:"overdue,omitempty"`
	// Hosts says how current the records of each connected host are.
	Hosts []TaskHost `json:"hosts"`
}

// NewTaskBoard sorts records into the columns.
func NewTaskBoard(records []TaskRecord) TaskBoard {
	return NewTaskBoardAt(records, time.Now(), nil)
}

// NewTaskBoardAt sorts records into the columns as of now, each up to its limit or else MaxTaskColumn.
func NewTaskBoardAt(records []TaskRecord, now time.Time, limits map[string]int) TaskBoard {
	b := TaskBoard{Columns: sortTaskColumns(records), Attention: map[string]int{}}
	for i := range b.Columns {
		c := &b.Columns[i]
		for j := range c.Tasks {
			if a := c.Tasks[j].Attention(); a != "" {
				b.Attention[a]++
			}
			if c.Tasks[j].IsOverdue(now) {
				b.Overdue++
			}
		}
		limit, ok := limits[c.Name]
		if !ok {
			limit = MaxTaskColumn
		}
		c.Tasks = c.Tasks[:min(len(c.Tasks), limit)]
	}
	return b
}

// sortTaskColumns sorts the records that are on the board into the columns, without a limit and without their history.
func sortTaskColumns(records []TaskRecord) []TaskColumn {
	columns := make([]TaskColumn, len(TaskColumns))
	for i, name := range TaskColumns {
		columns[i] = TaskColumn{Name: name, Tasks: []TaskRecord{}}
	}
	for _, r := range records {
		if !r.OnBoard() {
			continue
		}
		i := slices.Index(TaskColumns, r.Card.Column)
		if i < 0 {
			continue
		}
		r.History = nil
		columns[i].Tasks = append(columns[i].Tasks, r)
	}
	for i := range columns {
		c := &columns[i]
		SortTasks(c.Name, c.Tasks)
		c.Total = len(c.Tasks)
	}
	return columns
}

// Column is a column by its name.
func (b *TaskBoard) Column(name string) TaskColumn {
	for _, c := range b.Columns {
		if c.Name == name {
			return c
		}
	}
	return TaskColumn{Name: name}
}

// TaskBoardSummary is the board in the digest and the status of the control center.
type TaskBoardSummary struct {
	// Counts has the number of tasks by column.
	Counts map[string]int `json:"counts"`
	// Overdue counts the tasks on the board that passed their due date.
	Overdue int `json:"overdue,omitempty"`
	// Attention are the tasks that need somebody, the ones that changed last first and at most MaxTaskBoardAttention. AttentionTotal counts them all.
	Attention      []TaskBoardItem `json:"attention,omitempty"`
	AttentionTotal int             `json:"attentionTotal,omitempty"`
}

// MaxTaskBoardAttention bounds TaskBoardSummary.Attention.
const MaxTaskBoardAttention = 20

// TaskBoardItem names a task that needs somebody. What it says stays out of it, as the summary is sent over the network.
type TaskBoardItem struct {
	ID       string `json:"id"`
	Title    string `json:"title,omitempty"`
	HostName string `json:"hostName,omitempty"`
	Column   string `json:"column"`
	Reason   string `json:"reason"`
}

// NewTaskBoardSummary sums up records, which come with the last changed first.
func NewTaskBoardSummary(records []TaskRecord) *TaskBoardSummary {
	return NewTaskBoardSummaryAt(records, time.Now())
}

// NewTaskBoardSummaryAt sums up records as of now.
func NewTaskBoardSummaryAt(records []TaskRecord, now time.Time) *TaskBoardSummary {
	out := &TaskBoardSummary{Counts: map[string]int{}}
	for i := range records {
		r := &records[i]
		if !r.OnBoard() {
			continue
		}
		out.Counts[r.Card.Column]++
		if r.IsOverdue(now) {
			out.Overdue++
		}
		reason := r.Attention()
		if reason == "" {
			continue
		}
		if out.AttentionTotal++; out.AttentionTotal <= MaxTaskBoardAttention {
			out.Attention = append(out.Attention, TaskBoardItem{ID: r.ID, Title: r.Title, HostName: r.HostName, Column: r.Card.Column, Reason: reason})
		}
	}
	return out
}

// taskColumnWords are the columns as the digest and the command line name them.
var taskColumnWords = map[string]string{
	TaskColumnBacklog: "Backlog", TaskColumnToDo: "To Do", TaskColumnDoing: "Doing", TaskColumnReview: "In Review", TaskColumnDone: "Done", TaskColumnNone: "off the board",
}

// TaskColumnName is the English name of a column.
func TaskColumnName(column string) string { return cmp.Or(taskColumnWords[column], column) }

// String is the summary in a line, such as "Backlog 2, Doing 1".
func (s *TaskBoardSummary) String() string {
	var parts []string
	for _, c := range TaskColumns {
		if n := s.Counts[c]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", TaskColumnName(c), n))
		}
	}
	if len(parts) == 0 {
		return "nothing"
	}
	return strings.Join(parts, ", ")
}

func (s *TaskBoardSummary) describe() string {
	out := " Task board: " + s.String() + "."
	if s.Overdue > 0 {
		out += fmt.Sprintf(" %d overdue.", s.Overdue)
	}
	for _, a := range s.Attention[:min(len(s.Attention), maxDigestFailures)] {
		out += fmt.Sprintf(" %q is %s in %s.", cmp.Or(oneLine(a.Title, 60), a.ID), strings.ReplaceAll(a.Reason, "needs-input", "waiting for an answer"), TaskColumnName(a.Column))
	}
	if n := s.AttentionTotal - min(len(s.Attention), maxDigestFailures); n > 0 {
		out += fmt.Sprintf(" %d more tasks on it need somebody.", n)
	}
	return out
}
