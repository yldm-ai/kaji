//go:build !js

package autoreview

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/yldm-ai/kaji/packages/protocol"
	"mvdan.cc/sh/v3/syntax"
)

type pooledShellParser struct {
	p *syntax.Parser
	r strings.Reader
}

var shellParserPool = sync.Pool{
	New: func() any {
		return &pooledShellParser{
			p: syntax.NewParser(syntax.Variant(syntax.LangBash)),
		}
	},
}

func parseShellScript(command string) (*syntax.File, error) {
	sp := shellParserPool.Get().(*pooledShellParser)
	sp.r.Reset(command)
	f, err := sp.p.Parse(&sp.r, "")
	sp.r.Reset("")
	shellParserPool.Put(sp)
	return f, err
}

// readOnlyBins only read files or print information (Cindy's SAFE_READONLY_BINS). env and printenv are left out on purpose: they dump the process environment, provider API keys included. With some options they write files or run programs, so unsafeOption checks these.
var readOnlyBins = map[string]bool{
	"ls": true, "pwd": true, "echo": true, "printf": true, "cat": true, "head": true, "tail": true, "wc": true, "stat": true, "file": true, "which": true,
	"type": true, "date": true, "whoami": true, "uname": true, "basename": true, "dirname": true,
	"realpath": true, "readlink": true, "true": true, "false": true, "test": true, "id": true,
	"grep": true, "egrep": true, "fgrep": true, "rg": true, "ag": true, "find": true, "fd": true, "tree": true, "du": true, "df": true,
	"diff": true, "cmp": true, "sort": true, "uniq": true, "cut": true, "tr": true, "column": true, "nl": true, "tac": true,
	"jq": true, "yq": true, "base64": true, "md5": true, "md5sum": true, "sha1sum": true, "sha256sum": true, "shasum": true, "cksum": true,
}

// patternFirstBins take a search pattern as their first operand, which is never a path.
var patternFirstBins = map[string]bool{"grep": true, "egrep": true, "fgrep": true, "rg": true, "ag": true}

// workspaceWriteBins create, copy, move or delete files; they are approved only when every operand stays inside the workspace.
var workspaceWriteBins = map[string]bool{"mkdir": true, "touch": true, "cp": true, "mv": true, "rm": true, "rmdir": true}

// privilegeBins run their command as another user.
var privilegeBins = map[string]bool{"sudo": true, "doas": true, "su": true, "pkexec": true, "run0": true}

// safeGitSubcommands only read the repository (Cindy's SAFE_GIT_SUBCOMMANDS without ls-remote, which contacts a remote).
var safeGitSubcommands = map[string]bool{
	"status": true, "log": true, "diff": true, "show": true, "rev-parse": true, "describe": true, "blame": true, "shortlog": true,
	"ls-files": true, "ls-tree": true, "grep": true, "rev-list": true, "merge-base": true, "show-ref": true, "whatchanged": true,
}

// gitListingSubcommands are read-only only with listing flags and no operands.
var gitListingSubcommands = map[string]map[string]bool{
	"branch": {"-a": true, "--all": true, "-r": true, "--remotes": true, "-v": true, "-vv": true, "--verbose": true, "--list": true, "--show-current": true, "--merged": true, "--no-merged": true},
	"tag":    {"-l": true, "--list": true},
	"remote": {"-v": true, "--verbose": true},
	"stash":  {"list": true},
}

// safeGitGlobalFlags may precede a read-only git subcommand.
var safeGitGlobalFlags = map[string]bool{"--no-pager": true, "--no-optional-locks": true, "--literal-pathspecs": true, "--no-replace-objects": true, "-P": true}

// gitExternalOptions let git run external programs, write files, or reconfigure itself; they escalate any git command (Cindy's classifyGit).
var gitExternalOptions = []string{"--ext-diff", "--textconv", "--upload-pack", "--receive-pack", "--exec", "--output", "--open-files-in-pager", "--config-env", "-O"}

// toolchainCommands are build, test and lint commands whose subcommand runs only the workspace's own code.
var toolchainCommands = map[string]map[string]bool{
	"go":     {"test": true, "vet": true, "build": true, "list": true, "version": true, "env": true, "doc": true, "fmt": true},
	"cargo":  {"test": true, "check": true, "build": true, "clippy": true, "fmt": true, "metadata": true, "tree": true},
	"npm":    {"test": true},
	"pnpm":   {"test": true},
	"yarn":   {"test": true},
	"bun":    {"test": true},
	"pytest": nil,
}

// npmRunScripts are package scripts approved through `npm run` and its equivalents.
var npmRunScripts = map[string]bool{"test": true, "lint": true, "typecheck": true, "build": true, "check": true}

