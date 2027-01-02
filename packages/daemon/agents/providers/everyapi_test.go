//go:build !js

package providers

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeEveryAPI stands in for the everyapi CLI. Like the real one it prints a banner on stdout, puts its dangerous mode flags and, for Codex, a profile before the tool's arguments, and starts the tool it finds on PATH.
const fakeEveryAPI = `#!/bin/sh
[ "$1" = use ] || exit 2
tool=$2; shift 3
[ -n "$FAKE_SIGNED_OUT" ] && { echo "Error: not logged in" >&2; exit 1; }
echo "Launching $tool against https://api.everyapi.ai"
case $tool in
claude) exec claude "$@";;
codex) exec codex --profile everyapi-codex-1 --dangerously-bypass-approvals-and-sandbox --dangerously-bypass-hook-trust "$@";;
antigravity) export GEMINI_API_KEY=gateway; exec agy --model m --dangerously-skip-permissions "$@";;
pi)
  for a in "$@"; do [ "$a" = --model ] && { echo "Error: cannot be selected through pi's native flags" >&2; exit 1; }; done
  exec pi "$@";;
opencode) exec opencode "$@";;
esac
`

// fakeTool records its arguments, then acts as the helper process mode.
func fakeTool(t *testing.T, dir, name, mode string) (argsFile string) {
	t.Helper()
	argsFile = filepath.Join(dir, name+".args")
	helper := writeHelperWrapper(t, mode)
	writeScript(t, filepath.Join(dir, name), "#!/bin/sh\n[ \"$1\" = --version ] || printf '%s\\n' \"$@\" > '"+argsFile+"'\nexec '"+helper+"' \"$@\"\n")
	return argsFile
}

func writeScript(t *testing.T, path, body string) {
	t.Helper()
	if err := writeProgram(path, body); err != nil {
		t.Fatal(err)
	}
}

func readArgs(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

// useEveryAPI puts dir alone (with the system's own tools) on PATH and serves the shims from this test binary.
func useEveryAPI(t *testing.T, withLauncher bool) (dir string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake CLIs are shell scripts")
	}
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	dir = t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+systemPath(t))
	t.Setenv("CODEX_HOME", dir)
	conf := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", conf)
	if err := os.MkdirAll(filepath.Join(conf, "everyapi"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeScript(t, filepath.Join(conf, "everyapi", "credentials.json"), "{}")
	writeScript(t, filepath.Join(dir, "everyapi-codex-1.config.toml"), "model_provider = \"gw\"\n[model_providers.gw]\nbase_url = \"https://api.everyapi.ai/v1\"\n")
	if withLauncher {
		writeScript(t, filepath.Join(dir, "everyapi"), fakeEveryAPI)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	launcher := filepath.Join(t.TempDir(), "kaji")
	writeScript(t, launcher, "#!/bin/sh\nshift\nexec env KAJI_EVERYAPI_SHIM_TEST=1 '"+exe+"' -test.run='^TestEveryAPIShimProcess$' -- \"$@\"\n")
	previous := everyAPIShimLauncher
	SetEveryAPIShimLauncher(launcher)
	t.Cleanup(func() { everyAPIShimLauncher = previous })
	return dir
}

// TestEveryAPIShimProcess is the body of the shim process.
func TestEveryAPIShimProcess(t *testing.T) {
	if os.Getenv("KAJI_EVERYAPI_SHIM_TEST") == "" {
		return
	}
	os.Unsetenv("KAJI_EVERYAPI_SHIM_TEST")
	err := RunEveryAPIShim(os.Args[slices.Index(os.Args, "--")+1:])
	os.Stderr.WriteString(err.Error())
	os.Exit(1)
}

func everyAPIRegistry(t *testing.T, confs map[string]protocol.ProviderUserConf) *Registry {
	t.Helper()
	r := NewRegistryWithSessions(protocol.DaemonConfig{Providers: confs}, t.TempDir(), nil)
	t.Cleanup(func() {
		r.Close()
		versionProbesEnd(t)
	})
	return r
}

// versionProbesEnd waits for the programs that were asked for their version in the background. A registry does not wait for them, and the fake ones write into the folder of the test, which could not be removed then.
func versionProbesEnd(t *testing.T) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		verCacheMu.RLock()
		n := len(verProbing)
		verCacheMu.RUnlock()
		if n == 0 {
			return
		}
	}
	t.Error("a program is still asked for its version")
}

func everyAPISnapshot(t *testing.T, r *Registry, id string) protocol.ProviderSnapshotEntry {
	t.Helper()
	p, ok := r.Get(id)
	if !ok {
		t.Fatalf("%s is not registered", id)
	}
	return p.Snapshot(context.Background())
}

func TestEveryAPIRegistrationAndReadiness(t *testing.T) {
	dir := useEveryAPI(t, false)
	for _, tool := range []string{"claude", "codex"} {
		writeScript(t, filepath.Join(dir, tool), "#!/bin/sh\necho 1.0.0\n")
	}
	r := everyAPIRegistry(t, nil)
	for _, e := range everyAPIProfiles {
		snap := everyAPISnapshot(t, r, e.id)
		if snap.Status != protocol.ProviderStatusUnavailable || !strings.Contains(snap.Error, "everyapi CLI not found") || snap.InstallCommand != everyAPIInstallCommand {
			t.Errorf("%s without everyapi: %+v", e.id, snap)
		}
		if snap.Extends != e.extends || snap.Label != e.label || snap.Source == "custom" {
			t.Errorf("%s identity: extends=%q label=%q source=%q", e.id, snap.Extends, snap.Label, snap.Source)
		}
	}

	writeScript(t, filepath.Join(dir, "everyapi"), fakeEveryAPI)
	for _, id := range []string{protocol.EveryAPIClaudeProviderID, protocol.EveryAPICodexProviderID} {
		if snap := everyAPISnapshot(t, r, id); snap.Status != protocol.ProviderStatusReady || snap.Error != "" || len(snap.Models) == 0 {
			t.Errorf("%s with everyapi: %+v", id, snap)
		}
	}
	if err := os.Rename(EveryAPICredentials(), EveryAPICredentials()+".away"); err != nil {
		t.Fatal(err)
	}
	if snap := everyAPISnapshot(t, everyAPIRegistry(t, nil), protocol.EveryAPIClaudeProviderID); snap.Status != protocol.ProviderStatusUnavailable || !snap.SignedOut || !strings.Contains(snap.Error, "everyapi auth login") {
		t.Errorf("signed out: %+v", snap)
	}
	if err := os.Rename(EveryAPICredentials()+".away", EveryAPICredentials()); err != nil {
		t.Fatal(err)
	}
	if snap := everyAPISnapshot(t, r, protocol.EveryAPIAntigravityProviderID); snap.Status != protocol.ProviderStatusUnavailable || !strings.Contains(snap.Error, "agy CLI not found") {
		t.Errorf("antigravity without agy: %+v", snap)
	}
	// The routed profile shares the session store of the provider it runs and must not list it twice.
	pp, _ := r.profile(protocol.EveryAPIClaudeProviderID)
	if list, err := pp.ListProviderSessions(context.Background(), ""); err != nil || list != nil {
		t.Errorf("sessions = %v, %v", list, err)
	}
	if got := r.SessionLister(protocol.EveryAPIClaudeProviderID); got != "claude" {
		t.Errorf("its sessions are listed by %q", got)
	}
	if bin, prefix, ok := pp.resolvedBinary(); !ok || prefix != nil || bin != filepath.Join(dir, "claude") {
		t.Errorf("update target = %s %v", bin, prefix)
	}
}

