// Package demohost is a computer that exists only inside the app: a few projects and sessions to look at before a real computer is paired. It speaks the daemon's protocol over a connection that never leaves the process. No agent runs, no file is read or written, and nothing is kept.
package demohost

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	jsonv2 "github.com/go-json-experiment/json"
	jsonv1 "github.com/go-json-experiment/json/v1"

	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

const (
	provider = "demo"
	model    = "kaji-demo"
	root     = "/demo/"

	loginPermission = "demo-login-tests"
	storageQuestion = "demo-storage"
)

// Host is the demo computer. Its connections come and go, as those of a real one do.
type Host struct {
	// Pace is the time between two steps of a session, 0 for none.
	Pace time.Duration

	mu         sync.Mutex
	w          words
	seq        int64
	projects   []protocol.Project
	workspaces []protocol.Workspace
	sessions   []*session
	conns      map[*conn]bool
	closed     bool
	started    time.Time
}

type session struct {
	protocol.SessionSnapshot
	rows []protocol.TimelineRow
	// turn counts the turns, so that the steps of one that was stopped find that it is over.
	turn int
}

// New makes a demo computer whose sessions speak the language of the BCP 47 tag locale.
func New(locale string) *Host {
	h := &Host{Pace: 700 * time.Millisecond, w: wordsFor(locale), conns: map[*conn]bool{}, started: time.Now()}
	w, now := h.w, time.Now()
	calendar := h.project("calendar", w.calendar, "sky", now.Add(-72*time.Hour))
	shop := h.project("shop", w.shop, "amber", now.Add(-48*time.Hour))

	login := h.session(calendar, w.loginTitle, "fix-login", now.Add(-9*time.Minute))
	h.note(login)
	h.add(login, message(protocol.TimelineUserMessage, w.loginAsk))
	h.add(login, tool("Grep", protocol.ToolCallDetail{Type: protocol.ToolDetailSearch, Query: "ExpiresAt", Output: "session.go:18\nsession.go:27"}))
	h.add(login, message(protocol.TimelineAssistantMessage, w.loginFound))
	h.add(login, tool("Edit", protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "session.go", OldString: loginOld, NewString: loginNew}))
	h.add(login, message(protocol.TimelineAssistantMessage, w.loginFixed))
	run := tool("Bash", protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test ./...", Description: w.loginTest})
	run.CallID, run.ToolStatus = loginPermission, protocol.ToolCallWaiting
	h.add(login, run)
	login.PendingPermissions = []protocol.SessionPermissionRequest{{ID: loginPermission, SessionID: login.ID, ToolName: "Bash", Title: w.loginTest, Command: "go test ./...", CreatedAt: now.Add(-2 * time.Minute)}}
	h.wait(login, "permission:Bash", now.Add(-2*time.Minute))

	storage := h.session(calendar, w.storageTitle, "main", now.Add(-24*time.Minute))
	h.note(storage)
	h.add(storage, message(protocol.TimelineUserMessage, w.storageAsk))
	h.add(storage, tool("Read", protocol.ToolCallDetail{Type: protocol.ToolDetailRead, FilePath: "events.go"}))
	h.add(storage, message(protocol.TimelineAssistantMessage, w.storageRead))
	storage.PendingQuestions = []protocol.SessionQuestionRequest{{ID: storageQuestion, SessionID: storage.ID, Kind: "question", Title: w.storageHeader, CreatedAt: now.Add(-6 * time.Minute), Questions: []protocol.SessionQuestionItem{{
		Header: w.storageHeader, Question: w.storageQuestion,
		Options: []protocol.SessionQuestionOption{{Label: w.storageFile, Description: w.storageFileWhy}, {Label: w.storageDatabase, Description: w.storageDatabaseWhy}},
	}}}}
	h.wait(storage, "question:question", now.Add(-6*time.Minute))

	metrics := h.session(shop, w.metricsTitle, "main", now.Add(-17*time.Minute))
	h.note(metrics)
	h.add(metrics, message(protocol.TimelineUserMessage, w.metricsAsk))
	h.add(metrics, message(protocol.TimelineAssistantMessage, w.metricsSays))
	started := now.Add(-17 * time.Minute)
	metrics.Status, metrics.Activity, metrics.TurnStartedAt, metrics.ActiveTurnID = protocol.SessionStatusRunning, protocol.ActivityWorking, &started, "turn-0"

	checkout := h.session(shop, w.checkoutTitle, "main", now.Add(-3*time.Hour))
	h.note(checkout)
	h.add(checkout, message(protocol.TimelineUserMessage, w.checkoutAsk))
	h.add(checkout, tool("Read", protocol.ToolCallDetail{Type: protocol.ToolDetailRead, FilePath: "checkout.html"}))
	h.add(checkout, message(protocol.TimelineAssistantMessage, w.checkoutSays))
	return h
}

