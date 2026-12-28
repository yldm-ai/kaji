//go:build !js

package autoreview

import (
	"regexp"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// LowRisk reports whether a permission request made in cwd is one that a session may go on with when nobody is there to answer: it reads files that are no credentials, or runs a command made only of ones that look at something, fetch from a configured git remote, read from GitHub or, with tests, run the project's own tests. Whatever is not known to be that is not.
//
// Note: why this is a list of what may run, see .agents/notes/implemented/feature/2026-12-27-low-risk-requests-do-not-wait.md.
func LowRisk(req protocol.SessionPermissionRequest, cwd string, tests bool) bool {
	a := FromRequest(req, cwd)
	switch a.Kind {
	case KindRead:
		return Classify(a, nil).Outcome == Allow
	case KindShell:
		// Without roots there is nowhere to write to.
		dir := cleanPathFast(a.Cwd)
		c := &shellCheck{cwd: dir, cwdResolved: resolvePath(dir), readsOnly: true, lowRisk: true, verdict: Verdict{Outcome: Allow, Reason: reasonSafeCommand}}
		if tests && cwd != "" {
			c.testRoot = resolvePath(cleanPathFast(cwd))
		}
		c.script(a.Command)
		return c.verdict.Outcome == Allow
	}
	return false
}

// literalStatus replaces $?, which is always a number, so that a script may print how a command ended.
func literalStatus(f *syntax.File) {
	replace := func(parts []syntax.WordPart) {
		for i, p := range parts {
			if e, ok := p.(*syntax.ParamExp); ok && e.Short && e.Param != nil && e.Param.Value == "?" {
				parts[i] = &syntax.Lit{ValuePos: e.Pos(), ValueEnd: e.End(), Value: "0"}
			}
		}
	}
	syntax.Walk(f, func(n syntax.Node) bool {
		switch n := n.(type) {
		case *syntax.Word:
			replace(n.Parts)
		case *syntax.DblQuoted:
			replace(n.Parts)
		}
		return true
	})
}

var (
	// sedPrints is a sed script that prints lines by their number and nothing else.
	sedPrints = regexp.MustCompile(`^(\d+|\$)(,(\d+|\$))?p(;(\d+|\$)(,(\d+|\$))?p)*$`)
	// remoteName and refName leave out addresses, options, and refspecs that write a local branch.
	remoteName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	refName    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/#-]*$`)

	gitFetchOptions = set("-q", "--quiet", "-v", "--verbose", "--all", "-t", "--tags", "-n", "--no-tags", "--dry-run", "--progress", "--no-progress")
	gitRemoteHeads  = set("-q", "--quiet", "-h", "--heads", "--branches", "-t", "--tags", "--refs", "--symref")

	// gitHubReads are the subcommands of gh that only read, by what they are about.
	gitHubReads = map[string]map[string]bool{
		"pr":      set("view", "list", "diff", "checks", "status"),
		"issue":   set("view", "list", "status"),
		"run":     set("view", "list", "watch"),
		"release": set("view", "list"),
		"repo":    set("view", "list"),
		"label":   set("list"),
	}
	// gitHubOptions are the options of gitHubReads together.
	gitHubOptions = options{alone: "cdfv", withValue: "AaBbeHijLlmOoqRSstu", long: names(
		"app= archived assignee= attempt= author= base= branch= closed color= comments commit= compact created= draft event= exclude= exclude-drafts exclude-pre-releases exit-status fail-fast fork head= interval= job= jq= json= label= language= limit= log log-failed mention= milestone= name-only no-archived order= patch repo= required search= sort= source state= status= template= topic= user= verbose visibility= watch workflow=")}
	// processLists are the options of ps without those that show the environment of a process, such as "e".
	processLists = set("aux", "auxw", "auxww", "ax", "-e", "-A", "-f", "-ef", "-aux")
	// testScripts are the package scripts that check a project.
	testScripts = set("test", "lint", "typecheck", "check")
)

// gitFetches reports a git command that only brings what a configured remote has.
func gitFetches(sub string, args []string) bool {
	options := gitFetchOptions
	switch sub {
	case "fetch":
	case "ls-remote":
		options = gitRemoteHeads
	default:
		return false
	}
	ops := 0
	for _, a := range args {
		switch {
		case options[a]:
		case ops == 0 && remoteName.MatchString(a), ops > 0 && refName.MatchString(a):
			ops++
		default:
			return false
		}
	}
	return true
}

// looks notes what LowRisk allows beyond Reads, and reports whether it knows the command.
func (c *shellCheck) looks(name string, args []string) bool {
	switch name {
	case "sleep", "uptime", "nproc":
		return true
	case "ps":
		return !slices.ContainsFunc(args, func(a string) bool { return !processLists[a] })
	case "sed":
		return len(args) > 1 && args[0] == "-n" && sedPrints.MatchString(args[1]) && !slices.ContainsFunc(args[2:], func(a string) bool { return strings.HasPrefix(a, "-") })
	case "gh":
		return gitHubRead(args)
	}
	if c.testRoot == "" || !insideResolvedRoots(resolvePath(c.cwd), []string{c.testRoot}) || !runsTests(name, args) {
		return false
	}
	c.toolchain(name, args)
	return true
}

// gitHubRead reports a gh command that reads from github.com. Another host could be sent the user's token.
func gitHubRead(args []string) bool {
	if len(args) < 2 || !gitHubReads[args[0]][args[1]] {
		return false
	}
	rest := args[2:]
	if !gitHubOptions.parse(rest).known {
		return false
	}
	for i, a := range rest {
		if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "-R") && !strings.HasPrefix(a, "--") && strings.Contains(a, "R") || readsEnviron(a) {
			// -cR is -c and -R in one.
			return false
		}
		name, value, attached := strings.Cut(a, "=")
		switch {
		case abbreviates(a, "--web"), strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.Contains(a, "w"):
			// It opens a browser.
			return false
		case strings.HasPrefix(a, "-R"), name == "--repo":
			if !attached {
				value = strings.TrimPrefix(a, "-R")
				if value == "" || a == "--repo" {
					if i+1 == len(rest) {
						return false
					}
					value = rest[i+1]
				}
			}
			if strings.Count(value, "/") != 1 {
				return false
			}
		case !strings.HasPrefix(a, "-") && strings.Contains(a, "://") && !strings.HasPrefix(a, "https://github.com/"):
			return false
		case args[0] == "repo" && !strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "https://") && strings.Count(a, "/") > 1:
			return false
		}
	}
	return true
}

// runsTests reports a command that checks the project; its options are judged by toolchain.
func runsTests(name string, args []string) bool {
	if slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, "-fix") || strings.HasPrefix(a, "--fix") }) {
		return false
	}
	if name == "pytest" {
		return true
	}
	if len(args) == 0 {
		return false
	}
	switch name {
	case "go":
		return args[0] == "test" || args[0] == "vet"
	case "cargo":
		return args[0] == "test" || args[0] == "check" || args[0] == "clippy"
	case "npm", "pnpm", "yarn", "bun":
		return args[0] == "test" || args[0] == "run" && len(args) > 1 && testScripts[args[1]]
	}
	return false
}
