package providers

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestClaudeSubagents(t *testing.T) {
	root := t.TempDir()
	config, repo, pluginDir := filepath.Join(root, "config"), filepath.Join(root, "repo"), filepath.Join(root, "plugin")
	cwd := filepath.Join(repo, "app")
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	agent := func(name, description string) string {
		return "---\nname: " + name + "\ndescription: " + description + "\n---\nYou help.\n"
	}
	write(filepath.Join(repo, ".git", "HEAD"), "ref: refs/heads/main\n")
	write(filepath.Join(root, ".claude", "agents", "outside.md"), agent("outside", "Above the repository"))
	write(filepath.Join(repo, ".claude", "agents", "review", "security.md"), agent("security", `"Use this when: a change touches login.\n\n<example>Long</example>"`))
	write(filepath.Join(repo, ".claude", "agents", "tester.md"), agent("tester", "Of the repository"))
	write(filepath.Join(cwd, ".claude", "agents", "tester.md"), agent("tester", "Of the app: the closest"))
	write(filepath.Join(cwd, ".claude", "agents", "spaced.md"), agent("two words", "No message can call it"))
	write(filepath.Join(cwd, ".claude", "agents", "nameless.md"), "---\ndescription: No name\n---\n")
	write(filepath.Join(cwd, ".claude", "agents", "notes.md"), "Just notes\n")
	write(filepath.Join(config, "agents", "own.md"), agent("own", "Of the user"))
	write(filepath.Join(config, "agents", "plan.md"), agent("Plan", "The user's plan"))
	write(filepath.Join(pluginDir, "agents", "lint.md"), "---\ndescription: Lints\n---\n")
	write(filepath.Join(pluginDir, "agents", "team", "file.md"), agent("lead", "Leads"))
	registry := fmt.Sprintf(`{"version":2,"plugins":{"tools@shop":[{"scope":"project","projectPath":"/elsewhere","installPath":"/nowhere"},{"scope":"project","projectPath":%q,"installPath":%q}],"off@shop":[{"installPath":%[2]q}],"unset@shop":[{"installPath":%[2]q}]}}`, cwd, pluginDir)
	write(filepath.Join(config, "plugins", "installed_plugins.json"), registry)
	write(filepath.Join(config, "settings.json"), `{"enabledPlugins":{"off@shop":true}}`)
	write(filepath.Join(cwd, ".claude", "settings.json"), `{"enabledPlugins":{"tools@shop":true,"off@shop":false}}`)

	launch := LaunchOverride{Env: map[string]string{"CLAUDE_CONFIG_DIR": config}}
	list := func(cwd string) []protocol.SubagentDefinition {
		t.Helper()
		got, err := NewClaudeProvider(protocol.ProviderUserConf{}).ListSubagentDefinitions(context.Background(), cwd, launch)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	want := []protocol.SubagentDefinition{
		{Name: "tester", Description: "Of the app: the closest", Source: "project", Mention: "@agent-tester"},
		{Name: "security", Description: "Use this when: a change touches login.", Source: "project", Mention: "@agent-security"},
		{Name: "Plan", Description: "The user's plan", Source: "user", Mention: "@agent-Plan"},
		{Name: "own", Description: "Of the user", Source: "user", Mention: "@agent-own"},
		{Name: "tools:lint", Description: "Lints", Source: "plugin", Mention: "@agent-tools:lint"},
		{Name: "tools:team:lead", Description: "Leads", Source: "plugin", Mention: "@agent-tools:team:lead"},
	}
	for _, a := range claudeOwnSubagents[:2] {
		a.Source, a.Mention = "builtin", "@agent-"+a.Name
		want = append(want, a)
	}
	if got := list(cwd); !slices.Equal(got, want) {
		t.Errorf("in the app:\n got %+v\nwant %+v", got, want)
	}
	// Without a directory only what the user has counts, and there the plugin that the project turned off is on.
	var names []string
	for _, a := range list("") {
		names = append(names, a.Name)
	}
	if want := []string{"Plan", "own", "off:lint", "off:team:lead", "Explore", "general-purpose"}; !slices.Equal(names, want) {
		t.Errorf("without a directory: got %q, want %q", names, want)
	}
}

// A project's links to definitions count within its repository only. The user's own may lead anywhere.
func TestClaudeSubagentsThroughLinks(t *testing.T) {
	root := t.TempDir()
	config, repo, outside := filepath.Join(root, "config"), filepath.Join(root, "repo"), filepath.Join(root, "outside")
	for _, dir := range []string{filepath.Join(repo, ".git"), filepath.Join(repo, "app", ".claude", "agents"), filepath.Join(repo, "shared"), filepath.Join(repo, ".claude"), config, outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for path, name := range map[string]string{filepath.Join(repo, "shared", "a.md"): "shared", filepath.Join(outside, "a.md"): "outside"} {
		if err := os.WriteFile(path, []byte("---\nname: "+name+"\ndescription: Helps\n---\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, at string) {
		t.Helper()
		if err := os.Symlink(target, at); err != nil {
			t.Skip("no symlinks here:", err)
		}
	}
	link(filepath.Join(repo, "shared", "a.md"), filepath.Join(repo, "app", ".claude", "agents", "in.md"))
	link(filepath.Join(outside, "a.md"), filepath.Join(repo, "app", ".claude", "agents", "out.md"))
	link(outside, filepath.Join(repo, ".claude", "agents"))
	list := func() []string {
		t.Helper()
		got, err := NewClaudeProvider(protocol.ProviderUserConf{}).ListSubagentDefinitions(context.Background(), filepath.Join(repo, "app"), LaunchOverride{Env: map[string]string{"CLAUDE_CONFIG_DIR": config}})
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, a := range got[:len(got)-len(claudeOwnSubagents)] {
			names = append(names, a.Source+" "+a.Name)
		}
		return names
	}
	if got := list(); !slices.Equal(got, []string{"project shared"}) {
		t.Errorf("the project's = %q", got)
	}
	link(outside, filepath.Join(config, "agents"))
	if got := list(); !slices.Equal(got, []string{"project shared", "user outside"}) {
		t.Errorf("with the user's = %q", got)
	}
}

// Claude Code loads an agent whose file is not UTF-8, so a message can call it.
func TestClaudeSubagentInAnOldEncoding(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "checker.md"), []byte("---\nname: checker\ndescription: Pr\xfcft\n---\nYou help.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, want := scanClaudeSubagents(dir, "", os.ReadFile), []protocol.SubagentDefinition{{Name: "checker", Description: "Pr\ufffdft"}}; !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// A header that does not parse is named in the log, once until it changes.
func TestClaudeSubagentWithABrokenHeader(t *testing.T) {
	config := t.TempDir()
	file := filepath.Join(config, "agents", "broken.md")
	write := func(header string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("---\n"+header+"\n---\nYou help.\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var log bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })
	list := func() (listed bool) {
		t.Helper()
		got, err := NewClaudeProvider(protocol.ProviderUserConf{}).ListSubagentDefinitions(context.Background(), "", LaunchOverride{Env: map[string]string{"CLAUDE_CONFIG_DIR": config}})
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(got, func(a protocol.SubagentDefinition) bool { return a.Name == "broken" })
	}
	const broken = "name: broken\n\tdescription: [no end"
	write(broken)
	for range 3 {
		if list() {
			t.Fatal("a definition that does not parse is listed")
		}
	}
	if n := strings.Count(log.String(), "broken.md"); n != 1 {
		t.Errorf("the file is named %d times: %s", n, &log)
	}
	write("name: broken\ndescription: Repaired")
	if !list() {
		t.Error("the repaired definition is not listed")
	}
	write(broken)
	list()
	if n := strings.Count(log.String(), "broken.md"); n != 2 {
		t.Errorf("the file is named %d times after it broke again: %s", n, &log)
	}
}
