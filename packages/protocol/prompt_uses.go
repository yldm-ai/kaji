package protocol

import (
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The history of saved prompts: what each one was filled in with and where it went, so that it can be used again with the same values.
const (
	MsgPromptUsesReq        = "prompt.uses.request"
	MsgPromptUsesResp       = "prompt.uses.response"
	MsgPromptUsesForgetReq  = "prompt.uses.forget.request"
	MsgPromptUsesForgetResp = "prompt.uses.forget.response"
)

const (
	// PromptUsesKept is how many uses of one prompt the daemon keeps; the oldest goes first.
	PromptUsesKept = 50
	// PromptUseMaxBytes is the most text of its values and selection a use is kept with. A longer one is not kept, as it could not be repeated.
	PromptUseMaxBytes = 64 << 10
)

// PromptUse is one time a saved prompt was run or put into a message.
type PromptUse struct {
	ID     string    `json:"id"`
	Prompt string    `json:"prompt"`
	At     time.Time `json:"at"`
	// SessionID is the session that got the prompt, "" when it went into the first message of a session that did not exist yet.
	SessionID    string            `json:"sessionId,omitempty"`
	SessionTitle string            `json:"sessionTitle,omitempty"`
	WorkspaceID  string            `json:"workspaceId,omitempty"`
	Fields       map[string]string `json:"fields,omitempty"`
	Selection    string            `json:"selection,omitempty"`
}

// PromptUsesRequest asks for the kept uses of a prompt, the newest first.
type PromptUsesRequest struct {
	Name string `json:"name"`
}

// PromptUsesResponse has the uses of one prompt.
type PromptUsesResponse struct {
	Uses []PromptUse `json:"uses"`
}

// PromptUsesForgetRequest removes the use ID of the prompt Name from its history, or all of them when ID is empty. The sessions stay.
type PromptUsesForgetRequest struct {
	Name string `json:"name"`
	ID   string `json:"id,omitempty"`
}

// promptUploadMark is what the app and the command line put before the name of an uploaded file, so that files of one name do not replace each other.
var promptUploadMark = regexp.MustCompile(`^([0-9a-f]{8}|[0-9a-f]{12})-(.)`)

// PromptFileName is the name of the file at a path of a file or picture field: its own, and that of an upload as it was before it was sent.
func PromptFileName(at string) string {
	dir, name := path.Split(strings.ReplaceAll(at, "\\", "/"))
	if strings.HasSuffix("/"+dir, "/"+AttachmentUploadDir+"/") {
		name = promptUploadMark.ReplaceAllString(name, "$2")
	}
	return name
}

// Summary is what p was filled in with, on one line, "" for nothing.
func (u PromptUse) Summary(p SavedPrompt) string {
	var out []string
	for _, f := range p.Fields {
		v := strings.TrimSpace(u.Fields[f.Name])
		switch {
		case v == "":
		case f.EffectiveType() == PromptFieldBool:
			if on, _ := strconv.ParseBool(v); on {
				out = append(out, f.DisplayLabel())
			}
		case f.TakesFiles():
			for _, at := range PromptFieldPaths(v) {
				out = append(out, PromptFileName(at))
			}
		default:
			out = append(out, strings.Join(strings.Fields(v), " "))
		}
	}
	if len(out) == 0 && u.Selection != "" {
		out = append(out, strings.Join(strings.Fields(u.Selection), " "))
	}
	return strings.Join(out, " · ")
}
