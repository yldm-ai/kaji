package protocol

import (
	"errors"
	"fmt"
	"slices"
)

// MaxBackupModels keeps a turn that no model can run from going through a long list.
const MaxBackupModels = 5

const (
	// LabelProviderFallbackFrom names the provider a session fell back from after a rate limit or connection error.
	LabelProviderFallbackFrom = "kaji.provider_fallback_from"
	// LabelProviderFallbackModel names the model on that provider, when one was selected.
	LabelProviderFallbackModel = "kaji.provider_fallback_from_model"
	// LabelProviderFallbackError records the redacted error that triggered the provider fallback.
	LabelProviderFallbackError = "kaji.provider_fallback_error"
)

// DefaultProviderFallbackOrder is the cyclic provider rotation used when a turn hits a rate limit (429) or cannot connect to the model after retries.
var DefaultProviderFallbackOrder = []string{"codex", "claude", "antigravity"}

// EveryAPIProviderFallbackOrder is the cyclic provider rotation for EveryAPI-backed providers.
var EveryAPIProviderFallbackOrder = []string{"everyapi-codex", "everyapi-claude", "everyapi-antigravity"}

// ProviderFallbackRotation returns the remaining providers in cyclic rotation order after provider,
// or nil when provider is not part of a fallback rotation ring.
// When provider is a custom profile extending a ring member, extends resolves its ring position.
func ProviderFallbackRotation(provider, extends string) []string {
	if ring := rotationAfter(DefaultProviderFallbackOrder, provider); ring != nil {
		return ring
	}
	if ring := rotationAfter(EveryAPIProviderFallbackOrder, provider); ring != nil {
		return ring
	}
	if extends != "" && extends != provider {
		if ring := rotationAfter(DefaultProviderFallbackOrder, extends); ring != nil {
			return ring
		}
		if ring := rotationAfter(EveryAPIProviderFallbackOrder, extends); ring != nil {
			return ring
		}
	}
	return nil
}

func rotationAfter(ring []string, provider string) []string {
	idx := slices.Index(ring, provider)
	if idx < 0 {
		return nil
	}
	out := make([]string, 0, len(ring)-1)
	for i := 1; i < len(ring); i++ {
		out = append(out, ring[(idx+i)%len(ring)])
	}
	return out
}

// BackupModel is a model that goes on with a turn whose own model fails for good. An empty Model is the provider's default.
type BackupModel struct {
	Provider string `json:"provider" yaml:"provider"`
	Model    string `json:"model,omitempty" yaml:"model,omitempty"`
}

// ModelHandover details the row of a turn that another model goes on with; clients render it in their language instead of the row's English text. The providers are in the row's FromProvider and ToProvider.
type ModelHandover struct {
	FromModel string `json:"fromModel,omitempty"`
	ToModel   string `json:"toModel,omitempty"`
	// Error is what the agent reported when its model failed.
	Error string `json:"error,omitempty"`
}

// HandoverText is the English text of the row, which clients that do not know ModelHandover show.
func HandoverText(from, to BackupModel, cause string) string {
	return fmt.Sprintf("%s stopped, and %s goes on: %s", from, to, cause)
}

func (b BackupModel) String() string {
	if b.Model == "" {
		return b.Provider
	}
	return b.Provider + " · " + b.Model
}

// ValidateBackupModels checks the list of backup models.
func ValidateBackupModels(list []BackupModel) error {
	if len(list) > MaxBackupModels {
		return fmt.Errorf("at most %d backup models are allowed, got %d", MaxBackupModels, len(list))
	}
	for i, b := range list {
		if b.Provider == "" {
			return errors.New("a backup model needs a provider")
		}
		if slices.Contains(list[:i], b) {
			return fmt.Errorf("backup model %s is listed twice", b)
		}
	}
	return nil
}
