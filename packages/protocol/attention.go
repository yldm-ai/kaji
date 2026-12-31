package protocol

import (
	"bytes"
	"cmp"
	"errors"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/cloudflare/ahocorasick"
	jsonv2 "github.com/go-json-experiment/json"
)

// Attention, presence and notification routing messages (Paseo-compatible names).
const (
	// MsgClientHeartbeat is a fire-and-forget presence report; the daemon sends no response.
	MsgClientHeartbeat = "client_heartbeat"

	MsgClearSessionAttentionReq    = "clear_session_attention"
	MsgClearSessionAttentionResp   = "clear_session_attention_response"
	MsgWorkspaceClearAttentionReq  = "workspace.clear_attention.request"
	MsgWorkspaceClearAttentionResp = "workspace.clear_attention.response"
	MsgWorkspaceMarkUnreadReq      = "workspace.mark_unread.request"
	MsgWorkspaceMarkUnreadResp     = "workspace.mark_unread.response"

	MsgSessionAttentionEvent  = "session_attention_required"
	MsgTerminalAttentionEvent = "terminal_attention_required"
	// MsgAutomationAttentionEvent carries an AutomationAttentionEvent.
	MsgAutomationAttentionEvent = "automation_attention_required"
)

const (
	MsgAutomationSeenReq  = "automation.seen.request"
	MsgAutomationSeenResp = "automation.seen.response"

	// automation.alerts lists the AutomationAlerts of the daemon.
	MsgAutomationAlertsReq  = "automation.alerts.request"
	MsgAutomationAlertsResp = "automation.alerts.response"
)

// Attention reasons carried by SessionSnapshot.AttentionReason. Permission and question prompts keep their historical "permission:<tool>" and "question:<kind>" forms; AttentionKind folds them into AttentionPermission.
const (
	AttentionFinished   = "finished"
	AttentionError      = "error"
	AttentionPermission = "permission"
	// AttentionBack is only sent, never stored: the snooze of the session's workspace is over. An app that does not know it shows nothing.
	AttentionBack = "back"
)

// Terminal attention reasons.
const (
	TerminalAttentionNeedsInput = "needs_input"
	TerminalAttentionFinished   = "finished"
)

// AttentionKind maps a stored AttentionReason to "finished", "error" or "permission" ("" when none).
func AttentionKind(reason string) string {
	switch {
	case reason == AttentionFinished:
		return AttentionFinished
	case reason == AttentionError:
		return AttentionError
	case reason == AttentionPermission, strings.HasPrefix(reason, "permission:"), strings.HasPrefix(reason, "question:"):
		return AttentionPermission
	}
	return ""
}

// ClientHeartbeat reports where a client's user is looking, so the daemon can route notifications to the right device and skip the ones the user is already watching.
type ClientHeartbeat struct {
	DeviceType       string `json:"deviceType"` // "web" | "mobile" | "desktop"
	FocusedSessionID string `json:"focusedSessionId,omitempty"`
	// SplitSessionID is a second session on screen, in Kaji's split pane beside the focused one; it counts as watched too.
	SplitSessionID         string     `json:"splitSessionId,omitempty"`
	FocusedTerminalID      string     `json:"focusedTerminalId,omitempty"`
	LastActivityAt         time.Time  `json:"lastActivityAt"`
	AppVisible             bool       `json:"appVisible"`
	AppVisibilityChangedAt *time.Time `json:"appVisibilityChangedAt,omitempty"`
}

// SessionIDList decodes either a single session ID string or an array of IDs, as Paseo's clear_agent_attention accepts both.
type SessionIDList []string

func (l *SessionIDList) UnmarshalJSON(b []byte) error {
	switch firstNonSpaceByte(b) {
	case '"', 'n':
		var one string
		if err := jsonv2.Unmarshal(b, &one, protoJSONUnmarshalOpts); err == nil {
			if one == "" {
				*l = nil
			} else {
				*l = SessionIDList{one}
			}
			return nil
		}
	case '[':
		var many []string
		if err := jsonv2.Unmarshal(b, &many, protoJSONUnmarshalOpts); err == nil {
			*l = many
			return nil
		}
	}
	return errors.New("sessionId must be a string or an array of strings")
}

// ClearSessionAttentionRequest acknowledges unread finish/error attention on one or more sessions.
type ClearSessionAttentionRequest struct {
	SessionID SessionIDList `json:"sessionId"`
}

// ClearSessionAttentionResponse returns the sessions after their attention was cleared.
type ClearSessionAttentionResponse struct {
	SessionID SessionIDList     `json:"sessionId"`
	Sessions  []SessionSnapshot `json:"sessions"`
}

// WorkspaceClearAttentionRequest marks every session of the workspace as read.
type WorkspaceClearAttentionRequest struct {
	WorkspaceID string `json:"workspaceId"`
}

// WorkspaceClearAttentionResponse lists the sessions whose attention was cleared.
type WorkspaceClearAttentionResponse struct {
	WorkspaceID       string   `json:"workspaceId"`
	ClearedSessionIDs []string `json:"clearedSessionIds"`
}

// WorkspaceMarkUnreadRequest restores unread attention on the workspace's most recently updated settled session.
type WorkspaceMarkUnreadRequest struct {
	WorkspaceID string `json:"workspaceId"`
}

// WorkspaceMarkUnreadResponse names the session that was marked unread.
type WorkspaceMarkUnreadResponse struct {
	WorkspaceID     string `json:"workspaceId"`
	MarkedSessionID string `json:"markedSessionId"`
}

// AttentionNotification is the title, body and routing data a client shows (or a push carries) for an attention event.
type AttentionNotification struct {
	Title string         `json:"title"`
	Body  string         `json:"body"`
	Data  map[string]any `json:"data,omitempty"`
	// Action, when set, is what the notification lets the user answer without opening the session; the daemon sets it only where answering from a notification is safe (see NotificationAction).
	Action *NotificationAction `json:"action,omitempty"`
}

// SessionNotificationID names a session's attention notification on every client and push device, so a later notification replaces it and a dismissal retires it.
func SessionNotificationID(sessionID string) string { return "session:" + sessionID }

// TerminalNotificationID names a terminal's attention notification, as SessionNotificationID does a session's.
func TerminalNotificationID(workspaceID, terminalID string) string {
	return "terminal:" + workspaceID + ":" + terminalID
}

// AutomationNotificationID is the notification ID of a schedule or workflow.
func AutomationNotificationID(kind, id string) string {
	return "automation:" + kind + ":" + id
}

// Notification action kinds (Cindy's notification actions).
const (
	// NotificationActionPermission offers Allow once and Deny for the one pending permission request.
	NotificationActionPermission = "permission"
	// NotificationActionQuestion offers the options of the one pending question, and a reply.
	NotificationActionQuestion = "question"
	// NotificationActionReply offers a reply to a finished session.
	NotificationActionReply = "reply"
)

// Limits on a question notification's option buttons: past them the notification offers only a reply.
const (
	NotificationActionMaxOptions     = 8
	NotificationActionMaxOptionRunes = 80
)

// NotificationAction is the structured action a notification carries. RequestID names the permission or question it answers, so an answer to a request already resolved elsewhere does nothing (the first decision wins). OperationText is a permission's full operation, verbatim, which the notification body ends with and which a client must find unchanged on the pending request before it allows it.
type NotificationAction struct {
	Kind          string   `json:"kind"`
	RequestID     string   `json:"requestId,omitempty"`
	OperationText string   `json:"operationText,omitempty"`
	Options       []string `json:"options,omitempty"`
	// OptionsOnly means a question takes one of its options and no reply in the user's own words.
	OptionsOnly bool `json:"optionsOnly,omitempty"`
}

// NotificationActionCategory is the push category (Expo's categoryId) that shows a kind's buttons on mobile.
func NotificationActionCategory(kind string) string {
	switch kind {
	case NotificationActionPermission, NotificationActionQuestion, NotificationActionReply:
		return "session-" + kind
	}
	return ""
}

// PermissionOperationText is a permission request's operation as a notification shows it in full: the command, else the file path, else "" for a request only the app can show. The daemon writing a notification and a client checking a press use this one function, so they always agree.
func PermissionOperationText(p SessionPermissionRequest) string {
	if c := strings.TrimSpace(p.Command); c != "" {
		return c
	}
	return strings.TrimSpace(p.FilePath)
}