func (h *Host) next() int64 { h.seq++; return h.seq }

func (h *Host) project(id, name, color string, at time.Time) string {
	h.projects = append(h.projects, protocol.Project{ID: id, Name: name, Path: root + id, IsGitRepo: true, DefaultBranch: "main", IconColor: color, Sequence: h.next(), CreatedAt: at, UpdatedAt: at})
	return id
}

// session starts an idle session in a workspace of its own.
func (h *Host) session(project, title, branch string, at time.Time) *session {
	n := strconv.Itoa(len(h.sessions) + 1)
	kind := protocol.WorkspaceKindLocalCheckout
	cwd := root + project
	if branch != "main" {
		kind, cwd = protocol.WorkspaceKindWorktree, cwd+"-"+branch
	}
	s := &session{SessionSnapshot: protocol.SessionSnapshot{ID: "demo-session-" + n, WorkspaceID: "demo-workspace-" + n, ProjectID: project, Cwd: cwd, Title: title, Provider: provider, Model: model, Mode: "default", Status: protocol.SessionStatusIdle, Epoch: 1, Sequence: h.next(), CreatedAt: at, UpdatedAt: at}}
	h.sessions = append(h.sessions, s)
	status := checkout(cwd, branch)
	h.workspaces = append(h.workspaces, protocol.Workspace{ID: s.WorkspaceID, ProjectID: project, Title: title, Cwd: cwd, Kind: kind, Branch: branch, BaseBranch: "main", CheckoutStatus: &status, ActiveSessionIDs: []string{s.ID}, Sequence: h.next(), CreatedAt: at, UpdatedAt: at})
	return s
}

func message(kind protocol.TimelineItemType, text string) protocol.TimelineItem {
	return protocol.TimelineItem{Type: kind, Text: text}
}

func tool(name string, d protocol.ToolCallDetail) protocol.TimelineItem {
	return protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: name, ToolStatus: protocol.ToolCallCompleted, Detail: &d}
}

// note says at the top of a session that it is one of the demo.
func (h *Host) note(s *session) {
	h.add(s, protocol.TimelineItem{Type: protocol.TimelineNotification, Severity: "info", Text: h.w.note})
}

// add appends a row to s.
func (h *Host) add(s *session, item protocol.TimelineItem) protocol.TimelineRow {
	s.LastSequence++
	if item.ID == "" {
		item.ID = fmt.Sprintf("%s-%d", s.ID, s.LastSequence)
	}
	item.TurnID = "turn-" + strconv.Itoa(s.turn)
	if item.CallID == "" && item.Type == protocol.TimelineToolCall {
		item.CallID = item.ID
	}
	row := protocol.TimelineRow{SessionID: s.ID, Epoch: s.Epoch, Sequence: s.LastSequence, Timestamp: s.CreatedAt.Add(time.Duration(s.LastSequence) * 5 * time.Second), Item: item}
	if s.turn > 0 {
		row.Timestamp = time.Now()
	}
	s.rows = append(s.rows, row)
	switch item.Type {
	case protocol.TimelineUserMessage:
		s.LastUserText = protocol.PreviewText(item.Text)
	case protocol.TimelineAssistantMessage:
		s.LastAssistantText = protocol.PreviewText(item.Text)
	}
	return row
}