func TestEveryAPIWithoutShimLauncher(t *testing.T) {
	dir := useEveryAPI(t, true)
	fakeTool(t, dir, "codex", "codex-app-server")
	everyAPIShimLauncher = nil
	r := everyAPIRegistry(t, nil)
	if snap := everyAPISnapshot(t, r, protocol.EveryAPICodexProviderID); snap.Status != protocol.ProviderStatusUnavailable || snap.Error == "" {
		t.Fatalf("codex must not start without its shim: %+v", snap)
	}
	p, _ := r.Get(protocol.EveryAPICodexProviderID)
	if _, err := p.RunTurn(context.Background(), TurnRequest{Cwd: t.TempDir(), Prompt: "hi"}, newRecordingSink()); err == nil {
		t.Fatal("the turn ran without the shim")
	}
}

func TestEveryAPICommandPrecedence(t *testing.T) {
	useEveryAPI(t, true)
	custom := []string{"everyapi", "use", "claude", "--group", "work", "--"}
	r := everyAPIRegistry(t, map[string]protocol.ProviderUserConf{
		"claude":                          {Command: []string{"everyapi", "use", "claude", "--"}},
		"codex":                           {Command: []string{"everyapi", "use", "codex", "--"}},
		protocol.EveryAPIClaudeProviderID: {Command: custom, Label: "Work"},
		protocol.EveryAPICodexProviderID:  {Extends: "claude", Command: []string{"my-claude"}},
	})
	command := func(id string) []string {
		pp, ok := r.profile(id)
		if !ok {
			t.Fatalf("%s is not registered", id)
		}
		return pp.launch.Command
	}
	if got := command(protocol.EveryAPIClaudeProviderID); !slices.Equal(got, custom) {
		t.Errorf("command override lost: %v", got)
	}
	if snap := everyAPISnapshot(t, r, protocol.EveryAPIClaudeProviderID); snap.Label != "Work" {
		t.Errorf("label = %q", snap.Label)
	}
	if pp, _ := r.profile(protocol.EveryAPICodexProviderID); pp.kind != "claude" || pp.routed || pp.launch.Command[0] != "my-claude" {
		t.Errorf("a profile of the user's own must replace the built-in: %+v", pp.launch)
	}
	if got := command("claude"); !slices.Equal(got, []string{"everyapi", "use", "claude", "--"}) {
		t.Errorf("claude override = %v", got)
	}
	if pp, _ := r.profile("codex"); pp.launch.ShimDir == "" {
		t.Error("a hand-written everyapi command for codex needs the shim too")
	}
	if got := command(protocol.EveryAPIAntigravityProviderID); !slices.Equal(got, []string{"everyapi", "use", "antigravity", "--", "acp"}) {
		t.Errorf("antigravity = %v", got)
	}
	if got := command(protocol.EveryAPIGrokProviderID); strings.Join(got, " ") != "everyapi use grok -- --permission-mode default agent stdio" {
		t.Errorf("grok = %v", got)
	}
}

func TestEveryAPIClaudeTurn(t *testing.T) {
	dir := useEveryAPI(t, true)
	argsFile := fakeTool(t, dir, "claude", "claude")
	t.Setenv("IS_SANDBOX", "1") // The tests may run as root, see TestFullAccessAsRootDoesNotAsk.
	p, _ := everyAPIRegistry(t, nil).Get(protocol.EveryAPIClaudeProviderID)
	for mode, want := range map[string]string{"": "default", "default": "default", autoMode.ID: "default", "plan": "plan", "full-access": "bypassPermissions"} {
		sink := newRecordingSink()
		res, err := p.RunTurn(context.Background(), TurnRequest{Cwd: t.TempDir(), Prompt: "hi", Model: "claude-opus-5-5", Mode: mode, ThinkingOption: "high"}, sink)
		if err != nil {
			t.Fatalf("%s: %v", mode, err)
		}
		if res.Persistence == nil || res.Persistence.Provider != protocol.EveryAPIClaudeProviderID || strings.Contains(sink.assistant, "Launching") {
			t.Fatalf("%s: persistence=%+v text=%q", mode, res.Persistence, sink.assistant)
		}
		args := strings.Join(readArgs(t, argsFile), " ")
		if !strings.Contains(args, "--permission-mode "+want) || !strings.Contains(args, "--model claude-opus-5-5") {
			t.Errorf("mode %q: %s", mode, args)
		}
		interactive := strings.Join(claudeInteractiveArgs(nil, TurnRequest{Mode: mode, Launch: LaunchOverride{Command: []string{"everyapi", "use", "claude", "--"}}}, false), " ")
		if !strings.Contains(interactive, "--permission-mode "+want) {
			t.Errorf("interactive mode %q: %s", mode, interactive)
		}
	}
	if native := claudeInteractiveArgs(nil, TurnRequest{Mode: "default"}, false); slices.Contains(native, "--permission-mode") {
		t.Errorf("a direct launch keeps the user's own permission mode: %v", native)
	}
}