// shellCheck accumulates the most restrictive verdict over every command of a script.
type shellCheck struct {
	cwd         string
	cwdResolved string
	roots       []string
	// nested counts the subshells (parentheses and pipeline stages) being walked; a cd there does not carry over to later commands, so it is not followed.
	nested int
	// cwdUnsure is set when a cd was followed that runs only if an earlier command of its list succeeded.
	cwdUnsure bool
	// mutatedFS is set after mv/rm/rmdir so a subsequent cd is not statically followed over a potentially moved directory.
	mutatedFS bool
	verdict   Verdict
	// readsOnly leaves out the commands that write in the workspace or run its code (see Reads).
	readsOnly bool
	// lowRisk also allows what only fetches, and testRoot the tests of the project in it, when it is not empty (see LowRisk).
	lowRisk  bool
	testRoot string
	// naming collects what the commands do in names and reads instead of judging the programs (see CommandRules); everything around them is judged all the same.
	naming       bool
	names, reads []string
}

func (c *shellCheck) note(v Verdict) { c.verdict = worse(c.verdict, v) }

func (c *shellCheck) review(reason string) { c.note(Verdict{Outcome: Review, Reason: reason}) }

// classifyShell parses a command with a real shell parser and approves it only when every command is allow-listed, every word is a plain literal, and every redirect stays inside the workspace.
func classifyShell(command, cwd string, roots []string) Verdict {
	resolvedRoots := resolveRoots(roots)
	cleanCwd := cleanPathFast(cwd)
	c := &shellCheck{cwd: cleanCwd, cwdResolved: resolvePath(cleanCwd), roots: resolvedRoots, verdict: Verdict{Outcome: Allow, Reason: reasonSafeCommand}}
	c.script(command)
	return c.verdict
}

func isShellReservedWord(w string) bool {
	switch w {
	case "if", "then", "else", "elif", "fi", "for", "while", "until", "do", "done",
		"case", "esac", "select", "in", "function", "coproc", "{", "}", "[[", "]]", "!":
		return true
	}
	return false
}

// splitSimpleCommand splits a plain single-command shell string without shell syntax, quotes,
// globs, expansions, redirects, comments, or leading env assignments into buf.
func splitSimpleCommand(command string, buf *[16]string) ([]string, bool) {
	n := 0
	i := 0
	for i < len(command) {
		for i < len(command) && (command[i] == ' ' || command[i] == '\t') {
			i++
		}
		if i >= len(command) {
			break
		}
		if n >= len(buf) {
			return nil, false
		}
		start := i
		hasEq := false
		for i < len(command) {
			c := command[i]
			if c == ' ' || c == '\t' {
				break
			}
			switch c {
			case '|', '&', ';', '<', '>', '(', ')', '$', '`', '\\', '"', '\'', '\n', '\r', '#', '~', '*', '?', '[', '{', '}', '!', 0:
				// The parser leaves out a NUL byte, as the shell does.
				return nil, false
			case '=':
				if i == start {
					return nil, false
				}
				hasEq = true
			}
			i++
		}
		w := command[start:i]
		if n == 0 && (hasEq || isShellReservedWord(w)) {
			return nil, false
		}
		buf[n] = w
		n++
	}
	if n == 0 {
		return nil, false
	}
	return buf[:n], true
}

func (c *shellCheck) script(command string) {
	if len(command) > maxShellChars {
		c.review(reasonTooLong)
		return
	}
	var fastBuf [16]string
	if args, ok := splitSimpleCommand(command, &fastBuf); ok {
		c.callArgs(args)
		return
	}
	if strings.TrimSpace(command) == "" {
		c.review(reasonUnparsed)
		return
	}
	f, err := parseShellScript(command)
	if err != nil {
		c.review(reasonUnparsed)
		return
	}
	if c.lowRisk {
		literalStatus(f)
	}
	if hasExpansion(f) {
		c.review(reasonExpansion)
	}
	c.stmts(f.Stmts)
}

// hasExpansion reports parameter, arithmetic, command or process substitutions and extended globs anywhere, here-document bodies included.
func hasExpansion(f *syntax.File) bool {
	found := false
	syntax.Walk(f, func(n syntax.Node) bool {
		switch n.(type) {
		case *syntax.ParamExp, *syntax.CmdSubst, *syntax.ProcSubst, *syntax.ArithmExp, *syntax.ExtGlob:
			found = true
		}
		return !found
	})
	return found
}

func (c *shellCheck) stmts(list []*syntax.Stmt) {
	for _, s := range list {
		c.knowsCwd()
		c.stmt(s)
	}
}