// wait leaves s in a turn that goes on once the user has answered.
func (h *Host) wait(s *session, reason string, at time.Time) {
	s.Status, s.Activity, s.TurnStartedAt, s.ActiveTurnID = protocol.SessionStatusRunning, protocol.ActivityWaiting, &s.CreatedAt, "turn-0"
	s.AttentionRequired, s.AttentionReason, s.AttentionTimestamp, s.UpdatedAt = true, reason, &at, at
}

// Dial opens a connection to the host.
func (h *Host) Dial(context.Context) (relay.Transport, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, io.ErrClosedPipe
	}
	c := &conn{host: h, done: make(chan struct{}), ready: make(chan struct{}, 1)}
	h.conns[c] = true
	return c, nil
}

// Close ends every connection and the turns that still run.
func (h *Host) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for c := range h.conns {
		c.end()
	}
	clear(h.conns)
}

// push sends an event to every connection.
func (h *Host) push(kind string, data any) {
	for c := range h.conns {
		c.session(protocol.SessionMessage{Type: kind}, data)
	}
}

func (h *Host) changed(s *session) {
	s.Sequence, s.UpdatedAt = h.next(), time.Now()
	h.push(protocol.MsgSessionUpdateEvent, s.SessionSnapshot)
}

func (h *Host) stream(s *session, ev protocol.SessionStreamEvent) {
	ev.SessionID, ev.TurnID, ev.Timestamp = s.ID, s.ActiveTurnID, time.Now()
	h.push(protocol.MsgSessionStreamEvent, ev)
}

func (h *Host) find(id string) *session {
	if i := slices.IndexFunc(h.sessions, func(s *session) bool { return s.ID == id }); i >= 0 {
		return h.sessions[i]
	}
	return nil
}

// step is one thing a turn does; a turn is over after its last one.
type step func(h *Host, s *session)

// start begins a turn, which takes its steps one after the other at the host's pace.
func (h *Host) start(s *session, steps ...step) {
	h.cut(s)
	if s.turn++; s.ActiveTurnID == "" {
		now := time.Now()
		s.Status, s.TurnStartedAt, s.ActiveTurnID = protocol.SessionStatusRunning, &now, "turn-"+strconv.Itoa(s.turn)
		h.stream(s, protocol.SessionStreamEvent{Type: protocol.StreamTurnStarted})
	}
	s.Activity, s.AttentionRequired, s.AttentionReason, s.AttentionTimestamp = protocol.ActivityWorking, false, "", nil
	h.changed(s)
	turn := s.turn
	go func() {
		for _, do := range append(steps, finish) {
			time.Sleep(h.Pace)
			h.mu.Lock()
			if h.closed || s.turn != turn {
				h.mu.Unlock()
				return
			}
			do(h, s)
			h.mu.Unlock()
		}
	}()
}

func finish(h *Host, s *session) {
	h.stream(s, protocol.SessionStreamEvent{Type: protocol.StreamTurnCompleted})
	now := time.Now()
	s.Status, s.Activity, s.ActiveTurnID, s.TurnStartedAt = protocol.SessionStatusIdle, "", "", nil
	s.AttentionRequired, s.AttentionReason, s.AttentionTimestamp = true, protocol.AttentionFinished, &now
	h.changed(s)
}

// show appends a row to a running turn.
func show(item protocol.TimelineItem) step {
	return func(h *Host, s *session) {
		row := h.add(s, item)
		h.stream(s, protocol.SessionStreamEvent{Type: protocol.StreamTimeline, Row: &row})
	}
}

// say writes a reply sentence by sentence, as an agent does.
func say(text string) []step {
	var steps []step
	at := -1
	for i, r := range text {
		end := i + utf8.RuneLen(r)
		if last := end == len(text); !last && !strings.ContainsRune(".。,，、\n", r) {
			continue
		}
		so, done := text[:end], end == len(text)
		steps = append(steps, func(h *Host, s *session) {
			item := message(protocol.TimelineAssistantMessage, so)
			item.Streaming = !done
			if at < 0 {
				at = len(s.rows)
				h.add(s, item)
			} else {
				item.ID, item.TurnID = s.rows[at].Item.ID, s.rows[at].Item.TurnID
				s.rows[at].Item = item
				s.LastAssistantText = protocol.PreviewText(so)
			}
			row := s.rows[at]
			h.stream(s, protocol.SessionStreamEvent{Type: protocol.StreamTimeline, Row: &row})
		})
	}
	return steps
}

