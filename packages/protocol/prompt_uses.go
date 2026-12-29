package protocol

import (
	"cmp"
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
	// PromptUseMaxBytes is the most text of its values a use is kept with. A longer one is not kept, as it could not be repeated.
	PromptUseMaxBytes = 64 << 10
)

// PromptUse is one time a saved prompt was run or put into a message.
type PromptUse struct {
	ID     string    `json:"id"`
	Prompt string    `json:"prompt"`
	At     time.Time `json:"at"`
	// Scope is where the prompt came from, PromptScopeDaemon also for a built-in one, as its edited copy goes on with its history. It is empty for a use that was kept before the history told prompts of one name apart.
	Scope PromptScope `json:"scope,omitempty"`
	// Repository is the repository of a PromptScopeRepo prompt (see Workspace.PromptRepository).
	Repository string `json:"repository,omitempty"`
	// SessionID is the session that got the prompt, "" when it went into the first message of a session that did not exist yet.
	SessionID    string            `json:"sessionId,omitempty"`
	SessionTitle string            `json:"sessionTitle,omitempty"`
	WorkspaceID  string            `json:"workspaceId,omitempty"`
	Fields       map[string]string `json:"fields,omitempty"`
}

// PromptUsesRequest asks for the newest PromptUsesKept uses of a prompt, the newest first. Scope and Repository, as in PromptUse, say which prompt of that name is meant. Without a scope, which older clients do not send, the uses of all of them count.
type PromptUsesRequest struct {
	Name       string      `json:"name"`
	Scope      PromptScope `json:"scope,omitempty"`
	Repository string      `json:"repository,omitempty"`
}

// PromptRepository names the repository whose saved prompts w can use: its project, which the worktrees of a repository share, or w itself without one.
func (w Workspace) PromptRepository() string { return cmp.Or(w.ProjectID, w.ID) }

// PromptUsesResponse has the uses of one prompt.
type PromptUsesResponse struct {
	Uses []PromptUse `json:"uses"`
}

// PromptUsesForgetRequest removes the use ID of the prompt Name from its history, or when ID is empty all uses of every prompt of that name. The sessions stay.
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
	return strings.Join(out, " · ")
}