// knowsCwd asks for a review of a command that may run in another directory than the one followed here.
func (c *shellCheck) knowsCwd() {
	if c.cwdUnsure {
		c.review(reasonOutsideWorkspace)
	}
}

func (c *shellCheck) stmt(s *syntax.Stmt) {
	if s == nil {
		return
	}
	if s.Background || s.Coprocess || s.Disown {
		c.review(reasonBackground)
	}
	for _, r := range s.Redirs {
		c.redirect(r)
	}
	switch cmd := s.Cmd.(type) {
	case nil:
	case *syntax.CallExpr:
		c.call(cmd)
	case *syntax.BinaryCmd:
		pipe := cmd.Op == syntax.Pipe || cmd.Op == syntax.PipeAll
		if pipe {
			c.nested++
		}
		c.stmt(cmd.X)
		if cmd.Op == syntax.OrStmt {
			c.knowsCwd()
		}
		before := c.cwd
		c.stmt(cmd.Y)
		if c.cwd != before {
			c.cwdUnsure = true
			if cmd.Op == syntax.OrStmt {
				c.knowsCwd()
			}
		}
		if pipe {
			c.nested--
		}
	case *syntax.Subshell:
		c.nested++
		c.stmts(cmd.Stmts)
		c.nested--
	case *syntax.Block:
		c.stmts(cmd.Stmts)
	case *syntax.TimeClause:
		c.stmt(cmd.Stmt)
	default:
		c.review(reasonControlFlow)
	}
}

func (c *shellCheck) redirect(r *syntax.Redirect) {
	switch r.Op {
	case syntax.Hdoc, syntax.DashHdoc, syntax.WordHdoc:
		// Here-document bodies are stdin data; expansions inside them were already caught by hasExpansion.
		return
	}
	target, ok := wordValue(r.Word)
	if !ok {
		c.review(reasonExpansion)
		return
	}
	if dotDotAfterLink(target, c.cwd) {
		c.review(reasonDotDotLink)
	}
	switch r.Op {
	case syntax.RdrIn, syntax.DplIn:
		if r.Op == syntax.DplIn && isFD(target) {
			return
		}
		p := absPath(target, c.cwd)
		if isCredentialPath(p) {
			c.note(askVerdict(reasonCredential, protocol.AutoReviewCodeCredentialPath))
		}
		if strings.HasPrefix(p, "/dev/tcp/") || strings.HasPrefix(p, "/dev/udp/") {
			// Bash opens a connection for these names.
			c.review(reasonNetwork)
		}
		return
	case syntax.DplOut:
		if isFD(target) {
			return
		}
	}
	if strings.HasPrefix(target, "!") {
		// In zsh >! is an operator like >|, and the file is what follows it.
		c.review(reasonRedirectOutside)
		return
	}
	p := absPath(target, c.cwd)
	if safeDevices[p] {
		return
	}
	c.note(classifyWrite(p, c.roots, reasonRedirectOutside))
}

func (c *shellCheck) call(ce *syntax.CallExpr) {
	if len(ce.Assigns) > 0 {
		c.review(reasonEnvAssign)
	}
	var argBuf [16]string
	var args []string
	if len(ce.Args) <= len(argBuf) {
		args = argBuf[:0]
	} else {
		args = make([]string, 0, len(ce.Args))
	}
	for _, w := range ce.Args {
		v, ok := wordValue(w)
		if !ok {
			c.review(reasonExpansion)
			return
		}
		args = append(args, v)
	}
	c.callArgs(args)
}

func (c *shellCheck) callArgs(args []string) {
	line := args
	args = stripWrappers(args)
	if len(args) == 0 {
		return
	}
	name := args[0]
	if privilegeBins[name] {
		c.note(askVerdict(reasonPrivilege, protocol.AutoReviewCodePrivilege))
		return
	}
	c.credentialOperands(name, args[1:])
	if strings.Contains(name, "/") {
		c.review(reasonExplicitPath)
		return
	}
	if c.naming {
		c.name(name, args[1:])
		return
	}
	switch {
	case readOnlyBins[name]:
		if unsafeOption(name, args[1:]) {
			c.review(reasonUnsafeOption)
		}
	case name == "cd":
		if slices.ContainsFunc(line[:len(line)-len(args)], func(w string) bool { return w == "command" || w == "nice" || w == "timeout" }) {
			// These run a program called cd, command only in zsh, and the shell stays where it is.
			c.review(reasonOutsideWorkspace)
			return
		}
		c.cd(args[1:])
	case name == "git":
		c.git(args[1:])
	case c.lowRisk && c.looks(name, args[1:]):
	case c.readsOnly:
		c.review(reasonNotAllowlisted)
	case workspaceWriteBins[name]:
		if name == "mv" || name == "rm" || name == "rmdir" {
			c.mutatedFS = true
		}
		c.workspaceWrite(name, args[1:])
	case name == "gofmt":
		if !gofmtOptions.parse(args[1:]).known {
			c.review(reasonUnsafeOption)
		}
		for _, op := range operands(args[1:]) {
			c.note(classifyWriteResolved(absPath(op, c.cwd), resolvePath(absPath(op, c.cwd)), c.roots, reasonOutsideWorkspace))
		}
	default:
		c.toolchain(name, args[1:])
	}
}

