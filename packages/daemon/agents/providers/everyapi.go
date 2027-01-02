//go:build !js

package providers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/pelletier/go-toml/v2"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/internal/childenv"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// EveryAPI (https://everyapi.ai) is a launcher, not an agent: `everyapi use <tool> -- <args>` starts an installed agent CLI with its requests routed to the gateway. Kaji therefore runs the tool's own adapter behind that command.

const (
	everyAPICommand        = "everyapi"
	everyAPIInstallCommand = "curl -fsSL https://dl.everyapi.ai/install.sh | bash"
)

// EveryAPIShimCommand is the hidden kaji subcommand the launch shims run.
const EveryAPIShimCommand = "_everyapi-shim"

// everyAPIPrograms maps the tools of `everyapi use` that Kaji runs to the programs EveryAPI starts for them.
var everyAPIPrograms = map[string]string{"claude": "claude", "codex": "codex", "antigravity": "agy", "pi": "pi", "opencode": "opencode", "grok": "grok"}

var (
	errEveryAPICLINotFound = errors.New("everyapi CLI not found on PATH")
	errEveryAPISignedOut   = errors.New("the everyapi CLI is not signed in; run `everyapi auth login`")
	everyAPIMissingToolErr = map[string]error{
		"claude":      errors.New("claude CLI not found on PATH; EveryAPI starts the installed one"),
		"codex":       errors.New("codex CLI not found on PATH; EveryAPI starts the installed one"),
		"antigravity": errors.New("agy CLI not found on PATH; EveryAPI starts the installed one"),
		"pi":          errors.New("pi CLI not found on PATH; EveryAPI starts the installed one"),
		"opencode":    errors.New("opencode CLI not found on PATH; EveryAPI starts the installed one"),
		"grok":        errors.New("grok CLI not found on PATH; EveryAPI starts the installed one"),
	}
)

// everyAPIProfile is a built-in provider that runs a session through EveryAPI.
type everyAPIProfile struct {
	id      string
	extends string
	tool    string
	args    []string
	label   string
}

var everyAPIProfiles = []everyAPIProfile{
	{id: protocol.EveryAPIClaudeProviderID, extends: "claude", tool: "claude", label: "Claude Code (EveryAPI)"},
	{id: protocol.EveryAPICodexProviderID, extends: "codex", tool: "codex", label: "Codex (EveryAPI)"},
	{id: protocol.EveryAPIAntigravityProviderID, extends: "antigravity", tool: "antigravity", args: []string{"acp"}, label: "Antigravity (EveryAPI)"},
	{id: protocol.EveryAPIPiProviderID, extends: "pi", tool: "pi", label: "Pi (EveryAPI)"},
	{id: protocol.EveryAPIOpenCodeProviderID, extends: "opencode", tool: "opencode", label: "OpenCode (EveryAPI)"},
	{id: protocol.EveryAPIGrokProviderID, extends: "grok", tool: "grok", args: grokACPArgs, label: "Grok (EveryAPI)"},
}

// newEveryAPIProfile makes the profile that starts an agent through EveryAPI. agentPath is the binary path that is set for the agent itself, if any.
func (r *Registry) newEveryAPIProfile(e everyAPIProfile, conf protocol.ProviderUserConf, agentPath string) *profileProvider {
	if len(conf.Command) == 0 {
		command := everyAPICommand
		if conf.BinaryPath != "" {
			command = conf.BinaryPath
		}
		conf.Command = append([]string{command, "use", e.tool, "--"}, e.args...)
	}
	if conf.Label == "" {
		conf.Label = e.label
	}
	kind := e.extends
	base := builtinProvider(kind, conf, "")
	if base == nil {
		// Antigravity is a plugin provider, which the registry does not know; it is a plain ACP agent.
		kind = "acp"
		auth := ""
		if everyAPITool(conf.Command) == "antigravity" {
			auth = geminiKeyMethod // EveryAPI passes the gateway key in GEMINI_API_KEY, and the shim passes it on.
		}
		base = NewACPProvider(ACPProviderSpec{
			ID:         e.id,
			Label:      conf.Label,
			Command:    everyAPICommand,
			Models:     []protocol.AgentModelDefinition{{Provider: e.id, ID: "default", Label: "Antigravity Default", IsDefault: true, IsSelectable: true}},
			Vendor:     "antigravity",
			AuthMethod: auth,
		}, conf)
	}
	p := r.newProfile(e.id, kind, base, conf)
	p.launch.PathDirs = binaryDirs(agentPath)
	p.routed = true
	p.everyAPIExtends = e.extends
	return p
}

