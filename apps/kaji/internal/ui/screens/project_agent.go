package screens

import (
	"cmp"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// projectAgentRow picks what new sessions of a project start with: an agent, or one of its models. A daemon that would not keep it has no row.
func projectAgentRow(app *state.AppState, draft *core.Signal[protocol.ProjectAgent]) core.Node {
	return core.Show{When: func() bool { return app.ServerInfo.Get().Features.ProjectAgents }, Then: func(cx *core.Scope) core.Node {
		return motion.FormRow{
			TitleFunc: func() string { return locales.ProjectsAgent(cx) },
			Control: motion.Select[string]{
				TestID:     "projects-agent",
				LabelFunc:  func() string { return locales.ProjectsAgent(cx) },
				Value:      func() string { return projectAgentValue(draft.Get()) },
				Searchable: true,
				OptionsFunc: func() []ui.Option[string] {
					options := []ui.Option[string]{{Label: locales.ProjectsAgentLast(cx)}}
					return append(options, projectAgentOptions(app.Providers.Get(), draft.Get())...)
				},
				OnChange: func(v string) {
					provider, model, _ := strings.Cut(v, metadataModelSep)
					draft.Set(protocol.ProjectAgent{Provider: provider, Model: model})
				},
			},
		}
	}}
}

func projectAgentValue(a protocol.ProjectAgent) string {
	if a.Model == "" {
		return a.Provider
	}
	return a.Provider + metadataModelSep + a.Model
}

// projectAgentOptions are the agents that can start now, each before its models. What is chosen is among them also while the host does not offer it.
func projectAgentOptions(providers []protocol.ProviderSnapshotEntry, chosen protocol.ProjectAgent) []ui.Option[string] {
	var out []ui.Option[string]
	add := func(p protocol.ProviderSnapshotEntry, model, name string) {
		label := cmp.Or(p.Label, p.Provider)
		if name != "" {
			label += " · " + name
		}
		out = append(out, ui.Option[string]{Value: projectAgentValue(protocol.ProjectAgent{Provider: p.Provider, Model: model}), Label: label, Leading: theme.ProviderMark{Provider: p.Provider, Extends: p.Extends, Size: 14}})
	}
	for _, p := range providers {
		if !p.Enabled || p.Status != protocol.ProviderStatusReady {
			continue
		}
		add(p, "", "")
		for _, m := range p.Models {
			add(p, m.ID, cmp.Or(m.Label, m.ID))
		}
	}
	if chosen.Provider != "" && !slices.ContainsFunc(out, func(o ui.Option[string]) bool { return o.Value == projectAgentValue(chosen) }) {
		add(protocol.ProviderSnapshotEntry{Provider: chosen.Provider}, chosen.Model, chosen.Model)
	}
	return out
}
