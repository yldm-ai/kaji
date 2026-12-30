package protocol

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// Browser automation host protocol, ported from Paseo's browser-automation RPC schemas: a UI client that hosts web views registers as a browser host, the daemon's broker routes browser_* tool commands to the host that owns the target tab, and the host answers with a correlated response.
const (
	MsgBrowserHostRegisterReq        = "browser.host.register.request"
	MsgBrowserHostRegisterResp       = "browser.host.register.response"
	MsgBrowserAutomationExecuteEvent = "browser.automation.execute.request"
	MsgBrowserAutomationResultReq    = "browser.automation.execute.response"
	MsgBrowserAutomationResultResp   = "browser.automation.execute.ack"
)

const (
	// Browser Automation Bridge (MCP -> UI WebView)
	MsgBrowserCommandEvent = "browser.command"
	MsgBrowserResultReq    = "browser.result.request"
	MsgBrowserResultResp   = "browser.result.response"
)

// Browser automation command names.
const (
	BrowserCmdListTabs   = "list_tabs"
	BrowserCmdNewTab     = "new_tab"
	BrowserCmdSnapshot   = "snapshot"
	BrowserCmdClick      = "click"
	BrowserCmdFill       = "fill"
	BrowserCmdWait       = "wait"
	BrowserCmdType       = "type"
	BrowserCmdKeypress   = "keypress"
	BrowserCmdNavigate   = "navigate"
	BrowserCmdBack       = "back"
	BrowserCmdForward    = "forward"
	BrowserCmdReload     = "reload"
	BrowserCmdScreenshot = "screenshot"
	BrowserCmdUpload     = "upload"
	BrowserCmdSelect     = "select"
	BrowserCmdHover      = "hover"
	BrowserCmdDrag       = "drag"
	BrowserCmdLogs       = "logs"
	BrowserCmdEvaluate   = "evaluate"
	BrowserCmdScroll     = "scroll"
	BrowserCmdResize     = "resize"
	BrowserCmdCloseTab   = "close_tab"
	BrowserCmdRead       = "read"
	BrowserCmdDialog     = "dialog"
	// BrowserCmdDownloads lists the files a tab gave to the session, BrowserCmdTakeDownload hands one over in parts.
	BrowserCmdDownloads    = "downloads"
	BrowserCmdTakeDownload = "take_download"
	// BrowserCmdHandOver gives a tab to the user for a step only they can do, and BrowserCmdWaitForUser waits until they gave it back or decided about a payment. Both answer with one of the BrowserUser outcomes.
	BrowserCmdHandOver    = "hand_over"
	BrowserCmdWaitForUser = "wait_for_user"
)

// What the user did with a tab that waited for them (BrowserAutomationResult.Outcome).
const (
	BrowserUserWaiting  = "waiting"  // not decided yet
	BrowserUserDone     = "done"     // gave the tab back
	BrowserUserDeclined = "declined" // refused the step or the payment
	BrowserUserApproved = "approved" // allowed the payment once
	BrowserUserNone     = "none"     // nothing waited for the user
)

// Results the daemon makes itself out of what a host answered: a file written into the session's folder.
const (
	BrowserResultExport       = "export"
	BrowserResultSaveDownload = "save_download"
)

// BrowserAutomationCommandNames lists every command a browser host may support, Paseo's first and in its order.
var BrowserAutomationCommandNames = []string{
	BrowserCmdListTabs, BrowserCmdNewTab, BrowserCmdSnapshot, BrowserCmdClick, BrowserCmdFill,
	BrowserCmdWait, BrowserCmdType, BrowserCmdKeypress, BrowserCmdNavigate, BrowserCmdBack,
	BrowserCmdForward, BrowserCmdReload, BrowserCmdScreenshot, BrowserCmdUpload, BrowserCmdSelect,
	BrowserCmdHover, BrowserCmdDrag, BrowserCmdLogs, BrowserCmdEvaluate, BrowserCmdScroll,
	BrowserCmdResize, BrowserCmdCloseTab, BrowserCmdRead, BrowserCmdDialog,
	BrowserCmdDownloads, BrowserCmdTakeDownload,
	BrowserCmdHandOver, BrowserCmdWaitForUser,
}

