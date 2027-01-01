//go:build !js

package sessions

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// completionTriggerFiles are the workspace's top-level files; all but README.md match "ma". Beside them is the folder internal with a file.
var completionTriggerFiles = []string{"main.go", "main_test.go", "Makefile", "manifest.json", "mapper.go", "marshal.go", "manual.md", "format.go", "schema.sql", "README.md"}

// subagentProvider is the titleWriterProvider with a subagent to call.
type subagentProvider struct{ *titleWriterProvider }

func (subagentProvider) ListSubagentDefinitions(context.Context, string, providers.LaunchOverride) ([]protocol.SubagentDefinition, error) {
	return []protocol.SubagentDefinition{{Name: "scout", Description: "Looks ahead", Source: protocol.SubagentSourceProject, Mention: "@agent-scout"}}, nil
}

// startCompletionTriggersApp starts a daemon with a non-demo provider beside the demo one, saved prompts whose names crowd "ma", and two workspaces over a folder of "ma" files: Checkout with a demo agent and Billing with the other provider's session. It returns the app, its state and the two workspace IDs.
func startCompletionTriggersApp(t *testing.T) (*nsgotest.App, *state.AppState, string, string) {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{subagentProvider{&titleWriterProvider{titles: []string{"Billing"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// The oldest of the four is the one the empty conversation leaves out.
	for _, p := range []protocol.SavedPrompt{
		{Name: "map-dependencies", Title: "Map the dependencies", Body: "Map the dependencies of {{workspace}}."},
		{Name: "main-summary", Title: "Summarize main", Body: "Summarize what main does."},
		{Name: "make-release", Title: "Make a release", Body: "Prepare the release notes and tag."},
		{Name: "status-check", Title: "Status check", Body: "Report where the work in {{workspace}} stands."},
	} {
		if _, err := cl.UpsertPrompt(ctx, p); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "completion-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	for _, name := range completionTriggerFiles {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("package main\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	deep := filepath.Join(dir, "internal", "web")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deep, "handler.go"), []byte("package web\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	shop := filepath.Join(dir+"-more", "storefront")
	if err := os.MkdirAll(shop, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir + "-more") })
	if _, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Name: "storefront", Path: shop}); err != nil {
		t.Fatal(err)
	}
	workspace := func(title, provider, model string) string {
		t.Helper()
		res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: title, InitialSession: &protocol.SessionConfig{Provider: provider, Model: model, Mode: "default", Title: title + " session"}})
		if err != nil || res.Session == nil {
			t.Fatalf("create workspace %s: %v", title, err)
		}
		return res.Workspace.ID
	}
	checkout := workspace("Checkout", "demo", "kaji-fast")
	billing := workspace("Billing", "titlewriter", "small")

	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
		return fixture.RootOf(cx, st)
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	return app, st, checkout, billing
}

