//go:build !js

package autoreview

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
	"mvdan.cc/sh/v3/syntax"
)

const (
	reasonDestructiveDelete    = "deletes files recursively or forcefully"
	reasonDestructiveGitPush   = "rewrites or deletes remote git history"
	reasonDestructiveGitReset  = "discards uncommitted git changes"
	reasonDestructiveGitClean  = "deletes untracked files from the repository"
	reasonDestructiveGitBranch = "force-deletes a git branch"
	reasonDestructiveDisk      = "modifies disks or host power state"
	reasonDestructivePerm      = "changes permissions or ownership recursively"
	reasonDestructivePipeShell = "pipes downloaded content into a shell"
	reasonDestructiveInfra     = "runs a destructive infrastructure, database, or repository command"
	reasonDestructiveCommand   = "runs a high-risk destructive command"
)

var (
	destructiveDevPrefix = []string{"/dev/sd", "/dev/nvme", "/dev/disk", "/dev/hd"}
	destructiveSQL       = regexp.MustCompile(`(?i)\b(drop\s+(table|database|schema)|truncate\s+table)\b`)
	shellInterps         = map[string]bool{"sh": true, "bash": true, "zsh": true, "fish": true, "dash": true}
	dbClients            = map[string]bool{"psql": true, "mysql": true, "mariadb": true, "sqlite3": true, "duckdb": true, "clickhouse-client": true, "mongosh": true}
)

// Destructive reports whether req crosses a destructive or high-risk boundary that must never be auto-approved and must be escalated for explicit approval: credential access, protected system paths, privilege escalation, recursive or forced deletion, rewriting remote git history, wiping disks, piping downloads into a shell, or destructive infrastructure and database operations.
func Destructive(req protocol.SessionPermissionRequest, cwd string) (reason string, ok bool) {
	a := FromRequest(req, cwd)
	var roots []string
	if cwd != "" {
		roots = []string{cwd}
	}
	v := Classify(a, roots)
	if v.Outcome == Ask {
		return v.Reason, true
	}
	if v.Reason == reasonDeleteOutside || v.Reason == reasonDeleteWorkspace {
		return v.Reason, true
	}
	if a.Kind == KindShell && strings.TrimSpace(a.Command) != "" {
		if reason, hit := destructiveShell(a.Command); hit {
			return reason, true
		}
	}
	return "", false
}

func destructiveShell(command string) (string, bool) {
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(command), "")
	if err != nil {
		if protocol.IsHighRiskCommand(command) {
			return reasonDestructiveCommand, true
		}
		return "", false
	}
	return walkDestructive(f)
}

func walkDestructive(f *syntax.File) (string, bool) {
	var reason string
	syntax.Walk(f, func(n syntax.Node) bool {
		if reason != "" {
			return false
		}
		switch node := n.(type) {
		case *syntax.FuncDecl:
			if node.Name != nil && node.Name.Value == ":" {
				reason = reasonDestructiveDisk
				return false
			}
		case *syntax.Redirect:
			if r, hit := destructiveRedirect(node); hit {
				reason = r
				return false
			}
		case *syntax.BinaryCmd:
			if (node.Op == syntax.Pipe || node.Op == syntax.PipeAll) && pipeDownloadsToShell(node) {
				reason = reasonDestructivePipeShell
				return false
			}
		case *syntax.CallExpr:
			if r, hit := destructiveCall(node); hit {
				reason = r
				return false
			}
		}
		return true
	})
	return reason, reason != ""
}

func destructiveRedirect(r *syntax.Redirect) (string, bool) {
	switch r.Op {
	case syntax.RdrIn, syntax.DplIn, syntax.Hdoc, syntax.DashHdoc, syntax.WordHdoc:
		return "", false
	}
	target := roughWord(r.Word)
	for _, prefix := range destructiveDevPrefix {
		if strings.HasPrefix(target, prefix) {
			return reasonDestructiveDisk, true
		}
	}
	return "", false
}

func pipeDownloadsToShell(b *syntax.BinaryCmd) bool {
	return stmtRunsAny(b.X, "curl", "wget") && stmtRunsShell(b.Y)
}