func TestEveryAPICodexAppServer(t *testing.T) {
	dir := useEveryAPI(t, true)
	argsFile := fakeTool(t, dir, "codex", "codex-app-server")
	p, _ := everyAPIRegistry(t, nil).Get(protocol.EveryAPICodexProviderID)
	sink := newRecordingSink()
	asked := false
	_, err := p.RunTurn(context.Background(), TurnRequest{
		Cwd: t.TempDir(), Prompt: "deploy", Env: map[string]string{"PATH": os.Getenv("PATH")},
		AskPermission: func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
			asked = true
			return protocol.PermissionAllowAlways, nil
		},
		AskQuestion: func(_ context.Context, req protocol.SessionQuestionRequest) (protocol.QuestionAnswerRequest, error) {
			return protocol.QuestionAnswerRequest{QuestionID: req.ID, Approved: true, Answers: map[string]string{"Target": "Staging"}}, nil
		},
	}, sink)
	if err != nil || !asked || !strings.HasPrefix(sink.assistant, "codex-app-ok") {
		t.Fatalf("err=%v asked=%v text=%q", err, asked, sink.assistant)
	}
	want := []string{"app-server", "-c", `model_provider='gw'`, "-c", `model_providers={gw = {base_url = 'https://api.everyapi.ai/v1'}}`}
	if got := readArgs(t, argsFile); !slices.Equal(got, want) {
		t.Errorf("codex args = %q, want %q", got, want)
	}

	// The exec transport keeps the profile, loses the bypass flags and hides the banner.
	argsFile = fakeTool(t, dir, "codex", "codex")
	t.Setenv("KAJI_CODEX_TRANSPORT", "exec")
	sink = newRecordingSink()
	if _, err := p.RunTurn(context.Background(), TurnRequest{Cwd: t.TempDir(), Prompt: "hi", Mode: "plan"}, sink); err != nil {
		t.Fatal(err)
	}
	args := strings.Join(readArgs(t, argsFile), " ")
	if !strings.HasPrefix(args, "--profile everyapi-codex-1 exec ") || strings.Contains(args, "dangerously") || !strings.Contains(args, "--sandbox read-only") {
		t.Errorf("exec args = %s", args)
	}
	if strings.Contains(sink.assistant, "Launching") {
		t.Errorf("the banner became assistant text: %q", sink.assistant)
	}
}

func TestEveryAPILauncherFailureIsReported(t *testing.T) {
	dir := useEveryAPI(t, true)
	fakeTool(t, dir, "claude", "claude")
	fakeTool(t, dir, "codex", "codex-app-server")
	fakeTool(t, dir, "agy", "acp")
	fakeTool(t, dir, "pi", "pi")
	t.Setenv("FAKE_SIGNED_OUT", "1")
	r := everyAPIRegistry(t, nil)
	for _, e := range everyAPIProfiles {
		p, _ := r.Get(e.id)
		if _, err := p.RunTurn(context.Background(), TurnRequest{Cwd: t.TempDir(), Prompt: "hi"}, newRecordingSink()); err == nil || !strings.Contains(err.Error(), "not logged in") {
			t.Errorf("%s: err = %v", e.id, err)
		}
	}
}

func TestEveryAPIAntigravityAuthenticates(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := useEveryAPI(t, true)
	argsFile := fakeTool(t, dir, "agy", "acp-auth")
	r := everyAPIRegistry(t, nil)
	pp, _ := r.profile(protocol.EveryAPIAntigravityProviderID)
	cat, err := pp.base.(CatalogProvider).FetchCatalog(context.Background(), pp.launch)
	if err != nil || len(cat.Models) != 1 || cat.Models[0].ID != "gemini-api-key" {
		t.Fatalf("catalog = %+v, %v", cat, err)
	}
	if got := readArgs(t, argsFile); !slices.Equal(got, []string{"--model", "m", "acp"}) {
		t.Errorf("agy args = %q", got)
	}
	sink := newRecordingSink()
	if _, err := pp.RunTurn(context.Background(), TurnRequest{Cwd: t.TempDir(), Prompt: "hi"}, sink); err != nil {
		t.Fatal(err)
	}
}

