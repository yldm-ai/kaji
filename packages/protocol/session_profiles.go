package protocol

import "time"

const (
	MsgProfileListReq    = "profile.list.request"
	MsgProfileListResp   = "profile.list.response"
	MsgProfileSaveReq    = "profile.save.request"
	MsgProfileSaveResp   = "profile.save.response"
	MsgProfileDeleteReq  = "profile.delete.request"
	MsgProfileDeleteResp = "profile.delete.response"
)

type SessionProfile struct {
	ID             string                     `json:"id"`
	Name           string                     `json:"name"`
	Description    string                     `json:"description,omitempty"`
	Provider       string                     `json:"provider"`
	Model          string                     `json:"model,omitempty"`
	Mode           string                     `json:"mode,omitempty"`
	ThinkingOption string                     `json:"thinkingOption,omitempty"`
	SystemPrompt   string                     `json:"systemPrompt,omitempty"`
	Skills         []string                   `json:"skills,omitempty"`
	McpServers     map[string]McpServerConfig `json:"mcpServers,omitempty"`
	Builtin        bool                       `json:"builtin,omitempty"`
	UpdatedAt      time.Time                  `json:"updatedAt,omitempty"`
	// ProviderOptions are the profile's provider option controls (feature toggles and selects).
	ProviderOptions map[string]any `json:"providerOptions,omitempty"`
}
