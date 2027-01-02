package protocol

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Provider catalog, profile, diagnostic, update, and ACP preset RPCs.
const (
	MsgProviderVerifyReq       = "provider.verify.request"
	MsgProviderVerifyResp      = "provider.verify.response"
	MsgProviderRefreshReq      = "provider.refresh.request"
	MsgProviderRefreshResp     = "provider.refresh.response"
	MsgProviderDiagnosticReq   = "provider.diagnostic.request"
	MsgProviderDiagnosticResp  = "provider.diagnostic.response"
	MsgProviderUpdateReq       = "provider.update.request"
	MsgProviderUpdateResp      = "provider.update.response"
	MsgProviderUpdateCheckReq  = "provider.update_check.request"
	MsgProviderUpdateCheckResp = "provider.update_check.response"
	MsgProviderCommandsReq     = "provider.commands.list.request"
	MsgProviderCommandsResp    = "provider.commands.list.response"
	MsgSubagentDefinitionsReq  = "provider.subagent_definitions.list.request"
	MsgSubagentDefinitionsResp = "provider.subagent_definitions.list.response"
	MsgACPCatalogListReq       = "provider.acp_catalog.list.request"
	MsgACPCatalogListResp      = "provider.acp_catalog.list.response"
	MsgACPCatalogAddReq        = "provider.acp_catalog.add.request"
	MsgACPCatalogAddResp       = "provider.acp_catalog.add.response"
	MsgProviderAccountAddReq   = "provider.account.add.request"
	MsgProviderAccountAddResp  = "provider.account.add.response"
)

const (
	MsgProviderCheckUpdatesReq  = "provider.updates.check.request"
	MsgProviderCheckUpdatesResp = "provider.updates.check.response"
	MsgProviderInstallReq       = "provider.install.request"
	MsgProviderInstallResp      = "provider.install.response"
)

// ProviderProfileModel is a model entry declared in a provider profile (`models` / `additional_models`).
type ProviderProfileModel struct {
	ID              string                          `json:"id" yaml:"id"`
	Label           string                          `json:"label" yaml:"label"`
	Description     string                          `json:"description,omitempty" yaml:"description,omitempty"`
	IsDefault       bool                            `json:"isDefault,omitempty" yaml:"is_default,omitempty"`
	ThinkingOptions []ProviderProfileThinkingOption `json:"thinkingOptions,omitempty" yaml:"thinking_options,omitempty"`
}

// ModelFacts is what the user says of a model that its provider does not know, or has wrong.
type ModelFacts struct {
	// ContextWindow is how many tokens the model's context holds; 0 leaves it to the provider.
	ContextWindow int `json:"contextWindow,omitempty" yaml:"context_window,omitempty"`
	// Price is what the model costs, for an agent that works out its cost from it; nil leaves it to the provider.
	Price *ModelPrice `json:"price,omitempty" yaml:"price,omitempty"`
	// Pictures says whether the model takes pictures; nil leaves it to the provider.
	Pictures *bool `json:"pictures,omitempty" yaml:"pictures,omitempty"`
}

// Equal reports whether f and o say the same.
func (f ModelFacts) Equal(o ModelFacts) bool {
	return f.ContextWindow == o.ContextWindow && equalPtr(f.Price, o.Price) && equalPtr(f.Pictures, o.Pictures)
}

func equalPtr[T comparable](a, b *T) bool { return a == b || a != nil && b != nil && *a == *b }

// ModelPrice is what a model costs, in USD for a million tokens. A price of zeros is that of a free model.
type ModelPrice struct {
	Input  float64 `json:"input" yaml:"input"`
	Output float64 `json:"output" yaml:"output"`
	// CachedInput and CacheWrite are for input read from a prompt cache and written to it; 0 means as much as Input.
	CachedInput float64 `json:"cachedInput,omitempty" yaml:"cached_input,omitempty"`
	CacheWrite  float64 `json:"cacheWrite,omitempty" yaml:"cache_write,omitempty"`
}

// Validate checks that no price is negative or no number.
func (p ModelPrice) Validate() error {
	for _, v := range []float64{p.Input, p.Output, p.CachedInput, p.CacheWrite} {
		if err := validateUSD("model price", v); err != nil {
			return err
		}
	}
	return nil
}

// ValidateModelFacts checks what the user says of the models.
func (c ProviderUserConf) ValidateModelFacts() error {
	for id, f := range c.ModelFacts {
		if f.ContextWindow < 0 {
			return fmt.Errorf("model %s: the context window must not be negative", id)
		}
		if f.Price == nil {
			continue
		}
		if err := f.Price.Validate(); err != nil {
			return fmt.Errorf("model %s: %w", id, err)
		}
	}
	return nil
}