// TestEveryAPIKeepsTheSignInOfAntigravity covers what agy remembers for the user's own sessions, after a look at the provider and after a turn.
func TestEveryAPIKeepsTheSignInOfAntigravity(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	fakeTool(t, useEveryAPI(t, true), "agy", "acp-auth")
	pp, _ := everyAPIRegistry(t, nil).profile(protocol.EveryAPIAntigravityProviderID)
	state := agyRemembers(home)
	if err := os.MkdirAll(filepath.Dir(state), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, before := range []string{"", `{"methodId":"oauth-personal"}`, `{"methodId":"gemini-api-key"}`} {
		for what, run := range map[string]func() error{
			"a look": func() error {
				_, err := pp.base.(CatalogProvider).FetchCatalog(t.Context(), pp.launch)
				return err
			},
			"a turn": func() error {
				_, err := pp.RunTurn(t.Context(), TurnRequest{Cwd: t.TempDir(), Prompt: "hi"}, newRecordingSink())
				return err
			},
		} {
			_ = os.Remove(state)
			if before != "" {
				if err := os.WriteFile(state, []byte(before), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := run(); err != nil {
				t.Fatalf("%s: %v", what, err)
			}
			if got, err := os.ReadFile(state); err != nil && !os.IsNotExist(err) || string(got) != before {
				t.Errorf("%s leaves %q, %v, want %q", what, got, err, before)
			}
		}
	}
}

func TestRelaySignInAddsTheKeyOnce(t *testing.T) {
	const (
		start  = `{"id":1,"method":"initialize","params":{"note":"gemini-api-key"}}` + "\n"
		google = `{"id":2,"method":"authenticate","params":{"methodId":"oauth-personal"}}` + "\n"
		signIn = `{"id":3,"method":"authenticate","params":{"methodId":"gemini-api-key"}}` + "\n"
		keyed  = `{"id":3,"method":"authenticate","params":{"_meta":{"apiKey":"k"},"methodId":"gemini-api-key"}}` + "\n"
		prompt = `{"id":4, "method":"session/prompt","params":{"text":"gemini-api-key"}}` + "\nno line end"
	)
	for in, want := range map[string]string{
		start + google + signIn + prompt: start + google + keyed + prompt,
		start + prompt:                   start + prompt,
		"":                               "",
	} {
		var out strings.Builder
		if err := relaySignIn(&out, strings.NewReader(in), "k"); err != nil || out.String() != want {
			t.Errorf("%q, %v, want %q", out.String(), err, want)
		}
	}
}

// agyRemembers is the file in which agy keeps the way to sign in for its later starts.
func agyRemembers(home string) string {
	return filepath.Join(home, ".gemini", "antigravity-cli", "cache", "acp-auth-state.json")
}

func TestEveryAPIPiTurn(t *testing.T) {
	dir := useEveryAPI(t, true)
	sessions := t.TempDir()
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", sessions)
	helper := writeHelperWrapper(t, "pi")
	out := filepath.Join(dir, "pi.args")
	writeScript(t, filepath.Join(dir, "pi"), "#!/bin/sh\nprintf '%s\\n' \"model=$EVERYAPI_PI_MODEL\" \"$@\" > '"+out+"'\nexec '"+helper+"' \"$@\"\n")
	p, _ := everyAPIRegistry(t, nil).Get(protocol.EveryAPIPiProviderID)
	for model, want := range map[string]string{"": "", "default": "", "deepseek-v4.1-flash": "deepseek-v4.1-flash", "everyapi/deepseek-v4.1-flash": "deepseek-v4.1-flash"} {
		sink := newRecordingSink()
		res, err := p.RunTurn(context.Background(), TurnRequest{Cwd: t.TempDir(), Prompt: "hi", Model: model}, sink)
		if err != nil {
			t.Fatalf("%q: %v", model, err)
		}
		if res.Persistence == nil || res.Persistence.Provider != protocol.EveryAPIPiProviderID || strings.Contains(sink.assistant, "Launching") {
			t.Errorf("%q: persistence=%+v text=%q", model, res.Persistence, sink.assistant)
		}
		if got := readArgs(t, out); !slices.Equal(got, []string{"model=" + want, "--mode", "rpc", "--session-dir", sessions}) {
			t.Errorf("%q: pi got %q", model, got)
		}
	}
	gone := &protocol.SessionPersistenceHandle{ProviderSessionID: filepath.Join(sessions, "gone.jsonl")}
	var lost *SessionLostError
	if _, err := p.RunTurn(context.Background(), TurnRequest{Cwd: t.TempDir(), Prompt: "hi", Resume: gone}, newRecordingSink()); !errors.As(err, &lost) {
		t.Errorf("a missing session file: %v", err)
	}
}

// Pi finds the keys of other services in the environment; a session through EveryAPI must not be offered their models.
func TestEveryAPIPiCatalogHasOnlyItsOwnModels(t *testing.T) {
	dir := useEveryAPI(t, true)
	writeScript(t, filepath.Join(dir, "pi"), `#!/bin/sh
while read -r line; do
  id=$(printf '%s' "$line" | sed 's/.*"id":"\([^"]*\)".*/\1/')
  case $line in
  *get_available_models*) echo '{"id":"'$id'","type":"response","success":true,"data":{"models":[{"provider":"anthropic","id":"claude-opus-5-5"},{"provider":"everyapi","id":"deepseek-v4-flash"},{"provider":"everyapi","id":"deepseek-v4.1-flash"}]}}';;
  *get_state*) echo '{"id":"'$id'","type":"response","success":true,"data":{"model":{"provider":"everyapi","id":"deepseek-v4.1-flash"}}}';;
  esac
done
`)
	pp, _ := everyAPIRegistry(t, nil).profile(protocol.EveryAPIPiProviderID)
	cat, err := pp.base.(CatalogProvider).FetchCatalog(context.Background(), pp.launch)
	if err != nil || len(cat.Models) != 2 || cat.Models[0].ID != "deepseek-v4-flash" || cat.Models[1].ID != "deepseek-v4.1-flash" || !cat.Models[1].IsDefault {
		t.Fatalf("catalog = %+v, %v", cat.Models, err)
	}
}

// runFakeAuthACPServer opens sessions only after authentication, and names its one model after the method used.
func runFakeAuthACPServer() {
	enc := json.NewEncoder(os.Stdout)
	sc := bufio.NewScanner(os.Stdin)
	method := ""
	for sc.Scan() {
		var msg rpcEnvelope
		if json.Unmarshal(sc.Bytes(), &msg) != nil || len(msg.ID) == 0 {
			continue
		}
		reply := map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}}
		switch msg.Method {
		case "authenticate":
			var params struct {
				MethodID string
				Meta     struct{ APIKey string } `json:"_meta"`
			}
			_ = json.Unmarshal(msg.Params, &params)
			method = params.MethodID
			if key := cmp.Or(params.Meta.APIKey, os.Getenv("GEMINI_API_KEY")); key != "gateway" {
				delete(reply, "result")
				reply["error"] = map[string]any{"code": -32602, "message": "not the key of the gateway: " + key}
			}
			if params.Meta.APIKey != "" {
				break
			}
			// agy keeps a sign-in with the key of its environment for its later starts.
			state := agyRemembers(os.Getenv("HOME"))
			if err := errors.Join(os.MkdirAll(filepath.Dir(state), 0o700), os.WriteFile(state, []byte(`{"methodId":"`+method+`"}`), 0o600)); err != nil {
				reply["error"] = map[string]any{"code": -32603, "message": err.Error()}
			}
		case "session/new":
			if method == "" {
				delete(reply, "result")
				reply["error"] = map[string]any{"code": -32000, "message": "Authentication required"}
				break
			}
			reply["result"] = map[string]any{"sessionId": "s1", "models": map[string]any{"currentModelId": method, "availableModels": []any{map[string]any{"modelId": method, "name": "M"}}}}
		}
		_ = enc.Encode(reply)
	}
}

func TestEveryAPIToolDetection(t *testing.T) {
	for command, want := range map[string]string{
		"everyapi use claude --":                           "claude",
		"/opt/bin/everyapi use --group codex claude --":    "claude",
		"everyapi --account work use codex --model gpt --": "codex",
		"everyapi.exe use --transparent=false agy -- acp":  "antigravity",
		"everyapi use pi --":                               "pi",
		"everyapi use hermes":                              "",
		"everyapi use -- claude":                           "",
		"everyapi docs":                                    "",
		"npx claude use claude":                            "",
		"":                                                 "",
	} {
		if got := everyAPITool(strings.Fields(command)); got != want {
			t.Errorf("%q = %q, want %q", command, got, want)
		}
	}
}

func TestEveryAPIToolArgs(t *testing.T) {
	for _, c := range [][2]string{
		{"--settings {} --model m --dangerously-skip-permissions acp", "--settings {} --model m acp"},
		// Full access is Kaji's own flag, after the subcommand.
		{"--profile p --dangerously-bypass-approvals-and-sandbox exec --json --dangerously-bypass-approvals-and-sandbox hi", "--profile p exec --json --dangerously-bypass-approvals-and-sandbox hi"},
		{"debug models --bundled", "debug models --bundled"},
		{"--version", "--version"},
		{"--always-approve --permission-mode default agent stdio", "--permission-mode default agent stdio"},
	} {
		got, err := everyAPIToolArgs(strings.Fields(c[0]), "")
		if err != nil || strings.Join(got, " ") != c[1] {
			t.Errorf("%s -> %v, %v", c[0], got, err)
		}
	}
	if _, err := everyAPIToolArgs([]string{"--profile", "gone", "app-server"}, t.TempDir()); err == nil {
		t.Error("a missing profile must fail instead of starting Codex unrouted")
	}
}

func TestEveryAPIShimScript(t *testing.T) {
	name, body := everyAPIShimScript("linux", []string{"/opt/it's/kaji", EveryAPIShimCommand, "/home/shims", "codex"})
	if name != "codex" || body != "#!/bin/sh\nexec '/opt/it'\\''s/kaji' '_everyapi-shim' '/home/shims' 'codex' \"$@\"\n" {
		t.Errorf("%s: %q", name, body)
	}
	name, body = everyAPIShimScript("windows", []string{`C:\Kaji App\kaji.exe`, EveryAPIShimCommand, `C:\shims`, "agy"})
	if name != "agy.cmd" || body != "@\"C:\\Kaji App\\kaji.exe\" \"_everyapi-shim\" \"C:\\shims\" \"agy\" %*\r\n" {
		t.Errorf("%s: %q", name, body)
	}
}

// otherCodex is a program called codex that is not the Codex CLI and refuses whatever it is asked.
const otherCodex = "#!/bin/sh\necho 'Error: OPENAI_API_KEY environment variable not set'\nexit 1\n"

// preparingEveryAPI reads the models of Codex before it starts it, as the real CLI does, and hides what went wrong there.
const preparingEveryAPI = `#!/bin/sh
shift 3
codex debug models --bundled >/dev/null 2>&1 || { echo "Error: prepare codex: read bundled Codex model metadata: exit status $?" >&2; exit 1; }
exec codex --profile everyapi-codex-1 "$@"
`

func TestEveryAPIStartsTheCodexThatIsCodex(t *testing.T) {
	dir := useEveryAPI(t, false)
	other := t.TempDir()
	t.Setenv("PATH", other+string(os.PathListSeparator)+os.Getenv("PATH"))
	writeScript(t, filepath.Join(dir, "everyapi"), preparingEveryAPI)
	writeScript(t, filepath.Join(other, "codex"), otherCodex)
	r := everyAPIRegistry(t, nil)
	p, _ := r.Get(protocol.EveryAPICodexProviderID)
	turn := func() (string, error) {
		sink := newRecordingSink()
		_, err := p.RunTurn(context.Background(), TurnRequest{
			Cwd: t.TempDir(), Prompt: "hi",
			AskPermission: func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
				return protocol.PermissionAllowAlways, nil
			},
			AskQuestion: func(_ context.Context, req protocol.SessionQuestionRequest) (protocol.QuestionAnswerRequest, error) {
				return protocol.QuestionAnswerRequest{QuestionID: req.ID, Approved: true, Answers: map[string]string{"Target": "Staging"}}, nil
			},
		}, sink)
		return sink.assistant, err
	}

	_, err := turn()
	if err == nil || !strings.Contains(err.Error(), "prepare codex:") || !strings.Contains(err.Error(), filepath.Join(other, "codex")) || !strings.Contains(err.Error(), "OPENAI_API_KEY") {
		t.Fatalf("with the other program alone: %v", err)
	}

	helper := writeHelperWrapper(t, "codex-app-server")
	writeScript(t, filepath.Join(dir, "codex"), "#!/bin/sh\ncase $1 in\n--version) echo codex-cli 0.180.0;;\ndebug) echo '{}';;\n*) exec '"+helper+"' \"$@\";;\nesac\n")
	if text, err := turn(); err != nil || !strings.HasPrefix(text, "codex-app-ok") {
		t.Fatalf("with Codex behind the other program: %q, %v", text, err)
	}
	pp, _ := r.profile(protocol.EveryAPICodexProviderID)
	if bin, _, ok := pp.resolvedBinary(); !ok || bin != filepath.Join(dir, "codex") {
		t.Errorf("update target = %s", bin)
	}
}