// send takes a message of the user and answers what the demo can.
func (h *Host) send(s *session, req protocol.SendSessionMessageRequest) {
	h.write(s, req.Text, req.ClientMessageID, req.Attachments)
	h.start(s, append([]step{show(tool("Read", protocol.ToolCallDetail{Type: protocol.ToolDetailRead, FilePath: "README.md", Description: h.w.reading}))}, say(h.w.reply)...)...)
}

func (h *Host) write(s *session, text, id string, files []protocol.SessionAttachment) {
	item := message(protocol.TimelineUserMessage, text)
	item.ID, item.Attachments = id, files
	row := h.add(s, item)
	h.stream(s, protocol.SessionStreamEvent{Type: protocol.StreamTimeline, Row: &row})
}

// stop ends the turn of s.
func (h *Host) stop(s *session) {
	if s.ActiveTurnID == "" {
		return
	}
	s.turn++
	h.cut(s)
	h.settle(s, protocol.ToolCallCanceled)
	row := h.add(s, protocol.TimelineItem{Type: protocol.TimelineNotification, Severity: "info", Text: h.w.stopped})
	h.stream(s, protocol.SessionStreamEvent{Type: protocol.StreamTimeline, Row: &row})
	h.stream(s, protocol.SessionStreamEvent{Type: protocol.StreamTurnCanceled})
	s.Status, s.Activity, s.ActiveTurnID, s.TurnStartedAt = protocol.SessionStatusIdle, "", "", nil
	s.AttentionRequired, s.AttentionReason, s.AttentionTimestamp = false, "", nil
	h.changed(s)
}

// cut ends the reply that a turn leaves half written, which would otherwise show as being written for good.
func (h *Host) cut(s *session) {
	for i := range s.rows {
		if s.rows[i].Item.Streaming {
			s.rows[i].Item.Streaming = false
			row := s.rows[i]
			h.stream(s, protocol.SessionStreamEvent{Type: protocol.StreamTimeline, Row: &row})
		}
	}
}

// settle answers what s waits for, and gives the tool call it asked about its end.
func (h *Host) settle(s *session, to protocol.ToolCallStatus) {
	for _, p := range s.PendingPermissions {
		p.Resolved = true
		h.stream(s, protocol.SessionStreamEvent{Type: protocol.StreamPermissionResolved, Permission: &p})
		for i := range s.rows {
			if s.rows[i].Item.CallID != p.ID {
				continue
			}
			s.rows[i].Item.ToolStatus = to
			if to == protocol.ToolCallCompleted {
				d := *s.rows[i].Item.Detail
				code := 0
				d.Output, d.ExitCode = "ok  \tdemo/calendar\t0.41s", &code
				s.rows[i].Item.Detail = &d
			}
			row := s.rows[i]
			h.stream(s, protocol.SessionStreamEvent{Type: protocol.StreamTimeline, Row: &row})
		}
	}
	for _, q := range s.PendingQuestions {
		q.Resolved = true
		h.stream(s, protocol.SessionStreamEvent{Type: protocol.StreamQuestionResolved, Question: &q})
	}
	s.PendingPermissions, s.PendingQuestions = nil, nil
}

// create starts a session of the user in a project.
func (h *Host) create(project, title, prompt string, files []protocol.SessionAttachment) *session {
	if i := slices.IndexFunc(h.projects, func(p protocol.Project) bool { return p.ID == project }); i < 0 {
		project = h.projects[0].ID
	}
	if title == "" {
		title = protocol.PreviewText(prompt)
	}
	if title == "" {
		title = h.w.host
	}
	s := h.session(project, title, "main", time.Now())
	h.push(protocol.MsgWorkspaceUpdateEvent, h.workspaces[len(h.workspaces)-1])
	h.note(s)
	h.changed(s)
	if prompt != "" {
		h.send(s, protocol.SendSessionMessageRequest{Text: prompt, Attachments: files})
	}
	return s
}

