package protocol

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Saved prompts (Alma prompt apps, Amp's editable built-in prompts): named, reusable prompt templates with typed fields that a person picks in the composer, a session sends by name, the CLI runs and a repository ships. The daemon keeps its own library, reads a repository's prompts from its checkout and embeds the built-in ones; it renders every prompt so the composer, MCP and the CLI agree.
const (
	MsgPromptListReq    = "prompt.list.request"
	MsgPromptListResp   = "prompt.list.response"
	MsgPromptUpsertReq  = "prompt.upsert.request"
	MsgPromptUpsertResp = "prompt.upsert.response"
	MsgPromptDeleteReq  = "prompt.delete.request"
	MsgPromptDeleteResp = "prompt.delete.response"
	MsgPromptRenderReq  = "prompt.render.request"
	MsgPromptRenderResp = "prompt.render.response"
	MsgPromptRunReq     = "prompt.run.request"
	MsgPromptRunResp    = "prompt.run.response"
	MsgPromptExportReq  = "prompt.export.request"
	MsgPromptExportResp = "prompt.export.response"
	MsgPromptImportReq  = "prompt.import.request"
	MsgPromptImportResp = "prompt.import.response"
	// MsgPromptsChangedEvent tells clients the daemon's prompt library changed, so they list it again; it carries no payload.
	MsgPromptsChangedEvent = "prompt.changed"
)

// PromptScope is where a saved prompt comes from. Resolving a name prefers the repository's prompt, then the daemon's, then the built-in one.
type PromptScope string

const (
	PromptScopeRepo    PromptScope = "repo"
	PromptScopeDaemon  PromptScope = "daemon"
	PromptScopeBuiltin PromptScope = "builtin"
)

// PromptFieldType is how a prompt field is entered.
type PromptFieldType string

const (
	PromptFieldText      PromptFieldType = "text"
	PromptFieldMultiline PromptFieldType = "multiline"
	PromptFieldSelect    PromptFieldType = "select"
	PromptFieldBool      PromptFieldType = "bool"
	PromptFieldNumber    PromptFieldType = "number"
	// PromptFieldDate is a day, written as 2026-12-31.
	PromptFieldDate PromptFieldType = "date"
	// PromptFieldFile and PromptFieldImage are one or more files that go along with the prompt as attachments. The value has the path of one on each line, inside the directory the prompt is for.
	PromptFieldFile  PromptFieldType = "file"
	PromptFieldImage PromptFieldType = "image"
)

// PromptDateToday is the default of a date field that stands for the day the prompt is used on.
const PromptDateToday = "today"

// PromptFieldTypes lists the field types in the order the editor offers them.
var PromptFieldTypes = []PromptFieldType{PromptFieldText, PromptFieldMultiline, PromptFieldSelect, PromptFieldBool, PromptFieldNumber, PromptFieldDate, PromptFieldFile, PromptFieldImage}

const (
	// PromptBodyMaxChars caps a prompt's template and its rendered text.
	PromptBodyMaxChars = 10_000
	// PromptFieldsMax caps how many fields one prompt declares.
	PromptFieldsMax = 20
	// PromptFilesMax caps how many files the fields of one prompt take along.
	PromptFilesMax = 20
	// PromptImportMax caps how many prompt files one import takes, and PromptFileMaxBytes the size of each.
	PromptImportMax    = 200
	PromptFileMaxBytes = 64 * 1024
)

// Built-in template variables every prompt can use besides its own fields.
const (
	PromptVarBranch    = "branch"
	PromptVarBase      = "base"
	PromptVarMergeBase = "merge_base"
	PromptVarWorkspace = "workspace"
	PromptVarCwd       = "cwd"
	PromptVarPRURL     = "pr_url"
	PromptVarDiffFiles = "diff_files"
	PromptVarSelection = "selection"
)

// PromptVariables lists the built-in template variables; a field may not take one of these names.
var PromptVariables = []string{PromptVarBranch, PromptVarBase, PromptVarMergeBase, PromptVarWorkspace, PromptVarCwd, PromptVarPRURL, PromptVarDiffFiles, PromptVarSelection}

// PromptField is one value a prompt asks for before it renders, referenced in the body as {{Name}}. A bool field renders as true or false and is false for {{#if}}; any other empty field renders as an empty string.
type PromptField struct {
	Name     string          `json:"name" yaml:"name"`
	Label    string          `json:"label,omitempty" yaml:"label,omitempty"`
	Type     PromptFieldType `json:"type,omitempty" yaml:"type,omitempty"`
	Options  []string        `json:"options,omitempty" yaml:"options,omitempty"`
	Default  string          `json:"default,omitempty" yaml:"default,omitempty"`
	Required bool            `json:"required,omitempty" yaml:"required,omitempty"`
}

// EffectiveType is the field's type, text when unset.
func (f PromptField) EffectiveType() PromptFieldType {
	if f.Type == "" {
		return PromptFieldText
	}
	return f.Type
}

// TakesFiles reports whether the field's value is a list of files.
func (f PromptField) TakesFiles() bool {
	return f.Type == PromptFieldFile || f.Type == PromptFieldImage
}

// PromptFieldPaths are the files in the value of a file or image field, one on each line.
func PromptFieldPaths(value string) []string {
	var out []string
	for line := range strings.Lines(value) {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// DefaultOn is the field's default on the day now, which gives a date field its today.
func (f PromptField) DefaultOn(now time.Time) string {
	if f.Type == PromptFieldDate && f.Default == PromptDateToday {
		return now.Format(time.DateOnly)
	}
	return f.Default
}

// DisplayLabel is the field's label, its name when unset.
func (f PromptField) DisplayLabel() string {
	if strings.TrimSpace(f.Label) != "" {
		return f.Label
	}
	return f.Name
}

// PromptRunSettings are the optional agent settings a prompt starts a new session with; empty ones keep the caller's choice.
type PromptRunSettings struct {
	Provider         string `json:"provider,omitempty" yaml:"provider,omitempty"`
	Model            string `json:"model,omitempty" yaml:"model,omitempty"`
	ThinkingOptionID string `json:"thinkingOptionId,omitempty" yaml:"thinkingOptionId,omitempty"`
	ModeID           string `json:"modeId,omitempty" yaml:"modeId,omitempty"`
}

// IsZero reports whether no setting is set.
func (s PromptRunSettings) IsZero() bool { return s == PromptRunSettings{} }

// SavedPrompt is a named prompt template. Name is its handle (unique per scope; see ValidatePromptName); Body is a Handlebars template of at most PromptBodyMaxChars with {{field}} placeholders, the PromptVariables and {{#if field}}…{{else}}…{{/if}} blocks.
type SavedPrompt struct {
	ID          string        `json:"id,omitempty"`
	Name        string        `json:"name"`
	Title       string        `json:"title,omitempty"`
	Description string        `json:"description,omitempty"`
	Body        string        `json:"body"`
	Fields      []PromptField `json:"fields,omitempty"`
	PromptRunSettings
	Scope PromptScope `json:"scope,omitempty"`
	// Source is the file a repository prompt was read from, relative to the checkout.
	Source string `json:"source,omitempty"`
	// Shadows lists the lower scopes whose prompt of the same name this one hides; a daemon prompt that shadows a built-in one is that built-in's edited copy, and deleting it resets the built-in.
	Shadows   []PromptScope `json:"shadows,omitempty"`
	UpdatedAt time.Time     `json:"updatedAt,omitzero"`
}

// DisplayTitle is the prompt's title, its name when unset.
func (p SavedPrompt) DisplayTitle() string {
	if strings.TrimSpace(p.Title) != "" {
		return p.Title
	}
	return p.Name
}

// ShadowsBuiltin reports whether this prompt hides the built-in prompt of the same name.
func (p SavedPrompt) ShadowsBuiltin() bool { return slices.Contains(p.Shadows, PromptScopeBuiltin) }

var promptSelectionRe = regexp.MustCompile(`\{\{[^{}]*\b` + PromptVarSelection + `\b[^{}]*\}\}`)

func isASCIIWordByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
}

// UsesSelection reports whether the prompt says where a selected text goes, so that it can be offered on one.
func (p SavedPrompt) UsesSelection() bool {
	if !strings.Contains(p.Body, PromptVarSelection) || !strings.Contains(p.Body, "{{") {
		return false
	}
	return promptSelectionRe.MatchString(p.Body)
}

// Editable reports whether the daemon's library can change this prompt: a daemon prompt, or a built-in one, which an edit copies into the library. Repository prompts are changed in their files.
func (p SavedPrompt) Editable() bool { return p.Scope != PromptScopeRepo }

// PromptNameOf makes a prompt handle of the name of a file or a title, "" when it has no letter or digit a handle can have.
func PromptNameOf(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		} else if b.Len() > 0 && !strings.HasSuffix(b.String(), "-") {
			b.WriteByte('-')
		}
		if b.Len() == 48 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

func isValidPromptName(name string) bool {
	if len(name) == 0 || len(name) > 48 {
		return false
	}
	c0 := name[0]
	if !((c0 >= 'a' && c0 <= 'z') || (c0 >= '0' && c0 <= '9')) {
		return false
	}
	for i := 1; i < len(name); i++ {
		c := name[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
			return false
		}
	}
	return true
}

func isValidPromptFieldName(name string) bool {
	if len(name) == 0 || len(name) > 48 {
		return false
	}
	c0 := name[0]
	if !((c0 >= 'a' && c0 <= 'z') || (c0 >= 'A' && c0 <= 'Z') || c0 == '_') {
		return false
	}
	for i := 1; i < len(name); i++ {
		if !isASCIIWordByte(name[i]) {
			return false
		}
	}
	return true
}

// promptReservedNames are identifiers Handlebars resolves before a field of the same name: the stock helpers, the context keyword and the literals, so {{if}} or {{true}} could never render the field.
var promptReservedNames = []string{"if", "unless", "with", "each", "log", "lookup", "equal", "else", "this", "true", "false", "null", "undefined"}

// ValidatePromptName reports whether name is a prompt handle: lowercase letters, digits and dashes, starting with a letter or digit, at most 48 characters.
func ValidatePromptName(name string) error {
	if !isValidPromptName(name) {
		return fmt.Errorf("invalid prompt name %q: use lowercase letters, digits and dashes, starting with a letter or digit, at most 48 characters", name)
	}
	return nil
}

// Validate checks the prompt's name, body size and fields.
func (p SavedPrompt) Validate() error {
	if err := ValidatePromptName(p.Name); err != nil {
		return err
	}
	if strings.TrimSpace(p.Body) == "" {
		return errors.New("prompt body is empty")
	}
	if n := utf8.RuneCountInString(p.Body); n > PromptBodyMaxChars {
		return fmt.Errorf("prompt body has %d characters, more than %d", n, PromptBodyMaxChars)
	}
	if len(p.Fields) > PromptFieldsMax {
		return fmt.Errorf("prompt declares %d fields, more than %d", len(p.Fields), PromptFieldsMax)
	}
	for i, f := range p.Fields {
		if !isValidPromptFieldName(f.Name) {
			return fmt.Errorf("invalid field name %q: use letters, digits and underscores, starting with a letter or underscore", f.Name)
		}
		if slices.Contains(PromptVariables, f.Name) {
			return fmt.Errorf("field %q has the name of a built-in variable", f.Name)
		}
		if slices.Contains(promptReservedNames, f.Name) {
			return fmt.Errorf("field %q has a name the template language reserves", f.Name)
		}
		for j := 0; j < i; j++ {
			if p.Fields[j].Name == f.Name {
				return fmt.Errorf("field %q is declared twice", f.Name)
			}
		}
		switch f.EffectiveType() {
		case PromptFieldText, PromptFieldMultiline, PromptFieldBool, PromptFieldNumber:
		case PromptFieldSelect:
			if len(f.Options) == 0 {
				return fmt.Errorf("select field %q has no options", f.Name)
			}
		case PromptFieldDate:
			if f.Default != "" && f.Default != PromptDateToday {
				if _, err := time.Parse(time.DateOnly, f.Default); err != nil {
					return fmt.Errorf("date field %q has the default %q, which is neither %s nor a day such as 2026-12-31", f.Name, f.Default, PromptDateToday)
				}
			}
		case PromptFieldFile, PromptFieldImage:
			if f.Default != "" {
				return fmt.Errorf("%s field %q cannot have a default", f.Type, f.Name)
			}
		default:
			return fmt.Errorf("field %q has unknown type %q", f.Name, f.Type)
		}
	}
	return nil
}

// PromptListRequest lists the prompts a workspace can use: its repository's, the daemon's and the built-in ones. Without a workspace it lists the daemon's and the built-in ones.
type PromptListRequest struct {
	WorkspaceID string `json:"workspaceId,omitempty"`
}

// PromptListResponse holds the resolved prompts in the order the user gave them by hand, the others after them by name, one per name, each with the scopes it shadows. RepoError reports a repository prompt file that could not be read; the other prompts are still listed.
type PromptListResponse struct {
	Prompts   []SavedPrompt `json:"prompts"`
	RepoError string        `json:"repoError,omitempty"`
}

// PromptUpsertRequest saves a prompt in the daemon's library, replacing the one of the same name; saving a built-in prompt's name stores an edited copy that shadows it.
type PromptUpsertRequest struct {
	Prompt SavedPrompt `json:"prompt"`
}

// PromptUpsertResponse returns the saved prompt.
type PromptUpsertResponse struct {
	Prompt SavedPrompt `json:"prompt"`
}

// PromptDeleteRequest deletes the daemon library's prompt of that name; for an edited built-in prompt this resets it to the default.
type PromptDeleteRequest struct {
	Name string `json:"name"`
}

// PromptRenderRequest renders a prompt for a workspace with the given field values; Selection fills {{selection}}.
type PromptRenderRequest struct {
	Name        string            `json:"name"`
	WorkspaceID string            `json:"workspaceId,omitempty"`
	Fields      map[string]string `json:"fields,omitempty"`
	Selection   string            `json:"selection,omitempty"`
	// Keep adds what the prompt is filled in with to its history, for a text that goes into a message. SessionID is the session of that message, "" when it does not exist yet.
	Keep      bool   `json:"keep,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
}

// PromptRenderResponse is a rendered prompt and the agent settings it carries.
type PromptRenderResponse struct {
	Text     string            `json:"text"`
	Settings PromptRunSettings `json:"settings,omitzero"`
	Scope    PromptScope       `json:"scope,omitempty"`
	// Attachments are the files of the prompt's file and image fields, which go along with its text.
	Attachments []SessionAttachment `json:"attachments,omitempty"`
}

// PromptExportRequest asks for a prompt a workspace can use as a file: Markdown with the title, fields and settings as YAML front matter, which is also the format of a repository's .kaji/prompts.
type PromptExportRequest struct {
	Name        string `json:"name"`
	WorkspaceID string `json:"workspaceId,omitempty"`
}

// PromptFile is a saved prompt as a file. The file's name is the prompt's.
type PromptFile struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

// PromptImportRequest adds prompt files to the daemon's library, all or none of them. Without Replace nothing is saved while one would take the place of a prompt the host has.
type PromptImportRequest struct {
	Files   []PromptFile `json:"files"`
	Replace bool         `json:"replace,omitempty"`
}

// PromptImportResponse has the prompts that were saved, or the names of those that Replace would take the place of.
type PromptImportResponse struct {
	Prompts   []SavedPrompt `json:"prompts,omitempty"`
	Conflicts []string      `json:"conflicts,omitempty"`
}

// PromptRunRequest renders a prompt and sends it to the session SessionID, or with NewSession starts a session in WorkspaceID with the prompt's settings, falling back to Defaults and then the daemon's default provider. ActiveTurnBehavior is how a message to a running session is delivered (queue, steer or interrupt; empty queues).
type PromptRunRequest struct {
	Name               string            `json:"name"`
	SessionID          string            `json:"sessionId,omitempty"`
	WorkspaceID        string            `json:"workspaceId,omitempty"`
	NewSession         bool              `json:"newSession,omitempty"`
	Fields             map[string]string `json:"fields,omitempty"`
	Selection          string            `json:"selection,omitempty"`
	ActiveTurnBehavior string            `json:"activeTurnBehavior,omitempty"`
	Defaults           PromptRunSettings `json:"defaults,omitzero"`
	// ProfileID is the session profile a new session starts from, sent beside Defaults and like them not used when the prompt names its own provider.
	ProfileID string `json:"profileId,omitempty"`
}

// PromptRunResponse is the session that received the prompt and the text it got.
type PromptRunResponse struct {
	Session SessionSnapshot `json:"session"`
	Text    string          `json:"text"`
	// Created is set when the run started a new session.
	Created bool `json:"created,omitempty"`
	// Scope is where the prompt came from.
	Scope PromptScope `json:"scope,omitempty"`
}

// MissingPromptFieldsError lists the required fields a render did not get.
type MissingPromptFieldsError struct {
	Fields []string
}

func (e *MissingPromptFieldsError) Error() string {
	return "missing required prompt fields: " + strings.Join(e.Fields, ", ")
}
