//go:build !js

package scripts

import (
	"bytes"
	"runtime"
	"slices"
	"strings"
	"unicode"

	jsonv2 "github.com/go-json-experiment/json"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/yldm-ai/kaji/packages/daemon/internal/realpath"
	"github.com/yldm-ai/kaji/packages/daemon/repo/worktree"
	"github.com/yldm-ai/kaji/packages/protocol"
	"mvdan.cc/sh/v3/syntax"
)

const (
	// maxDeclaringFile bounds how much of a file is read for the commands it declares.
	maxDeclaringFile = 1 << 20
	// maxDeclared is how many commands of one tool are offered.
	maxDeclared = 12
)

// makefiles are the names make looks for, in its order.
var makefiles = []string{"GNUmakefile", "makefile", "Makefile"}

// usualScripts come first, in this order; the other scripts of a package.json follow by name.
var usualScripts = []string{"dev", "start", "test", "build", "lint", "typecheck", "format"}

// installScripts are run by the package manager itself.
var installScripts = []string{"install", "prepare", "prepublish", "prepublishOnly", "dependencies"}

// declaringFiles are the files declared looks at, for the cache of Discover.
func declaringFiles() []string {
	files := []string{"package.json", "go.mod", "Cargo.toml", "src/main.rs"}
	files = append(files, makefiles...)
	for _, lock := range worktree.NodeLockfiles {
		files = append(files, lock.File)
	}
	return files
}

// declared are the commands that a project without scripts of its own in kaji.yaml or paseo.json declares for its tools: the scripts of its package.json, the targets of its Makefile, and what cargo and go do in every project. Nothing of the project runs to find them.
func declared(dir string) []protocol.ScriptConfig {
	var out []protocol.ScriptConfig
	// Two tools may both have a "test". The first one keeps the plain ID.
	add := func(tool string, sc protocol.ScriptConfig) {
		if slices.ContainsFunc(out, func(have protocol.ScriptConfig) bool { return have.ID == sc.ID }) {
			sc.ID = tool + ":" + sc.ID
		}
		if !slices.ContainsFunc(out, func(have protocol.ScriptConfig) bool { return have.ID == sc.ID }) {
			out = append(out, sc)
		}
	}
	has := func(name string) bool {
		info, err := realpath.StatInRepository(dir, name)
		return err == nil && info.Mode().IsRegular()
	}
	if names := packageScripts(readDeclaring(dir, "package.json")); len(names) > 0 {
		run := worktree.PackageManager(dir) + " run "
		for _, name := range names {
			word, ok := shellWord(name, runtime.GOOS)
			if !ok {
				continue
			}
			sc := protocol.ScriptConfig{ID: name, Name: name, Command: run + word}
			if name == "dev" {
				sc.Type = "service"
			}
			add("package", sc)
		}
	}
	if i := slices.IndexFunc(makefiles, has); i >= 0 {
		for _, name := range makeTargets(readDeclaring(dir, makefiles[i])) {
			add("make", protocol.ScriptConfig{ID: name, Name: "make " + name, Command: "make " + name})
		}
	}
	if has("Cargo.toml") {
		if has("src/main.rs") {
			add("cargo", protocol.ScriptConfig{ID: "run", Name: "cargo run", Command: "cargo run"})
		}
		add("cargo", protocol.ScriptConfig{ID: "test", Name: "cargo test", Command: "cargo test"})
	}
	if has("go.mod") {
		add("go", protocol.ScriptConfig{ID: "test", Name: "go test", Command: "go test ./..."})
		add("go", protocol.ScriptConfig{ID: "vet", Name: "go vet", Command: "go vet ./..."})
	}
	return out
}

// readDeclaring reads a file of the project, nil when it is none that declares commands.
func readDeclaring(dir, name string) []byte {
	if info, err := realpath.StatInRepository(dir, name); err != nil || !info.Mode().IsRegular() || info.Size() > maxDeclaringFile {
		return nil
	}
	b, _ := realpath.ReadInRepository(dir, name)
	return b
}