// GlanceableOperationLimit is the longest operation a notification or a Live Activity shows in full; a longer one gets no Allow button, as the user could not read all of what they allow.
const GlanceableOperationLimit = 220

// highRiskCommand matches commands never offered to allow outside the app (Cindy's notification actions): deleting recursively or by force, running as root, rewriting history, wiping disks and running downloads in a shell. Options may come before the subcommand and before or after the operands, and a command may go on in the next line. These are approved in the app only.
var highRiskCommand = regexp.MustCompile(`(?is)((^|[^\w-])rm\b[^|;&]*\s["']?-(-r|-f|[a-z]*[rf])|\bfind\b[^|;&]*\s-(delete\b|exec(dir)?\s+(\S*/)?rm\b)|\bsudo\b|\bdoas\b|\bmkfs|\bdd\s+if=|\bshutdown\b|\breboot\b|\bgit\b[^|;&]*\spush\b.*(--force|\s-[a-z]*f|\s\+)|\bgit\b[^|;&]*\sreset\b[^|;&]*\s--hard\b|\bgit\b[^|;&]*\sclean\b[^|;&]*\s-(-force|[a-z]*f)|\b(chmod|chown)\b[^|;&]*\s-(-recursive|[a-z]*R)|\b(curl|wget)\b.*\|\s*((\S*/)?env\s+)?(\S*/)?(ba|da|fi|k|z)?sh\b|\b((ba|da|fi|k|z)?sh|eval|source)\b[^|;&]*(\$\(|<\(|\x60)\s*(\S*/)?(curl|wget)\b|>\s*/dev/(sd|disk|nvme|hd)|:\(\)\s*\{)`)

var (
	highRiskCommandPatterns = []string{
		"rm", "reboot", "find", "sudo", "shutdown", "dd", "doas",
		"mkfs", "git", "chmod", "chown", "curl", "wget", "/dev/", ":(",
	}
	highRiskCommandMaxLen  = maxPatternLen(highRiskCommandPatterns)
	highRiskCommandMatcher = sync.OnceValue(func() *ahocorasick.Matcher {
		return ahocorasick.NewStringMatcher(highRiskCommandPatterns)
	})
)

func maybeHighRiskCommand(op string) bool {
	return ahocorasickContainsStringFoldASCII(highRiskCommandMatcher(), op, highRiskCommandMaxLen)
}

// GlanceablePermission returns the permission session a waits on and its operation, when it may be answered at a glance, from a notification or the Lock Screen: it is the only request pending, so a press cannot answer a different one, it has a plain operation short enough to show in full and not high-risk, and auto mode did not hand it to the user for a reason, which only the app shows.
func GlanceablePermission(a SessionSnapshot) (p SessionPermissionRequest, op string, ok bool) {
	if len(a.PendingPermissions) != 1 || len(a.PendingQuestions) != 0 {
		return p, "", false
	}
	p = a.PendingPermissions[0]
	if p.AutoReview != nil && p.AutoReview.Source != AutoReviewSourceUnavailable {
		return p, "", false
	}
	op = PermissionOperationText(p)
	if op == "" || utf8.RuneCountInString(op) > GlanceableOperationLimit {
		return p, op, false
	}
	if !maybeHighRiskCommand(op) {
		return p, op, true
	}
	return p, op, !highRiskCommand.MatchString(op)
}

// SessionAttentionEvent tells clients a session finished, failed or asked for permission. ShouldNotify is true only for the one client the daemon picked to show an in-app/OS notification.
type SessionAttentionEvent struct {
	SessionID    string                `json:"sessionId"`
	WorkspaceID  string                `json:"workspaceId,omitempty"`
	Reason       string                `json:"reason"`
	Timestamp    time.Time             `json:"timestamp"`
	ShouldNotify bool                  `json:"shouldNotify"`
	Notification AttentionNotification `json:"notification"`
	// Muted is set when the session or its workspace is muted: a client then shows the notification only for a prompt, and only while its MutedAllowUrgent preference is on.
	Muted bool `json:"muted,omitempty"`
}

// TerminalAttentionEvent tells clients an agent CLI running in a terminal needs input or finished.
type TerminalAttentionEvent struct {
	ServerID     string `json:"serverId,omitempty"`
	TerminalID   string `json:"terminalId"`
	WorkspaceID  string `json:"workspaceId,omitempty"`
	Cwd          string `json:"cwd,omitempty"`
	Reason       string `json:"reason"`
	Title        string `json:"title"`
	Body         string `json:"body"`
	ShouldNotify bool   `json:"shouldNotify"`
	// Muted is set when the terminal's workspace is muted, as SessionAttentionEvent.Muted.
	Muted bool `json:"muted,omitempty"`
}

// Kinds of an automation, for AutomationAttentionEvent and AutomationNotificationID.
const (
	AutomationSchedule = "schedule"
	AutomationWorkflow = "workflow"
	// AutomationBot is a bot, which has an alert for its Held only.
	AutomationBot = "bot"
)

// AutomationAttentionEvent tells clients that a schedule or a workflow, which may have no session to show it, failed or waits for an approval.
type AutomationAttentionEvent struct {
	ServerID string `json:"serverId,omitempty"`
	Kind     string `json:"kind"` // AutomationSchedule | AutomationWorkflow | AutomationBudget
	ID       string `json:"id"`   // of the schedule or workflow, or the day of the budget
	RunID    string `json:"runId,omitempty"`
	Reason   string `json:"reason"` // AttentionError | AttentionPermission | AttentionBudget
	Name     string `json:"name"`
	// Title and Body are the texts of a push notification.
	Title        string `json:"title"`
	Body         string `json:"body"`
	ShouldNotify bool   `json:"shouldNotify"`
	// Spend is what was spent, for AutomationBudget.
	Spend *AutomationSpend `json:"spend,omitempty"`
}

// AutomationSeenRequest says that the user has seen how the runs of a schedule or a workflow ended, or what a bot holds; one of the three is set.
type AutomationSeenRequest struct {
	ScheduleID string `json:"scheduleId,omitempty"`
	WorkflowID string `json:"workflowId,omitempty"`
	// BotID goes with the Address of its Bot.Held.
	BotID   string `json:"botId,omitempty"`
	Address string `json:"address,omitempty"`
}

// AutomationAlert is a schedule or a workflow that failed while nobody looked, or that waits for an approval, or a bot that has no project for what it is asked. No session of a workspace shows it.
type AutomationAlert struct {
	// Automation is AutomationSchedule, AutomationWorkflow or AutomationBot, and ID that of the schedule, the workflow or the bot.
	Automation string `json:"automation"`
	ID         string `json:"id"`
	// RunID is the Address of what an AutomationBot holds.
	RunID  string `json:"runId,omitempty"`
	Name   string `json:"name"`
	Reason string `json:"reason"` // AttentionError | AttentionPermission
	// Text is what is asked, the error, or the Source of what a bot holds.
	Text string    `json:"text,omitempty"`
	At   time.Time `json:"at"`
}

// AutomationAlerts are what the schedules, the runs of the workflows and the bots need the user for: what waits first, then the others, the newest first. A workflow that failed several times is one alert.
func AutomationAlerts(schedules []Schedule, runs []WorkflowRun, bots []Bot) []AutomationAlert {
	var out []AutomationAlert
	for i := range bots {
		b := &bots[i]
		if h := b.Held; h.Address != "" {
			out = append(out, AutomationAlert{Automation: AutomationBot, ID: b.ID, RunID: h.Address, Name: cmp.Or(b.Name, b.Handle, b.ID), Reason: AttentionError, Text: h.Source, At: h.At})
		}
	}
	for i := range schedules {
		sc := &schedules[i]
		if t := sc.Trouble; t != nil {
			out = append(out, AutomationAlert{Automation: AutomationSchedule, ID: sc.ID, RunID: t.RunID, Name: cmp.Or(sc.Name, sc.ID), Reason: AttentionError, Text: t.Error, At: t.At})
		}
	}
	failed := map[string]int{}
	for i := range runs {
		r := &runs[i]
		a := AutomationAlert{Automation: AutomationWorkflow, ID: r.WorkflowID, RunID: r.ID, Name: cmp.Or(r.Name, r.WorkflowID), At: r.StartedAt}
		switch {
		case r.Status == "waiting_gate":
			a.Reason = AttentionPermission
			if r.PendingGate != nil {
				a.Text = r.PendingGate.Prompt
			}
			out = append(out, a)
		case r.Unseen:
			a.Reason, a.Text = AttentionError, r.Error
			if r.FinishedAt != nil {
				a.At = *r.FinishedAt
			}
			if at, ok := failed[a.ID]; !ok {
				failed[a.ID] = len(out)
				out = append(out, a)
			} else if a.At.After(out[at].At) {
				out[at] = a
			}
		}
	}
	slices.SortStableFunc(out, CompareAutomationAlerts)
	return out
}

