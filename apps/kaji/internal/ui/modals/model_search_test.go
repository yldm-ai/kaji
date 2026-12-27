package modals

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestModelsAreFoundHoweverTheirNameIsSpelled(t *testing.T) {
	app := &state.AppState{Scope: core.NewRoot(core.RootOptions{Post: func(func()) {}})}
	app.Providers = core.NewSignalFunc(app.Scope, []protocol.ProviderSnapshotEntry{
		{Provider: "claude", Label: "Claude Code", Enabled: true, Models: []protocol.AgentModelDefinition{{ID: "claude-opus-5-5", Label: "Opus 5.5"}, {ID: "claude-sonnet-5-5", Label: "Sonnet 5.5"}}},
		{Provider: "codex", Label: "Codex", Enabled: true, Models: []protocol.AgentModelDefinition{{ID: "gpt-6-luna", Label: "GPT-6 Luna"}, {ID: "gpt-5.5", Label: "GPT-5.5"}}},
	}, nil)
	for query, want := range map[string][]string{
		"opus55":      {"claude-opus-5-5"},
		"Opus 5.5":    {"claude-opus-5-5"},
		"claude opus": {"claude-opus-5-5"},
		"gpt 6":       {"gpt-6-luna"},
		"GPT6":        {"gpt-6-luna"},
		"55":          {"claude-opus-5-5", "claude-sonnet-5-5", "gpt-5.5"},
		"codex":       {"gpt-6-luna", "gpt-5.5"},
		"opus 6":      nil,
		"??":          nil,
	} {
		var got []string
		for _, e := range core.Untracked(app.Scope, func() []formdata.ModelBrowserEntry { return formdata.ModelBrowserEntries(app, query) }) {
			got = append(got, e.Model.ID)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q finds %q, want %q", query, got, want)
		}
	}
}