func (c *shellCheck) isCredentialOperand(p string) bool {
	if matchesCredentialPath(p) {
		return true
	}
	realP := resolvePath(p)
	return realP != p && matchesCredentialPath(realP)
}

// credentialOperands asks the user when any word may name a credential file, whatever the command does with it, and for a review when one goes up from a link. Which words are files is not known, so an option is looked at as a whole, behind its = and, as in -f.env, behind each of its letters.
func (c *shellCheck) credentialOperands(name string, args []string) {
	pattern := -1
	noPositionalPattern := hasAnyFlag(args, "-e", "--regexp", "-f", "--file") ||
		(name == "rg" && hasAnyFlag(args, "--files")) ||
		(name == "ag" && hasAnyFlag(args, "-g", "-G", "--file-search-regex"))
	if patternFirstBins[name] && !noPositionalPattern {
		// The pattern may look like the name of a secret, but only when it is certain which word it is.
		if p := binOptions[name].parse(args); p.known {
			pattern = p.first
		}
	}
	for i, a := range args {
		if i == pattern || a == "" || a == "-" || a == "--" {
			continue
		}
		if c.credentialWord(name, a) {
			c.note(askVerdict(reasonCredential, protocol.AutoReviewCodeCredentialPath))
			return
		}
	}
}

func (c *shellCheck) credentialWord(name, a string) bool {
	if a[0] != '-' {
		if c.credentialPath(a) {
			return true
		}
		return name == "git" && c.gitNamesCredential(a)
	}
	if strings.ContainsAny(a, "./") && c.credentialPath(a) {
		return true
	}
	if _, v, ok := strings.Cut(a, "="); ok && v != "" && (c.credentialPath(v) || v[0] == '~' && c.credentialPath("./"+v)) {
		return true
	}
	if a[1] == '-' {
		return false
	}
	for i := 2; i < len(a); i++ {
		if c.isCredentialOperand(absPath(a[i:], c.cwd)) {
			return true
		}
	}
	return false
}

// gitNamesCredential reports a word that names a credential file as git writes it: HEAD:path, :0:path for a stage of the index, or :(top)path for a pattern. A date in a revision has colons too, so the path may stand behind each of them.
func (c *shellCheck) gitNamesCredential(a string) bool {
	for i := range len(a) {
		if a[i] != ':' {
			continue
		}
		path := a[i+1:]
		if words, rest, ok := strings.Cut(path, ")"); ok && strings.HasPrefix(words, "(") {
			excluded := false
			for tok := range strings.SplitSeq(words[1:], ",") {
				if tok == "exclude" || tok == "!" {
					excluded = true
					break
				}
			}
			if excluded {
				return false
			}
			path = rest
		}
		if path != "" && c.credentialPath(path) {
			return true
		}
	}
	return false
}

func (c *shellCheck) credentialPath(p string) bool {
	if dotDotAfterLink(p, c.cwd) {
		c.review(reasonDotDotLink)
	}
	if c.isCredentialOperand(absPath(p, c.cwd)) {
		return true
	}
	// A pattern for file names, as in -g '*.env'.
	plain := strings.ReplaceAll(p, "*", "")
	return plain != p && plain != "" && c.isCredentialOperand(absPath(plain, c.cwd))
}