var (
	scriptsJSONUnmarshalOpts = jsonv2.JoinOptions(
		jsonv1.DefaultOptionsV1(),
		jsonv1.ReportErrorsWithLegacySemantics(false),
	)
	makeLineContReplacer = strings.NewReplacer("\\\r\n", " ", "\\\n", " ")
	makeContLF           = []byte("\\\n")
	makeContCRLF         = []byte("\\\r\n")
	aroundScriptPrefixes = []string{"pre", "post"}
	aroundScriptBases    = []string{"install", "pack", "publish", "version"}
)

// packageScripts are the scripts of a package.json that a person runs: not the ones the package manager runs around others or when it installs.
func packageScripts(manifest []byte) []string {
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if jsonv2.Unmarshal(manifest, &pkg, scriptsJSONUnmarshalOpts) != nil {
		return nil
	}
	around := func(name string) bool {
		for _, prefix := range aroundScriptPrefixes {
			if base, ok := strings.CutPrefix(name, prefix); ok && (pkg.Scripts[base] != "" || slices.Contains(aroundScriptBases, base)) {
				return true
			}
		}
		return slices.Contains(installScripts, name)
	}
	rank := func(name string) int {
		if i := slices.Index(usualScripts, name); i >= 0 {
			return i
		}
		return len(usualScripts)
	}
	names := make([]string, 0, len(pkg.Scripts))
	for name, command := range pkg.Scripts {
		if strings.TrimSpace(command) != "" && !around(name) {
			names = append(names, name)
		}
	}
	slices.SortFunc(names, func(a, b string) int {
		if d := rank(a) - rank(b); d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	return names[:min(len(names), maxDeclared)]
}

// shellWord writes name as one word of a command line, false for one that cannot stand there: an option, or text a person would not see as it is.
func shellWord(name, goos string) (string, bool) {
	if name == "" || strings.HasPrefix(name, "-") || strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return "", false
	}
	if goos == "windows" {
		// cmd has no quoting that holds for every character.
		return name, plainName(name)
	}
	word, err := syntax.Quote(name, syntax.LangPOSIX)
	return word, err == nil
}

// plainName reports whether name means nothing but itself to every shell and to make.
func plainName(name string) bool {
	return name != "" && !strings.HasPrefix(name, "-") && !strings.ContainsFunc(name, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-+:/@", r))
	})
}

// makeTargets are the targets of a makefile that stand for a command: those named in .PHONY, or without any the ones that do not look like a file. It reads names only, as asking make for them would run parts of the makefile.
func makeTargets(makefile []byte) []string {
	var targets []string
	// A makefile may name very many targets, so that looking for each in a list would take minutes.
	seen, phony := map[string]bool{}, map[string]bool{}
	text := string(makefile)
	if bytes.Contains(makefile, makeContLF) || bytes.Contains(makefile, makeContCRLF) {
		text = makeLineContReplacer.Replace(text)
	}
	inText := false
	for line := range strings.Lines(text) {
		if word, _, _ := strings.Cut(strings.TrimSpace(line), " "); word == "define" || word == "endef" {
			inText = word == "define"
		}
		if inText || strings.HasPrefix(line, "\t") {
			continue // text of a variable, or a command of a rule
		}
		line, _, _ = strings.Cut(line, "#")
		left, right, ok := strings.Cut(line, ":")
		// An assignment (a := b, a ::= b, a = b:c), or one for a target (a: b = c).
		if !ok || strings.Contains(left, "=") || strings.HasPrefix(strings.TrimLeft(right, ":"), "=") {
			continue
		}
		right, _, _ = strings.Cut(right, ";")
		if strings.TrimSpace(left) == ".PHONY" {
			for name := range strings.FieldsSeq(right) {
				phony[name] = true
			}
			continue
		}
		if strings.Contains(right, "=") {
			continue
		}
		for name := range strings.FieldsSeq(left) {
			if plainName(name) && !strings.HasPrefix(name, ".") && !seen[name] {
				seen[name] = true
				targets = append(targets, name)
			}
		}
	}
	command := func(name string) bool { return phony[name] }
	if !slices.ContainsFunc(targets, command) {
		command = func(name string) bool { return !strings.ContainsAny(name, "./") }
	}
	targets = slices.DeleteFunc(targets, func(name string) bool { return !command(name) })
	return targets[:min(len(targets), maxDeclared)]
}
