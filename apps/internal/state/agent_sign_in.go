package state

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/mod/semver"
)

// SignIn is what an agent's own command said about its account.
type SignIn int

const (
	// SignInUnknown is an agent that was not asked, cannot be asked, or gave no clear answer.
	SignInUnknown SignIn = iota
	SignedIn
	SignedOut
)

const (
	signInWait = 5 * time.Second
	signInKept = 5 * time.Minute
	// Older releases of Claude Code take "auth status" for a prompt and send it to the model.
	claudeAuthSince = "v2.1.41"
)

type signInCheck struct {
	result  SignIn
	at      time.Time
	running bool
}

// AgentLoginCommand returns the commands that sign in to the agent id and that tell whether it is signed in, nil for the ones it does not have. Only these fixed commands run on the client: a host cannot supply an executable or arguments.
func AgentLoginCommand(id string) (login, status []string) {
	switch id {
	case "claude":
		return []string{"claude", "auth", "login"}, []string{"claude", "auth", "status"}
	case "codex":
		return []string{"codex", "login"}, []string{"codex", "login", "status"}
	case "antigravity":
		return []string{"agy", "login"}, []string{"agy", "login", "--status"}
	case protocol.EveryAPIClaudeProviderID, protocol.EveryAPICodexProviderID, protocol.EveryAPIAntigravityProviderID, protocol.EveryAPIPiProviderID, protocol.EveryAPIOpenCodeProviderID, protocol.EveryAPIGrokProviderID:
		return []string{"everyapi", "auth", "login"}, []string{"everyapi", "auth", "status"}
	case "grok":
		return []string{"grok", "login"}, []string{"grok", "models"}
	case "cursor":
		return []string{"cursor-agent", "login"}, nil
	case "opencode":
		return []string{"opencode", "auth", "login"}, nil
	case "kimi":
		return []string{"kimi", "login"}, nil
	case "gemini", "pi", "omp":
		return []string{id}, nil
	}
	return nil, nil
}