// refusal is why the host does not do what it is asked.
type refusal string

func (r refusal) Error() string { return string(r) }

// asks reports whether a request of this kind only reads.
func asks(kind string) bool {
	kind = strings.TrimSuffix(strings.TrimSuffix(kind, ".request"), "_request")
	last := kind[strings.LastIndexByte(kind, '.')+1:]
	if strings.HasPrefix(last, "get_") || strings.HasPrefix(last, "list_") || strings.HasPrefix(kind, "fetch_") {
		return true
	}
	_, ok := readers[last]
	return ok
}

// readers are how the names of requests end that only read.
var readers = map[string]struct{}{
	"list": {}, "get": {}, "status": {}, "read": {}, "search": {}, "messages": {}, "snapshot": {},
	"history": {}, "templates": {}, "operations": {}, "staff": {}, "reports": {}, "standings": {},
	"runs": {}, "running": {}, "branches": {}, "commits": {}, "info": {}, "logs": {}, "activity": {},
	"files": {}, "brief": {}, "runtime": {}, "recent": {}, "suggestions": {}, "checks": {},
	"accounts": {}, "events": {},
}

// running is how many sessions work and wait for nobody.
func (h *Host) running() (n int) {
	for _, s := range h.sessions {
		if s.ActiveTurnID != "" && len(s.PendingPermissions)+len(s.PendingQuestions) == 0 {
			n++
		}
	}
	return n
}