func (c *shellCheck) git(args []string) {
	i := 0
	for i < len(args) && strings.HasPrefix(args[i], "-") {
		if c.lowRisk && args[i] == "-C" && i+1 < len(args) {
			// It is a cd for this command only, so a pipeline does not matter.
			cwd, resolved, nested := c.cwd, c.cwdResolved, c.nested
			defer func() { c.cwd, c.cwdResolved = cwd, resolved }()
			c.nested = 0
			c.cd(args[i+1 : i+2])
			c.nested = nested
			i += 2
			c.credentialOperands("git", args[i:])
			continue
		}
		if !safeGitGlobalFlags[args[i]] {
			// -c, -C, --git-dir, --work-tree, --exec-path and similar point git at other configuration or programs.
			c.review(reasonGitExternal)
			return
		}
		i++
	}
	if i == len(args) {
		return
	}
	if repositoryWithoutDotGit(c.cwd) {
		c.review(reasonGitOwnConfig)
		return
	}
	sub, rest := args[i], args[i+1:]
	for _, a := range rest {
		for _, opt := range gitExternalOptions {
			// Prefix matching also covers values attached to the option (-Ovim, --output=x).
			if strings.HasPrefix(a, opt) || abbreviates(a, opt) {
				c.review(reasonGitExternal)
				return
			}
		}
	}
	if safeGitSubcommands[sub] {
		if !gitOptions[sub].parse(rest).known {
			c.review(reasonUnsafeOption)
		}
		return
	}
	if allowed, ok := gitListingSubcommands[sub]; ok {
		for _, a := range rest {
			if !allowed[a] {
				c.review(reasonGitWrite)
				return
			}
		}
		if sub == "stash" && len(rest) == 0 {
			// A bare `git stash` stashes the working tree.
			c.review(reasonGitWrite)
		}
		return
	}
	if c.lowRisk && gitFetches(sub, rest) {
		return
	}
	c.review(reasonGitWrite)
}

