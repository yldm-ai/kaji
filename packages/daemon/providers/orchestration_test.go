//go:build !js

package providers

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCodexMcpConfig(t *testing.T) {
	servers := map[string]protocol.McpServerConfig{
		"kaji": {Type: "http", URL: "http://127.0.0.1:6767/mcp/sessions?callerSessionId=se-1", Headers: map[string]string{"Authorization": "Bearer tok"}},
		"docs": {Type: "stdio", Command: "docs-mcp", Args: []string{"--stdio"}, Env: map[string]string{"A": "1"}},
	}
	cfg := codexMcpConfig(servers)
	want := map[string]any{
		"mcp_servers.kaji": map[string]any{"url": "http://127.0.0.1:6767/mcp/sessions?callerSessionId=se-1", "http_headers": map[string]string{"Authorization": "Bearer tok"}, "tool_timeout_sec": 330},
		"mcp_servers.docs": map[string]any{"command": "docs-mcp", "args": []string{"--stdio"}, "env": map[string]string{"A": "1"}},
	}
	if !reflect.DeepEqual(cfg, want) {
		t.Fatalf("config mismatch:\n got %#v\nwant %#v", cfg, want)
	}

	dotted := codexMcpConfig(map[string]protocol.McpServerConfig{"a.b": {Type: "http", URL: "http://x"}})
	if _, ok := dotted["mcp_servers"]; !ok || len(dotted) != 1 {
		t.Fatalf("a dotted server name needs the whole table: %#v", dotted)
	}
	if codexMcpConfig(nil) != nil {
		t.Fatal("no servers should produce no config")
	}

	if runtime.GOOS == "windows" {
		return // where a server gets its environment from Codex itself
	}
	args, env := codexMcpConfigArgs(servers)
	wantArgs := []string{
		"-c", `mcp_servers.docs={args = ['-c', 'export A="$KAJI_MCP_TOKEN_1"; unset KAJI_MCP_TOKEN_1; exec "$0" "$@"', 'docs-mcp', '--stdio'], command = '/bin/sh', env_vars = ['KAJI_MCP_TOKEN_1']}`,
		"-c", `mcp_servers.kaji={env_http_headers = {Authorization = 'KAJI_MCP_TOKEN_2'}, tool_timeout_sec = 330, url = 'http://127.0.0.1:6767/mcp/sessions?callerSessionId=se-1'}`,
	}
	if !slices.Equal(args, wantArgs) {
		t.Fatalf("args mismatch:\n got %q\nwant %q", args, wantArgs)
	}
	if want := map[string]string{"KAJI_MCP_TOKEN_1": "1", "KAJI_MCP_TOKEN_2": "Bearer tok"}; !maps.Equal(env, want) {
		t.Fatalf("env = %q, want %q", env, want)
	}
}

// The command that Codex is told to start for a stdio server gives it its arguments and variables as configured.
func TestCodexExecStartsServersWithTheirEnvironment(t *testing.T) {
	server := scriptedAgent(t, `printf '%s|' "$@" "$API_KEY" "$EMPTY" "$(env | grep -c KAJI_MCP_TOKEN)"`)
	values := map[string]string{"API_KEY": `it's "$HOME" and a \ `, "EMPTY": "", "with.dot": "x"}
	table := map[string]any{"env": values}
	var env []string
	codexServerEnv(table, protocol.McpServerConfig{Type: "stdio", Command: server, Args: []string{"--a b", "$c"}, Env: values}, func(v string) string {
		name := fmt.Sprintf("KAJI_MCP_TOKEN_%d", len(env)+1)
		env = append(env, name+"="+v)
		return name
	})
	cmd := exec.Command(table["command"].(string), table["args"].([]string)...)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if want := "--a b|$c|" + values["API_KEY"] + "||0|"; err != nil || string(out) != want {
		t.Fatalf("the server got %q, want %q, err = %v", out, want, err)
	}
	if rest := table["env"]; !reflect.DeepEqual(rest, map[string]string{"with.dot": "x"}) {
		t.Fatalf("left to Codex: %v", rest)
	}
}

// A turn on the exec transport configures its MCP servers by the names of variables, which its process has.
func TestCodexExecNamesTheVariablesOfItsServers(t *testing.T) {
	t.Setenv("KAJI_CODEX_TRANSPORT", "exec")
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	bin := scriptedAgent(t, `printf '%s\n' "$@" > "$LOG.args"; env | grep "^KAJI_MCP_TOKEN" > "$LOG.env"
echo '{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":1}}'
`)
	_, err := NewCodexProvider(protocol.ProviderUserConf{BinaryPath: bin}).RunTurn(t.Context(), TurnRequest{SessionID: "a", Cwd: dir, Prompt: "hi", Env: map[string]string{"LOG": log}, McpServers: map[string]protocol.McpServerConfig{
		"web":  {Type: "http", URL: "http://127.0.0.1/mcp", Headers: map[string]string{"Authorization": "header-value"}},
		"docs": {Type: "stdio", Command: "docs-mcp", Env: map[string]string{"API_KEY": "env-value"}},
	}}, newRecordingSink())
	if err != nil {
		t.Fatal(err)
	}
	args, _ := os.ReadFile(log + ".args")
	env, _ := os.ReadFile(log + ".env")
	for _, value := range []string{"header-value", "env-value"} {
		if strings.Contains(string(args), value) || !strings.Contains(string(env), value) {
			t.Errorf("%s: args\n%s\nvariables\n%s", value, args, env)
		}
	}
}

func TestApplyTurnEnvKeepsExistingEnv(t *testing.T) {
	cmd := exec.Command("true")
	cmd.Env = []string{"BASE=1"}
	applyTurnEnv(cmd, map[string]string{"KAJI_SESSION_ID": "se-1", "KAJI_SESSION_CWD": "/w"})
	want := []string{"BASE=1", "KAJI_SESSION_CWD=/w", "KAJI_SESSION_ID=se-1"}
	if !slices.Equal(cmd.Env, want) {
		t.Fatalf("env: %q", cmd.Env)
	}

	inherit := exec.Command("true")
	applyTurnEnv(inherit, map[string]string{"KAJI_SESSION_ID": "se-2"})
	if len(inherit.Env) == 0 || inherit.Env[len(inherit.Env)-1] != "KAJI_SESSION_ID=se-2" {
		t.Fatalf("inherited env should gain the session id: %d entries", len(inherit.Env))
	}

	untouched := exec.Command("true")
	applyTurnEnv(untouched, nil)
	if untouched.Env != nil {
		t.Fatal("no extra env should leave the command inheriting the daemon env")
	}
}

func TestCodexSupportsSteering(t *testing.T) {
	var p Provider = NewCodexProvider(protocol.ProviderUserConf{})
	sp, ok := p.(SteeringProvider)
	if !ok || !sp.SupportsSteering() {
		t.Fatal("codex should report steering support")
	}
	if sp, ok := Provider(NewMuseProvider(protocol.ProviderUserConf{})).(SteeringProvider); !ok || !sp.SupportsSteering() {
		t.Fatal("muse should report steering support")
	}
	if _, ok := Provider(NewMockProvider()).(SteeringProvider); ok {
		t.Fatal("the demo provider cannot steer")
	}
}