// Browser automation error codes.
const (
	BrowserErrDisabled      = "browser_disabled"
	BrowserErrNoHost        = "browser_no_host"
	BrowserErrHostAmbiguous = "browser_host_ambiguous"
	BrowserErrTabNotFound   = "browser_tab_not_found"
	BrowserErrTabClosed     = "browser_tab_closed"
	BrowserErrTimeout       = "browser_timeout"
	BrowserErrLoadFailed    = "browser_load_failed"
	BrowserErrNoFrame       = "screenshot_no_frame"
	BrowserErrDenied        = "browser_denied"
	BrowserErrUnsupported   = "browser_unsupported"
	BrowserErrStaleRef      = "browser_stale_ref"
	BrowserErrUnknown       = "browser_unknown_error"
	// BrowserErrUserControl refuses a command on a tab the user has taken over, and BrowserErrApproval one that would pay before the user approved it.
	BrowserErrUserControl = "browser_user_control"
	BrowserErrApproval    = "browser_approval_required"
)

// Limits shared by the daemon validation and the UI host.
const (
	BrowserWaitMaxTimeoutMs     = 30_000
	BrowserWaitDefaultTimeoutMs = 5_000
	BrowserLogsDefaultEntries   = 50
	BrowserLogsMaxEntries       = 200
	// BrowserUserWaitMs is how long one hand_over or wait_for_user call waits for the user. It stays under the minute after which some agents give up on a tool.
	BrowserUserWaitMs     = 45_000
	BrowserReasonMaxChars = 300
	BrowserUploadMaxBytes = 5 << 20 // base64 must fit the 8 MB outbound session frame budget
	// BrowserScreenshotMaxBytes caps a screenshot PNG: its base64 inside the host's response, and again inside an E2EE frame, must stay under the daemon's 16 MB websocket read limit, which otherwise closes the whole UI connection.
	BrowserScreenshotMaxBytes = 8 << 20
	// BrowserReadMaxChars is how much Markdown of a page one browser_read returns.
	BrowserReadMaxChars = 40_000
	// BrowserDownloadPartBytes is how much of a file one take_download answers; its base64 must stay under the daemon's 16 MB websocket read limit.
	BrowserDownloadPartBytes = 4 << 20
	// BrowserDownloadMaxBytes is the largest file browser_save_download takes.
	BrowserDownloadMaxBytes = 512 << 20
)

// BrowserHostRegistration is sent by a UI client that can host browser tabs.
type BrowserHostRegistration struct {
	HostKind          string   `json:"hostKind"`
	Label             string   `json:"label,omitempty"`
	InstanceID        string   `json:"instanceId,omitempty"`
	SupportedCommands []string `json:"supportedCommands"`
}

// BrowserHostRegisterResponse returns the opaque host ID the broker assigned.
type BrowserHostRegisterResponse struct {
	BrowserHostID string `json:"browserHostId"`
}

// BrowserHostTarget describes a registered browser host as sessions see it.
type BrowserHostTarget struct {
	BrowserHostID string `json:"browserHostId"`
	Label         string `json:"label"`
	CanOpenTabs   bool   `json:"canOpenTabs"`
}

// BrowserUploadFile is a workspace file the daemon read for browser_upload.
type BrowserUploadFile struct {
	Path       string `json:"path"`
	Name       string `json:"name"`
	MimeType   string `json:"mimeType,omitempty"`
	DataBase64 string `json:"dataBase64"`
}

// BrowserAutomationCommand is the flattened union of Paseo's per-command args.
type BrowserAutomationCommand struct {
	Command     string              `json:"command"`
	BrowserID   string              `json:"browserId,omitempty"`
	URL         string              `json:"url,omitempty"`
	Ref         string              `json:"ref,omitempty"`
	Button      string              `json:"button,omitempty"`
	DoubleClick bool                `json:"doubleClick,omitempty"`
	Modifiers   []string            `json:"modifiers,omitempty"`
	Value       string              `json:"value,omitempty"`
	Text        string              `json:"text,omitempty"`
	Key         string              `json:"key,omitempty"`
	TimeoutMs   int                 `json:"timeoutMs,omitempty"`
	FullPage    bool                `json:"fullPage,omitempty"`
	FilePaths   []string            `json:"filePaths,omitempty"`
	Files       []BrowserUploadFile `json:"files,omitempty"`
	SourceRef   string              `json:"sourceRef,omitempty"`
	TargetRef   string              `json:"targetRef,omitempty"`
	MaxEntries  int                 `json:"maxEntries,omitempty"`
	Function    string              `json:"function,omitempty"`
	DeltaX      float64             `json:"deltaX,omitempty"`
	DeltaY      float64             `json:"deltaY,omitempty"`
	Width       int                 `json:"width,omitempty"`
	Height      int                 `json:"height,omitempty"`
	Whole       bool                `json:"whole,omitempty"`
	Offset      int                 `json:"offset,omitempty"`
	Accept      bool                `json:"accept,omitempty"`
	DownloadID  string              `json:"downloadId,omitempty"`
}