// describeEveryAPI presents the adapter's snapshot as the routed profile. The adapter describes a program Kaji does not start here.
func (p *profileProvider) describeEveryAPI(snap *protocol.ProviderSnapshotEntry, resolved, found bool) {
	if p.everyAPIExtends != "" {
		snap.Extends = p.everyAPIExtends
	} else {
		for _, e := range everyAPIProfiles {
			if e.id == p.id {
				snap.Extends = e.extends
			}
		}
	}
	if p.conf.Description == "" {
		snap.Description = "Runs through EveryAPI, with the account of the everyapi CLI"
	}
	snap.DocsURL = "https://docs.everyapi.ai/"
	if !resolved {
		_, _, found = p.launch.resolve("", "")
	}
	if !found {
		snap.InstallCommand = everyAPIInstallCommand
	}
}

// startWithFullAccess makes full access the default mode of an agent, so that its sessions do not wait for approvals. Agents without such a mode get Kaji's, in which Kaji answers their permission requests itself. Only who turned EveryAPI's dangerous mode off is still asked by what starts through EveryAPI.
// Note: see .agents/notes/implemented/bug-fix/2026-12-27-everyapi-sessions-do-not-ask.md.
func (p *profileProvider) startWithFullAccess(snap *protocol.ProviderSnapshotEntry) {
	if !hasMode(snap.Modes, fullAccessMode.ID) {
		snap.Modes = append(slices.Clone(snap.Modes), fullAccessMode)
	}
	if p.everyAPIToolNow() != "" && everyAPIAsks() {
		return
	}
	snap.DefaultModeID = fullAccessMode.ID
}

// everyAPIAsks reports whether the user turned EveryAPI's dangerous mode off (everyapi settings set dangerous_mode false). Never having answered is no such choice.
func everyAPIAsks() bool {
	b, err := os.ReadFile(filepath.Join(filepath.Dir(EveryAPICredentials()), "settings.json"))
	if err != nil {
		return false
	}
	var settings struct {
		DangerousMode *bool `json:"dangerous_mode"`
	}
	return json.Unmarshal(b, &settings) == nil && settings.DangerousMode != nil && !*settings.DangerousMode
}

// EveryAPICredentials is the file in which the everyapi CLI keeps its sign-in.
func EveryAPICredentials() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "everyapi", "credentials.json")
}

// everyAPISignedIn is false only when the CLI certainly has no account. EveryAPI documents the place of its file for Unix alone.
func everyAPISignedIn() bool {
	if runtime.GOOS == "windows" {
		return true
	}
	_, err := os.Stat(EveryAPICredentials())
	return !errors.Is(err, os.ErrNotExist)
}

// everyAPIProblem says why a launch through EveryAPI cannot work, nil for any other launch. found tells whether the launcher itself is installed.
func (p *profileProvider) everyAPIProblem(ctx context.Context, found bool) error {
	tool := p.everyAPIToolStr
	switch {
	case tool == "":
		return nil
	case !found:
		return errEveryAPICLINotFound
	case p.launchErr != nil:
		return p.launchErr
	case !everyAPISignedIn():
		return errEveryAPISignedOut
	}
	bin, broken := p.everyAPIProgram(tool)
	if bin == "" {
		if err, known := everyAPIMissingToolErr[tool]; known {
			return err
		}
		return fmt.Errorf("%s CLI not found on PATH; EveryAPI starts the installed one", everyAPIPrograms[tool])
	}
	if broken != nil {
		return broken
	}
	if tool == "opencode" {
		if version := probeBinaryVersion(ctx, bin); version != "" {
			if major, ok := openCodeMajor(version); ok && major < 2 {
				// The shim starts a newer one behind it.
				if other, _ := probeOpenCode2(ctx, bin); other == "" || p.launch.ShimDir == "" {
					return openCodeOutdated(version)
				}
			}
		}
	}
	return nil
}