// CompareAutomationAlerts orders two alerts as AutomationAlerts lists them.
func CompareAutomationAlerts(a, b AutomationAlert) int {
	if waits := a.Reason == AttentionPermission; waits != (b.Reason == AttentionPermission) {
		if waits {
			return -1
		}
		return 1
	}
	return b.At.Compare(a.At)
}

// --- Notification preferences ---

// NotificationEventPreferences toggles each notifying event.
type NotificationEventPreferences struct {
	SessionPermission  bool `json:"sessionPermission"`
	SessionError       bool `json:"sessionError"`
	SessionFinished    bool `json:"sessionFinished"`
	TerminalNeedsInput bool `json:"terminalNeedsInput"`
	TerminalFinished   bool `json:"terminalFinished"`
}

// NotificationPluginPreferences toggles plugin notifications.
type NotificationPluginPreferences struct {
	Enabled bool     `json:"enabled"`
	Muted   []string `json:"muted"`
}

// Built-in notification sounds. NotificationSoundSystem leaves the sound to the system notification; the others the app bundles, for the notification to play where the platform plays an app's own sounds, else the app plays them itself. Any other NotificationPreferences.Sound is the path of a sound file (WAV, AAC/M4A or MP3), which the app plays itself.
const (
	NotificationSoundSystem = "system"
	NotificationSoundChime  = "chime"
	NotificationSoundBell   = "bell"
	NotificationSoundPop    = "pop"
)

// DefaultNotificationVolume is the volume the app plays notification sounds at when it plays them itself.
const DefaultNotificationVolume = 0.8

// NotificationPreferences says which events notify a device (per push device on the daemon, per app install locally). Sound and Volume apply to the app's own notifications only, Volume where the app plays the sound itself. MutedAllowUrgent lets permission and question prompts (and terminals asking for input) of a muted workspace or session still notify.
type NotificationPreferences struct {
	Enabled          bool                          `json:"enabled"`
	Events           NotificationEventPreferences  `json:"events"`
	Plugins          NotificationPluginPreferences `json:"plugins"`
	Sound            string                        `json:"sound"`
	Volume           float64                       `json:"volume"`
	MutedAllowUrgent bool                          `json:"mutedAllowUrgent"`
}

// NotificationSoundIsBuiltin reports whether sound names one of the app's built-in sounds rather than a file.
func NotificationSoundIsBuiltin(sound string) bool {
	switch sound {
	case NotificationSoundChime, NotificationSoundBell, NotificationSoundPop:
		return true
	}
	return false
}

// DefaultNotificationPreferences matches Paseo's defaults: permission, error and terminal-input events notify, finishes do not.
func DefaultNotificationPreferences() NotificationPreferences {
	return NotificationPreferences{
		Enabled: true,
		Events: NotificationEventPreferences{
			SessionPermission:  true,
			SessionError:       true,
			SessionFinished:    false,
			TerminalNeedsInput: true,
			TerminalFinished:   false,
		},
		Plugins:          NotificationPluginPreferences{Enabled: true, Muted: []string{}},
		Sound:            NotificationSoundSystem,
		Volume:           DefaultNotificationVolume,
		MutedAllowUrgent: true,
	}
}

// ParseNotificationPreferences decodes possibly partial preferences JSON, filling every missing field from the defaults. Empty or invalid input yields the defaults.
func ParseNotificationPreferences(raw []byte) NotificationPreferences {
	out := DefaultNotificationPreferences()
	var in struct {
		Enabled *bool `json:"enabled"`
		Events  *struct {
			SessionPermission  *bool `json:"sessionPermission"`
			SessionError       *bool `json:"sessionError"`
			SessionFinished    *bool `json:"sessionFinished"`
			TerminalNeedsInput *bool `json:"terminalNeedsInput"`
			TerminalFinished   *bool `json:"terminalFinished"`
		} `json:"events"`
		Plugins *struct {
			Enabled *bool    `json:"enabled"`
			Muted   []string `json:"muted"`
		} `json:"plugins"`
		Sound            *string  `json:"sound"`
		Volume           *float64 `json:"volume"`
		MutedAllowUrgent *bool    `json:"mutedAllowUrgent"`
	}
	if len(raw) == 0 || jsonv2.Unmarshal(raw, &in, protoJSONUnmarshalOpts) != nil {
		return out
	}
	set := func(dst *bool, src *bool) {
		if src != nil {
			*dst = *src
		}
	}
	set(&out.Enabled, in.Enabled)
	set(&out.MutedAllowUrgent, in.MutedAllowUrgent)
	if e := in.Events; e != nil {
		set(&out.Events.SessionPermission, e.SessionPermission)
		set(&out.Events.SessionError, e.SessionError)
		set(&out.Events.SessionFinished, e.SessionFinished)
		set(&out.Events.TerminalNeedsInput, e.TerminalNeedsInput)
		set(&out.Events.TerminalFinished, e.TerminalFinished)
	}
	if p := in.Plugins; p != nil {
		set(&out.Plugins.Enabled, p.Enabled)
		if p.Muted != nil {
			out.Plugins.Muted = normalizeMuted(p.Muted)
		}
	}
	if in.Sound != nil {
		if snd := strings.TrimSpace(*in.Sound); snd != "" {
			out.Sound = snd
		}
	}
	if in.Volume != nil && !math.IsNaN(*in.Volume) {
		out.Volume = min(max(*in.Volume, 0), 1)
	}
	return out
}

func normalizeMuted(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, m := range in {
		m = strings.TrimSpace(m)
		if m == "" || seen[m] {
			continue
		}
		seen[m] = true
		out = append(out, m)
	}
	sort.Strings(out)
	return out
}

// NotificationKind identifies what a notification is about, for ShouldDeliver. Muted marks an event of a muted workspace or session.
type NotificationKind struct {
	Kind     string // "session" | "terminal" | "automation" | "plugin"
	Reason   string // session: finished|error|permission|back; terminal: needs_input|finished; automation: error|permission
	PluginID string
	Muted    bool
}

// ShouldDeliver reports whether these preferences let the notification through.
func (p NotificationPreferences) ShouldDeliver(k NotificationKind) bool {
	if !p.Enabled {
		return false
	}
	if k.Muted && !(p.MutedAllowUrgent && k.NotificationUrgent()) {
		return false
	}
	switch k.Kind {
	case "session", "automation":
		switch k.Reason {
		case AttentionPermission:
			return p.Events.SessionPermission
		case AttentionError:
			return p.Events.SessionError
		case AttentionFinished:
			return p.Events.SessionFinished
		case AttentionBack:
			// The user asked for it with the snooze.
			return true
		}
	case "terminal":
		switch k.Reason {
		case TerminalAttentionNeedsInput:
			return p.Events.TerminalNeedsInput
		case TerminalAttentionFinished:
			return p.Events.TerminalFinished
		}
	case "plugin":
		if !p.Plugins.Enabled {
			return false
		}
		for _, m := range p.Plugins.Muted {
			if m == k.PluginID {
				return false
			}
		}
		return true
	}
	return false
}

// --- Notification text ---

const notificationPreviewLimit = 220

type plainMDScratch struct {
	buf []byte
}

var plainMDPool = sync.Pool{
	New: func() any { return &plainMDScratch{} },
}

// NotificationPreview strips markdown, collapses whitespace and truncates text to a notification-sized preview ("" when nothing is left).
func NotificationPreview(text string) string {
	t := PlainMarkdown(text)
	if t == "" {
		return ""
	}
	if len(t) <= notificationPreviewLimit || utf8.RuneCountInString(t) <= notificationPreviewLimit {
		return t
	}
	cutAt := 0
	fullAt := 0
	runes := 0
	for i := range t {
		if runes == notificationPreviewLimit-3 {
			cutAt = i
		}
		if runes == notificationPreviewLimit {
			fullAt = i
			break
		}
		runes++
	}
	cut := strings.TrimRight(t[:cutAt], " ")
	if cut == "" {
		return t[:fullAt]
	}
	return cut + "..."
}