// SetModelFacts keeps what the user says of the model id, or forgets it when f says nothing.
func (c *ProviderUserConf) SetModelFacts(id string, f ModelFacts) {
	facts := maps.Clone(c.ModelFacts)
	if f.Equal(ModelFacts{}) {
		delete(facts, id)
	} else {
		if facts == nil {
			facts = make(map[string]ModelFacts)
		}
		facts[id] = f
	}
	if len(facts) == 0 {
		facts = nil
	}
	c.ModelFacts = facts
}

// AddModel lists the model id, which the provider does not report itself. A profile with a choice of shown models shows it too.
func (c *ProviderUserConf) AddModel(id, label string) {
	if i := slices.IndexFunc(c.AdditionalModels, func(m ProviderProfileModel) bool { return m.ID == id }); i >= 0 {
		c.AdditionalModels = slices.Clone(c.AdditionalModels)
		c.AdditionalModels[i].Label = label
	} else {
		c.AdditionalModels = append(slices.Clone(c.AdditionalModels), ProviderProfileModel{ID: id, Label: label})
	}
	if len(c.ShownModels) > 0 && !slices.Contains(c.ShownModels, id) {
		c.ShownModels = append(slices.Clone(c.ShownModels), id)
	}
}

// RemoveModel takes away a model that AddModel listed and reports whether there was one.
func (c *ProviderUserConf) RemoveModel(id string) bool {
	if !c.HasAddedModel(id) {
		return false
	}
	c.AdditionalModels = slices.DeleteFunc(slices.Clone(c.AdditionalModels), func(m ProviderProfileModel) bool { return m.ID == id })
	c.ShownModels = slices.DeleteFunc(slices.Clone(c.ShownModels), func(shown string) bool { return shown == id })
	if c.DefaultModel == id {
		c.DefaultModel = ""
	}
	return true
}

// HasAddedModel reports whether the model id was listed by hand.
func (c ProviderUserConf) HasAddedModel(id string) bool {
	return slices.ContainsFunc(c.AdditionalModels, func(m ProviderProfileModel) bool { return m.ID == id })
}

// ProviderProfileThinkingOption is a thinking/reasoning level declared on a profile model.
type ProviderProfileThinkingOption struct {
	ID          string `json:"id" yaml:"id"`
	Label       string `json:"label" yaml:"label"`
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
	IsDefault   bool   `json:"isDefault,omitempty" yaml:"is_default,omitempty"`
}

// AgentOptionChoice is one value of a select-type provider option control.
type AgentOptionChoice struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// AgentOptionControl describes a provider-owned toggle or select (Claude Fast, Codex Speed/Plan, ...).
// Its value lives in SessionConfig.ProviderOptions[Key].
type AgentOptionControl struct {
	Type         string              `json:"type"` // "toggle" | "select"
	Key          string              `json:"key"`
	Label        string              `json:"label"`
	Description  string              `json:"description,omitempty"`
	Icon         string              `json:"icon,omitempty"`
	DefaultValue any                 `json:"defaultValue,omitempty"`
	Choices      []AgentOptionChoice `json:"choices,omitempty"`
	// Models and ModelPrefixes limit the control to the models with one of these ids or id prefixes; both empty means every model of the provider.
	Models        []string `json:"models,omitempty"`
	ModelPrefixes []string `json:"modelPrefixes,omitempty"`
}

// AppliesTo reports whether the control is offered for model.
func (c AgentOptionControl) AppliesTo(model string) bool {
	if len(c.Models) == 0 && len(c.ModelPrefixes) == 0 {
		return true
	}
	return slices.Contains(c.Models, model) || slices.ContainsFunc(c.ModelPrefixes, func(prefix string) bool { return strings.HasPrefix(model, prefix) })
}

// ProviderDiagnostic is a label/value report about one provider's installation and catalog.
type ProviderDiagnostic struct {
	Provider string          `json:"provider"`
	Entries  []SessionMetric `json:"entries"`
	Text     string          `json:"text"`
}

// ProviderUpdateCheck reports whether a newer provider CLI release exists.
type ProviderUpdateCheck struct {
	Provider         string `json:"provider"`
	Status           string `json:"status"` // "available" | "current" | "unknown"
	InstalledVersion string `json:"installedVersion,omitempty"`
	LatestVersion    string `json:"latestVersion,omitempty"`
	Message          string `json:"message,omitempty"`
	CanUpdate        bool   `json:"canUpdate,omitempty"`
	CheckedAt        string `json:"checkedAt,omitempty"`
}