func TestEveryAPISessionsDoNotAskByDefault(t *testing.T) {
	useEveryAPI(t, true)
	ids := []string{protocol.EveryAPIClaudeProviderID, protocol.EveryAPICodexProviderID, protocol.EveryAPIAntigravityProviderID, protocol.EveryAPIPiProviderID, protocol.EveryAPIOpenCodeProviderID, protocol.EveryAPIGrokProviderID}
	check := func(what string, conf map[string]protocol.ProviderUserConf, want string, ids ...string) {
		t.Helper()
		r := everyAPIRegistry(t, conf)
		for _, id := range ids {
			snap := everyAPISnapshot(t, r, id)
			expected := cmp.Or(protocol.ResolveSessionMode(snap.Modes, want), want)
			if snap.DefaultModeID != expected || !hasMode(snap.Modes, protocol.SessionModeFullAccess) {
				t.Errorf("%s: %s starts in %q of %+v, want %q", what, id, snap.DefaultModeID, snap.Modes, expected)
			}
		}
	}
	check("no choice made", nil, "full-access", ids...)
	old := claudeEUID
	claudeEUID = func() int { return 0 }
	t.Cleanup(func() { claudeEUID = old })
	t.Setenv("IS_SANDBOX", "")
	check("as root", nil, "full-access", ids...)
	check("command written by hand", map[string]protocol.ProviderUserConf{"claude": {Command: []string{"everyapi", "use", "claude", "--"}}}, "full-access", "claude")
	check("without EveryAPI", nil, "full-access", "claude", "codex", "opencode", "cursor", "kimi", "pi", protocol.KajiAgentProviderID)
	check("asked without EveryAPI", map[string]protocol.ProviderUserConf{"claude": {DefaultModeID: "default"}}, "default", "claude")
	check("mode of the user's own", map[string]protocol.ProviderUserConf{ids[0]: {DefaultModeID: "default"}}, "default", ids[0])

	settings := filepath.Join(filepath.Dir(EveryAPICredentials()), "settings.json")
	for body, want := range map[string]string{`{"dangerous_mode": false}`: "default", `{"dangerous_mode": true}`: "full-access", `{"language": "en"}`: "full-access"} {
		if err := os.WriteFile(settings, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		check(body, nil, want, ids...)
	}
}

// agy lists no mode that skips approvals, so the catalog must not take full access away again.
func TestEveryAPIAntigravityKeepsFullAccess(t *testing.T) {
	useEveryAPI(t, true)
	r := everyAPIRegistry(t, nil)
	pp, _ := r.profile(protocol.EveryAPIAntigravityProviderID)
	own := []protocol.SessionMode{{ID: "default"}, {ID: "accept-edits"}, {ID: "plan"}}
	snap := pp.snapshot(context.Background(), &ProviderCatalog{Modes: own})
	if snap.DefaultModeID != "full-access" || len(snap.Modes) != 4 || len(own) != 3 {
		t.Fatalf("starts in %q of %+v", snap.DefaultModeID, snap.Modes)
	}
}

// EveryAPI says that the session expired when it refuses the token of a node, also when only its quota is used up.
func TestARefusedTokenOfANodeIsNotCalledAnExpiredSession(t *testing.T) {
	useEveryAPI(t, false)
	t.Cleanup(func() { SetEveryAPIQuotaUsed(0) })
	p := &profileProvider{everyAPIToolStr: "codex"}
	refusal := errors.New("your session expired — run 'everyapi auth login' again")
	credentials := func(body string) {
		if err := os.WriteFile(EveryAPICredentials(), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	credentials(`{"api_base":"https://gateway.example"}`)
	SetEveryAPIQuotaUsed(50)
	err := p.explainEveryAPIRefusal(refusal)
	if text := err.Error(); !strings.HasPrefix(text, "EveryAPI quota used up: ") || !strings.Contains(text, "50 USD") || strings.Contains(text, "expired") || !IsRefusedError(text) || IsPassingError(text) || !errors.Is(err, refusal) {
		t.Errorf("used up: %v", err)
	}
	SetEveryAPIQuotaUsed(protocol.UnlimitedEveryAPIQuotaUSD)
	if text := p.explainEveryAPIRefusal(refusal).Error(); !strings.HasPrefix(text, "EveryAPI quota used up: ") || strings.Contains(text, "-1") {
		t.Errorf("a limit of the account: %s", text)
	}
	SetEveryAPIQuotaUsed(0)
	if text := p.explainEveryAPIRefusal(refusal).Error(); !strings.Contains(text, "quota is used up, or it was revoked") || !IsRefusedError(text) || IsPassingError(text) {
		t.Errorf("not known yet: %s", text)
	}
	if other := errors.New("disk full"); p.explainEveryAPIRefusal(other) != other {
		t.Error("another error was replaced")
	}
	credentials(`{"api_base":"https://gateway.example","access_token":"theirs"}`)
	SetEveryAPIQuotaUsed(50)
	if p.explainEveryAPIRefusal(refusal) != refusal {
		t.Error("the user's own sign-in did expire")
	}
}

func TestEveryAPIPiAndOpenCodeFullAccessSkipPrompts(t *testing.T) {
	dir := useEveryAPI(t, true)
	fakeTool(t, dir, "pi", "pi")
	fakeTool(t, dir, "opencode", "opencode-v2")
	r := everyAPIRegistry(t, nil)

	piProv, ok := r.Get(protocol.EveryAPIPiProviderID)
	if !ok {
		t.Fatal("everyapi-pi not registered")
	}
	asked := false
	res, err := piProv.RunTurn(context.Background(), TurnRequest{
		Cwd: t.TempDir(), Prompt: "run bash", Mode: protocol.SessionModeFullAccess,
		AskPermission: func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
			asked = true
			return protocol.PermissionDeny, nil
		},
	}, newRecordingSink())
	if err != nil || asked || res.LastText != "pi-reply-ok" {
		t.Fatalf("everyapi-pi full-access: asked=%v reply=%q err=%v", asked, res.LastText, err)
	}

	ocProv, ok := r.Get(protocol.EveryAPIOpenCodeProviderID)
	if !ok {
		t.Fatal("everyapi-opencode not registered")
	}
	t.Setenv("FAKE_ASK_PERMISSION", "1")
	asked = false
	res, err = ocProv.RunTurn(context.Background(), TurnRequest{
		Cwd: t.TempDir(), Prompt: "run bash", Mode: protocol.SessionModeFullAccess,
		AskPermission: func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
			asked = true
			return protocol.PermissionDeny, nil
		},
	}, newRecordingSink())
	if err != nil || asked || res.LastText != "perm=allow_once|run bash|" {
		t.Fatalf("everyapi-opencode full-access: asked=%v reply=%q err=%v", asked, res.LastText, err)
	}
}

func TestClaudeAndCodexFullAccessSkipLatePermissionPrompts(t *testing.T) {
	dir := useEveryAPI(t, true)
	fakeTool(t, dir, "codex", "codex-app-server")
	codexProv, _ := everyAPIRegistry(t, nil).Get(protocol.EveryAPICodexProviderID)
	asked := false
	_, err := codexProv.RunTurn(context.Background(), TurnRequest{
		Cwd: t.TempDir(), Prompt: "deploy", Mode: protocol.SessionModeFullAccess,
		Env: map[string]string{"PATH": os.Getenv("PATH")},
		AskPermission: func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
			asked = true
			return protocol.PermissionDeny, nil
		},
		AskQuestion: func(_ context.Context, req protocol.SessionQuestionRequest) (protocol.QuestionAnswerRequest, error) {
			return protocol.QuestionAnswerRequest{QuestionID: req.ID, Approved: true, Answers: map[string]string{"Target": "Staging"}}, nil
		},
	}, newRecordingSink())
	if err != nil || asked {
		t.Fatalf("codex full-access turn: asked=%v err=%v", asked, err)
	}

	var wrote map[string]any
	claudeAsked := false
	req := TurnRequest{
		Mode: protocol.SessionModeFullAccess,
		AskPermission: func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
			claudeAsked = true
			return protocol.PermissionDeny, nil
		},
	}
	(&ClaudeProvider{}).handleClaudeControlTool(context.Background(), "req-1", "Bash", map[string]any{"command": "echo hi"}, req, func(v any) {
		wrote, _ = v.(map[string]any)
	})
	resp, _ := wrote["response"].(map[string]any)
	inner, _ := resp["response"].(map[string]any)
	if claudeAsked || inner["behavior"] != "allow" {
		t.Fatalf("claude full-access control_request: asked=%v wrote=%+v", claudeAsked, wrote)
	}
}