// answer does what a request asks for.
func (h *Host) answer(kind string, data []byte) (any, error) {
	read := func(into any) { _ = jsonv2.Unmarshal(data, into, jsonv1.DefaultOptionsV1()) }
	of := func() *session {
		var in struct {
			SessionID string `json:"sessionId"`
		}
		read(&in)
		return h.find(in.SessionID)
	}
	switch kind {
	case protocol.MsgDirectoryChangesReq:
		sessions := make([]protocol.SessionSnapshot, len(h.sessions))
		for i, s := range h.sessions {
			sessions[i] = s.SessionSnapshot
		}
		return protocol.DirectoryChangesResponse{Mode: protocol.DirectoryModeSnapshot, Cursor: protocol.DirectoryCursor{Epoch: "demo", Seq: h.seq}, Projects: h.projects, Workspaces: h.workspaces, Sessions: sessions}, nil
	case protocol.MsgProjectListReq:
		return h.projects, nil
	case protocol.MsgProjectIconReq:
		var in protocol.ProjectIconRequest
		read(&in)
		return demoProjectIcon(in.ProjectID), nil
	case protocol.MsgFetchWorkspacesReq:
		return h.workspaces, nil
	case protocol.MsgProvidersListReq:
		return []protocol.ProviderSnapshotEntry{{Provider: provider, Label: "Kaji Demo", Status: protocol.ProviderStatusReady, Enabled: true, Source: "builtin", DefaultModeID: "default",
			Models: []protocol.AgentModelDefinition{{Provider: provider, ID: model, Label: "Kaji Demo", IsDefault: true, IsSelectable: true}},
			Modes:  []protocol.SessionMode{{ID: "default", Label: "Default"}}}}, nil
	case protocol.MsgTimelineSetSubscriptionReq:
		var in protocol.SetTimelineSubscriptionRequest
		read(&in)
		return protocol.SetTimelineSubscriptionResponse{SubscriptionID: "demo-timeline", SessionIDs: in.SessionIDs}, nil
	case protocol.MsgSessionEventsSetSubscriptionReq:
		return protocol.SetSessionEventsSubscriptionResponse{SubscriptionID: "demo-events"}, nil
	case protocol.MsgUnsubscribeReq:
		return protocol.SubscriptionReleaseResponse{Released: true, OK: true}, nil
	case protocol.MsgFetchTimelineReq:
		if s := of(); s != nil {
			return s.page(), nil
		}
	case protocol.MsgFetchSessionReq:
		if s := of(); s != nil {
			return s.SessionSnapshot, nil
		}
	case protocol.MsgClearSessionAttentionReq:
		var in protocol.ClearSessionAttentionRequest
		read(&in)
		out := protocol.ClearSessionAttentionResponse{SessionID: in.SessionID}
		for _, id := range in.SessionID {
			// What waits for an answer goes on waiting, however often it is looked at.
			if s := h.find(id); s != nil && s.AttentionRequired && s.ActiveTurnID == "" {
				s.AttentionRequired, s.AttentionReason, s.AttentionTimestamp = false, "", nil
				h.changed(s)
				out.Sessions = append(out.Sessions, s.SessionSnapshot)
			}
		}
		return out, nil
	case protocol.MsgWorkspaceDoneSetReq:
		var in protocol.WorkspaceDoneRequest
		read(&in)
		for i := range h.workspaces {
			if w := &h.workspaces[i]; w.ID == in.WorkspaceID {
				w.DoneMark, w.Sequence = in.Stamp, h.next()
				h.push(protocol.MsgWorkspaceUpdateEvent, *w)
				return *w, nil
			}
		}
	case protocol.MsgSendSessionMsgReq:
		var in protocol.SendSessionMessageRequest
		read(&in)
		if s := h.find(in.SessionID); s != nil {
			h.settle(s, protocol.ToolCallCanceled)
			h.send(s, in)
			return s.SessionSnapshot, nil
		}
	case protocol.MsgAbortSessionReq:
		if s := of(); s != nil {
			h.stop(s)
			return struct{}{}, nil
		}
	case protocol.MsgPermissionRespReq:
		var in protocol.PermissionResponseRequest
		read(&in)
		if s := h.find(in.SessionID); s != nil && len(s.PendingPermissions) > 0 && s.PendingPermissions[0].ID == in.PermissionID {
			if in.Decision == protocol.PermissionDeny {
				h.settle(s, protocol.ToolCallCanceled)
				h.start(s, say(h.w.loginDenied)...)
			} else {
				h.settle(s, protocol.ToolCallCompleted)
				h.start(s, say(h.w.loginDone)...)
			}
			return struct{}{}, nil
		}
	case protocol.MsgSessionQuestionAnswerReq:
		var in protocol.QuestionAnswerRequest
		read(&in)
		if s := h.find(in.SessionID); s != nil && len(s.PendingQuestions) > 0 && s.PendingQuestions[0].ID == in.QuestionID {
			h.settle(s, protocol.ToolCallCompleted)
			var chosen []string
			for _, a := range in.Answers {
				chosen = append(chosen, a)
			}
			slices.Sort(chosen)
			h.start(s, say(fmt.Sprintf(h.w.chose, strings.Join(chosen, ", ")))...)
			return struct{}{}, nil
		}
	case protocol.MsgCreateWorkspaceReq:
		var in protocol.CreateWorkspaceRequest
		read(&in)
		s := h.create(in.ProjectID, in.Title, in.InitialPrompt, in.InitialAttachments)
		return protocol.CreateWorkspaceResponse{Workspace: h.workspaces[len(h.workspaces)-1], Session: &s.SessionSnapshot}, nil
	case protocol.MsgCheckoutStatusReq:
		var in struct {
			Cwd string `json:"cwd"`
		}
		read(&in)
		for _, w := range h.workspaces {
			if w.Cwd == in.Cwd {
				return *w.CheckoutStatus, nil
			}
		}
		return protocol.CheckoutStatus{Cwd: in.Cwd}, nil
	case protocol.MsgCheckoutDiffReq:
		var in protocol.CheckoutDiffRequest
		read(&in)
		return diff(in.Cwd, in.Mode), nil
	case protocol.MsgCheckoutDiffSubscribeReq:
		var in protocol.CheckoutDiffSubscribeRequest
		read(&in)
		return protocol.CheckoutDiffSubscribeResponse{SubscriptionID: in.SubscriptionID, Diff: diff(in.Cwd, in.Mode)}, nil
	case protocol.MsgFileListReq, protocol.MsgFileReadReq, protocol.MsgFileVersionReq, protocol.MsgFileSearchReq, protocol.MsgFileSubscribeReq:
		var in struct {
			Cwd            string `json:"cwd"`
			Path           string `json:"path"`
			Query          string `json:"query"`
			SubscriptionID string `json:"subscriptionId"`
		}
		read(&in)
		switch kind {
		case protocol.MsgFileReadReq:
			f, ok := h.read(in.Cwd, in.Path)
			if !ok {
				return nil, refusal("not found")
			}
			return f, nil
		case protocol.MsgFileVersionReq:
			return h.version(in.Cwd, in.Path), nil
		case protocol.MsgFileSubscribeReq:
			return protocol.FileSubscribeResponse{SubscriptionID: cmp.Or(in.SubscriptionID, "demo-file"), Initial: h.version(in.Cwd, in.Path)}, nil
		}
		return h.list(in.Cwd, in.Query), nil
	case protocol.MsgFileUnsubscribeReq:
		return nil, nil
	case protocol.MsgDaemonStatusReq:
		return protocol.DaemonStatus{ServerID: ID, StartedAt: h.started, UptimeSec: int64(time.Since(h.started).Seconds()), Sessions: len(h.sessions), RunningSessions: h.running()}, nil
	default:
		if asks(kind) {
			return nil, nil // the zero value of whatever the app reads: there is none of it here
		}
		return nil, refusal(h.w.cannot)
	}
	return nil, refusal("not found")
}