// ProviderUpdateResult is the outcome of running a provider CLI's own updater.
type ProviderUpdateResult struct {
	Provider string `json:"provider"`
	Output   string `json:"output"`
	Version  string `json:"version,omitempty"`
	// Busy means nothing was done, as a session is working with the program (ProviderTargetRequest.WhenIdle).
	Busy bool `json:"busy,omitempty"`
}

// OutdatedProviders are the providers in use that have a newer release, one for each program, as several profiles can run the same one.
func OutdatedProviders(list []ProviderSnapshotEntry) []ProviderSnapshotEntry {
	var out []ProviderSnapshotEntry
	for _, p := range list {
		if p.Enabled && p.UpdateAvailable && !slices.ContainsFunc(out, func(o ProviderSnapshotEntry) bool { return o.BinaryPath == p.BinaryPath }) {
			out = append(out, p)
		}
	}
	return out
}

// ProviderCommandsRequest lists slash commands for a provider in a working directory.
type ProviderCommandsRequest struct {
	Provider string `json:"provider"`
	Cwd      string `json:"cwd,omitempty"`
}

// Where a subagent of a provider is defined.
const (
	SubagentSourceProject = "project"
	SubagentSourceUser    = "user"
	SubagentSourcePlugin  = "plugin"
	SubagentSourceBuiltin = "builtin"
)

// SubagentDefinition is a subagent a provider can start for a session, as its CLI finds it in the project, in the user's configuration and in plugins.
type SubagentDefinition struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Source      string `json:"source"`
	// Mention is what a message says to have the subagent do its task.
	Mention string `json:"mention"`
}

// SubagentDefinitionsRequest lists the subagents of a provider in a working directory.
type SubagentDefinitionsRequest struct {
	Provider string `json:"provider"`
	Cwd      string `json:"cwd,omitempty"`
}

// ProviderVerifyRequest runs one fixed connectivity check on the named session, without a workspace.
type ProviderVerifyRequest struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

// ProviderVerification deliberately excludes CLI output, which may contain account details.
type ProviderVerification struct {
	Connected bool   `json:"connected"`
	Reason    string `json:"reason,omitempty"`
}

const (
	VerifyUnavailable = "unavailable"
	VerifyModel       = "model"
	VerifyTimeout     = "timeout"
	VerifyFailed      = "failed"
	VerifyUnexpected  = "unexpected"
	// VerifySignIn is an agent that is not signed in or whose key was refused, VerifyNoCredit one whose account has no credit left, and VerifyLimit one whose account used up its quota for now.
	VerifySignIn   = "sign_in"
	VerifyNoCredit = "no_credit"
	VerifyLimit    = "limit"
)

const (
	providerErrPrefix = "provider_"
	// ProviderErrSignIn is an agent that is not signed in or whose key was refused.
	ProviderErrSignIn = providerErrPrefix + "sign_in"
	// ProviderErrAccountFolder is a further account whose folder could not be made.
	ProviderErrAccountFolder = providerErrPrefix + "account_folder"
	// ProviderErrNoModel is a text that was to be generated while no model is ready to write it, ProviderErrNoAnswer one that every model failed to write (Detail says why each did), and ProviderErrTimeout one that took too long.
	ProviderErrNoModel  = providerErrPrefix + "no_model"
	ProviderErrNoAnswer = providerErrPrefix + "no_answer"
	ProviderErrTimeout  = providerErrPrefix + "timeout"
)

// ProviderError says why a provider or an account of it was refused. Code names the reason and Message keeps the words of the agent or the system.
type ProviderError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// Detail is what the agents themselves gave as the reason, for a client that says the rest in its own words.
	Detail string `json:"detail,omitempty"`
	// Wrapped is that of CheckoutError.
	Wrapped bool `json:"wrapped,omitempty"`
}

func (e *ProviderError) Error() string { return e.Message }

// AsProviderError is AsCheckoutError for a ProviderError.
func AsProviderError(err error) *ProviderError {
	refused, ok := errors.AsType[*ProviderError](err)
	if !ok || err.Error() == refused.Message {
		return refused
	}
	whole := *refused
	whole.Message, whole.Wrapped = err.Error(), true
	return &whole
}

// IsProviderErrorCode reports whether code is one of a ProviderError.
func IsProviderErrorCode(code string) bool { return strings.HasPrefix(code, providerErrPrefix) }

// MaxProviderAccountName bounds the name of an account in characters, as every list of agents shows it.
const MaxProviderAccountName = 40