const (
	mdFlagCR uint16 = 1 << iota
	mdFlagTick
	mdFlagTilde
	mdFlagBang
	mdFlagBracket
	mdFlagHash
	mdFlagGT
	mdFlagStar
	mdFlagUnder
	mdFlagLT
	mdFlagLineList
	mdFlagLineRule
)

var mdByteFlags = func() [256]uint16 {
	var t [256]uint16
	t['\r'] = mdFlagCR
	t['`'] = mdFlagTick
	t['~'] = mdFlagTilde
	t['!'] = mdFlagBang
	t['['] = mdFlagBracket
	t['#'] = mdFlagHash
	t['>'] = mdFlagGT
	t['*'] = mdFlagStar
	t['_'] = mdFlagUnder
	t['<'] = mdFlagLT
	return t
}()

func trimASCIISpaceString(s string) string {
	start := 0
	for start < len(s) && isASCIISpace(s[start]) {
		start++
	}
	end := len(s)
	for end > start && isASCIISpace(s[end-1]) {
		end--
	}
	return s[start:end]
}

const (
	mdClassPlain uint8 = iota
	mdClassSpace
	mdClassNL
	mdClassOtherWS
	mdClassMD
	mdClassNonASCII
)

var mdScanClass = func() [256]uint8 {
	var t [256]uint8
	t[' '] = mdClassSpace
	t['\n'] = mdClassNL
	t['\t'] = mdClassOtherWS
	t['\v'] = mdClassOtherWS
	t['\f'] = mdClassOtherWS
	t['\r'] = mdClassOtherWS
	for _, c := range []byte("`~!#[>*_<") {
		t[c] = mdClassMD
	}
	for c := 0x80; c < 256; c++ {
		t[c] = mdClassNonASCII
	}
	return t
}()

func mdLineStartFlags(s string, i int) uint16 {
	c := s[i]
	switch {
	case c == '-' || c == '*':
		return mdFlagLineList | mdFlagLineRule
	case c == '+':
		return mdFlagLineList
	case c == '_':
		return mdFlagLineRule
	case c >= '0' && c <= '9':
		j := i + 1
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
		}
		if j < len(s) && s[j] == '.' {
			return mdFlagLineList
		}
	}
	return 0
}

// scanMarkdownFlags detects in a single pass which markdown constructs may be present in s,
// along with whether s is pure ASCII and whether internal whitespace collapsing or only outer trimming is needed.
func scanMarkdownFlags(s string) (flags uint16, ascii bool, needsCollapse bool, needsTrim bool) {
	ascii = true
	n := len(s)
	i := 0
	seenNonSpace := false

	// Check start of line 0.
	if i < n {
		cl0 := mdScanClass[s[i]]
		if cl0 == mdClassSpace || cl0 == mdClassNL || cl0 == mdClassOtherWS {
			needsTrim = true
			atLineStart := true
			leadSpaces := 0
			for i < n {
				c := s[i]
				if c == ' ' {
					if atLineStart && leadSpaces < 3 {
						leadSpaces++
					} else {
						atLineStart = false
					}
					i++
					continue
				}
				if c == '\n' {
					atLineStart = true
					leadSpaces = 0
					i++
					continue
				}
				if c == '\r' || c == '\t' || c == '\v' || c == '\f' {
					if c == '\r' {
						flags |= mdFlagCR
					}
					atLineStart = false
					i++
					continue
				}
				break
			}
			if i == n {
				return flags, ascii, false, true
			}
			if atLineStart && s[i] < utf8.RuneSelf {
				flags |= mdLineStartFlags(s, i)
			}
		} else if cl0 != mdClassNonASCII {
			flags |= mdLineStartFlags(s, i)
		}
	}

	for i < n {
		c := s[i]
		cl := mdScanClass[c]
		if cl == mdClassPlain {
			seenNonSpace = true
			i++
			for i < n && mdScanClass[s[i]] == mdClassPlain {
				i++
			}
			continue
		}
		if cl == mdClassSpace {
			if i+1 < n {
				nextCl := mdScanClass[s[i+1]]
				if nextCl == mdClassPlain {
					i += 2
					for i < n && mdScanClass[s[i]] == mdClassPlain {
						i++
					}
					continue
				}
				if nextCl >= mdClassMD {
					i++
					continue
				}
			}
		}
		if cl == mdClassMD {
			seenNonSpace = true
			flags |= mdByteFlags[c]
			i++
			continue
		}
		if cl == mdClassNonASCII {
			seenNonSpace = true
			ascii = false
			i++
			continue
		}
		// Whitespace run (multiple spaces, trailing space, newline, or \t/\r/\v/\f).
		runLen := 0
		hadNonSpaceWS := false
		atLineStart := false
		leadSpaces := 0
		for i < n {
			w := s[i]
			if w == ' ' {
				runLen++
				if atLineStart && leadSpaces < 3 {
					leadSpaces++
				} else {
					atLineStart = false
				}
				i++
				continue
			}
			if w == '\n' {
				runLen++
				hadNonSpaceWS = true
				atLineStart = true
				leadSpaces = 0
				i++
				continue
			}
			if w == '\r' || w == '\t' || w == '\v' || w == '\f' {
				runLen++
				hadNonSpaceWS = true
				if w == '\r' {
					flags |= mdFlagCR
				}
				atLineStart = false
				i++
				continue
			}
			break
		}
		if i == n {
			needsTrim = true
			break
		}
		if !seenNonSpace {
			needsTrim = true
		} else if runLen > 1 || hadNonSpaceWS {
			needsCollapse = true
		}
		if atLineStart && s[i] < utf8.RuneSelf {
			flags |= mdLineStartFlags(s, i)
		}
	}
	return flags, ascii, needsCollapse, needsTrim
}

func isRegexSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r'
}

// stripCRLFInPlace replaces "\r\n" with "\n" in place.
func stripCRLFInPlace(b []byte) []byte {
	w := 0
	for r := 0; r < len(b); r++ {
		if b[r] == '\r' && r+1 < len(b) && b[r+1] == '\n' {
			continue
		}
		b[w] = b[r]
		w++
	}
	return b[:w]
}

// stripFencesInPlace removes lines matching `(?m)^\s*(?:```|~~~)[^\n]*$`.
func stripFencesInPlace(b []byte) []byte {
	w := 0
	i := 0
	n := len(b)
	for i < n {
		// From start of line, skip horizontal/vertical regex whitespace (matching ^\s*).
		j := i
		for j < n && isRegexSpace(b[j]) {
			j++
		}
		if j+2 < n && ((b[j] == '`' && b[j+1] == '`' && b[j+2] == '`') || (b[j] == '~' && b[j+1] == '~' && b[j+2] == '~')) {
			// Skip to end of fence line (before '\n').
			j += 3
			for j < n && b[j] != '\n' {
				j++
			}
			i = j
			continue
		}
		// Copy through end of this line (including '\n' if any).
		nl := bytes.IndexByte(b[i:], '\n')
		var end int
		if nl < 0 {
			end = n
		} else {
			end = i + nl + 1
		}
		if w != i {
			copy(b[w:], b[i:end])
		}
		w += end - i
		i = end
	}
	return b[:w]
}

// codeFence is a line that opens a fenced code block: size characters ch.
type codeFence struct {
	ch   byte
	size int
	// info is whether a language or something else follows them.
	info bool
}

// fenceRun returns how many characters of a fence line begins with, 0 for any other line, and what follows them.
func fenceRun(line []byte) (size int, rest []byte) {
	if len(line) < 3 || line[0] != '`' && line[0] != '~' {
		return 0, nil
	}
	n := 1
	for n < len(line) && line[n] == line[0] {
		n++
	}
	if n < 3 {
		return 0, nil
	}
	return n, bytes.TrimSpace(line[n:])
}

// openingFence reads the fence that line opens, also as the first line of a list item. Ticks with more ticks behind them are code within the line.
func openingFence(line []byte) (codeFence, bool) {
	line = bytes.TrimLeft(line, " \t")
	size, rest := fenceRun(line)
	if size == 0 {
		n := listMarker(line)
		if n == 0 {
			return codeFence{}, false
		}
		line = bytes.TrimLeft(line[n:], " \t")
		if size, rest = fenceRun(line); size == 0 {
			return codeFence{}, false
		}
	}
	f := codeFence{ch: line[0], size: size, info: len(rest) > 0}
	return f, f.ch != '`' || bytes.IndexByte(rest, '`') < 0
}