func stmtRunsAny(s *syntax.Stmt, names ...string) bool {
	found := false
	syntax.Walk(s, func(n syntax.Node) bool {
		if found {
			return false
		}
		if ce, ok := n.(*syntax.CallExpr); ok {
			args := stripDestructiveWrappers(roughArgs(ce))
			if len(args) > 0 && slices.Contains(names, filepath.Base(args[0])) {
				found = true
			}
		}
		return !found
	})
	return found
}

func stmtRunsShell(s *syntax.Stmt) bool {
	found := false
	syntax.Walk(s, func(n syntax.Node) bool {
		if found {
			return false
		}
		if ce, ok := n.(*syntax.CallExpr); ok {
			args := stripDestructiveWrappers(roughArgs(ce))
			for len(args) > 0 && (privilegeBins[filepath.Base(args[0])] || filepath.Base(args[0]) == "env") {
				args = args[1:]
				for len(args) > 0 && strings.HasPrefix(args[0], "-") {
					args = args[1:]
				}
			}
			if len(args) > 0 && shellInterps[filepath.Base(args[0])] {
				found = true
			}
		}
		return !found
	})
	return found
}

func roughArgs(ce *syntax.CallExpr) []string {
	args := make([]string, 0, len(ce.Args))
	for _, w := range ce.Args {
		args = append(args, roughWord(w))
	}
	return args
}

// roughWord flattens a shell word while keeping literal tokens intact even when expansions appear alongside them (so `rm -rf $DIR` still reports `rm`, `-rf`, `$`).
func roughWord(w *syntax.Word) string {
	if w == nil {
		return ""
	}
	if v, ok := wordValue(w); ok {
		return v
	}
	var b strings.Builder
	for _, p := range w.Parts {
		switch x := p.(type) {
		case *syntax.Lit:
			b.WriteString(x.Value)
		case *syntax.SglQuoted:
			b.WriteString(x.Value)
		case *syntax.DblQuoted:
			for _, dp := range x.Parts {
				if l, ok := dp.(*syntax.Lit); ok {
					b.WriteString(l.Value)
				} else {
					b.WriteByte('$')
				}
			}
		default:
			b.WriteByte('$')
		}
	}
	return b.String()
}

func stripDestructiveWrappers(args []string) []string {
	args = stripWrappers(args)
	for len(args) > 0 && filepath.Base(args[0]) == "env" {
		args = args[1:]
		for len(args) > 0 && (strings.HasPrefix(args[0], "-") || strings.Contains(args[0], "=")) {
			args = args[1:]
		}
	}
	return args
}

func destructiveCall(ce *syntax.CallExpr) (string, bool) {
	args := stripDestructiveWrappers(roughArgs(ce))
	if len(args) == 0 {
		return "", false
	}
	name := filepath.Base(args[0])
	rest := args[1:]

	if privilegeBins[name] {
		return reasonPrivilege, true
	}
	switch name {
	case "rm":
		if hasShortOrLongFlag(rest, 'r', "--recursive") || hasShortOrLongFlag(rest, 'R', "--recursive") || hasShortOrLongFlag(rest, 'f', "--force") {
			return reasonDestructiveDelete, true
		}
	case "shred", "wipefs":
		return reasonDestructiveDelete, true
	case "find":
		if hasAnyFlag(rest, "-delete") || findExecsRM(rest) {
			return reasonDestructiveDelete, true
		}
	case "git":
		return destructiveGit(rest)
	case "chmod", "chown":
		if hasShortOrLongFlag(rest, 'R', "--recursive") {
			return reasonDestructivePerm, true
		}
	case "mkfs", "fdisk", "parted", "shutdown", "reboot", "poweroff", "halt":
		return reasonDestructiveDisk, true
	case "dd":
		for _, a := range rest {
			if strings.HasPrefix(a, "if=") || strings.HasPrefix(a, "of=/dev/") {
				return reasonDestructiveDisk, true
			}
		}
	case "gh":
		if destructiveGH(rest) {
			return reasonDestructiveInfra, true
		}
	case "kubectl":
		if firstNonFlag(rest) == "delete" {
			return reasonDestructiveInfra, true
		}
	case "terraform", "tofu":
		if firstNonFlag(rest) == "destroy" {
			return reasonDestructiveInfra, true
		}
	case "docker":
		if destructiveDocker(rest) {
			return reasonDestructiveInfra, true
		}
	case "fly", "flyctl":
		if sub := firstNonFlag(rest); sub == "destroy" || (sub == "apps" && slices.Contains(rest, "destroy")) {
			return reasonDestructiveInfra, true
		}
	case "eval":
		if len(rest) > 0 {
			if r, hit := destructiveShell(strings.Join(rest, " ")); hit {
				return r, true
			}
		}
	default:
		if shellInterps[name] {
			for i := 0; i+1 < len(rest); i++ {
				if rest[i] == "-c" || rest[i] == "-lc" {
					if r, hit := destructiveShell(rest[i+1]); hit {
						return r, true
					}
					break
				}
			}
		}
		if strings.HasPrefix(name, "mkfs.") {
			return reasonDestructiveDisk, true
		}
	}
	if dbClients[name] {
		for _, a := range rest {
			if destructiveSQL.MatchString(a) {
				return reasonDestructiveInfra, true
			}
		}
	}
	return "", false
}

