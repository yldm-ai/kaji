package protocol

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"time"
)

// Task export: the task board for programs that keep a copy of it, such as the board of a manager agent. TaskRecord may change with what the clients of Kaji need; the export may not. A field is never renamed, removed or given another meaning within a schema, and every field is always there, so that a reader needs no defaults. New fields can be added.

const (
	// MsgTaskExportReq reads the board in the format of TaskExport.
	MsgTaskExportReq  = "task.export.request"
	MsgTaskExportResp = "task.export.response"
)

// TaskExportPath is the board in the format of TaskExport beside the control page, for a program that has only a link to the pages (PrincipalKindWebLink). It says what a task waits for and why it failed, with credentials masked. It leaves out the commands that wait for a permission, and the texts of acceptances and evidence.
const TaskExportPath = "/tasks.json"

// TaskExportSchema names the format. Another one gets another number.
const TaskExportSchema = "kaji.tasks/v1"

// States of an exported task: the columns of the board.
const (
	TaskStateBacklog  = "Backlog"
	TaskStateToDo     = "ToDo"
	TaskStateDoing    = "Doing"
	TaskStateInReview = "InReview"
	TaskStateDone     = "Done"
)

var taskExportStates = map[string]string{
	TaskColumnBacklog: TaskStateBacklog, TaskColumnToDo: TaskStateToDo, TaskColumnDoing: TaskStateDoing, TaskColumnReview: TaskStateInReview, TaskColumnDone: TaskStateDone,
}

// TaskExportRequest has no choices: a copy that misses tasks could not tell which ones left the board.
type TaskExportRequest struct{}

// TaskExport is the whole board at one moment. A task that is not in it is not on the board any more.
type TaskExport struct {
	Schema string `json:"schema"`
	// Source is the serverId of the daemon whose board this is. Copies from different daemons are different boards.
	Source     string    `json:"source"`
	ExportedAt time.Time `json:"exported_at"`
	// Revision is the same as long as Tasks is.
	Revision string `json:"revision"`
	// Tasks are in the order of the board: the columns from left to right, each from the top.
	Tasks []ExportedTask `json:"tasks"`
}

// ExportedTask is a task of the board. What a task does not have is an empty text, an empty list or null.
type ExportedTask struct {
	// ID stays the same for as long as the task exists, whichever session or host works on it.
	ID    string `json:"id"`
	Key   string `json:"key"`
	Title string `json:"title"`
	State string `json:"state"`
	// Status is what its session does: planned, queued, running, needs-input, done, failed or archived.
	Status   string     `json:"status"`
	Priority string     `json:"priority"`
	Labels   []string   `json:"labels"`
	Assignee string     `json:"assignee"`
	DueAt    *time.Time `json:"due_at"`
	// Attention is failed, blocked or needs-input when the task needs somebody, and AttentionReason says why.
	Attention       string `json:"attention"`
	AttentionReason string `json:"attention_reason"`
	// Question is what the session asks and waits to have answered: the oldest open question or plan. It is there too while AttentionReason is about something else.
	Question      string `json:"question"`
	FailureReason string `json:"failure_reason"`
	Session       string `json:"session"`
	// Host is the computer the task runs on, or is meant for while no session works on it.
	Host string `json:"host"`
	// HostOffline says that this is the last known state, because the host is out of reach.
	HostOffline  bool                  `json:"host_offline"`
	Provider     string                `json:"provider"`
	PullRequests []ExportedPullRequest `json:"pull_requests"`
	Issues       []ExportedIssue       `json:"issues"`
	Acceptance   *ExportedAcceptance   `json:"acceptance"`
	// Evidence shows that the task does what was asked. What was brought before it was last rejected is left out, as it does not count any more.
	Evidence  []ExportedEvidence `json:"evidence"`
	CreatedAt time.Time          `json:"created_at"`
	// UpdatedAt is when the task last changed, on the board or in its session.
	UpdatedAt time.Time `json:"updated_at"`
}

// ExportedPullRequest is a pull or merge request of a task. State is open, closed or merged, and empty until it was read once.
type ExportedPullRequest struct {
	URL    string `json:"url"`
	Number int    `json:"number"`
	State  string `json:"state"`
}

// ExportedIssue is an issue a task is about. Number is 0 when its address has none.
type ExportedIssue struct {
	URL    string `json:"url"`
	Number int    `json:"number"`
}