// page is the whole timeline, which is short.
func (s *session) page() protocol.FetchTimelineResponse {
	return protocol.FetchTimelineResponse{SessionID: s.ID, Epoch: s.Epoch, Rows: slices.Clone(s.rows), LastSequence: s.LastSequence, Direction: protocol.TimelineDirectionTail,
		StartCursor: &protocol.TimelineCursor{Epoch: s.Epoch, Seq: 1}, EndCursor: &protocol.TimelineCursor{Epoch: s.Epoch, Seq: s.LastSequence}}
}

// info is what the host says of itself on every connection. It has no version, being a part of the app.
func (h *Host) info() protocol.ServerInfoPayload {
	return protocol.ServerInfoPayload{Status: "server_info", ServerID: ID, Hostname: h.w.host, ProtocolVersion: protocol.ProtocolVersion, MinProtocolVersion: protocol.MinProtocolVersion, OS: "darwin", Arch: "arm64", HomeDir: root, Generation: 1,
		Features: protocol.ServerFeatures{OwnedSubscriptions: true, DirectorySync: true, SelectiveSessionTimeline: true, WholeTurnTimeline: true, Worktrees: true, ProjectIcons: true},
		Access:   &protocol.SessionAccess{PrincipalID: "demo", Permissions: []protocol.DaemonPermission{protocol.PermDaemonRead, protocol.PermWorkspaceRead, protocol.PermWorkspaceWrite, protocol.PermWorkspaceManage}}}
}

// ID is the identity of the demo computer.
const ID = "demo"

func demoProjectIcon(id string) protocol.ProjectIconResponse {
	switch id {
	case "calendar":
		return protocol.ProjectIconResponse{
			Path:     "public/favicon.svg",
			MimeType: protocol.ProjectIconSVG,
			Data:     []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" rx="7" fill="#2563eb"/><rect x="7" y="10" width="18" height="15" rx="3" fill="#ffffff"/><rect x="7" y="10" width="18" height="5" rx="2" fill="#93c5fd"/><rect x="11" y="7" width="2.5" height="5" rx="1.25" fill="#ffffff"/><rect x="18.5" y="7" width="2.5" height="5" rx="1.25" fill="#ffffff"/><circle cx="12.5" cy="19.5" r="1.6" fill="#2563eb"/><circle cx="19.5" cy="19.5" r="1.6" fill="#2563eb"/></svg>`),
		}
	case "shop":
		return protocol.ProjectIconResponse{
			Path:     "public/logo.svg",
			MimeType: protocol.ProjectIconSVG,
			Data:     []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" rx="7" fill="#d97706"/><path d="M9 12h14l-1.4 12.5a2 2 0 0 1-2 1.8h-7.2a2 2 0 0 1-2-1.8L9 12Z" fill="#ffffff"/><path d="M12.5 12V10a3.5 3.5 0 0 1 7 0v2" fill="none" stroke="#fef3c7" stroke-width="2.2" stroke-linecap="round"/></svg>`),
		}
	default:
		return protocol.ProjectIconResponse{}
	}
}