// BrowserAutomationRequest is pushed from the daemon to the browser host that should run Command.
type BrowserAutomationRequest struct {
	RequestID   string                   `json:"requestId"`
	SessionID   string                   `json:"sessionId,omitempty"`
	Cwd         string                   `json:"cwd,omitempty"`
	WorkspaceID string                   `json:"workspaceId,omitempty"`
	Command     BrowserAutomationCommand `json:"command"`
}

// BrowserTabInfo describes one browser tab.
type BrowserTabInfo struct {
	BrowserID    string             `json:"browserId"`
	WorkspaceID  string             `json:"workspaceId,omitempty"`
	URL          string             `json:"url"`
	Title        string             `json:"title"`
	IsActive     bool               `json:"isActive"`
	IsLoading    bool               `json:"isLoading"`
	CanGoBack    bool               `json:"canGoBack,omitempty"`
	CanGoForward bool               `json:"canGoForward,omitempty"`
	BrowserHost  *BrowserHostTarget `json:"browserHost,omitempty"`
}

// How far a download is.
const (
	BrowserDownloadRunning  = "running"
	BrowserDownloadFinished = "finished"
	BrowserDownloadFailed   = "failed"
)

// BrowserDownloadInfo is a file a tab's page gave to the session that works in it.
type BrowserDownloadInfo struct {
	DownloadID string `json:"downloadId"`
	Name       string `json:"name"`
	Bytes      int64  `json:"bytes"`
	State      string `json:"state"`
}

// BrowserSnapshotStats summarizes an ARIA snapshot.
type BrowserSnapshotStats struct {
	NodeCount   int `json:"nodeCount"`
	RefCount    int `json:"refCount"`
	TextLength  int `json:"textLength"`
	IframeCount int `json:"iframeCount,omitempty"`
	MaxDepth    int `json:"maxDepth,omitempty"`
}

// BrowserConsoleLogEntry is one captured console message or page error.
type BrowserConsoleLogEntry struct {
	Level     string  `json:"level"`
	Message   string  `json:"message"`
	Source    string  `json:"source,omitempty"`
	Line      int     `json:"line,omitempty"`
	Timestamp float64 `json:"timestamp"`
}

// BrowserNetworkLogEntry is one resource timing entry.
type BrowserNetworkLogEntry struct {
	URL          string  `json:"url"`
	Method       string  `json:"method,omitempty"`
	Status       int     `json:"status,omitempty"`
	Type         string  `json:"type,omitempty"`
	StartTime    float64 `json:"startTime"`
	Duration     float64 `json:"duration"`
	TransferSize float64 `json:"transferSize,omitempty"`
}

// BrowserDialogEvent reports a JavaScript dialog the host handled during a command.
type BrowserDialogEvent struct {
	Type         string  `json:"type"` // alert | confirm | prompt | beforeunload
	Message      string  `json:"message"`
	DefaultValue string  `json:"defaultValue,omitempty"`
	Action       string  `json:"action"` // accepted | dismissed
	Timestamp    float64 `json:"timestamp"`
}