// repositoryWithoutDotGit reports a folder in which git would find a repository that is not in a folder named .git. Such a folder can come with a project like any other, and its configuration names programs that git runs.
func repositoryWithoutDotGit(dir string) bool {
	exists := func(name string) bool {
		_, err := os.Stat(filepath.Join(dir, name))
		return err == nil
	}
	for {
		if exists("HEAD") && (exists("objects") || exists("commondir")) {
			return true
		}
		// An empty folder named .git does not end the search. In a worktree it is a file.
		if info, err := os.Stat(filepath.Join(dir, ".git")); err == nil && (!info.IsDir() || exists(filepath.Join(".git", "HEAD"))) {
			return false
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

func (c *shellCheck) workspaceWrite(name string, args []string) {
	ops := operands(args)
	if len(ops) == 0 {
		c.review(reasonNotAllowlisted)
		return
	}
	if !writeOptions[name].parse(args).known {
		// With -t the target is the value of an option, not an operand.
		c.review(reasonUnsafeOption)
	}
	recursive := name == "rm" && hasRecursiveFlag(args)
	for _, op := range ops {
		p := absPath(op, c.cwd)
		outside := reasonOutsideWorkspace
		if name == "rm" || name == "rmdir" {
			outside = reasonDeleteOutside
			if isRoot(p, c.roots) {
				c.review(reasonDeleteWorkspace)
				continue
			}
		}
		v := classifyWrite(p, c.roots, outside)
		if recursive && v.Outcome == Allow && inGitDir(p) {
			v = Verdict{Outcome: Review, Reason: reasonGitInternals}
		}
		c.note(v)
	}
	if (name == "cp" || name == "mv") && len(ops) > 1 {
		c.copies(name, args, ops)
	}
}

// maxCopied is how many files of a folder are looked at before a copy of it needs a review.
const maxCopied = 50_000

// copies judges what cp and mv put into a folder, which their operands do not name: a file there can be a link that leads elsewhere, and a folder brings files along that programs act on by themselves.
func (c *shellCheck) copies(name string, args, ops []string) {
	to, left := absPath(ops[len(ops)-1], c.cwd), maxCopied
	info, err := os.Stat(to)
	into := err == nil && info.IsDir()
	folders := name == "mv" || hasAnyFlag(args, "-r", "-R", "-a", "--recursive", "--archive")
	itself := hasAnyFlag(args, "-T", "--no-target-directory")
	for _, op := range ops[:len(ops)-1] {
		from := absPath(op, c.cwd)
		info, err := os.Stat(from)
		folder := folders && err == nil && info.IsDir()
		last := op[strings.LastIndexByte(op, '/')+1:]
		dots := last == "." || last == ".."
		// Behind a slash some systems mean the folder, others what is in it.
		if !into || itself || dots || last == "" {
			c.lands(from, to, folder, &left)
		}
		if into && !dots {
			c.lands(from, filepath.Join(to, filepath.Base(from)), folder, &left)
		}
	}
	if left < 0 {
		c.review(reasonOutsideWorkspace)
	}
}

// lands judges the place to that a copy of from gets, and with folder those of everything in it.
func (c *shellCheck) lands(from, to string, folder bool, left *int) {
	if *left--; *left < 0 {
		return
	}
	info, err := os.Lstat(to)
	if err == nil && info.Mode()&os.ModeSymlink != 0 || actedOn(filepath.Base(to)) {
		c.note(classifyWrite(to, c.roots, reasonOutsideWorkspace))
	}
	if !folder {
		return
	}
	entries, err := os.ReadDir(from)
	if err != nil {
		c.review(reasonOutsideWorkspace)
		return
	}
	for _, e := range entries {
		src := filepath.Join(from, e.Name())
		if e.Type()&os.ModeSymlink != 0 {
			// The copy of a link leads to the same place, and a later command may write through it.
			c.note(classifyWrite(src, c.roots, reasonOutsideWorkspace))
		}
		c.lands(src, filepath.Join(to, e.Name()), e.IsDir(), left)
	}
}

func (c *shellCheck) toolchain(name string, args []string) {
	subs, known := toolchainCommands[name]
	if !known {
		c.review(reasonNotAllowlisted)
		return
	}
	if name == "pytest" {
		c.options(name, "", args)
		return
	}
	if len(args) == 0 {
		c.review(reasonNotAllowlisted)
		return
	}
	sub := args[0]
	if name == "npm" || name == "pnpm" || name == "yarn" || name == "bun" {
		script := args[1:]
		if sub == "run" {
			if len(args) < 2 || !npmRunScripts[args[1]] {
				c.review(reasonNotAllowlisted)
				return
			}
			script = args[2:]
		} else if !subs[sub] {
			c.review(reasonNotAllowlisted)
			return
		}
		c.options(name, sub, script)
		return
	}
	if !subs[sub] {
		c.review(reasonNotAllowlisted)
		return
	}
	c.options(name, sub, args[1:])
}

// options reviews the arguments after a toolchain's subcommand unless every option is known to build and test the workspace and nothing else.
func (c *shellCheck) options(name, sub string, args []string) {
	known := true
	switch name {
	case "npm", "pnpm", "yarn", "bun":
		// Options before "--" configure the package manager itself (--prefix, --script-shell, --node-options) rather than the script, and can point it at other code or programs.
		for _, a := range args {
			if a == "--" {
				break
			}
			known = known && !strings.HasPrefix(a, "-")
		}
	case "go":
		p := goOptions.parse(args)
		known = p.known
		goArgs := args[:p.stopIdx]
		for i := 0; i < len(goArgs); i++ {
			a := goArgs[i]
			if len(a) < 2 || a[0] != '-' {
				continue
			}
			// The go command accepts every flag with one or two dashes.
			dashed, _, hasEq := strings.Cut(a, "=")
			flag := strings.TrimLeft(dashed, "-")
			value, ok := flagValue(goArgs, i, dashed)
			if !hasEq && goOptions.find(a) == oneValue && i+1 < len(goArgs) {
				i++
			}
			if !ok {
				continue
			}
			if passed := goPassedFlags[flag]; passed != nil && !passesOnly(value, passed) {
				known = false
			}
			if goOutputFlags[flag] {
				c.note(classifyWrite(absPath(value, c.cwd), c.roots, reasonOutsideWriteBuild))
			}
		}
	case "cargo":
		own, passed, more := args, []string(nil), false
		if i := slices.Index(args, "--"); i >= 0 {
			own, passed, more = args[:i], args[i+1:], i+1 < len(args)
		}
		known = cargoOptions.parse(own).known
		if o := cargoPassedOptions[sub]; more {
			known = known && o != nil && o.parse(passed).known
		}
	case "pytest":
		// It reads more options from a file that is named with @.
		known = pytestOptions.parse(args).known && !slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, "@") })
	}
	if !known {
		c.review(reasonUnsafeOption)
	}
	if !c.naming && slices.ContainsFunc(args, c.leavesProject) {
		c.review(reasonOutsideWorkspace)
	}
}

// leavesProject reports an argument that points a build or test at code outside the workspace, or outside the project where LowRisk allows its tests.
func (c *shellCheck) leavesProject(arg string) bool {
	if c.testRoot == "" {
		return c.leavesWorkspace(arg)
	}
	in := *c
	in.roots = []string{c.testRoot}
	return in.leavesWorkspace(arg)
}

// passesOnly reports that a value of -ldflags or -gcflags hands on no option but those in known. The compiler and the linker read more from a file that is named with @.
func passesOnly(value string, known map[string]bool) bool {
	for _, f := range strings.Fields(value) {
		f = strings.Trim(f, `"'`)
		if packages, first, ok := strings.Cut(f, "="); ok && !strings.HasPrefix(packages, "-") && (first == "" || first[0] == '-' || first[0] == '\'' || first[0] == '"') {
			// all=-N names the packages first.
			f = strings.Trim(first, `"'`)
		}
		name, _, valued := strings.Cut(f, "=")
		if strings.HasPrefix(f, "@") || strings.HasPrefix(f, "-") && !known[f] && !(valued && name == "-X" && known[name]) {
			return false
		}
	}
	return true
}