// listMarker is the length of the marker that line begins with as an item of a list, or 0.
func listMarker(line []byte) int {
	n := 0
	for n < len(line) && line[n] >= '0' && line[n] <= '9' {
		n++
	}
	if n < len(line)-1 && (line[n+1] == ' ' || line[n+1] == '\t') {
		if c := line[n]; n > 0 && (c == '.' || c == ')') || n == 0 && (c == '-' || c == '*' || c == '+') {
			return n + 1
		}
	}
	return 0
}

// closedBy reports whether line ends the block that f opened.
func (f codeFence) closedBy(line []byte) bool {
	line = bytes.TrimLeft(line, " \t")
	size, rest := fenceRun(line)
	return size >= f.size && line[0] == f.ch && len(rest) == 0
}

// lineEnd is where the line at b[i:] ends, after its newline if it has one.
func lineEnd(b []byte, i int) int {
	if nl := bytes.IndexByte(b[i:], '\n'); nl >= 0 {
		return i + nl + 1
	}
	return len(b)
}

// stripFencedInPlace strips the markdown around the fenced code blocks of b and only the fences of the blocks. As in CommonMark, code whose closing fence is missing lasts until the end. A last fence without a language, though, is taken for the end of a block whose beginning was cut off.
func stripFencedInPlace(b []byte, flags uint16) []byte {
	w, text := 0, 0
	// put moves a part to the end of what is done, on a line of its own, for which the fences make room.
	put := func(part []byte) {
		w += copy(b[w:], part)
		if w > 0 && b[w-1] != '\n' && w < len(b) {
			b[w] = '\n'
			w++
		}
	}
	for i := 0; i < len(b); {
		begin := lineEnd(b, i)
		fence, ok := openingFence(b[i:begin])
		if !ok {
			i = begin
			continue
		}
		end, next := begin, len(b)
		closed := false
		for end < len(b) && !closed {
			next = lineEnd(b, end)
			if closed = fence.closedBy(b[end:next]); !closed {
				end = next
			}
		}
		if !closed && !fence.info {
			break
		}
		put(stripMarkupInPlace(stripFencesInPlace(b[text:i]), flags))
		put(b[begin:end])
		i, text = next, next
	}
	w += copy(b[w:], stripMarkupInPlace(stripFencesInPlace(b[text:]), flags))
	return b[:w]
}

// stripImagesInPlace replaces `![alt](url)` with `alt` using SIMD IndexByte skipping.
func stripImagesInPlace(b []byte) []byte {
	w := 0
	n := len(b)
	for i := 0; i < n; {
		off := bytes.IndexByte(b[i:], '!')
		if off < 0 {
			if w != i {
				copy(b[w:], b[i:])
			}
			w += n - i
			break
		}
		pos := i + off
		if off > 0 {
			if w != i {
				copy(b[w:], b[i:pos])
			}
			w += off
		}
		if pos+1 < n && b[pos+1] == '[' {
			closeBracket := bytes.IndexByte(b[pos+2:], ']')
			if closeBracket >= 0 {
				cbPos := pos + 2 + closeBracket
				if cbPos+1 < n && b[cbPos+1] == '(' {
					closeParen := bytes.IndexByte(b[cbPos+2:], ')')
					if closeParen >= 0 {
						altStart, altEnd := pos+2, cbPos
						copy(b[w:], b[altStart:altEnd])
						w += altEnd - altStart
						i = cbPos + 2 + closeParen + 1
						continue
					}
				}
			}
		}
		b[w] = '!'
		w++
		i = pos + 1
	}
	return b[:w]
}

// stripLinksInPlace replaces `[label](url)` with `label` (non-empty label) using SIMD IndexByte skipping.
func stripLinksInPlace(b []byte) []byte {
	w := 0
	n := len(b)
	for i := 0; i < n; {
		off := bytes.IndexByte(b[i:], '[')
		if off < 0 {
			if w != i {
				copy(b[w:], b[i:])
			}
			w += n - i
			break
		}
		pos := i + off
		if off > 0 {
			if w != i {
				copy(b[w:], b[i:pos])
			}
			w += off
		}
		closeBracket := bytes.IndexByte(b[pos+1:], ']')
		if closeBracket > 0 {
			cbPos := pos + 1 + closeBracket
			if cbPos+1 < n && b[cbPos+1] == '(' {
				closeParen := bytes.IndexByte(b[cbPos+2:], ')')
				if closeParen >= 0 {
					lblStart, lblEnd := pos+1, cbPos
					copy(b[w:], b[lblStart:lblEnd])
					w += lblEnd - lblStart
					i = cbPos + 2 + closeParen + 1
					continue
				}
			}
		}
		b[w] = '['
		w++
		i = pos + 1
	}
	return b[:w]
}

// stripHeadingsInPlace removes `(?m)^ {0,3}#{1,6}\s+`.
func stripHeadingsInPlace(b []byte) []byte {
	w := 0
	n := len(b)
	i := 0
	for i < n {
		j := i
		for j < n && j-i < 3 && b[j] == ' ' {
			j++
		}
		hStart := j
		for j < n && j-hStart < 6 && b[j] == '#' {
			j++
		}
		if j > hStart && j < n && isRegexSpace(b[j]) {
			for j < n && isRegexSpace(b[j]) {
				j++
			}
			// If we consumed a newline, we are at a new line start; otherwise advance to next line after copying remainder.
			if b[j-1] == '\n' {
				i = j
				continue
			}
			i = j
		}
		nl := bytes.IndexByte(b[i:], '\n')
		var end int
		if nl < 0 {
			end = n
		} else {
			end = i + nl + 1
		}
		if w != i {
			copy(b[w:], b[i:end])
		}
		w += end - i
		i = end
	}
	return b[:w]
}

// stripQuotesInPlace removes `(?m)^ {0,3}>+ ?`.
func stripQuotesInPlace(b []byte) []byte {
	w := 0
	n := len(b)
	i := 0
	for i < n {
		j := i
		for j < n && j-i < 3 && b[j] == ' ' {
			j++
		}
		qStart := j
		for j < n && b[j] == '>' {
			j++
		}
		if j > qStart {
			if j < n && b[j] == ' ' {
				j++
			}
			i = j
		}
		nl := bytes.IndexByte(b[i:], '\n')
		var end int
		if nl < 0 {
			end = n
		} else {
			end = i + nl + 1
		}
		if w != i {
			copy(b[w:], b[i:end])
		}
		w += end - i
		i = end
	}
	return b[:w]
}

// stripListsInPlace removes `(?m)^ {0,3}(?:[*+-]|\d+\.)\s+`.
func stripListsInPlace(b []byte) []byte {
	w := 0
	n := len(b)
	i := 0
	for i < n {
		j := i
		for j < n && j-i < 3 && b[j] == ' ' {
			j++
		}
		matched := false
		if j < n {
			c := b[j]
			if c == '*' || c == '+' || c == '-' {
				j++
				matched = true
			} else if c >= '0' && c <= '9' {
				for j < n && b[j] >= '0' && b[j] <= '9' {
					j++
				}
				if j < n && b[j] == '.' {
					j++
					matched = true
				}
			}
		}
		if matched && j < n && isRegexSpace(b[j]) {
			for j < n && isRegexSpace(b[j]) {
				j++
			}
			if b[j-1] == '\n' {
				i = j
				continue
			}
			i = j
		}
		nl := bytes.IndexByte(b[i:], '\n')
		var end int
		if nl < 0 {
			end = n
		} else {
			end = i + nl + 1
		}
		if w != i {
			copy(b[w:], b[i:end])
		}
		w += end - i
		i = end
	}
	return b[:w]
}

// stripRulesInPlace removes lines matching `(?m)^ {0,3}(?:[-*_] *){3,}$`.
func stripRulesInPlace(b []byte) []byte {
	w := 0
	n := len(b)
	i := 0
	for i < n {
		nl := bytes.IndexByte(b[i:], '\n')
		var lineEnd, nextStart int
		if nl < 0 {
			lineEnd, nextStart = n, n
		} else {
			lineEnd, nextStart = i+nl, i+nl+1
		}
		j := i
		for j < lineEnd && j-i < 3 && b[j] == ' ' {
			j++
		}
		marks := 0
		valid := true
		for j < lineEnd {
			c := b[j]
			if c == '-' || c == '*' || c == '_' {
				marks++
				j++
				for j < lineEnd && b[j] == ' ' {
					j++
				}
			} else {
				valid = false
				break
			}
		}
		if valid && marks >= 3 {
			// Strip line content, keeping '\n' if present.
			if lineEnd < nextStart {
				b[w] = '\n'
				w++
			}
			i = nextStart
			continue
		}
		if w != i {
			copy(b[w:], b[i:nextStart])
		}
		w += nextStart - i
		i = nextStart
	}
	return b[:w]
}