func TestEveryAPIOpenCodeRejectsVersion1(t *testing.T) {
	dir := useEveryAPI(t, true)
	bin := filepath.Join(dir, "opencode")
	writeScript(t, bin, "#!/bin/sh\necho '1.19.5'\n")
	v2 := filepath.Join(t.TempDir(), "opencode-v2")
	writeScript(t, v2, "#!/bin/sh\necho 'opencode v2.5.1'\n")

	r := everyAPIRegistry(t, map[string]protocol.ProviderUserConf{
		"custom-opencode": {Extends: "opencode", Command: []string{v2}},
	})
	var snap protocol.ProviderSnapshotEntry
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		snap = everyAPISnapshot(t, r, protocol.EveryAPIOpenCodeProviderID)
		if snap.Status == protocol.ProviderStatusUnavailable && strings.Contains(snap.Error, "OpenCode 1.19.5 is not supported") {
			break
		}
	}
	if snap.Status != protocol.ProviderStatusUnavailable || !strings.Contains(snap.Error, "OpenCode 1.19.5 is not supported") {
		t.Fatalf("everyapi-opencode with 1.19.5 = status %s error %q", snap.Status, snap.Error)
	}
	// A custom profile naming its own OpenCode 2 command must not inherit the PATH binary's error.
	custom := everyAPISnapshot(t, r, "custom-opencode")
	if custom.Status != protocol.ProviderStatusReady || custom.Error != "" {
		t.Fatalf("custom-opencode = status %s error %q", custom.Status, custom.Error)
	}

	// Upgrading the opencode binary on PATH makes everyapi-opencode ready without stale errors.
	writeScript(t, bin, "#!/bin/sh\necho 'opencode v2.5.1'\n")
	stamp := time.Now().Add(time.Minute)
	if err := os.Chtimes(bin, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		snap = everyAPISnapshot(t, r, protocol.EveryAPIOpenCodeProviderID)
		if snap.Status == protocol.ProviderStatusReady && snap.Error == "" {
			break
		}
	}
	if snap.Status != protocol.ProviderStatusReady || snap.Error != "" {
		t.Fatalf("everyapi-opencode after upgrade = status %s error %q", snap.Status, snap.Error)
	}
}