// CompletionTriggers covers the composer's completion lists, one family per trigger: "@" lists the workspace's files before sessions, so nothing crowds files out, "/" slash commands and saved prompts, and "$" skills; and the empty conversation's suggestions: the demo provider's example prompts, or the latest saved prompts for any other provider.
func CompletionTriggers(t *testing.T) {
	app, st, checkout, billing := startCompletionTriggersApp(t)
	app.WaitFor("id:ws-row-"+checkout, 10*time.Second)
	app.Press("id:ws-row-" + checkout)
	app.WaitFor("id:session-composer", 5*time.Second)

	// 1. The demo agent's empty conversation offers the example prompts.
	app.WaitFor("text:Test permission flow", 5*time.Second)

	// 2. "@" lists the workspace's files first, each kind up to its own cap, so the saved prompts and commands that also match never crowd them out.
	optionLabels := func() []string {
		var out []string
		for _, row := range app.Query("id:session-composer-suggestions >> role:option") {
			out = append(out, row.Props.Label)
		}
		return out
	}
	// The composer asks for rows once per query, so the workspace's file list has to be in before "@ma" is typed.
	var listed atomic.Int64
	app.WaitUntil(10*time.Second, func() bool {
		app.Post(func() { listed.Store(int64(len(st.WorkspaceFiles.GetUntracked()))) })
		return listed.Load() == int64(len(completionTriggerFiles)+1)
	})
	app.Type("id:session-composer", "@ma")
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:session-composer-suggestions >> text:main.go") })
	files := completionTriggerFiles[:9]
	got := optionLabels()
	if len(got) < len(files) {
		t.Fatalf("@ma lists %q, want the %d files first", got, len(files))
	}
	for i, label := range got[:len(files)] {
		if !slices.Contains(files, label) {
			t.Fatalf("@ma row %d is %q, want the files first", i, label)
		}
	}
	app.Settle()
	app.Screenshot("completion/after-at-files")
	app.Clear("id:session-composer")
	app.WaitForGone("id:session-composer-suggestions", 3*time.Second)
	// "@" lists neither saved prompts nor commands, which "/" lists.
	app.Type("id:session-composer", "@make")
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:session-composer-suggestions >> text:Makefile") })
	if got := optionLabels(); !slices.Equal(got, []string{"Makefile"}) {
		t.Fatalf("@make lists %q, want Makefile alone", got)
	}
	app.Clear("id:session-composer")
	app.WaitForGone("id:session-composer-suggestions", 3*time.Second)
	// A file in a folder of its own is found by its name, and choosing it puts its path into the message.
	app.Type("id:session-composer", "@handler")
	// What the host found for the letters so far shows with the next one.
	for _, letter := range []string{".", "g", "o"} {
		time.Sleep(300 * time.Millisecond)
		app.Type("id:session-composer", letter)
	}
	const deep = "id:session-composer-suggestions >> text:internal/web/handler.go"
	// On a busy computer the host answers after the last letter, which is then typed again.
	app.WaitUntil(15*time.Second, func() bool {
		if app.Exists(deep) {
			return true
		}
		app.Key("backspace")
		time.Sleep(300 * time.Millisecond)
		app.Type("id:session-composer", "o")
		app.Settle()
		return app.Exists(deep)
	})
	app.Settle()
	app.Screenshot("completion/after-at-deep-file")
	app.Key("enter")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:session-composer-input").Text == "@internal/web/handler.go " })
	app.Clear("id:session-composer")
	app.WaitForGone("id:session-composer-suggestions", 3*time.Second)
	app.Type("id:session-composer", "/ma")
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:session-composer-suggestions >> text:/make-release") })
	for _, label := range optionLabels() {
		if slices.Contains(completionTriggerFiles, label) {
			t.Fatalf("/ma lists the file %q, want commands and saved prompts only", label)
		}
	}
	for _, name := range []string{"/map-dependencies", "/main-summary"} {
		app.WaitFor("id:session-composer-suggestions >> text:"+name, 3*time.Second)
	}
	app.Settle()
	app.Screenshot("completion/after-slash")
	app.Clear("id:session-composer")
	app.WaitForGone("id:session-composer-suggestions", 3*time.Second)

	// "$" lists skills, inserting the request to use the chosen one.
	app.WaitUntil(10*time.Second, func() bool {
		app.Post(func() { listed.Store(int64(len(st.Skills.GetUntracked()))) })
		return listed.Load() > 0
	})
	app.Type("id:session-composer", "$diff")
	app.WaitFor("id:session-composer-suggestions >> text:$diff-review", 5*time.Second)
	if got := optionLabels(); !slices.Equal(got, []string{"$diff-review"}) {
		t.Fatalf("$diff lists %q, want $diff-review alone", got)
	}
	app.Settle()
	app.Screenshot("completion/after-skill")
	app.Clear("id:session-composer")
	app.WaitForGone("id:session-composer-suggestions", 3*time.Second)

	// 3. Another provider's empty conversation offers the latest three saved prompts, not the demo's examples.
	app.Press("id:ws-row-" + billing)
	app.WaitFor("id:empty-chat-prompt-status-check", 5*time.Second)
	for _, name := range []string{"make-release", "main-summary"} {
		app.WaitFor("id:empty-chat-prompt-"+name, 3*time.Second)
	}
	if app.Exists("text:Test permission flow") || app.Exists("id:empty-chat-prompt-map-dependencies") {
		t.Fatal("the non-demo agent offers the demo's examples or a fourth saved prompt")
	}
	app.Settle()
	app.Screenshot("empty-chat/after-non-demo")
	// "@" also lists this provider's subagents, which the demo has none of, and inserts what calls one. The files are read again for this conversation, and have to be in as well.
	var ready atomic.Bool
	app.WaitUntil(10*time.Second, func() bool {
		app.Post(func() {
			ready.Store(len(st.Subagents.GetUntracked()) == 1 && len(st.WorkspaceFiles.GetUntracked()) == len(completionTriggerFiles)+1)
		})
		return ready.Load()
	})
	app.Type("id:session-composer", "@sc")
	app.WaitFor("id:session-composer-suggestions >> text:@scout", 5*time.Second)
	if got := optionLabels(); !slices.Equal(got, []string{"schema.sql", "@scout"}) {
		t.Fatalf("@sc lists %q, want the file and then the subagent", got)
	}
	app.Settle()
	app.Screenshot("completion/after-subagent")
	app.Press("id:session-composer-suggestions >> text:@scout")
	app.WaitUntil(5*time.Second, func() bool {
		var draft atomic.Value
		app.Post(func() { draft.Store(st.ComposerDraft.GetUntracked()) })
		app.Settle()
		text, _ := draft.Load().(string)
		return text == "@agent-scout "
	})
	app.Clear("id:session-composer")
	// A chip runs its prompt in the session on screen.
	app.Press("id:empty-chat-prompt-make-release")
	app.WaitFor("text:Prepare the release notes and tag. >> nth=0", 5*time.Second)

	// 4. "@" also lists other projects and the messages of this conversation, which are attached instead of written.
	app.Type("id:session-composer", "@store")
	app.WaitFor("id:session-composer-suggestions >> text:@storefront", 5*time.Second)
	app.Settle()
	app.Screenshot("completion/after-project")
	app.Press("id:session-composer-suggestions >> text:@storefront")
	app.WaitForGone("id:session-composer-suggestions", 3*time.Second)
	app.Type("id:session-composer", "@release")
	app.WaitFor("id:session-composer-suggestions >> text:Prepare the release notes and tag.", 5*time.Second)
	app.Settle()
	app.Screenshot("completion/after-message")
	app.Press("id:session-composer-suggestions >> text:Prepare the release notes and tag.")
	app.WaitForGone("id:session-composer-suggestions", 3*time.Second)
	var names atomic.Value
	app.Post(func() {
		var out []string
		for _, a := range st.PendingAttachments.GetUntracked() {
			out = append(out, a.Name)
		}
		names.Store(out)
	})
	app.Settle()
	if got, _ := names.Load().([]string); !slices.Equal(got, []string{"@storefront", "“Prepare the release notes and tag.”"}) {
		t.Fatalf("attached %q", got)
	}
	app.Screenshot("completion/after-mentions")
}

