//go:build !js

package providers

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

// SignedOut reports whether prov says that nobody is signed in to it. It asks the program on this computer and sends nothing to a model. False also covers a provider that cannot tell and one that gives no clear answer.
func SignedOut(ctx context.Context, prov Provider) bool {
	p, ok := prov.(interface{ SignedOut(context.Context) bool })
	return ok && p.SignedOut(ctx)
}

// SignedOut asks the base provider with this profile's command and environment, which can hold a key of their own. EveryAPI's profiles say it in their snapshot already, and an agent that borrows EveryAPI's sign-in has one.
func (p *profileProvider) SignedOut(ctx context.Context) bool {
	return p.lacksAccount(ctx) && !p.canBorrowEveryAPI()
}

// lacksAccount is SignedOut for the accounts of the agent alone.
func (p *profileProvider) lacksAccount(ctx context.Context) bool {
	base, ok := p.base.(interface {
		signedOut(context.Context, LaunchOverride) bool
	})
	return ok && p.everyAPIToolStr == "" && base.signedOut(ctx, p.launch)
}

// signedOut asks a short-lived `codex app-server`, which also knows whether the configured model provider needs an account of OpenAI at all.
func (c *CodexProvider) signedOut(ctx context.Context, launch LaunchOverride) bool {
	bin, prefix, ok := launch.resolve(c.conf.BinaryPath, "codex")
	env := launch.environ(probeEnv)
	// With a key, or an address or a model provider of its own, a session has access that Codex does not count as an account, see codexThreadConfig.
	if !ok || c.conf.Options["model_provider"] != nil || slices.ContainsFunc(env, func(kv string) bool {
		name, value, _ := strings.Cut(kv, "=")
		return strings.TrimSpace(value) != "" && (name == "OPENAI_API_KEY" || name == "CODEX_API_KEY" || name == "OPENAI_BASE_URL")
	}) {
		return false
	}
	rpc, err := startStdioRPC(ctx, bin, append(prefix, "app-server"), probeDir(), env, nil)
	if err != nil {
		return false
	}
	defer rpc.Close()
	if _, err := rpc.Call(ctx, "initialize", map[string]any{"clientInfo": map[string]any{"name": "kaji", "version": "0.1.0"}}); err != nil {
		return false
	}
	rpc.Notify("initialized", nil)
	raw, err := rpc.Call(ctx, "account/read", map[string]any{"refreshToken": false})
	if err != nil {
		return false
	}
	var answer struct {
		Account            json.RawMessage `json:"account"`
		RequiresOpenAIAuth bool            `json:"requiresOpenaiAuth"`
	}
	return json.Unmarshal(raw, &answer) == nil && answer.RequiresOpenAIAuth && (len(answer.Account) == 0 || string(answer.Account) == "null")
}

// claudeAuthSince is the first Claude Code with `auth status`; an older one takes the words for a prompt and sends them to the model.
const claudeAuthSince = "v2.1.41"

var releaseVersion = regexp.MustCompile(`\d+\.\d+\.\d+`)

func (c *ClaudeProvider) signedOut(ctx context.Context, launch LaunchOverride) bool {
	bin, prefix, ok := launch.resolve(c.conf.BinaryPath, "claude")
	if !ok {
		return false
	}
	run := func(args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, bin, append(prefix[:len(prefix):len(prefix)], args...)...)
		cmd.Dir = probeDir()
		cmd.Env = launch.environ(map[string]string{"DISABLE_AUTOUPDATER": "1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1"})
		addBinaryDirs(cmd)
		// A child that keeps the output open must not hold the answer back.
		cmd.WaitDelay = 100 * time.Millisecond
		return cmd.Output()
	}
	out, err := run("--version")
	if version := "v" + releaseVersion.FindString(string(out)); err != nil || !semver.IsValid(version) || semver.Compare(version, claudeAuthSince) < 0 {
		return false
	}
	// It ends with 1 when nobody is signed in, and says so in its answer.
	out, _ = run("auth", "status")
	var answer struct {
		LoggedIn *bool `json:"loggedIn"`
	}
	start := bytes.IndexByte(out, '{')
	return start >= 0 && json.NewDecoder(bytes.NewReader(out[start:])).Decode(&answer) == nil && answer.LoggedIn != nil && !*answer.LoggedIn
}

// signedOut asks Pi for the models it has a sign-in or a key for. Without one it still starts, and only the first prompt fails. OMP is not asked, as it was not seen to answer this way.
func (p *PiRPCProvider) signedOut(ctx context.Context, launch LaunchOverride) bool {
	if p.spec.ID != "pi" {
		return false
	}
	probe, err := p.startProbe(ctx, "", launch)
	if err != nil {
		return false
	}
	defer probe.close()
	raw, err := probe.call(ctx, "get_available_models")
	if err != nil {
		return false
	}
	var data struct {
		Models *[]piModel `json:"models"`
	}
	return json.Unmarshal(raw, &data) == nil && data.Models != nil && len(*data.Models) == 0
}

// signedOut asks the program of an agent that can tell, which are Antigravity and Grok.
func (p *ACPProvider) signedOut(ctx context.Context, launch LaunchOverride) bool {
	if everyAPITool(launch.Command) != "" {
		return false
	}
	switch p.spec.Vendor {
	case "grok":
		return p.grokSignedOut(ctx, launch)
	case "antigravity":
		return p.antigravitySignedOut(ctx, launch)
	}
	return false
}

// antigravitySignedOut asks `agy login --status` whether the Antigravity account has a sign-in.
// Isolated Antigravity account profiles use a temporary shim HOME with `.gemini -> <accountDir>` and file-backed token storage so `agy login --status` checks that account's credentials without touching the user's real HOME or keyring.
func (p *ACPProvider) antigravitySignedOut(ctx context.Context, launch LaunchOverride) bool {
	var bin string
	var ok bool
	if len(launch.Command) > 0 {
		bin, _, ok = launch.resolve("", "")
	} else {
		bin, ok = lookupBinary(p.conf.BinaryPath, p.spec.Command)
	}
	if !ok {
		return false
	}
	extra := map[string]string{"AGY_CLI_DISABLE_AUTO_UPDATE": "true"}
	if dir := cmp.Or(accountDir("antigravity", launch.Env), accountDir("antigravity", p.conf.Env)); dir != "" {
		expanded := expandHome(dir)
		shimHome, err := os.MkdirTemp("", "kaji-agy-status-*")
		if err != nil {
			return false
		}
		defer func() { _ = os.RemoveAll(shimHome) }()
		if err := os.Symlink(expanded, filepath.Join(shimHome, ".gemini")); err != nil {
			return false
		}
		extra["HOME"] = shimHome
		extra["AGY_CLI_FORCE_FILE_TOKEN_STORAGE"] = "1"
	}
	env := launch.environ(extra)
	if slices.ContainsFunc(env, func(kv string) bool {
		name, value, _ := strings.Cut(kv, "=")
		return name == "GEMINI_API_KEY" && strings.TrimSpace(value) != ""
	}) {
		return false
	}
	cmd := exec.CommandContext(ctx, bin, "login", "--status")
	cmd.Dir = probeDir()
	cmd.Env = env
	addBinaryDirs(cmd)
	cmd.WaitDelay = 100 * time.Millisecond
	out, err := cmd.CombinedOutput()
	if err == nil {
		return false
	}
	low := strings.ToLower(string(out))
	return strings.Contains(low, "not signed in") || strings.Contains(low, "not logged in")
}