// heldCode stands for the characters of a code span that mean something outside of one, and heldTick for the ticks around it, next to which emphasis may begin and end. These bytes occur in no UTF-8 text.
const (
	heldCode = "\xf8\xf9\xfa\xfb\xfc"
	heldTick = 0xfd
)

const codeMarks = "*_~<>"

// stripCodeInPlace strips `<tick>([^<tick>]+)<tick>`. It puts heldCode in place of the codeMarks in the code, which the later passes would take for markdown, and heldTick in place of the ticks. It reports whether releaseCode has to undo that.
func stripCodeInPlace(b []byte) (_ []byte, held bool) {
	w := 0
	n := len(b)
	for i := 0; i < n; {
		off := bytes.IndexByte(b[i:], '`')
		if off < 0 {
			w += copy(b[w:], b[i:])
			break
		}
		w += copy(b[w:], b[i:i+off])
		pos := i + off
		closeOff := bytes.IndexByte(b[pos+1:], '`')
		if closeOff <= 0 {
			b[w] = '`'
			w++
			i = pos + 1
			continue
		}
		held = true
		b[w] = heldTick
		w++
		code := b[w : w+closeOff]
		copy(code, b[pos+1:])
		for k, c := range code {
			if mark := strings.IndexByte(codeMarks, c); mark >= 0 {
				code[k] = heldCode[mark]
			}
		}
		w += closeOff
		b[w] = heldTick
		w++
		i = pos + 1 + closeOff + 1
	}
	return b[:w], held
}

// releaseCode undoes the replacement of stripCodeInPlace and drops the ticks.
func releaseCode(b []byte) []byte {
	w := 0
	for _, c := range b {
		if c >= heldCode[0] {
			if c == heldTick {
				continue
			}
			if mark := strings.IndexByte(heldCode, c); mark >= 0 {
				c = codeMarks[mark]
			}
		}
		b[w] = c
		w++
	}
	return b[:w]
}

// emphasizes reports whether the run of the mark ch at b[open:text] begins emphasis of b[text:end], which the run at b[end:after] ends. As in CommonMark there is no space inside next to the marks, a star between a word and punctuation belongs to the punctuation, as in a*.go, and underscores within a word are part of a name such as read_file_tool. CommonMark would also take marks from src/*.go, **/dist/** and __init__.py, which stay as they are written.
func emphasizes(b []byte, ch byte, open, text, end, after int) bool {
	first, last := b[text], b[end-1]
	if isASCIISpace(first) || isASCIISpace(last) {
		return false
	}
	if ch == '~' {
		return true
	}
	double := text-open == 2
	for open > 0 && b[open-1] == ch {
		open--
	}
	for after < len(b) && b[after] == ch {
		after++
	}
	before, next := b[:open], b[after:]
	if ch == '_' {
		return !nameBefore(before) && !nameAfter(next)
	}
	if isASCIIPunct(first) && spacedWordBefore(before) || isASCIIPunct(last) && spacedWordAfter(next) {
		return false
	}
	if double {
		return first != '/' || last != '/'
	}
	return last != '/' && !(first == '.' && end-text == 1) && !(open > 0 && b[open-1] == '/') && !wordAfter(next, '.')
}

// nameBefore reports whether an underscore after b goes on with a name: a word, a path or the name before a dot, as in pkg.__init__.
func nameBefore(b []byte) bool {
	if n := len(b); n > 0 && b[n-1] < utf8.RuneSelf {
		switch b[n-1] {
		case '/', '\\':
			return true
		case '.':
			r, _ := utf8.DecodeLastRune(b[:n-1])
			return isWordRune(r)
		}
	}
	r, _ := utf8.DecodeLastRune(b)
	return isWordRune(r)
}

// nameAfter reports whether b goes on with the name that an underscore before it belongs to: a word, a path, a call or an extension, as in __init__.py.
func nameAfter(b []byte) bool {
	if len(b) > 0 && (b[0] == '/' || b[0] == '(') {
		return true
	}
	r, _ := utf8.DecodeRune(b)
	return isWordRune(r) || wordAfter(b, '.') || wordAfter(b, '\\')
}