// ProviderTargetRequest addresses one provider. Force bypasses cached results (update checks). Cwd makes a refresh answer with the models and modes of a session in that directory.
type ProviderTargetRequest struct {
	Provider string `json:"provider"`
	Force    bool   `json:"force,omitempty"`
	Cwd      string `json:"cwd,omitempty"`
	// WhenIdle leaves an agent alone, in an update request, whose program a session is working with.
	WhenIdle bool `json:"whenIdle,omitempty"`
}

// ACPCatalogAddRequest adds an ACP preset as a provider profile (or enables its bundled plugin).
type ACPCatalogAddRequest struct {
	ID string `json:"id"`
}

// ProviderAccountAddRequest adds a further account of an agent, as a provider profile with a folder of its own for the sign-in, the settings and the conversations, or a further model service of Kaji's own agent, as a profile still to be set up.
type ProviderAccountAddRequest struct {
	Provider string `json:"provider"`
	Name     string `json:"name"`
}

// ProviderAccountAddResult is the provider the account became and the saved configuration.
type ProviderAccountAddResult struct {
	Provider string       `json:"provider"`
	Config   DaemonConfig `json:"config"`
}

// AntigravityAccountEnv is the variable Kaji uses on an Antigravity account profile to name its local data folder.
// The Antigravity provider translates it to `--gemini-dir` and local file-backed token storage so each account stays isolated without overriding HOME.
const AntigravityAccountEnv = "ANTIGRAVITY_GEMINI_DIR"

// ProviderAccountEnv is the variable that names the folder an agent keeps an account in, "" for an agent that has one account only.
func ProviderAccountEnv(provider string) string {
	switch provider {
	case "claude":
		return "CLAUDE_CONFIG_DIR"
	case "codex":
		return "CODEX_HOME"
	case "antigravity":
		return AntigravityAccountEnv
	case "grok":
		return "GROK_HOME"
	}
	return ""
}

// ProviderTakesAnother reports whether a further account or model service of provider can be added.
func ProviderTakesAnother(provider string) bool {
	return provider == KajiAgentProviderID || ProviderAccountEnv(provider) != ""
}

// ACPCatalogEntry is a preset for adding a common ACP agent with one click.
type ACPCatalogEntry struct {
	ID          string            `json:"id"`
	Title       string            `json:"title"`
	Description string            `json:"description"`
	Version     string            `json:"version"`
	InstallLink string            `json:"installLink"`
	Command     []string          `json:"command"`
	Env         map[string]string `json:"env,omitempty"`
	Options     map[string]any    `json:"options,omitempty"`
	// Plugin names a bundled provider plugin that adding this entry enables instead of creating an ACP profile.
	Plugin string `json:"plugin,omitempty"`
	// Extends is the provider kind the entry adds a profile of, instead of an ACP agent. Such an entry has no command and needs setting up once added.
	Extends string `json:"extends,omitempty"`
	// Installed is true when the launch command is on PATH; Added is true when the preset is already configured.
	Installed bool `json:"installed,omitempty"`
	Added     bool `json:"added,omitempty"`
}

// KajiAgentProviderID is the agent built into Kaji, which talks to a model service itself.
const KajiAgentProviderID = "kaji"

// IsKajiAgent reports whether the provider is the built-in agent or a profile of it, which has a model service to set up instead of a program to install.
func (p ProviderSnapshotEntry) IsKajiAgent() bool {
	return p.Provider == KajiAgentProviderID || p.Extends == KajiAgentProviderID
}

// How providers.kaji names its model service. The key is an environment variable, because the daemon seals those and never sends them back to a client.
const (
	KajiAgentAPIKeyEnv = "KAJI_AGENT_API_KEY"
	// KajiAgentHeadersEnv holds further headers of each request to the service, one "Name: value" a line.
	KajiAgentHeadersEnv    = "KAJI_AGENT_HEADERS"
	KajiAgentOptionBaseURL = "baseUrl"
	// KajiAgentOptionAPI is the protocol the service speaks: one of the KajiAgentAPI values, KajiAgentAPIChat when unset.
	KajiAgentOptionAPI = "api"
	// KajiAgentSearchKeyEnv holds the API key of the web search service.
	KajiAgentSearchKeyEnv = "KAJI_AGENT_SEARCH_KEY"
	// KajiAgentOptionSearch names the service that searches the web for the agent: one of the KajiAgentSearch values. Unset, the agent cannot search.
	KajiAgentOptionSearch = "webSearch"
	// KajiAgentOptionSearchURL is the address of the user's own SearXNG.
	KajiAgentOptionSearchURL = "webSearchUrl"
	// KajiAgentOptionLocalPages is true when the agent may fetch pages of its host and of the host's local network.
	KajiAgentOptionLocalPages = "localPages"
	// KajiAgentOptionPictureModel names the model of the same service that describes pictures for the ones that take none.
	KajiAgentOptionPictureModel = "pictureModel"
)

