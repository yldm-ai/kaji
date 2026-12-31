//go:build !js

package providers

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// gatewayDialTimeout bounds how long a gateway on this computer may take to accept a connection.
const gatewayDialTimeout = time.Second

// Magpie speaks the native Messages and Responses APIs, so the existing agents
// connect directly without a launcher or a separate sign-in.
type magpieProfile struct {
	id, kind, label, model, modelLabel string
	urlEnv                             string // the variable of env with the address of the gateway
	env                                map[string]string
}

var magpieProfiles = []magpieProfile{
	{
		id: protocol.MagpieClaudeProviderID, kind: "claude", label: "Claude Code (Magpie)",
		model: "claude/claude-opus-5-6", modelLabel: "Claude Opus 5.6",
		urlEnv: "ANTHROPIC_BASE_URL",
		env:    map[string]string{"ANTHROPIC_BASE_URL": "http://127.0.0.1:3425", "ANTHROPIC_AUTH_TOKEN": "magpie"},
	},
	{
		id: protocol.MagpieCodexProviderID, kind: "codex", label: "Codex (Magpie)",
		model: "codex/gpt-6.2-sol", modelLabel: "GPT 6.2 Sol",
		urlEnv: "OPENAI_BASE_URL",
		env:    map[string]string{"OPENAI_BASE_URL": "http://127.0.0.1:3425/v1", "OPENAI_API_KEY": "magpie"},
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
	p.localGateway = localGateway(conf.Env[m.urlEnv])
	return p
}

// localGateway is the host and port of a gateway on this computer, or "" for one elsewhere, which somebody set and which can be behind a proxy.
func localGateway(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Port() == "" {
		return ""
	}
	if ip := net.ParseIP(u.Hostname()); u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return ""
	}
	return u.Host
}

// gatewayProblem says that the gateway of a profile does not run on this computer. Every computer has the profile, and one that counted as ready without its gateway would be taken for the agent that new work starts with.
func (p *profileProvider) gatewayProblem(ctx context.Context) error {
	if p.localGateway == "" {
		return nil
	}
	conn, err := (&net.Dialer{Timeout: gatewayDialTimeout}).DialContext(ctx, "tcp", p.localGateway)
	if err != nil {
		return fmt.Errorf("Magpie does not run on this computer (nothing answers at %s)", p.localGateway)
	}
	conn.Close()
	return nil
}