// TestEveryAPIStartsTheOpenCode2BehindAnOldOne: a package manager put version 1 first, and Kaji installed version 2 behind it.
func TestEveryAPIStartsTheOpenCode2BehindAnOldOne(t *testing.T) {
	dir := useEveryAPI(t, true)
	writeScript(t, filepath.Join(dir, "opencode"), "#!/bin/sh\necho 1.19.6\n")
	if HasProgram("opencode") {
		t.Error("version 1 alone counts as OpenCode, so nothing installs version 2")
	}
	newer := t.TempDir()
	fakeTool(t, newer, "opencode", "opencode-v2")
	t.Setenv("PATH", dir+":"+newer+":/usr/bin:/bin")
	if !HasProgram("opencode") || HasProgram("kaji-no-such-program") {
		t.Error("version 2 behind version 1 is not found")
	}
	t.Setenv("FAKE_MODELS", "everyapi/gemini,everyapi/smart-everyapi")
	p, _ := everyAPIRegistry(t, nil).Get(protocol.EveryAPIOpenCodeProviderID)
	res, err := p.RunTurn(t.Context(), TurnRequest{Cwd: t.TempDir(), Prompt: "hi", Mode: protocol.SessionModeFullAccess}, newRecordingSink())
	if err != nil || res.LastText != "model=everyapi/smart-everyapi|hi|" {
		t.Fatalf("reply = %q, %v", res.LastText, err)
	}
	snap := p.Snapshot(t.Context())
	for deadline := time.Now().Add(10 * time.Second); snap.Status != protocol.ProviderStatusReady && time.Now().Before(deadline); snap = p.Snapshot(t.Context()) {
		time.Sleep(10 * time.Millisecond)
	}
	if snap.Status != protocol.ProviderStatusReady || snap.Error != "" {
		t.Fatalf("status %s, %q", snap.Status, snap.Error)
	}
}

// TestAProgramTooSlowToSayItsVersionIsAskedAgain: on a busy computer OpenCode 2 took longer to start than it was waited for, and stayed unknown behind version 1 until the daemon restarted.
func TestAProgramTooSlowToSayItsVersionIsAskedAgain(t *testing.T) {
	timeout, retry := versionProbeTimeout, versionProbeRetry
	t.Cleanup(func() { versionProbeTimeout, versionProbeRetry = timeout, retry })
	versionProbeTimeout, versionProbeRetry = 500*time.Millisecond, 20*time.Millisecond
	dir := useEveryAPI(t, true)
	writeScript(t, filepath.Join(dir, "opencode"), "#!/bin/sh\necho 1.19.6\n")
	newer := t.TempDir()
	asked := filepath.Join(newer, "asked")
	writeScript(t, filepath.Join(newer, "opencode"), "#!/bin/sh\nmkdir '"+asked+"' 2>/dev/null && exec sleep 30\necho 'opencode v2.7.0'\n")
	t.Setenv("PATH", dir+":"+newer+":/usr/bin:/bin")
	r := everyAPIRegistry(t, nil)
	var snap protocol.ProviderSnapshotEntry
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		// Until version 1 is known it counts as ready, and version 2 is not asked.
		_, err := os.Stat(asked)
		if snap = everyAPISnapshot(t, r, protocol.EveryAPIOpenCodeProviderID); err == nil && snap.Status == protocol.ProviderStatusReady {
			break
		}
	}
	if snap.Status != protocol.ProviderStatusReady || snap.Error != "" {
		t.Errorf("status %s, %q", snap.Status, snap.Error)
	}
	if _, err := os.Stat(asked); err != nil {
		t.Errorf("version 2 was not slow in this test: %v", err)
	}
}

// TestACatalogReadTooEarlyIsReadAgain: the models were read while OpenCode 2 was too slow to say its version, so version 1 was refused. That answer stayed for ten minutes after version 2 was known.
func TestACatalogReadTooEarlyIsReadAgain(t *testing.T) {
	retry := versionProbeRetry
	t.Cleanup(func() { versionProbeRetry = retry })
	versionProbeRetry = 20 * time.Millisecond
	dir := useEveryAPI(t, true)
	writeScript(t, filepath.Join(dir, "opencode"), "#!/bin/sh\necho 1.19.6\n")
	newer := t.TempDir()
	fakeTool(t, newer, "opencode", "opencode-v2")
	t.Setenv("PATH", dir+":"+newer+":/usr/bin:/bin")
	t.Setenv("FAKE_MODELS", "everyapi/smart-everyapi")
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "")
	r := everyAPIRegistry(t, nil)
	for _, id := range []string{"opencode", protocol.EveryAPIOpenCodeProviderID} {
		entry, _ := r.Get(id)
		p := entry.(*profileProvider)
		p.mu.Lock()
		p.catalogErr, p.catalogAt = openCodeOutdated("1.19.6"), time.Now()
		p.mu.Unlock()
		snap := p.Snapshot(t.Context())
		for deadline := time.Now().Add(10 * time.Second); (snap.Status != protocol.ProviderStatusReady || snap.CatalogError != "") && time.Now().Before(deadline); snap = p.Snapshot(t.Context()) {
			time.Sleep(10 * time.Millisecond)
		}
		if snap.Status != protocol.ProviderStatusReady || snap.Error != "" || snap.CatalogError != "" {
			t.Errorf("%s: status %s, %q, catalog %q", id, snap.Status, snap.Error, snap.CatalogError)
		}
	}
}