// BrowserAutomationResult is the flattened union of Paseo's per-command results; Command names which fields apply.
type BrowserAutomationResult struct {
	Command     string             `json:"command"`
	BrowserID   string             `json:"browserId,omitempty"`
	WorkspaceID string             `json:"workspaceId,omitempty"`
	URL         string             `json:"url,omitempty"`
	Title       string             `json:"title,omitempty"`
	BrowserHost *BrowserHostTarget `json:"browserHost,omitempty"`

	Tabs []BrowserTabInfo `json:"tabs,omitempty"`

	Format    string                `json:"format,omitempty"`
	Snapshot  string                `json:"snapshot,omitempty"`
	Truncated bool                  `json:"truncated,omitempty"`
	Stats     *BrowserSnapshotStats `json:"stats,omitempty"`

	// Markdown is a part of the page from character Offset of Length on; the next part starts at Next, 0 when this is the last one.
	Markdown string `json:"markdown,omitempty"`
	Offset   int    `json:"offset,omitempty"`
	Length   int    `json:"length,omitempty"`
	Next     int    `json:"next,omitempty"`
	Accept   bool   `json:"accept,omitempty"`

	Downloads []BrowserDownloadInfo `json:"downloads,omitempty"`
	// FileBytes is the size of a whole file of which DataBase64 holds the part from byte Offset on.
	FileBytes int64 `json:"fileBytes,omitempty"`

	Ref       string   `json:"ref,omitempty"`
	SourceRef string   `json:"sourceRef,omitempty"`
	TargetRef string   `json:"targetRef,omitempty"`
	Key       string   `json:"key,omitempty"`
	Value     string   `json:"value,omitempty"`
	Matched   string   `json:"matched,omitempty"`
	Outcome   string   `json:"outcome,omitempty"`
	FilePaths []string `json:"filePaths,omitempty"`
	X         *float64 `json:"x,omitempty"`
	Y         *float64 `json:"y,omitempty"`
	DeltaX    float64  `json:"deltaX,omitempty"`
	DeltaY    float64  `json:"deltaY,omitempty"`
	Width     int      `json:"width,omitempty"`
	Height    int      `json:"height,omitempty"`

	MimeType   string `json:"mimeType,omitempty"`
	DataBase64 string `json:"dataBase64,omitempty"`

	Console []BrowserConsoleLogEntry `json:"console,omitempty"`
	Network []BrowserNetworkLogEntry `json:"network,omitempty"`

	ResultJSON string `json:"resultJson,omitempty"`
}

// BrowserAutomationError is a structured browser tool failure.
type BrowserAutomationError struct {
	Code         string              `json:"code"`
	Message      string              `json:"message"`
	Retryable    bool                `json:"retryable"`
	BrowserHosts []BrowserHostTarget `json:"browserHosts,omitempty"`
}

// BrowserAutomationResponse answers a BrowserAutomationRequest.
type BrowserAutomationResponse struct {
	RequestID string                   `json:"requestId"`
	OK        bool                     `json:"ok"`
	Result    *BrowserAutomationResult `json:"result,omitempty"`
	Error     *BrowserAutomationError  `json:"error,omitempty"`
	Dialogs   []BrowserDialogEvent     `json:"dialogs,omitempty"`
}

// BrowserFailure builds a failed response.
func BrowserFailure(requestID, code, message string, retryable bool) BrowserAutomationResponse {
	return BrowserAutomationResponse{
		RequestID: requestID,
		OK:        false,
		Error:     &BrowserAutomationError{Code: code, Message: message, Retryable: retryable},
	}
}

// BrowserSuccess builds a successful response.
func BrowserSuccess(requestID string, result BrowserAutomationResult) BrowserAutomationResponse {
	return BrowserAutomationResponse{RequestID: requestID, OK: true, Result: &result}
}