// ExportedAcceptance is the last acceptance check of a task. Status is accepted or rejected.
type ExportedAcceptance struct {
	Status string    `json:"status"`
	By     string    `json:"by"`
	Note   string    `json:"note"`
	At     time.Time `json:"at"`
}

// ExportedEvidence has a text, an address or both.
type ExportedEvidence struct {
	Text string    `json:"text"`
	URL  string    `json:"url"`
	By   string    `json:"by"`
	At   time.Time `json:"at"`
}

// NewTaskExport exports the board of the daemon source, whole.
func NewTaskExport(source string, records []TaskRecord, at time.Time) (TaskExport, error) {
	out := TaskExport{Schema: TaskExportSchema, Source: source, ExportedAt: at.UTC(), Tasks: []ExportedTask{}}
	for _, column := range sortTaskColumns(records) {
		for i := range column.Tasks {
			out.Tasks = append(out.Tasks, exportTask(&column.Tasks[i]))
		}
	}
	return out, out.revise()
}

func (e *TaskExport) revise() error {
	b, err := json.Marshal(e.Tasks)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(b)
	e.Revision = hex.EncodeToString(sum[:16])
	return nil
}

// ForPages makes e the export for those who have only a link to the pages: the notes of acceptances and the texts of evidence are emptied, and mask goes over what a task waits for and why it failed. The revision is then one of what is left.
func (e *TaskExport) ForPages(mask func(string) string) error {
	for i := range e.Tasks {
		t := &e.Tasks[i]
		t.AttentionReason, t.Question, t.FailureReason = mask(t.AttentionReason), mask(t.Question), mask(t.FailureReason)
		if t.Acceptance != nil {
			t.Acceptance.Note = ""
		}
		for n := range t.Evidence {
			t.Evidence[n].Text = ""
		}
	}
	return e.revise()
}

// taskWaits is the reason of a task that needs input and asks nothing, such as one whose goal was stopped.
const taskWaits = "waiting for a message or a decision"

// exportTask exports a task that is on the board.
func exportTask(r *TaskRecord) ExportedTask {
	c := r.Card
	labels := slices.Clone(c.Labels)
	if labels == nil {
		labels = []string{}
	}
	var dueAt *time.Time
	if c.DueAt != nil {
		u := c.DueAt.UTC()
		dueAt = &u
	}
	t := ExportedTask{
		ID: r.ID, Key: r.Key, Title: cmp.Or(r.Title, r.Prompt), State: taskExportStates[c.Column], Status: r.Status,
		Priority: c.Priority, Labels: labels, Assignee: c.Assignee, DueAt: dueAt,
		Attention: r.Attention(), AttentionReason: r.AttentionText(), Question: r.Question(), FailureReason: r.FailureText(),
		Session: r.SessionID, Host: r.HostName, HostOffline: r.HostOffline, Provider: r.Provider,
		PullRequests: []ExportedPullRequest{}, Issues: []ExportedIssue{}, Evidence: []ExportedEvidence{},
		CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt,
	}
	if t.Attention == TaskAttentionNeedsInput && t.AttentionReason == "" {
		t.AttentionReason = taskWaits
	}
	if r.SessionID == "" {
		t.Host = c.Host
	}
	for _, p := range r.PullRequests {
		t.PullRequests = append(t.PullRequests, ExportedPullRequest{URL: p.URL, Number: p.Number, State: p.State})
	}
	for _, link := range c.Issues {
		t.Issues = append(t.Issues, ExportedIssue{URL: link, Number: TaskLinkNumber(link)})
	}
	for _, e := range c.Evidence {
		if r.EvidenceCounts(e) {
			t.Evidence = append(t.Evidence, ExportedEvidence{Text: e.Text, URL: e.URL, By: e.By, At: e.At.UTC()})
		}
	}
	// The board can have been changed on another daemon than the one the record is from.
	changed := []time.Time{r.UpdatedAt, c.MovedAt}
	if c.EditedAt != nil {
		changed = append(changed, *c.EditedAt)
	}
	if a := r.Acceptance; a != nil {
		t.Acceptance = &ExportedAcceptance{Status: a.Status, By: a.By, Note: a.Note, At: a.At.UTC()}
		changed = append(changed, a.At)
	}
	t.UpdatedAt = slices.MaxFunc(changed, time.Time.Compare).UTC()
	return t
}