const (
	KajiAgentSearchBrave   = "brave"
	KajiAgentSearchTavily  = "tavily"
	KajiAgentSearchSearXNG = "searxng"
)

// KajiAgentSearch returns the search service that options name, and its address when it is one of the user's own.
func KajiAgentSearch(options map[string]any) (service, address string) {
	service, _ = options[KajiAgentOptionSearch].(string)
	if service == KajiAgentSearchSearXNG {
		address, _ = options[KajiAgentOptionSearchURL].(string)
	}
	return strings.TrimSpace(service), strings.TrimRight(strings.TrimSpace(address), "/")
}

// SetKajiAgentWeb returns options with what Kaji's own agent may do on the web.
func SetKajiAgentWeb(options map[string]any, service, address string, localPages bool) map[string]any {
	options = maps.Clone(options)
	if options == nil {
		options = make(map[string]any)
	}
	for _, name := range []string{KajiAgentOptionSearch, KajiAgentOptionSearchURL, KajiAgentOptionLocalPages} {
		delete(options, name)
	}
	if service != "" {
		options[KajiAgentOptionSearch] = service
	}
	if service == KajiAgentSearchSearXNG {
		options[KajiAgentOptionSearchURL] = address
	}
	if localPages {
		options[KajiAgentOptionLocalPages] = true
	}
	return options
}

const (
	KajiAgentAPIChat      = "openai-chat"
	KajiAgentAPIResponses = "openai-responses"
	KajiAgentAPIAnthropic = "anthropic"
	// KajiAgentAPIGateway picks the protocol by model name, for a service that offers models of several vendors.
	KajiAgentAPIGateway = "gateway"
)

// NSGoBotProviderID is the provider kind that chats with an NSGo Bot, a personal bot running on a computer of its own.
const NSGoBotProviderID = "nsgo-bot"

// IsNSGoBot reports whether the provider is an NSGo Bot.
func (p ProviderSnapshotEntry) IsNSGoBot() bool {
	return p.Provider == NSGoBotProviderID || p.Extends == NSGoBotProviderID
}

// The built-in profiles that connect native agents to Magpie.
const (
	MagpieClaudeProviderID = "magpie-claude"
	MagpieCodexProviderID  = "magpie-codex"
)

// The built-in profiles that run a session through EveryAPI (`everyapi use <tool>`).
const (
	EveryAPIClaudeProviderID      = "everyapi-claude"
	EveryAPICodexProviderID       = "everyapi-codex"
	EveryAPIAntigravityProviderID = "everyapi-antigravity"
	EveryAPIPiProviderID          = "everyapi-pi"
	EveryAPIOpenCodeProviderID    = "everyapi-opencode"
	EveryAPIGrokProviderID        = "everyapi-grok"
)

// OverflowProvider is the agent that does the work of provider where nobody is signed in to a subscription: the same one through EveryAPI. Any other provider stays.
func OverflowProvider(provider string) string {
	switch provider {
	case "claude":
		return EveryAPIClaudeProviderID
	case "codex":
		return EveryAPICodexProviderID
	case "antigravity":
		return EveryAPIAntigravityProviderID
	case "pi":
		return EveryAPIPiProviderID
	case "opencode":
		return EveryAPIOpenCodeProviderID
	case "grok":
		return EveryAPIGrokProviderID
	}
	return provider
}

// NeedsNoProgram reports whether the provider is set up with a service to reach instead of a program to install.
func (p ProviderSnapshotEntry) NeedsNoProgram() bool { return p.IsKajiAgent() || p.IsNSGoBot() }

// How a profile names its bot. The access code is what `nsgo-bot-server connect` prints: JSON with the port, the certificate's fingerprint and the token. It is an environment variable for the same reason as the API key above.
const (
	NSGoBotAccessEnv     = "NSGO_BOT_ACCESS"
	NSGoBotOptionAddress = "address"
)

// ProviderSecretEnvs are the variables a settings form sends alone, because it never sees the others of the profile.
var ProviderSecretEnvs = []string{KajiAgentAPIKeyEnv, KajiAgentHeadersEnv, KajiAgentSearchKeyEnv, NSGoBotAccessEnv}