func isASCIIHexByte(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

func isBrowserCommandKnown(cmd string) bool {
	return slices.Contains(BrowserAutomationCommandNames, cmd)
}

// IsBrowserID reports whether id is a tab ID as browser_new_tab and browser_list_tabs return them.
func IsBrowserID(id string) bool {
	// Branch 1: UUIDv4 (8-4-4-4-12 hex with version 4 and RFC 4122 variant).
	if len(id) == 36 && id[8] == '-' && id[13] == '-' && id[18] == '-' && id[23] == '-' && id[14] == '4' {
		v := id[19]
		if v == '8' || v == '9' || v == 'a' || v == 'b' || v == 'A' || v == 'B' {
			ok := true
			for i := 0; i < 36; i++ {
				if i == 8 || i == 13 || i == 18 || i == 23 {
					continue
				}
				if !isASCIIHexByte(id[i]) {
					ok = false
					break
				}
			}
			if ok {
				return true
			}
		}
	}
	// Branch 2: ^\d{13,}-[0-9a-fA-F]+$
	dash := strings.IndexByte(id, '-')
	if dash < 13 || dash >= len(id)-1 {
		return false
	}
	for i := 0; i < dash; i++ {
		if id[i] < '0' || id[i] > '9' {
			return false
		}
	}
	for i := dash + 1; i < len(id); i++ {
		if !isASCIIHexByte(id[i]) {
			return false
		}
	}
	return true
}

// IsBrowserRef reports whether ref is a snapshot element ref such as @e3.
func IsBrowserRef(ref string) bool {
	if len(ref) < 3 || ref[0] != '@' || ref[1] != 'e' {
		return false
	}
	for i := 2; i < len(ref); i++ {
		if ref[i] < '0' || ref[i] > '9' {
			return false
		}
	}
	return true
}

func hasHTTPPrefixFold(s string) bool {
	if len(s) >= 7 &&
		(s[0] == 'h' || s[0] == 'H') &&
		(s[1] == 't' || s[1] == 'T') &&
		(s[2] == 't' || s[2] == 'T') &&
		(s[3] == 'p' || s[3] == 'P') {
		if s[4] == ':' && s[5] == '/' && s[6] == '/' {
			return true
		}
		if len(s) >= 8 && (s[4] == 's' || s[4] == 'S') && s[5] == ':' && s[6] == '/' && s[7] == '/' {
			return true
		}
	}
	return false
}

func hasNonHTTPSchemePrefix(s string) bool {
	if len(s) < 4 {
		return false
	}
	c0 := s[0]
	if !((c0 >= 'a' && c0 <= 'z') || (c0 >= 'A' && c0 <= 'Z')) {
		return false
	}
	for i := 1; i+2 < len(s); i++ {
		c := s[i]
		if c == ':' {
			return s[i+1] == '/' && s[i+2] == '/'
		}
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '+' || c == '.' || c == '-') {
			return false
		}
	}
	return false
}

// NormalizeBrowserHTTPURL accepts an http(s) URL, or a scheme-less host URL which it treats as http, and returns "" for anything else.
func NormalizeBrowserHTTPURL(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return ""
	}
	if !hasHTTPPrefixFold(v) {
		for i := 0; i < len(v); i++ {
			switch v[i] {
			case ' ', '\t', '\r', '\n':
				return ""
			}
		}
		if hasNonHTTPSchemePrefix(v) {
			return ""
		}
		v = "http://" + v
	}
	u, err := url.Parse(v)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return v
}