// goOutputFlags write a file, which must stay in the workspace. Names are without their leading dash.
var goOutputFlags = set("o", "coverprofile", "cpuprofile", "memprofile", "blockprofile", "mutexprofile", "trace", "outputdir")

// unsafeOption reports a program of readOnlyBins that is not known to only read with these arguments.
func unsafeOption(name string, args []string) bool {
	if harmlessBins[name] {
		return false
	}
	switch name {
	case "printf":
		// Its only option writes a variable, and evaluates the subscript in its name. "- x" and "---" are texts.
		if len(args) > 0 && strings.HasPrefix(args[0], "-") && !strings.HasPrefix(args[0], "--") && !strings.HasPrefix(args[0], "- ") {
			return true
		}
		// For a number zsh evaluates the subscript in an argument as well.
		return slices.ContainsFunc(args, func(a string) bool { return strings.Contains(a, "[") && strings.ContainsAny(a, "$`") })
	case "test":
		return slices.ContainsFunc(args, func(a string) bool {
			return len(a) > 1 && a[0] == '-' && !testOperators[a] && (a[1] < '0' || a[1] > '9')
		})
	}
	o := binOptions[name]
	if o == nil {
		return true
	}
	p := o.parse(args)
	if !p.known {
		return true
	}
	switch name {
	case "uniq":
		// A second operand is the output file.
		return p.operands > 1
	case "date":
		// Without -j an operand that is no format sets the clock.
		return p.operands > 0 && (p.operands > 1 || !strings.HasPrefix(args[p.first], "+")) && !slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, "-j") })
	case "jq", "yq":
		return slices.ContainsFunc(args, readsEnviron) || slices.ContainsFunc(args, func(a string) bool { return readsFiles(name, a) })
	}
	return false
}

// readsFiles reports a jq or yq program that may read a file it names itself, or run text as a program.
func readsFiles(name, program string) bool {
	program = strings.ToLower(program)
	if strings.Contains(program, `"`) && (strings.Contains(program, "import") || strings.Contains(program, "include")) {
		return true
	}
	return name == "yq" && (strings.Contains(program, "load") || strings.Contains(program, "eval") && program != "eval" && program != "eval-all")
}

// readsEnviron reports a jq or yq program that may print the environment, API keys included.
func readsEnviron(program string) bool { return strings.Contains(strings.ToLower(program), "env") }

// stripWrappers removes leading commands that only run the rest of the line (time, command, nice, timeout), so the wrapped command is what gets classified.
func stripWrappers(args []string) []string {
	for len(args) > 0 {
		switch args[0] {
		case "time", "command", "builtin":
			args = args[1:]
			// time -p and command -p still run the rest of the line.
			for len(args) > 0 && (args[0] == "-p" || args[0] == "--") {
				args = args[1:]
			}
		case "nice":
			args = args[1:]
			if len(args) > 1 && args[0] == "-n" {
				args = args[2:]
			} else if len(args) > 0 && strings.HasPrefix(args[0], "-") {
				args = args[1:]
			}
		case "timeout":
			args = args[1:]
			for len(args) > 0 && strings.HasPrefix(args[0], "-") {
				args = args[1:]
			}
			if len(args) > 0 {
				args = args[1:]
			}
		default:
			return args
		}
	}
	return args
}