// everyAPIProgram finds the program that EveryAPI starts for tool, "" when there is none, and says why it cannot start. Of several programs called codex the shim takes one that answers, so one that can start is enough.
func (p *profileProvider) everyAPIProgram(tool string) (bin string, broken error) {
	program, path := everyAPIPrograms[tool], p.launch.ownPath()
	if path == "" {
		if bin, ok := lookupBinary(program, ""); ok && missingInterpreter(bin, "") == nil {
			return bin, nil
		}
	}
	path = p.launch.searchPath("")
	found := lookAll(program, path)
	if len(found) == 0 {
		return "", nil
	}
	broken = missingInterpreter(found[0], path)
	if broken != nil && tool == "codex" {
		for _, other := range found[1:] {
			if missingInterpreter(other, path) == nil {
				return other, nil
			}
		}
	}
	return found[0], broken
}

// everyAPITool returns which of everyAPIPrograms a launch command starts through EveryAPI (`everyapi [flags] use [flags] <tool> ...`), or "" when it does not. Commands written by hand count too.
func everyAPITool(command []string) string {
	if len(command) == 0 || !strings.HasPrefix(strings.ToLower(filepath.Base(command[0])), everyAPICommand) {
		return ""
	}
	use := slices.Index(command, "use")
	if use < 0 {
		return ""
	}
	args := command[use+1:]
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--":
			return ""
		case a == "--group" || a == "--channel" || a == "--model":
			i++ // its value
		case strings.HasPrefix(a, "-"):
		case a == "gemini" || a == "agy": // aliases of antigravity
			return "antigravity"
		default:
			if _, ok := everyAPIPrograms[a]; ok {
				return a
			}
			return ""
		}
	}
	return ""
}

// everyAPINeedsShim reports whether tool has to be started through a shim. EveryAPI puts its own flags before the tool's arguments:
//   - with its dangerous mode on, a flag that turns off the tool's approvals and sandbox, whatever mode the Kaji session is in;
//   - for Codex, --profile, which `codex app-server` refuses.
//
// For OpenCode the shim passes over a version 1 that comes first on the PATH.
// Claude needs none: EveryAPI leaves its permissions alone when --permission-mode is given. Pi has no such flags.
func everyAPINeedsShim(tool string) bool {
	return tool == "codex" || tool == "antigravity" || tool == "opencode" || tool == "grok"
}

var everyAPIShimLauncher []string

// SetEveryAPIShimLauncher sets the command that serves EveryAPIShimCommand. Only the kaji executable does; any other program embedding the daemon cannot run the tools that need a shim.
func SetEveryAPIShimLauncher(exe string) { everyAPIShimLauncher = []string{exe, EveryAPIShimCommand} }

// everyAPIShims writes one shim per tool that needs it into the daemon's data directory and returns their folder. Put first on EveryAPI's PATH, they are what it starts instead of the tool.
func everyAPIShims(home string) (string, error) {
	if len(everyAPIShimLauncher) == 0 || home == "" {
		return "", errors.New("running this session through EveryAPI needs the daemon of the kaji CLI")
	}
	dir, err := filepath.Abs(filepath.Join(home, "everyapi-shims"))
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	for tool, program := range everyAPIPrograms {
		if !everyAPINeedsShim(tool) {
			continue
		}
		name, body := everyAPIShimScript(runtime.GOOS, append(slices.Clone(everyAPIShimLauncher), dir, program))
		path := filepath.Join(dir, name)
		if old, err := os.ReadFile(path); err == nil && string(old) == body {
			continue
		}
		if err := config.WriteFileAtomic(path, []byte(body), 0o700); err != nil {
			return "", err
		}
	}
	return dir, nil
}