// ValidateBrowserCommand applies Paseo's per-command schema rules and fills defaults (button, maxEntries).
func ValidateBrowserCommand(cmd *BrowserAutomationCommand) error {
	if !isBrowserCommandKnown(cmd.Command) {
		return fmt.Errorf("unknown browser command %q", cmd.Command)
	}
	if cmd.Command != BrowserCmdListTabs && cmd.Command != BrowserCmdNewTab && !IsBrowserID(cmd.BrowserID) {
		return errors.New("browserId must be a real id returned by browser_new_tab or browser_list_tabs")
	}
	switch cmd.Command {
	case BrowserCmdNewTab:
		if cmd.URL != "" {
			n := NormalizeBrowserHTTPURL(cmd.URL)
			if n == "" {
				return errors.New("URL must use http/https only")
			}
			cmd.URL = n
		}
	case BrowserCmdNavigate:
		n := NormalizeBrowserHTTPURL(cmd.URL)
		if n == "" {
			return errors.New("URL must use http/https only")
		}
		cmd.URL = n
	case BrowserCmdClick:
		if !IsBrowserRef(cmd.Ref) {
			return errors.New("ref must be an element ref like @e1 from browser_snapshot")
		}
		if cmd.Button == "" {
			cmd.Button = "left"
		}
		switch cmd.Button {
		case "left", "right", "middle":
		default:
			return fmt.Errorf("button must be left, right or middle, not %q", cmd.Button)
		}
		for _, m := range cmd.Modifiers {
			switch m {
			case "Alt", "Control", "Meta", "Shift":
			default:
				return fmt.Errorf("modifier must be Alt, Control, Meta or Shift, not %q", m)
			}
		}
	case BrowserCmdFill, BrowserCmdSelect, BrowserCmdHover:
		if !IsBrowserRef(cmd.Ref) {
			return errors.New("ref must be an element ref like @e1 from browser_snapshot")
		}
	case BrowserCmdType, BrowserCmdEvaluate, BrowserCmdScroll:
		if cmd.Ref != "" && !IsBrowserRef(cmd.Ref) {
			return errors.New("ref must be an element ref like @e1 from browser_snapshot")
		}
		if cmd.Command == BrowserCmdEvaluate && strings.TrimSpace(cmd.Function) == "" {
			return errors.New("function must not be empty")
		}
	case BrowserCmdKeypress:
		if cmd.Ref != "" && !IsBrowserRef(cmd.Ref) {
			return errors.New("ref must be an element ref like @e1 from browser_snapshot")
		}
		if cmd.Key == "" {
			return errors.New("key must not be empty")
		}
	case BrowserCmdWait:
		if (cmd.Text != "") == (cmd.URL != "") {
			return errors.New("browser_wait requires exactly one of text or url")
		}
		if cmd.TimeoutMs < 0 || cmd.TimeoutMs > BrowserWaitMaxTimeoutMs {
			return fmt.Errorf("timeoutMs must be between 1 and %d", BrowserWaitMaxTimeoutMs)
		}
	case BrowserCmdDownloads:
		if cmd.TimeoutMs < 0 || cmd.TimeoutMs > BrowserWaitMaxTimeoutMs {
			return fmt.Errorf("timeoutMs must be between 1 and %d", BrowserWaitMaxTimeoutMs)
		}
	case BrowserCmdTakeDownload:
		if cmd.DownloadID == "" {
			return errors.New("downloadId must be an id returned by browser_downloads")
		}
		if cmd.Offset < 0 {
			return errors.New("offset must not be negative")
		}
	case BrowserCmdHandOver:
		cmd.Text = strings.Join(strings.Fields(cmd.Text), " ")
		if cmd.Text == "" {
			return errors.New("reason must say what the user should do")
		}
		if r := []rune(cmd.Text); len(r) > BrowserReasonMaxChars {
			cmd.Text = string(r[:BrowserReasonMaxChars-1]) + "…"
		}
	case BrowserCmdUpload:
		if !IsBrowserRef(cmd.Ref) {
			return errors.New("ref must be an element ref like @e1 from browser_snapshot")
		}
		if len(cmd.FilePaths) == 0 {
			return errors.New("filePaths must list at least one file")
		}
	case BrowserCmdDrag:
		if !IsBrowserRef(cmd.SourceRef) {
			return errors.New("sourceRef must be an element ref like @e1 from browser_snapshot")
		}
		if !IsBrowserRef(cmd.TargetRef) {
			return errors.New("targetRef must be an element ref like @e1 from browser_snapshot")
		}
	case BrowserCmdLogs:
		if cmd.MaxEntries == 0 {
			cmd.MaxEntries = BrowserLogsDefaultEntries
		}
		if cmd.MaxEntries < 0 || cmd.MaxEntries > BrowserLogsMaxEntries {
			return fmt.Errorf("maxEntries must be between 1 and %d", BrowserLogsMaxEntries)
		}
	case BrowserCmdRead:
		if cmd.Ref != "" && !IsBrowserRef(cmd.Ref) {
			return errors.New("ref must be an element ref like @e1 from browser_snapshot")
		}
		if cmd.Offset < 0 {
			return errors.New("offset must not be negative")
		}
	case BrowserCmdResize:
		if cmd.Width <= 0 || cmd.Height <= 0 {
			return errors.New("width and height must be positive integers")
		}
	}
	return nil
}

type BrowserCommand struct {
	ID     string  `json:"id"`
	Action string  `json:"action"` // "navigate" | "evaluate" | "click" | "type" | "key" | "reload" | "get_url"
	URL    string  `json:"url,omitempty"`
	Script string  `json:"script,omitempty"`
	Text   string  `json:"text,omitempty"`
	Key    string  `json:"key,omitempty"`
	X      float64 `json:"x,omitempty"`
	Y      float64 `json:"y,omitempty"`
}

type BrowserCommandResult struct {
	ID     string `json:"id"`
	OK     bool   `json:"ok"`
	Result string `json:"result,omitempty"`
	URL    string `json:"url,omitempty"`
	Error  string `json:"error,omitempty"`
}
