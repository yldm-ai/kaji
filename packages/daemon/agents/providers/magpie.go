//go:build !js

package providers

import "github.com/yldm-ai/kaji/packages/protocol"

// Magpie speaks the native Messages and Responses APIs, so the existing agents
// connect directly without a launcher or a separate sign-in.
type magpieProfile struct {
	id, kind, label, model, modelLabel string
	env                                map[string]string
}

var magpieProfiles = []magpieProfile{
	{
		id: protocol.MagpieClaudeProviderID, kind: "claude", label: "Claude Code (Magpie)",
		model: "claude/claude-opus-5-6", modelLabel: "Claude Opus 5.6",
		env: map[string]string{"ANTHROPIC_BASE_URL": "http://127.0.0.1:3425", "ANTHROPIC_AUTH_TOKEN": "magpie"},
	},
	{
		id: protocol.MagpieCodexProviderID, kind: "codex", label: "Codex (Magpie)",
		model: "codex/gpt-6.2-sol", modelLabel: "GPT 6.2 Sol",
		env: map[string]string{"OPENAI_BASE_URL": "http://127.0.0.1:3425/v1", "OPENAI_API_KEY": "magpie"},
	},
}

func (r *Registry) newMagpieProfile(m magpieProfile, conf protocol.ProviderUserConf, home string) *profileProvider {
	conf.Extends = m.kind
	if conf.Label == "" {
		conf.Label = m.label
	}
	if conf.Description == "" {
		conf.Description = "Runs through the Magpie gateway"
	}
	conf.Env = MergeEnv(conf.Env, m.env)
	if len(conf.Models) == 0 {
		model, label := m.model, m.modelLabel
		if conf.DefaultModel != "" && conf.DefaultModel != model {
			model, label = conf.DefaultModel, conf.DefaultModel
		}
		conf.Models = []protocol.ProviderProfileModel{{ID: model, Label: label, IsDefault: true}}
	}
	p := r.newProfile(m.id, m.kind, builtinProvider(m.kind, conf, home), conf)
	p.builtinProfile = true
	return p
}