type frame struct {
	kind websocket.MessageType
	data []byte
}

// conn is one connection. What the host sends waits in it until the app reads.
type conn struct {
	host *Host
	done chan struct{}
	once sync.Once

	mu    sync.Mutex
	queue []frame
	head  int
	ready chan struct{}
}

func (c *conn) end() { c.once.Do(func() { close(c.done) }) }

func (c *conn) put(e protocol.Envelope) {
	if data, err := jsonv2.Marshal(e, jsonv1.DefaultOptionsV1()); err == nil {
		c.send(websocket.MessageText, data)
	}
}

func (c *conn) send(kind websocket.MessageType, data []byte) {
	c.mu.Lock()
	c.queue = append(c.queue, frame{kind, data})
	c.mu.Unlock()
	select {
	case c.ready <- struct{}{}:
	default:
	}
}

func (c *conn) session(m protocol.SessionMessage, data any) {
	m.Data, _ = jsonv2.Marshal(data, jsonv1.DefaultOptionsV1())
	payload, _ := jsonv2.Marshal(m, jsonv1.DefaultOptionsV1())
	c.put(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: payload})
}

func (c *conn) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	for {
		c.mu.Lock()
		if c.head < len(c.queue) {
			f := c.queue[c.head]
			c.queue[c.head] = frame{}
			c.head++
			if c.head == len(c.queue) {
				c.queue = c.queue[:0]
				c.head = 0
			}
			c.mu.Unlock()
			return f.kind, f.data, nil
		}
		c.mu.Unlock()
		select {
		case <-c.ready:
		case <-c.done:
			return 0, nil, io.EOF
		case <-ctx.Done():
			return 0, nil, ctx.Err()
		}
	}
}

func (c *conn) Write(_ context.Context, kind websocket.MessageType, data []byte) error {
	select {
	case <-c.done:
		return io.ErrClosedPipe
	default:
	}
	if kind == websocket.MessageBinary {
		c.download(data)
		return nil
	}
	var e protocol.Envelope
	if err := jsonv2.Unmarshal(data, &e, jsonv1.DefaultOptionsV1()); err != nil {
		return nil
	}
	h := c.host
	h.mu.Lock()
	defer h.mu.Unlock()
	switch e.Type {
	case protocol.EnvelopeHello:
		payload, _ := jsonv2.Marshal(h.info(), jsonv1.DefaultOptionsV1())
		c.put(protocol.Envelope{Type: protocol.EnvelopeStatus, Payload: payload})
	case protocol.EnvelopePing:
		c.put(protocol.Envelope{Type: protocol.EnvelopePong, Timestamp: e.Timestamp})
	case protocol.EnvelopeSession:
		var in protocol.SessionMessage
		if jsonv2.Unmarshal(e.Payload, &in, jsonv1.DefaultOptionsV1()) != nil || in.RequestID == "" {
			return nil
		}
		out, err := h.answer(in.Type, in.Data)
		if err != nil {
			c.session(protocol.SessionMessage{Type: protocol.MsgRPCError, RequestID: in.RequestID, Error: err.Error()}, nil)
			return nil
		}
		c.session(protocol.SessionMessage{Type: "answer", RequestID: in.RequestID}, out)
	}
	return nil
}

func (c *conn) Close(websocket.StatusCode, string) error {
	c.end()
	c.host.mu.Lock()
	delete(c.host.conns, c)
	c.host.mu.Unlock()
	return nil
}