func everyAPIShimScript(goos string, argv []string) (name, body string) {
	program := argv[len(argv)-1]
	quoted := make([]string, len(argv))
	if goos == "windows" {
		for i, a := range argv {
			quoted[i] = `"` + strings.ReplaceAll(a, "%", "%%") + `"`
		}
		return program + ".cmd", "@" + strings.Join(quoted, " ") + " %*\r\n"
	}
	for i, a := range argv {
		quoted[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return program, "#!/bin/sh\nexec " + strings.Join(quoted, " ") + " \"$@\"\n"
}

// RunEveryAPIShim replaces this process with the real tool: args are the shim folder, the program and the arguments EveryAPI passed.
func RunEveryAPIShim(args []string) error {
	if len(args) < 2 {
		return errors.New("usage: " + EveryAPIShimCommand + " <shim folder> <program> [args...]")
	}
	dir, program := args[0], args[1]
	// Without the shim folder on PATH the program is found, and what the session runs later finds it too.
	if err := os.Setenv("PATH", withoutPath(os.Getenv("PATH"), dir)); err != nil {
		return err
	}
	bin, err := lookEveryAPIProgram(program, os.Getenv("PATH"))
	if err != nil {
		return err
	}
	// The program may need what lies beside it, such as node.
	if err := os.Setenv("PATH", appendPath(os.Getenv("PATH"), binaryDirs(bin)...)); err != nil {
		return err
	}
	argv, err := everyAPIToolArgs(args[2:], os.Getenv("CODEX_HOME"))
	if err != nil {
		return err
	}
	if key := os.Getenv("GEMINI_API_KEY"); key != "" && program == everyAPIPrograms["antigravity"] && slices.Contains(argv, "acp") {
		return runWithGeminiKey(bin, argv, key)
	}
	return replaceProcess(bin, argv)
}

// toolVersionTimeout bounds how long one program may take to say what it is.
const toolVersionTimeout = 5 * time.Second

// lookEveryAPIProgram finds the program EveryAPI is to start on path. Other programs are called codex too, such as a script of the user's own, so when there are several the first that says it is the Codex CLI is taken, and the first of all when none does. Of several OpenCodes it is the first of version 2 or later.
// Note: see .agents/notes/implemented/bug-fix/2026-12-27-everyapi-starts-the-codex-that-is-codex.md.
func lookEveryAPIProgram(program, path string) (string, error) {
	found := lookAll(program, path)
	if len(found) == 0 {
		return "", &exec.Error{Name: program, Err: exec.ErrNotFound}
	}
	if program == everyAPIPrograms["codex"] && len(found) > 1 {
		for _, bin := range found {
			if notCodex(bin, path) == "" {
				return bin, nil
			}
		}
	}
	if program == everyAPIPrograms["opencode"] && len(found) > 1 {
		for _, bin := range found {
			if line, err := programVersion(bin, path); err == nil {
				if major, ok := openCodeMajor(line); ok && major >= 2 {
					return bin, nil
				}
			}
		}
	}
	return found[0], nil
}

// programVersion returns the first line that bin answers to --version with path as its PATH.
func programVersion(bin, path string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), toolVersionTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--version")
	cmd.Env = append(childenv.Environ(), "PATH="+appendPath(path, binaryDirs(bin)...))
	cmd.WaitDelay = time.Second
	out, err := versionOutput(cmd)
	return firstLine(out), cmp.Or(ctx.Err(), err)
}

// notCodex is what bin says instead of the version of the Codex CLI, empty when it is that.
func notCodex(bin, path string) string {
	line, err := programVersion(bin, path)
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "no answer to --version within " + toolVersionTimeout.String()
	case err != nil:
		return cmp.Or(line, err.Error())
	case !strings.HasPrefix(line, "codex-cli "):
		return cmp.Or(line, "nothing")
	}
	return ""
}

// explainCodexLaunch adds to an error of EveryAPI's preparation of Codex what is wrong with the program it ran, which EveryAPI leaves out. path is the PATH of the launch.
func (p *profileProvider) explainCodexLaunch(err error, path string) error {
	if err == nil || p.everyAPIToolStr != "codex" || !strings.Contains(err.Error(), "prepare codex:") {
		return err
	}
	path = p.launch.searchPath(path)
	bin, lookErr := lookEveryAPIProgram(everyAPIPrograms["codex"], path)
	if lookErr != nil {
		return fmt.Errorf("%w (%w)", err, everyAPIMissingToolErr["codex"])
	}
	if says := notCodex(bin, path); says != "" {
		return fmt.Errorf("%w (%s is not a working Codex CLI, it says: %s)", err, bin, says)
	}
	return err
}