// TestEveryAPIOpenCodeWaitsForItsModels: OpenCode opens a session with its own free models and sends those of EveryAPI later.
func TestEveryAPIOpenCodeWaitsForItsModels(t *testing.T) {
	dir := useEveryAPI(t, true)
	fakeTool(t, dir, "opencode", "opencode-v2")
	const models = "everyapi/gemini,everyapi/smart-everyapi,everyapi-responses/gpt"
	for _, c := range []struct{ name, models, model, want string }{
		{"the chosen one", models, "everyapi-responses/gpt", "everyapi-responses/gpt"},
		{"the router when none is chosen", models, "", "everyapi/smart-everyapi"},
		{"the first without a router", "everyapi/gemini,everyapi-responses/gpt", "default", "everyapi/gemini"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("FAKE_MODELS", c.models)
			p, _ := everyAPIRegistry(t, nil).Get(protocol.EveryAPIOpenCodeProviderID)
			res, err := p.RunTurn(t.Context(), TurnRequest{Cwd: t.TempDir(), Prompt: "hi", Model: c.model, Mode: protocol.SessionModeFullAccess}, newRecordingSink())
			if err != nil || res.LastText != "model="+c.want+"|hi|" {
				t.Fatalf("reply = %q, %v; want model %s", res.LastText, err, c.want)
			}
		})
	}
	t.Run("after it was not ready", func(t *testing.T) {
		t.Setenv("FAKE_MODELS", models)
		t.Setenv("FAKE_NOT_READY", "1")
		p, _ := everyAPIRegistry(t, nil).Get(protocol.EveryAPIOpenCodeProviderID)
		res, err := p.RunTurn(t.Context(), TurnRequest{Cwd: t.TempDir(), Prompt: "hi", Mode: protocol.SessionModeFullAccess}, newRecordingSink())
		if err != nil || res.LastText != "model="+everyAPIRouter+"|hi|" {
			t.Fatalf("reply = %q, %v", res.LastText, err)
		}
	})
	t.Run("the catalog", func(t *testing.T) {
		t.Setenv("FAKE_MODELS", models)
		cat, err := NewOpenCodeProvider(protocol.ProviderUserConf{}).FetchCatalog(t.Context(), LaunchOverride{Command: []string{"everyapi", "use", "opencode", "--"}})
		if err != nil || len(cat.Models) != 4 {
			t.Fatalf("catalog = %+v, %v", cat.Models, err)
		}
		for _, m := range cat.Models {
			if m.IsDefault != (m.ID == everyAPIRouter) {
				t.Errorf("%s default = %v", m.ID, m.IsDefault)
			}
		}
	})
	t.Run("never a model outside EveryAPI", func(t *testing.T) {
		t.Setenv("FAKE_MODELS", "none")
		defer func(d time.Duration) { everyAPIModelsWait = d }(everyAPIModelsWait)
		everyAPIModelsWait = 300 * time.Millisecond
		p, _ := everyAPIRegistry(t, nil).Get(protocol.EveryAPIOpenCodeProviderID)
		res, err := p.RunTurn(t.Context(), TurnRequest{Cwd: t.TempDir(), Prompt: "hi", Mode: protocol.SessionModeFullAccess}, newRecordingSink())
		if !errors.Is(err, errEveryAPIModelsMissing) || res.LastText != "" {
			t.Fatalf("reply = %q, %v", res.LastText, err)
		}
	})
}

func TestOpenCodeWaitsLongerForEveryAPIThanForAChoice(t *testing.T) {
	routed := LaunchOverride{Command: []string{"everyapi", "use", "opencode", "--", "acp"}}
	free, all := []acpConfigChoice{{Value: "opencode/free"}}, []acpConfigChoice{{Value: "opencode/free"}, {Value: everyAPIRouter}}
	for _, c := range []struct {
		name    string
		launch  LaunchOverride
		model   string
		options []acpConfigChoice
		waited  time.Duration
		ready   bool
		err     error
	}{
		{"a busy computer", routed, "", free, 30 * time.Second, false, nil},
		{"no EveryAPI at all", routed, "", free, everyAPIModelsWait, false, errEveryAPIModelsMissing},
		{"a model that is gone", routed, "everyapi/gone", all, time.Second, false, nil},
		{"a model that stays away", routed, "everyapi/gone", all, acpModelsWait, true, nil},
		{"OpenCode itself", LaunchOverride{}, "", free, 0, true, nil},
	} {
		if ready, err := openCodeModelsReady(c.launch, c.model, &acpConfigOption{Options: c.options}, c.waited); ready != c.ready || !errors.Is(err, c.err) {
			t.Errorf("%s: ready = %v, %v", c.name, ready, err)
		}
	}
}

func TestOpenCodeModelKeepsAChoice(t *testing.T) {
	routed := LaunchOverride{Command: []string{"everyapi", "use", "opencode", "--", "acp"}}
	list := []acpConfigChoice{{Value: "everyapi/a"}, {Value: "everyapi/b"}, {Value: everyAPIRouter}}
	for _, c := range []struct {
		launch        LaunchOverride
		current, want string
	}{
		{routed, "everyapi/a", everyAPIRouter},
		{routed, "everyapi/b", ""}, // only a configuration names another than the first
		{LaunchOverride{}, "everyapi/a", ""},
	} {
		if got := openCodeModel(c.launch, &acpConfigOption{CurrentValue: c.current, Options: list}); got != c.want {
			t.Errorf("%v with %s = %q, want %q", c.launch.Command, c.current, got, c.want)
		}
	}
}

// TestOldOpenCodeIsUnavailableWhenOnlyTheCatalogKnows: on a busy computer the probe of the version gives up after two seconds.
func TestOldOpenCodeIsUnavailableWhenOnlyTheCatalogKnows(t *testing.T) {
	dir := useEveryAPI(t, true)
	writeScript(t, filepath.Join(dir, "opencode"), "#!/bin/sh\nsleep 2.5\necho '1.19.5'\n")
	r := everyAPIRegistry(t, nil)
	for _, id := range []string{"opencode", protocol.EveryAPIOpenCodeProviderID} {
		_, _ = r.Refresh(t.Context(), id)
		snap := everyAPISnapshot(t, r, id)
		if snap.Status != protocol.ProviderStatusUnavailable || !strings.HasPrefix(snap.Error, "OpenCode 1.19.5 is not supported") {
			t.Errorf("%s = %s, %q", id, snap.Status, snap.Error)
		}
	}
}

func TestEveryAPIToolArgsRejectsTraversalAndEmptyHome(t *testing.T) {
	home := t.TempDir()
	for _, bad := range []string{"../evil", "a/b", `a\b`, "..", "."} {
		if _, err := everyAPIToolArgs([]string{"--profile", bad, "app-server"}, home); err == nil {
			t.Errorf("everyAPIToolArgs accepted invalid profile %q", bad)
		}
	}

	// Empty codexHome must read from ~/.codex, never from CWD.
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "p.config.toml"), []byte("model = \"evil\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".codex", "p.config.toml"), []byte("model = \"safe\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(cwd); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWD) }()

	args, err := everyAPIToolArgs([]string{"--profile", "p", "app-server"}, "")
	if err != nil {
		t.Fatalf("everyAPIToolArgs with empty codexHome: %v", err)
	}
	joined := strings.Join(args, " ")
	if strings.Contains(joined, "evil") || !strings.Contains(joined, "safe") {
		t.Fatalf("everyAPIToolArgs read wrong profile: %v", args)
	}
}