// AgentAccount is the agent whose commands the provider p signs in with, and the environment that leads them to the account p has of its own.
func AgentAccount(p protocol.ProviderSnapshotEntry) (agent string, env []string) {
	if p.AccountDir == "" {
		return p.Provider, nil
	}
	if name := protocol.ProviderAccountEnv(p.Extends); name != "" {
		env = []string{name + "=" + localPath(p.AccountDir)}
		if p.Extends == "antigravity" {
			env = append(env, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1")
		}
	}
	return p.Extends, env
}

// AgentLoginForProvider returns the login command, status command, extra environment, and display command string for p.
// Isolated Antigravity account profiles sign in via `agy acp --login --gemini-dir <dir>` with file-backed token storage so they never collide with the default account or OS keyring.
func AgentLoginForProvider(p protocol.ProviderSnapshotEntry) (login, status, env []string, display string) {
	agent, env := AgentAccount(p)
	login, status = AgentLoginCommand(agent)
	if len(login) == 0 {
		return nil, nil, nil, ""
	}
	if agent == "antigravity" && p.AccountDir != "" {
		login = []string{"agy", "acp", "--login", "--gemini-dir", localPath(p.AccountDir)}
		display = "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1 agy acp --login --gemini-dir " + p.AccountDir
		return login, status, env, display
	}
	display = strings.Join(login, " ")
	if len(env) > 0 {
		display = protocol.ProviderAccountEnv(agent) + "=" + p.AccountDir + " " + display
	}
	return login, status, env, display
}

// localPath resolves the ~ of a folder on this computer.
func localPath(dir string) string {
	if rest, ok := strings.CutPrefix(dir, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	return dir
}

func localLoginBinary(path, name string) bool {
	switch runtime.GOOS {
	case "darwin", "windows", "linux":
	default:
		return false
	}
	bin, err := exec.LookPath(name)
	if err != nil {
		return false
	}
	local, err := os.Stat(bin)
	if err != nil {
		return false
	}
	host, err := os.Stat(path)
	return err == nil && os.SameFile(local, host)
}

// CanSignInHere reports whether the provider id runs on this computer with a program its commands reach (tracked).
func (s *AppState) CanSignInHere(id string) bool {
	p := s.ProviderByID(id)
	if p == nil || !s.LocalProviderHost() {
		return false
	}
	agent, _ := AgentAccount(*p)
	login, _ := AgentLoginCommand(agent)
	return len(login) > 0 && localLoginBinary(p.BinaryPath, login[0])
}

// SignInOf is what the provider id's own command last said about its account (tracked).
func (s *AppState) SignInOf(id string) SignIn {
	if !s.LocalProviderHost() {
		return SignInUnknown
	}
	return s.signIns.Get()[id].result
}

// CheckSignIn asks the provider id's own command whether it is signed in, unless it answered a few minutes ago. It looks by itself, so it leaves out what it cannot judge: a provider with a saved key or a command of its own.
func (s *AppState) CheckSignIn(id string) {
	conf := s.DaemonConfig.GetUntracked().Providers[id]
	if conf.HasSecret || len(conf.Command) > 0 {
		return
	}
	if c := s.signIns.GetUntracked()[id]; c.running || !c.at.IsZero() && time.Since(c.at) < signInKept {
		return
	}
	s.AskSignIn(id, nil)
}

// AskSignIn asks the provider id's own command now, and gives done the answer.
func (s *AppState) AskSignIn(id string, done func(SignIn)) {
	p := s.ProviderByID(id)
	if p == nil || !s.CanSignInHere(id) {
		return
	}
	agent, env := AgentAccount(*p)
	_, status := AgentLoginCommand(agent)
	if len(status) == 0 {
		return
	}
	last := s.signIns.GetUntracked()[id]
	last.running = true
	s.setSignIn(id, last)
	// The question goes on when what asked it runs again, as an effect does once its agent changes.
	var ctx context.Context
	s.Scope.Run(func() { ctx = s.Scope.Context() })
	go func() {
		op, cancel := context.WithTimeout(ctx, signInWait)
		defer cancel()
		result := askSignIn(op, status, env)
		s.Scope.Post(func() {
			s.setSignIn(id, signInCheck{result: result, at: time.Now()})
			if done != nil {
				done(result)
			}
		})
	}()
}

// forgetSignIn drops the answer about the provider id after something contradicted it.
func (s *AppState) forgetSignIn(id string) {
	s.signIns.Update(func(m map[string]signInCheck) map[string]signInCheck {
		m = maps.Clone(m)
		delete(m, id)
		return m
	})
}

func (s *AppState) setSignIn(id string, c signInCheck) {
	s.signIns.Update(func(m map[string]signInCheck) map[string]signInCheck {
		m = maps.Clone(m)
		if m == nil {
			m = map[string]signInCheck{}
		}
		m[id] = c
		return m
	})
}

func askSignIn(ctx context.Context, status, env []string) SignIn {
	extra := []string{"DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "AGY_CLI_DISABLE_AUTO_UPDATE=true", "GROK_DISABLE_AUTOUPDATER=1"}
	if status[0] == "agy" {
		if dir := envValue(env, protocol.AntigravityAccountEnv); dir != "" {
			shimHome, err := os.MkdirTemp("", "kaji-agy-signin-*")
			if err != nil {
				return SignInUnknown
			}
			defer func() { _ = os.RemoveAll(shimHome) }()
			if err := os.Symlink(dir, filepath.Join(shimHome, ".gemini")); err != nil {
				return SignInUnknown
			}
			extra = append(extra, "HOME="+shimHome, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1")
		}
	}
	merged := slices.Concat(os.Environ(), extra, env)
	if status[0] == "agy" {
		if shim := envValue(extra, "HOME"); shim != "" {
			merged = replaceEnvKey(merged, "HOME", shim)
		}
	}
	run := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, status[0], args...)
		cmd.Dir, _ = os.UserHomeDir()
		cmd.Env = merged
		// A child that keeps the output open must not hold the answer back.
		cmd.WaitDelay = 100 * time.Millisecond
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if status[0] == "claude" {
		out, err := run("--version")
		if err != nil || !hasClaudeAuth(out) {
			return SignInUnknown
		}
	}
	out, err := run(status[1:]...)
	return readSignIn(status[0], out, err)
}

func envValue(env []string, key string) string {
	prefix := key + "="
	for _, kv := range env {
		if rest, ok := strings.CutPrefix(kv, prefix); ok {
			return rest
		}
	}
	return ""
}

func replaceEnvKey(env []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, prefix) {
			out = append(out, kv)
		}
	}
	return append(out, prefix+value)
}

var releaseVersion = regexp.MustCompile(`\d+\.\d+\.\d+`)

func hasClaudeAuth(version string) bool {
	v := "v" + releaseVersion.FindString(version)
	return semver.IsValid(v) && semver.Compare(v, claudeAuthSince) >= 0
}

// readSignIn takes only the program's own words for signed out, as it also fails for other reasons.
func readSignIn(program, out string, err error) SignIn {
	if exit := (*exec.ExitError)(nil); err != nil && !errors.As(err, &exit) {
		return SignInUnknown
	}
	if program == "claude" {
		var answer struct {
			LoggedIn *bool `json:"loggedIn"`
		}
		start := strings.IndexByte(out, '{')
		if start < 0 || decodeFirstJSON(out[start:], &answer) != nil || answer.LoggedIn == nil {
			return SignInUnknown
		}
		if *answer.LoggedIn {
			return SignedIn
		}
		return SignedOut
	}
	if program == "grok" {
		// It lists its models either way and ends with 0.
		switch {
		case strings.Contains(out, "You are not authenticated"):
			return SignedOut
		case strings.Contains(out, "You are logged in"):
			return SignedIn
		}
		return SignInUnknown
	}
	switch {
	case err == nil:
		return SignedIn
	case program == "codex" && strings.Contains(out, "Not logged in"),
		program == "everyapi" && strings.Contains(out, "everyapi auth login"),
		program == "agy" && (strings.Contains(strings.ToLower(out), "not signed in") || strings.Contains(strings.ToLower(out), "not logged in")):
		return SignedOut
	}
	return SignInUnknown
}

// NoAgentReady reports that the active host has no agent that can take a task, and that this client may set one up there (tracked). The demo agent does not count, as it only plays back what it was given.
func (s *AppState) NoAgentReady() bool {
	list := s.Providers.Get()
	return len(list) > 0 && s.ConnStatus.Get() == "connected" && s.ServerInfo.Get().Access.Allows(protocol.PermDaemonManage) &&
		!slices.ContainsFunc(list, func(p protocol.ProviderSnapshotEntry) bool {
			// One that is still being looked for may turn out to be there.
			return p.Provider != "demo" && p.Enabled && (p.Status == protocol.ProviderStatusReady || p.Status == protocol.ProviderStatusLoading)
		})
}

// AgentsToSetUp are the active host's agents in the order that gets a new user to work soonest: those that are ready, those that only want a key, then those to install (tracked).
func (s *AppState) AgentsToSetUp() []protocol.ProviderSnapshotEntry {
	rank := func(p protocol.ProviderSnapshotEntry) int {
		switch {
		case p.Provider == "demo":
			return 3
		case p.Enabled && p.Status == protocol.ProviderStatusReady:
			return 0
		case p.IsKajiAgent():
			return 1
		}
		return 2
	}
	list := slices.Clone(s.Providers.Get())
	slices.SortStableFunc(list, func(a, b protocol.ProviderSnapshotEntry) int { return cmp.Compare(rank(a), rank(b)) })
	return list
}