// CompletionForgeTrigger covers "#" in the composer: it lists the forge's open issues and change requests by number or title, and choosing one attaches it to the prompt instead of inserting text.
func CompletionForgeTrigger(t *testing.T) {
	fixture.UseDemoGitLabForge(t)
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
		return fixture.RootOf(cx, st)
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("id:workspace-surface >> text:Analysis for", 5*time.Second)

	// The composer loads the items when it takes the focus. A list asks for rows once per query, so they have to be in before "#" is typed.
	app.Focus("id:session-composer-input")
	var loaded atomic.Int64
	app.WaitUntil(10*time.Second, func() bool {
		app.Post(func() { loaded.Store(int64(len(st.ForgeComposer.Items.GetUntracked()))) })
		return loaded.Load() == 3
	})
	app.Type("id:session-composer", "#9")
	app.WaitFor("id:session-composer-suggestions >> text:!9 Cool the engine with regenerative channels", 5*time.Second)
	app.Clear("id:session-composer")
	app.WaitForGone("id:session-composer-suggestions", 3*time.Second)
	app.Type("id:session-composer", "#over")
	row := "id:session-composer-suggestions >> text:#4 Engine overheats on ascent"
	app.WaitFor(row, 5*time.Second)
	app.Settle()
	app.Screenshot("completion/after-forge")
	app.Press(row)
	app.WaitFor("id:composer-forge-attachment-forge-issue-4", 3*time.Second)
	// "#over" left the draft with the pick, or its list would still be open.
	app.WaitForGone("id:session-composer-suggestions", 3*time.Second)
}
