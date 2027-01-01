//go:build !js

package providers

import (
	"fmt"
	"os/exec"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/internal/childenv"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SessionCostKeeper is implemented by providers whose reported cost is that of the whole provider session, so that it goes on in a new process. The others count from zero in every process.
type SessionCostKeeper interface {
	KeepsSessionCost() bool
}

// CostTeller is implemented by providers that say with SessionUsage.CostUnknown when they cannot tell a cost, so that without it a turn that cost nothing was free. Of the others a turn that used something and told no cost counts as one of unknown cost.
type CostTeller interface {
	TellsUnknownCost() bool
}

// SteeringProvider is implemented by providers that can take a message into a running turn through TurnRequest.SteerCh.
type SteeringProvider interface {
	SupportsSteering() bool
}

// SupportsSteering reports that Codex app-server turns accept turn/steer.
func (c *CodexProvider) SupportsSteering() bool { return true }

// SupportsSteering reports that a running Muse turn takes further messages.
func (p *MuseProvider) SupportsSteering() bool { return true }

// applyTurnEnv adds the per-agent environment to a provider process, keeping whatever environment the command already carries.
func applyTurnEnv(cmd *exec.Cmd, env map[string]string) {
	if len(env) == 0 {
		return
	}
	base := cmd.Env
	if base == nil {
		base = childenv.Environ()
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		base = append(base, k+"="+env[k])
	}
	cmd.Env = base
}

// codexMcpServer converts one MCP server to Codex's config table shape.
func codexMcpServer(server protocol.McpServerConfig) map[string]any {
	cfg := map[string]any{}
	switch server.Type {
	case "stdio":
		cfg["command"] = server.Command
		if len(server.Args) > 0 {
			cfg["args"] = server.Args
		}
		if len(server.Env) > 0 {
			cfg["env"] = server.Env
		}
	default:
		cfg["url"] = server.URL
		if len(server.Headers) > 0 {
			cfg["http_headers"] = server.Headers
		}
	}
	return cfg
}

// codexMcpConfig builds the app-server `config` override for thread/start and thread/resume. It emits per-server dotted keys (`mcp_servers.<name>`) so user-level overrides survive, and falls back to one whole `mcp_servers` table when a server name contains a dot that Codex cannot address as a single path segment.
func codexMcpConfig(servers map[string]protocol.McpServerConfig) map[string]any {
	return codexMcpTables(servers, codexMcpServer)
}

// codexKajiToolSeconds is how long Codex waits for a tool of Kaji. It gives up after a minute by itself, and a picture takes longer than that.
const codexKajiToolSeconds = 330

func codexMcpTables(servers map[string]protocol.McpServerConfig, table func(protocol.McpServerConfig) map[string]any) map[string]any {
	if len(servers) == 0 {
		return nil
	}
	names := make([]string, 0, len(servers))
	for n := range servers {
		names = append(names, n)
	}
	sort.Strings(names)
	serverTable := func(name string) map[string]any {
		t := table(servers[name])
		if name == "kaji" {
			t["tool_timeout_sec"] = codexKajiToolSeconds
		}
		return t
	}
	out := map[string]any{}
	dotted := false
	for _, n := range names {
		if strings.Contains(n, ".") {
			dotted = true
			break
		}
	}
	if dotted {
		whole := map[string]any{}
		for _, n := range names {
			whole[n] = serverTable(n)
		}
		out["mcp_servers"] = whole
		return out
	}
	for _, n := range names {
		out["mcp_servers."+n] = serverTable(n)
	}
	return out
}

// codexMcpConfigArgs renders the same overrides as `-c key=<toml>` flags for `codex exec`. The flags name the variables that hold the values of headers and of a server's environment, and env has those variables for the Codex process.
func codexMcpConfigArgs(servers map[string]protocol.McpServerConfig) (args []string, env map[string]string) {
	env = map[string]string{}
	variable := func(value string) string {
		name := fmt.Sprintf("KAJI_MCP_TOKEN_%d", len(env)+1)
		env[name] = value
		return name
	}
	cfg := codexMcpTables(servers, func(server protocol.McpServerConfig) map[string]any {
		table := codexMcpServer(server)
		if _, ok := table["http_headers"]; ok {
			delete(table, "http_headers")
			headers := map[string]string{}
			for _, k := range sortedKeys(server.Headers) {
				headers[k] = variable(server.Headers[k])
			}
			table["env_http_headers"] = headers
		}
		if _, ok := table["env"]; ok && runtime.GOOS != "windows" {
			codexServerEnv(table, server, variable)
		}
		return table
	})
	if cfg == nil {
		return nil, nil
	}
	keys := make([]string, 0, len(cfg))
	for k := range cfg {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if v, ok := tomlValue(cfg[k]); ok {
			args = append(args, "-c", k+"="+v)
		}
	}
	return args, env
}

// shellName matches the variables that a shell can set.
var shellName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// codexServerEnv lets a shell give a stdio server its environment. Codex hands variables on under their own names only (env_vars), and one meant for a server, such as OPENAI_API_KEY, would change Codex too.
func codexServerEnv(table map[string]any, server protocol.McpServerConfig, variable func(string) string) {
	var script strings.Builder
	var names []string
	rest := map[string]string{}
	for _, k := range sortedKeys(server.Env) {
		if !shellName.MatchString(k) {
			rest[k] = server.Env[k]
			continue
		}
		name := variable(server.Env[k])
		names = append(names, name)
		fmt.Fprintf(&script, `export %s="$%s"; unset %s; `, k, name, name)
	}
	delete(table, "env")
	if len(rest) > 0 {
		table["env"] = rest
	}
	if len(names) == 0 {
		return
	}
	table["env_vars"] = names
	table["command"] = "/bin/sh"
	table["args"] = append([]string{"-c", script.String() + `exec "$0" "$@"`, server.Command}, server.Args...)
}