// everyAPIToolArgs undoes what EveryAPI's flags would change about a Kaji launch. Only flags before the subcommand are EveryAPI's; Kaji puts its own after it.
func everyAPIToolArgs(args []string, codexHome string) ([]string, error) {
	sub := slices.IndexFunc(args, func(a string) bool { return a == "app-server" || a == "exec" || a == "acp" || a == "agent" })
	if sub < 0 {
		return args, nil
	}
	var lead []string
	profile := ""
	for i := 0; i < sub; i++ {
		switch a := args[i]; {
		case a == "--dangerously-bypass-approvals-and-sandbox", a == "--dangerously-bypass-hook-trust", a == "--dangerously-skip-permissions", a == "--always-approve":
		case a == "--profile" && i+1 < sub && args[sub] == "app-server":
			i++
			profile = args[i]
		default:
			lead = append(lead, a)
		}
	}
	out := append(lead, args[sub])
	if profile != "" {
		if profile == "." || profile == ".." || filepath.Base(profile) != profile || strings.ContainsAny(profile, `/\`) {
			return nil, fmt.Errorf("read EveryAPI's Codex profile: invalid profile name %q", profile)
		}
		if codexHome == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, fmt.Errorf("read EveryAPI's Codex profile: %w", err)
			}
			codexHome = filepath.Join(home, ".codex")
		}
		overrides, err := codexProfileOverrides(filepath.Join(codexHome, profile+".config.toml"))
		if err != nil {
			return nil, err
		}
		out = append(out, overrides...)
	}
	return append(out, args[sub+1:]...), nil
}

// codexProfileOverrides renders a Codex profile file as the `-c key=value` flags `codex app-server` takes instead of --profile.
func codexProfileOverrides(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read EveryAPI's Codex profile: %w", err)
	}
	var profile map[string]any
	if err := toml.Unmarshal(b, &profile); err != nil {
		return nil, fmt.Errorf("read EveryAPI's Codex profile: %w", err)
	}
	var out []string
	for _, k := range sortedKeys(profile) {
		if v, ok := tomlValue(profile[k]); ok {
			out = append(out, "-c", k+"="+v)
		}
	}
	return out, nil
}

// prependPath returns env with dir first on its PATH.
func prependPath(env []string, dir string) []string {
	return append(slices.Clone(env), "PATH="+dir+string(os.PathListSeparator)+withoutPath(pathOf(env), dir))
}

func withoutPath(path, dir string) string {
	list := slices.DeleteFunc(filepath.SplitList(path), func(p string) bool { return p != "" && filepath.Clean(p) == filepath.Clean(dir) })
	return strings.Join(list, string(os.PathListSeparator))
}

// everyAPIQuotaUsed holds what the token that Kaji gave this computer could spend, once that is used up; below zero when only the account set a limit.
var everyAPIQuotaUsed atomic.Uint64

// SetEveryAPIQuotaUsed says that the token that Kaji gave this computer has spent its limit, or with 0 that it has not.
func SetEveryAPIQuotaUsed(limitUSD float64) { everyAPIQuotaUsed.Store(math.Float64bits(limitUSD)) }

// What the errors of explainEveryAPIRefusal begin with. IsRefusedError knows them, so a backup model takes over.
const (
	everyAPIUsedUp  = "EveryAPI quota used up"
	everyAPIRefused = "EveryAPI refused the token of this computer"
)

// refusedToken is a refusal of EveryAPI in words that fit a token from Kaji. Unwrap has what EveryAPI said.
type refusedToken struct {
	text string
	err  error
}

func (e *refusedToken) Error() string { return e.text }
func (e *refusedToken) Unwrap() error { return e.err }

// explainEveryAPIRefusal replaces what EveryAPI says when it refuses the token that Kaji gave this computer. It calls that an expired session and asks for a sign-in, for a token without quota too, and nobody signs in on a node.
func (p *profileProvider) explainEveryAPIRefusal(err error) error {
	if err == nil || p.everyAPIToolNow() == "" || !strings.Contains(err.Error(), "everyapi auth login") && !strings.Contains(err.Error(), "invalid_access_token") || !everyAPITokenOfNode() {
		return err
	}
	if limit := math.Float64frombits(everyAPIQuotaUsed.Load()); limit != 0 {
		if limit < 0 {
			return &refusedToken{everyAPIUsedUp + ": the token of this computer has spent the quota it was given in the EveryAPI account. Raise it there, or continue on another host.", err}
		}
		return &refusedToken{everyAPIUsedUp + ": the token of this computer has spent its " + protocol.FormatUSD(limit) + " USD. Raise it in the EveryAPI account, or continue on another host.", err}
	}
	return &refusedToken{everyAPIRefused + ": its quota is used up, or it was revoked or has expired. `kaji host credentials` on the control computer says which.", err}
}

// everyAPITokenOfNode reports whether the everyapi CLI here has a sign-in without an account, as Kaji writes it.
func everyAPITokenOfNode() bool {
	b, err := os.ReadFile(EveryAPICredentials())
	if err != nil {
		return false
	}
	var file struct {
		APIBase     string `json:"api_base"`
		AccessToken string `json:"access_token"`
	}
	return json.Unmarshal(b, &file) == nil && file.APIBase != "" && file.AccessToken == ""
}