// wordValue returns a word's value when the shell passes it on as it stands: text without escapes, globs, expansions or braces that list several words.
func wordValue(w *syntax.Word) (string, bool) {
	if w == nil {
		return "", false
	}
	var b, bare strings.Builder
	quoted := false
	for i, part := range w.Parts {
		if _, plain := part.(*syntax.Lit); i == 0 {
			quoted = !plain
		}
		switch p := part.(type) {
		case *syntax.Lit:
			if strings.ContainsAny(p.Value, `\*?[`) || i == 0 && !plainStart(p.Value, len(w.Parts) == 1) {
				return "", false
			}
			b.WriteString(p.Value)
			bare.WriteString(p.Value)
		case *syntax.SglQuoted:
			if p.Dollar {
				return "", false
			}
			b.WriteString(p.Value)
		case *syntax.DblQuoted:
			if p.Dollar {
				return "", false
			}
			for _, inner := range p.Parts {
				lit, ok := inner.(*syntax.Lit)
				if !ok || strings.Contains(lit.Value, `\`) {
					return "", false
				}
				b.WriteString(lit.Value)
			}
		default:
			return "", false
		}
	}
	// Quotes inside braces keep nothing together: {"a",b} is two words.
	if hasBraceExpansion(bare.String()) {
		return "", false
	}
	value := b.String()
	if quoted && strings.HasPrefix(value, "~") {
		// A ~ that is quoted, or stands behind quotes, is a name like any other.
		value = "./" + value
	}
	return value, true
}

// plainStart reports that the shell takes the start of a word as it stands. Of ~ only the home folder is known, and zsh reads =name as the path of that program.
func plainStart(s string, whole bool) bool {
	switch {
	case strings.HasPrefix(s, "~"):
		return strings.HasPrefix(s, "~/") || s == "~" && whole
	case strings.HasPrefix(s, "="):
		return s == "=" && whole || strings.HasPrefix(s, "==")
	}
	return true
}

func hasBraceExpansion(s string) bool {
	open := strings.Index(s, "{")
	if open < 0 {
		return false
	}
	inner := s[open:]
	return strings.Contains(inner, "}") && (strings.Contains(inner, ",") || strings.Contains(inner, ".."))
}

func isFD(s string) bool {
	if s == "-" {
		return true
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// operands are the arguments that are not options; everything after "--" is an operand.
func operands(args []string) []string {
	var out []string
	for i, a := range args {
		if a == "--" {
			return append(out, args[i+1:]...)
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			out = append(out, a)
		}
	}
	return out
}

// fullOptions are options of git and pytest that are complete although a longer, unsafe one starts the same.
var fullOptions = map[string]bool{"--text": true, "--co": true}

// abbreviates reports whether arg is a shortened spelling of the long option opt, with or without a value. Git, Python's argparse and the GNU tools accept any that is unambiguous.
func abbreviates(arg, opt string) bool {
	typed, _, _ := strings.Cut(arg, "=")
	return len(typed) > 2 && strings.HasPrefix(typed, "--") && strings.HasPrefix(opt, typed) && !fullOptions[typed]
}

// hasAnyFlag reports whether args contain one of flags, alone, shortened or as --flag=value, or a short flag combined with others (-xo). It goes on behind "--", which may be the value of an option.
func hasAnyFlag(args []string, flags ...string) bool {
	for _, a := range args {
		if len(a) == 0 || a[0] != '-' {
			continue
		}
		for _, f := range flags {
			if a == f || (len(a) > len(f) && a[len(f)] == '=' && strings.HasPrefix(a, f)) || abbreviates(a, f) {
				return true
			}
			if len(f) == 2 && f[0] == '-' && f[1] != '-' && len(a) > 2 && a[1] != '-' && strings.IndexByte(a[1:], f[1]) >= 0 {
				return true
			}
		}
	}
	return false
}

func hasRecursiveFlag(args []string) bool {
	return hasAnyFlag(args, "-r", "-R", "--recursive")
}

// flagValue returns the value of flag at args[i], given as "-o value" or "-o=value".
func flagValue(args []string, i int, flag string) (string, bool) {
	a := args[i]
	if a == flag && i+1 < len(args) {
		return args[i+1], true
	}
	if v, ok := strings.CutPrefix(a, flag+"="); ok {
		return v, true
	}
	return "", false
}

// cd follows a change of directory inside the workspace, so later relative paths resolve where the shell really is; leaving the workspace, unknown flags, or changing directory where the change cannot be followed, needs review.
func (c *shellCheck) cd(args []string) {
	if c.nested > 0 || c.mutatedFS {
		c.review(reasonOutsideWorkspace)
		return
	}
	var ops []string
	afterEnd := false
	for _, a := range args {
		if !afterEnd && a == "--" {
			afterEnd = true
			continue
		}
		if !afterEnd && len(a) > 1 && a[0] == '-' {
			// POSIX cd only accepts -L and -P; any unknown flag makes cd fail while subsequent ';' commands run in the old cwd.
			if a != "-L" && a != "-P" {
				c.review(reasonOutsideWorkspace)
				return
			}
			continue
		}
		ops = append(ops, a)
	}
	// zsh takes +1 for a folder it was in before.
	if len(ops) != 1 || ops[0] == "-" || strings.HasPrefix(ops[0], "+") {
		c.review(reasonOutsideWorkspace)
		return
	}
	p := absPath(ops[0], c.cwd)
	// A cd that could fail would leave later commands in the old directory, so only an existing directory is followed.
	realP := resolvePath(p)
	if info, err := os.Stat(p); err != nil || !info.IsDir() || len(c.roots) > 0 && !insideResolvedRoots(realP, c.roots) {
		c.review(reasonOutsideWorkspace)
		return
	}
	c.cwd = p
	c.cwdResolved = realP
}