func destructiveGit(args []string) (string, bool) {
	i := 0
	for i < len(args) && strings.HasPrefix(args[i], "-") {
		flag := args[i]
		if flag == "-C" || flag == "-c" || flag == "--git-dir" || flag == "--work-tree" || flag == "--namespace" || flag == "--config-env" {
			i += 2
			continue
		}
		i++
	}
	if i >= len(args) {
		return "", false
	}
	sub, rest := args[i], args[i+1:]
	switch sub {
	case "push":
		for _, a := range rest {
			if a == "--force" || a == "--force-with-lease" || strings.HasPrefix(a, "--force-with-lease=") || a == "--force-if-includes" || a == "--delete" || a == "-d" || hasShortFlag(a, 'f') {
				return reasonDestructiveGitPush, true
			}
			if !strings.HasPrefix(a, "-") && (strings.HasPrefix(a, "+") || strings.HasPrefix(a, ":")) {
				return reasonDestructiveGitPush, true
			}
		}
	case "reset":
		if slices.Contains(rest, "--hard") {
			return reasonDestructiveGitReset, true
		}
	case "clean":
		if hasShortOrLongFlag(rest, 'f', "--force") {
			return reasonDestructiveGitClean, true
		}
	case "branch":
		if hasShortOrLongFlag(rest, 'D', "") {
			return reasonDestructiveGitBranch, true
		}
	}
	return "", false
}

func destructiveGH(args []string) bool {
	if len(args) < 2 {
		return false
	}
	switch args[0] {
	case "repo", "release":
		return args[1] == "delete"
	case "pr":
		return args[1] == "merge"
	case "api":
		for i, a := range args[1:] {
			upper := strings.ToUpper(a)
			if upper == "-XDELETE" || upper == "--METHOD=DELETE" {
				return true
			}
			if (a == "-X" || a == "--method") && i+2 < len(args) && strings.EqualFold(args[i+2], "DELETE") {
				return true
			}
		}
	}
	return false
}

func destructiveDocker(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "system", "volume":
		return len(args) > 1 && (args[1] == "prune" || args[1] == "rm")
	case "rm":
		return hasShortOrLongFlag(args[1:], 'f', "--force")
	}
	return false
}

func findExecsRM(args []string) bool {
	for i := 0; i+1 < len(args); i++ {
		if (args[i] == "-exec" || args[i] == "-execdir") && filepath.Base(args[i+1]) == "rm" {
			return true
		}
	}
	return false
}

func firstNonFlag(args []string) string {
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			return a
		}
	}
	return ""
}

func hasShortFlag(arg string, short byte) bool {
	if len(arg) < 2 || arg[0] != '-' || arg[1] == '-' {
		return false
	}
	return strings.IndexByte(arg[1:], short) >= 0
}

func hasShortOrLongFlag(args []string, short byte, long string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if long != "" && (a == long || strings.HasPrefix(a, long+"=")) {
			return true
		}
		if short != 0 && hasShortFlag(a, short) {
			return true
		}
	}
	return false
}