// wordAfter reports whether b begins with c and a word.
func wordAfter(b []byte, c byte) bool {
	if len(b) == 0 || b[0] != c {
		return false
	}
	r, _ := utf8.DecodeRune(b[1:])
	return isWordRune(r)
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// spacedWordBefore and spacedWordAfter tell whether a word of a script that puts spaces between words touches the mark. Chinese and Japanese put none, so there a mark next to a word can begin or end emphasis whatever it surrounds.
func spacedWordBefore(b []byte) bool {
	r, _ := utf8.DecodeLastRune(b)
	return r < firstUnspacedRune && isWordRune(r)
}

func spacedWordAfter(b []byte) bool {
	r, _ := utf8.DecodeRune(b)
	return r < firstUnspacedRune && isWordRune(r)
}

// firstUnspacedRune is where the blocks of Chinese and Japanese begin.
const firstUnspacedRune = 0x2e80

func isASCIIPunct(c byte) bool {
	return c > ' ' && c < 0x7f && !(c >= '0' && c <= '9') && !(c|0x20 >= 'a' && c|0x20 <= 'z')
}

// stripEmphasisInPlace strips `<ch>([^<ch>\n]+)<ch>` where it emphasizes, using SIMD IndexByte skipping.
func stripEmphasisInPlace(b []byte, ch byte) []byte {
	w := 0
	n := len(b)
	for i := 0; i < n; {
		off := bytes.IndexByte(b[i:], ch)
		if off < 0 {
			if w != i {
				copy(b[w:], b[i:])
			}
			w += n - i
			break
		}
		pos := i + off
		// What stands before the mark is read now: the text moves over it.
		closeOff := bytes.IndexByte(b[pos+1:], ch)
		end := pos + 1 + closeOff
		strip := closeOff > 0 && bytes.IndexByte(b[pos+1:end], '\n') < 0 && emphasizes(b, ch, pos, pos+1, end, end+1)
		if off > 0 {
			if w != i {
				copy(b[w:], b[i:pos])
			}
			w += off
		}
		if strip {
			copy(b[w:], b[pos+1:end])
			w += closeOff
			i = end + 1
			continue
		}
		b[w] = ch
		w++
		i = pos + 1
	}
	return b[:w]
}

var (
	mdFenceTicks  = []byte("```")
	mdFenceTildes = []byte("~~~")
)

// stripDelim2InPlace strips `<ch><ch>([^<ch>]+)<ch><ch>` where it emphasizes, using SIMD IndexByte skipping,
// and reports whether any unmatched ch byte remains in the output.
func stripDelim2InPlace(b []byte, ch byte) ([]byte, bool) {
	w := 0
	n := len(b)
	hasRemaining := false
	for i := 0; i < n; {
		off := bytes.IndexByte(b[i:], ch)
		if off < 0 {
			if w != i {
				copy(b[w:], b[i:])
			}
			w += n - i
			break
		}
		pos := i + off
		strip, closeOff := false, 0
		if pos+1 < n && b[pos+1] == ch {
			closeOff = bytes.IndexByte(b[pos+2:], ch)
			j := pos + 2 + closeOff
			strip = closeOff > 0 && j+1 < n && b[j+1] == ch && emphasizes(b, ch, pos, pos+2, j, j+2)
		}
		if off > 0 {
			if w != i {
				copy(b[w:], b[i:pos])
			}
			w += off
		}
		if strip {
			copy(b[w:], b[pos+2:pos+2+closeOff])
			w += closeOff
			i = pos + 2 + closeOff + 2
			continue
		}
		b[w] = ch
		w++
		hasRemaining = true
		i = pos + 1
	}
	return b[:w], hasRemaining
}

// stripAutolinksInPlace strips `<([^>\n]+)>` using SIMD IndexByte skipping.
func stripAutolinksInPlace(b []byte) []byte {
	w := 0
	n := len(b)
	for i := 0; i < n; {
		off := bytes.IndexByte(b[i:], '<')
		if off < 0 {
			if w != i {
				copy(b[w:], b[i:])
			}
			w += n - i
			break
		}
		pos := i + off
		if off > 0 {
			if w != i {
				copy(b[w:], b[i:pos])
			}
			w += off
		}
		closeOff := bytes.IndexByte(b[pos+1:], '>')
		if closeOff > 0 {
			end := pos + 1 + closeOff
			if bytes.IndexByte(b[pos+1:end], '\n') < 0 {
				copy(b[w:], b[pos+1:end])
				w += closeOff
				i = end + 1
				continue
			}
		}
		b[w] = '<'
		w++
		i = pos + 1
	}
	return b[:w]
}

// stripLineBlocksInPlace fuses headings, quotes, lists, and horizontal rules into a single pass
// over b whenever no heading or list marker consumes a newline; on the rare line where a marker's
// trailing whitespace crosses a newline, the unmodified tail falls back to the 4 sequential passes
// so cross-line interactions remain byte-for-byte identical.
func stripLineBlocksInPlace(b []byte, flags uint16) []byte {
	doHead := flags&mdFlagHash != 0
	doQuote := flags&mdFlagGT != 0
	doList := flags&(mdFlagLineList|mdFlagHash|mdFlagGT|mdFlagBracket) != 0
	doRule := flags&(mdFlagLineRule|mdFlagHash|mdFlagGT|mdFlagBracket) != 0
	w := 0
	n := len(b)
	for i := 0; i < n; {
		nl := bytes.IndexByte(b[i:], '\n')
		var lineEnd, nextStart int
		if nl < 0 {
			lineEnd, nextStart = n, n
		} else {
			lineEnd, nextStart = i+nl, i+nl+1
		}
		cur := i
		if doHead {
			j := cur
			for j < lineEnd && j-cur < 3 && b[j] == ' ' {
				j++
			}
			hStart := j
			for j < lineEnd && j-hStart < 6 && b[j] == '#' {
				j++
			}
			if j > hStart && j < nextStart && isRegexSpace(b[j]) {
				for j < lineEnd && isRegexSpace(b[j]) {
					j++
				}
				if j == lineEnd && lineEnd < nextStart {
					// Heading whitespace crosses '\n'; finish unmodified tail with sequential passes.
					tail := stripHeadingsInPlace(b[i:])
					if doQuote {
						tail = stripQuotesInPlace(tail)
					}
					if doList {
						tail = stripListsInPlace(tail)
					}
					if doRule {
						tail = stripRulesInPlace(tail)
					}
					if w != i {
						copy(b[w:], tail)
					}
					return b[:w+len(tail)]
				}
				cur = j
			}
		}
		if doQuote {
			j := cur
			for j < lineEnd && j-cur < 3 && b[j] == ' ' {
				j++
			}
			qStart := j
			for j < lineEnd && b[j] == '>' {
				j++
			}
			if j > qStart {
				if j < lineEnd && b[j] == ' ' {
					j++
				}
				cur = j
			}
		}
		if doList {
			j := cur
			for j < lineEnd && j-cur < 3 && b[j] == ' ' {
				j++
			}
			matched := false
			if j < lineEnd {
				c := b[j]
				if c == '*' || c == '+' || c == '-' {
					j++
					matched = true
				} else if c >= '0' && c <= '9' {
					for j < lineEnd && b[j] >= '0' && b[j] <= '9' {
						j++
					}
					if j < lineEnd && b[j] == '.' {
						j++
						matched = true
					}
				}
			}
			if matched && j < nextStart && isRegexSpace(b[j]) {
				for j < lineEnd && isRegexSpace(b[j]) {
					j++
				}
				if j == lineEnd && lineEnd < nextStart {
					// List whitespace crosses '\n'; finish unmodified tail with sequential passes.
					tail := b[i:]
					if doHead {
						tail = stripHeadingsInPlace(tail)
					}
					if doQuote {
						tail = stripQuotesInPlace(tail)
					}
					tail = stripListsInPlace(tail)
					if doRule {
						tail = stripRulesInPlace(tail)
					}
					if w != i {
						copy(b[w:], tail)
					}
					return b[:w+len(tail)]
				}
				cur = j
			}
		}
		if doRule {
			j := cur
			for j < lineEnd && j-cur < 3 && b[j] == ' ' {
				j++
			}
			marks := 0
			valid := true
			for j < lineEnd {
				c := b[j]
				if c == '-' || c == '*' || c == '_' {
					marks++
					j++
					for j < lineEnd && b[j] == ' ' {
						j++
					}
				} else {
					valid = false
					break
				}
			}
			if valid && marks >= 3 {
				if lineEnd < nextStart {
					b[w] = '\n'
					w++
				}
				i = nextStart
				continue
			}
		}
		if w != cur {
			copy(b[w:], b[cur:nextStart])
		}
		w += nextStart - cur
		i = nextStart
	}
	return b[:w]
}

// collapseWhitespaceInPlaceASCII collapses ASCII whitespace in-place inside mutable scratch b
// and returns a fresh string of the exact collapsed length; falls back to Unicode collapsing on non-ASCII.
func collapseWhitespaceInPlaceASCII(b []byte) string {
	w := 0
	inSpace := true
	n := len(b)
	for i := 0; i < n; {
		c := b[i]
		if uint8(c-0x21) < 0x5e {
			if w > 0 && inSpace {
				b[w] = ' '
				w++
			}
			inSpace = false
			b[w] = c
			w++
			i++
			for i < n && uint8(b[i]-0x21) < 0x5e {
				b[w] = b[i]
				w++
				i++
			}
			continue
		}
		if c >= utf8.RuneSelf {
			// Rare non-ASCII byte: preserve already-collapsed prefix b[:w] and collapse remainder.
			var sb strings.Builder
			sb.Grow(w + n - i)
			sb.Write(b[:w])
			if w > 0 && inSpace {
				// Restore a single space separator if the remaining suffix starts with non-space.
				rem := b[i:]
				var tmp strings.Builder
				tmp.Grow(len(rem))
				writeCollapsedWhitespace(&tmp, string(rem))
				if tmp.Len() > 0 {
					sb.WriteByte(' ')
					sb.WriteString(tmp.String())
				}
			} else {
				writeCollapsedWhitespace(&sb, string(b[i:]))
			}
			return sb.String()
		}
		if isASCIISpace(c) {
			inSpace = true
			i++
			continue
		}
		if w > 0 && inSpace {
			b[w] = ' '
			w++
		}
		inSpace = false
		b[w] = c
		w++
		i++
	}
	return string(b[:w])
}

// stripMarkupInPlace strips all markdown but fenced code from b, of which flags tell what it may have.
func stripMarkupInPlace(b []byte, flags uint16) []byte {
	if flags&mdFlagBracket != 0 {
		if flags&mdFlagBang != 0 {
			b = stripImagesInPlace(b)
		}
		b = stripLinksInPlace(b)
	}
	if flags&(mdFlagHash|mdFlagGT|mdFlagLineList|mdFlagLineRule|mdFlagBracket) != 0 {
		b = stripLineBlocksInPlace(b, flags)
	}
	held := false
	if flags&mdFlagTick != 0 {
		b, held = stripCodeInPlace(b)
	}
	hasStar := flags&mdFlagStar != 0
	if hasStar {
		b, hasStar = stripDelim2InPlace(b, '*')
	}
	hasUnder := flags&mdFlagUnder != 0
	if hasUnder {
		b, hasUnder = stripDelim2InPlace(b, '_')
	}
	if hasStar {
		b = stripEmphasisInPlace(b, '*')
	}
	if hasUnder {
		b = stripEmphasisInPlace(b, '_')
	}
	if flags&mdFlagTilde != 0 {
		b, _ = stripDelim2InPlace(b, '~')
	}
	if flags&(mdFlagLT|mdFlagGT) == (mdFlagLT | mdFlagGT) {
		b = stripAutolinksInPlace(b)
	}
	if held {
		b = releaseCode(b)
	}
	return b
}

// PlainMarkdown strips markdown syntax from text and collapses its whitespace, leaving what a one-line preview shows.
func PlainMarkdown(text string) string {
	if text == "" {
		return ""
	}
	flags, ascii, needsCollapse, needsTrim := scanMarkdownFlags(text)
	if flags == 0 {
		if ascii {
			if !needsCollapse {
				if needsTrim {
					return trimASCIISpaceString(text)
				}
				return text
			}
			sc := plainMDPool.Get().(*plainMDScratch)
			b := append(sc.buf[:0], text...)
			out := collapseWhitespaceInPlaceASCII(b)
			if cap(b) <= maxPooledSearchBytes {
				sc.buf = b[:0]
			} else {
				sc.buf = nil
			}
			plainMDPool.Put(sc)
			return out
		}
		return collapseWhitespace(text)
	}
	sc := plainMDPool.Get().(*plainMDScratch)
	b := append(sc.buf[:0], text...)
	if flags&mdFlagCR != 0 {
		b = stripCRLFInPlace(b)
	}
	if flags&mdFlagTick != 0 && bytes.Contains(b, mdFenceTicks) || flags&mdFlagTilde != 0 && bytes.Contains(b, mdFenceTildes) {
		b = stripFencedInPlace(b, flags)
	} else {
		b = stripMarkupInPlace(b, flags)
	}
	var out string
	if ascii {
		out = collapseWhitespaceInPlaceASCII(b)
	} else {
		out = collapseWhitespaceBytes(b)
	}
	if cap(b) <= maxPooledSearchBytes {
		sc.buf = b[:0]
	} else {
		sc.buf = nil
	}
	plainMDPool.Put(sc)
	return out
}

// BuildSessionAttentionNotification renders the notification for a session attention event: the session title, the reason, and a preview of the last assistant message or the pending permission.
func BuildSessionAttentionNotification(serverID string, session SessionSnapshot, reason, assistantMessage string) AttentionNotification {
	var title, fallback, preview string
	switch reason {
	case AttentionPermission:
		title, fallback = "Session needs permission", "Permission requested."
		if SessionAsksQuestion(session) {
			title, fallback = "Session has a question", "Asked a question."
		}
		preview = NotificationPreview(permissionDetails(session))
	case AttentionError:
		title, fallback = "Session needs attention", "Encountered an error."
		preview = NotificationPreview(session.LastError)
	case AttentionBack:
		title, fallback = "Back from snooze", "Snoozed until now."
		preview = NotificationPreview(session.LastAssistantText)
	default:
		title, fallback = "Session finished", "Finished working."
		preview = NotificationPreview(assistantMessage)
	}
	if t := strings.TrimSpace(session.Title); t != "" {
		title += " · " + t
	}
	body := preview
	if body == "" {
		body = fallback
	}
	data := map[string]any{
		"serverId":       serverID,
		"sessionId":      session.ID,
		"reason":         reason,
		"notificationId": SessionNotificationID(session.ID),
	}
	if session.WorkspaceID != "" {
		data["workspaceId"] = session.WorkspaceID
	}
	return AttentionNotification{Title: title, Body: body, Data: data}
}

func permissionDetails(session SessionSnapshot) string {
	if n := len(session.PendingPermissions); n > 0 {
		p := session.PendingPermissions[n-1]
		parts := make([]string, 0, 2)
		if p.ToolName != "" {
			parts = append(parts, ToolLabel(p.ToolName))
		}
		if d := strings.TrimSpace(p.Description); d != "" {
			parts = append(parts, d)
		}
		return strings.Join(parts, " - ")
	}
	if n := len(session.PendingQuestions); n > 0 {
		q := session.PendingQuestions[n-1]
		parts := make([]string, 0, 2)
		if t := strings.TrimSpace(q.Title); t != "" {
			parts = append(parts, t)
		}
		if pt := strings.TrimSpace(q.PlanText); pt != "" {
			parts = append(parts, pt)
		}
		return strings.Join(parts, " - ")
	}
	return ""
}

// TerminalAttentionTitle is the notification title for a terminal attention reason.
func TerminalAttentionTitle(reason string) string {
	if reason == TerminalAttentionNeedsInput {
		return "Terminal needs input"
	}
	return "Terminal finished"
}

// --- Session state buckets (Paseo's agent-state-bucket) ---

// Session state buckets, most urgent first in WorkspaceStateBucket's ranking.
const (
	BucketNeedsInput   = "needs_input" // a permission or question waits for the user
	BucketFailed       = "failed"      // an unread error
	BucketRunning      = "running"
	BucketWaitingReset = "waiting_reset" // a usage limit stopped the turn, which continues once the limit resets
	BucketAttention    = "attention"     // an unread finish
	BucketDone         = "done"          // settled and read
)

// SessionNeedsInput reports whether a permission or question prompt waits for the user.
func SessionNeedsInput(a SessionSnapshot) bool {
	if len(a.PendingPermissions) > 0 || len(a.PendingQuestions) > 0 {
		return true
	}
	return a.AttentionRequired && AttentionKind(a.AttentionReason) == AttentionPermission
}

// SessionAsksQuestion reports whether what a session waits for is an answer to a question or a plan, and not a permission. While it waits for both, the permission counts.
func SessionAsksQuestion(a SessionSnapshot) bool {
	if len(a.PendingPermissions) > 0 {
		return false
	}
	return len(a.PendingQuestions) > 0 || a.AttentionRequired && strings.HasPrefix(a.AttentionReason, "question:")
}

// SessionNeedsInputSince is when the oldest request a session still waits for was made; nil when it waits for none or the time is not known.
func SessionNeedsInputSince(a SessionSnapshot) *time.Time {
	if !SessionNeedsInput(a) {
		return nil
	}
	var since time.Time
	older := func(t time.Time) {
		if !t.IsZero() && (since.IsZero() || t.Before(since)) {
			since = t
		}
	}
	for _, p := range a.PendingPermissions {
		older(p.CreatedAt)
	}
	for _, q := range a.PendingQuestions {
		older(q.CreatedAt)
	}
	if since.IsZero() && a.AttentionTimestamp != nil {
		since = *a.AttentionTimestamp
	}
	if since.IsZero() {
		return nil
	}
	since = since.UTC()
	return &since
}

// SessionWorking reports whether a session is at work: it runs a turn, its provider's own subagents outlived the turn, or it waits for what starts its next one.
func SessionWorking(a SessionSnapshot) bool {
	return inTurn(a) || a.WaitingOn != nil || hasRunningSubagent(a)
}

// SessionHasOwnWork reports whether a sleeping computer or a stopped daemon would interrupt a session: it runs a turn, or its provider's own subagents outlived the turn. Other than SessionWorking it leaves out a session that only waits for others, which count themselves. A command left running in the background does not count either: a development server would keep the computer awake and hold back updates for good. Archiving ends the subagents but lets a turn run out.
func SessionHasOwnWork(a SessionSnapshot) bool {
	return inTurn(a) || (!a.Archived && hasRunningSubagent(a))
}

func inTurn(a SessionSnapshot) bool {
	return a.Status == SessionStatusRunning || a.Status == SessionStatusInitializing
}

func hasRunningSubagent(a SessionSnapshot) bool {
	return slices.ContainsFunc(a.ProviderSubagents, func(s ProviderSubagent) bool {
		return s.Status == ProviderSubagentRunning && !s.Dismissed
	})
}

// SessionStateBucket classifies a session the way Paseo's sidebar does. An error counts as a notification like a finish: once read, the session shows as done even though its status stays "error" until the next turn. A usage-limit error that continues at reset waits rather than fails.
func SessionStateBucket(a SessionSnapshot) string {
	switch {
	case SessionNeedsInput(a):
		return BucketNeedsInput
	case a.UsageLimit.WaitingForReset() && a.Status == SessionStatusError:
		return BucketWaitingReset
	case a.AttentionRequired && a.AttentionReason == AttentionError:
		return BucketFailed
	case SessionWorking(a):
		return BucketRunning
	case a.AttentionRequired:
		return BucketAttention
	}
	return BucketDone
}

var workspaceBucketRank = map[string]int{
	BucketNeedsInput:   0,
	BucketFailed:       1,
	BucketRunning:      2,
	BucketWaitingReset: 3,
	BucketAttention:    4,
	BucketDone:         5,
}

// WorkspaceStateBucket collapses the buckets of a workspace's non-archived sessions into the most urgent one; a working workspace keeps showing as running over an unread finish.
func WorkspaceStateBucket(sessions []SessionSnapshot, workspaceID string) string {
	best := BucketDone
	for _, a := range sessions {
		if a.WorkspaceID != workspaceID || a.Archived {
			continue
		}
		if b := SessionStateBucket(a); workspaceBucketRank[b] < workspaceBucketRank[best] {
			best = b
		}
	}
	return best
}
