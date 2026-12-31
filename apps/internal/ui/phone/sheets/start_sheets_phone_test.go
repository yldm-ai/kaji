//go:build !js

package sheets

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/changelog"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/palette"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startPhone mounts the sheets that start work on a phone that shows a fresh computer, and returns a client of that computer.
func startPhone(t *testing.T, size core.Size, scale float32) (*nsgotest.App, *state.AppState, *client.Client) {
	t.Helper()
	t.Setenv("KAJI_METADATA_GENERATION", "manual")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientID: "start-sheets-test"}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(palette.PhoneTheme(""))
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		navigation.Mount(st)
		return core.View{Style: phone.Fill, Children: []core.Node{
			dialogs(core.IdiomPhone)(cx, st),
		}}
	}, nsgotest.Size(size.Width, size.Height), nsgotest.Idiom(core.IdiomPhone), nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en", FontScale: scale}))
	app.WaitUntil(10*time.Second, func() bool {
		return st.ConnStatus.GetUntracked() == "connected" && len(st.Providers.GetUntracked()) > 0
	})
	return app, st, cl
}

// TestNewWorkspaceSheetCreates names a folder by the suggestion under the field, picks what opens in the workspace and creates it.
func TestNewWorkspaceSheetCreates(t *testing.T) {
	app, st, cl := startPhone(t, core.Size{Width: 390, Height: 844}, 1)
	parent := t.TempDir()
	folder := filepath.Join(parent, "billing")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	app.Post(func() { st.NewWorkspaceOpen.Set(true) })
	app.WaitFor("id:new-workspace-dialog", 3*time.Second)
	if app.Enabled("id:new-ws-submit") {
		t.Error("a workspace without a folder can be created")
	}
	app.Type("id:new-ws-path", filepath.Join(parent, "bil"))
	app.WaitFor("id:new-ws-path-hit-billing", 5*time.Second)
	// A button is read by its label alone, and folders of one name differ in their paths.
	if label := app.Find("id:new-ws-path-hit-billing").Props.Label; !strings.HasPrefix(label, "billing, ") || !strings.HasSuffix(label, string(filepath.Separator)+"billing") {
		t.Errorf("the folder is read as %q", label)
	}
	app.Press("id:new-ws-path-hit-billing")
	app.WaitForGone("id:new-ws-path-suggestions", 3*time.Second)
	app.Type("id:new-ws-title", "Invoices")

	app.Press("id:new-ws-launch")
	app.WaitFor("id:new-ws-launch-sheet", 3*time.Second)
	app.Press("id:new-ws-launch-1")
	app.WaitForGone("id:new-ws-launch-1", 3*time.Second)
	app.WaitForGone("id:new-ws-prompt", 3*time.Second)
	app.Press("id:new-ws-launch")
	app.WaitFor("id:new-ws-launch-0", 3*time.Second)
	app.Press("id:new-ws-launch-0")
	app.WaitFor("id:new-ws-prompt", 3*time.Second)

	app.Press("id:new-ws-submit")
	app.WaitForGone("id:new-ws-submit", 10*time.Second)
	list, err := cl.ListWorkspaces(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(list, func(w protocol.Workspace) bool { return w.Title == "Invoices" && filepath.Base(w.Cwd) == "billing" }) {
		t.Fatalf("workspaces after the sheet: %+v", list)
	}
}

// TestAddProjectSheet makes a new folder of a project, which the folder tab then no longer needs.
func TestAddProjectSheet(t *testing.T) {
	app, st, _ := startPhone(t, core.Size{Width: 390, Height: 844}, 1)
	parent := t.TempDir()
	app.Post(func() { st.Shell.AddProjectOpen.Set(true) })
	app.WaitFor("id:add-project-suggestions", 3*time.Second)
	if app.Exists("id:add-project-submit") {
		t.Error("the sheet offers to add a folder before one is named")
	}
	app.Type("id:add-project-path", parent)
	app.WaitFor("id:add-project-submit", 3*time.Second)

	app.Press("id:add-project-tab-new-folder")
	app.Type("id:add-project-name", "ledger")
	app.Type("id:add-project-parent", parent)
	app.Press("id:add-project-submit")
	app.WaitForGone("id:add-project-submit", 10*time.Second)
	if _, err := os.Stat(filepath.Join(parent, "ledger")); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(5*time.Second, func() bool {
		return slices.ContainsFunc(st.Projects.GetUntracked(), func(p protocol.Project) bool { return filepath.Base(p.Path) == "ledger" })
	})
}

// TestBotSheets takes a template by its row, then puts the bot it made into a group.
func TestBotSheets(t *testing.T) {
	app, st, _ := startPhone(t, core.Size{Width: 390, Height: 844}, 1)
	app.Post(func() { st.Bots.OpenNewBot("templates") })
	app.WaitFor("id:bot-template-use-pr-review", 5*time.Second)
	app.Press("id:bot-template-cat-ops")
	app.WaitForGone("id:bot-template-use-pr-review", 3*time.Second)
	app.Press("id:bot-template-cat-all")
	app.WaitFor("id:bot-template-use-pr-review", 3*time.Second)
	app.Press("id:bot-template-use-pr-review")
	app.WaitForGone("id:new-bot-tabs", 5*time.Second)
	// The host has its primary bot beside the one made here.
	var bot protocol.Bot
	app.WaitUntil(5*time.Second, func() bool {
		bots := st.Bots.Bots.GetUntracked()
		i := slices.IndexFunc(bots, func(b protocol.Bot) bool { return !b.IsPrimary })
		if i >= 0 {
			bot = bots[i]
		}
		return i >= 0
	})

	app.Post(func() { st.Bots.NewBotGroupOpen.Set(true) })
	app.WaitFor("id:bot-group-member-"+bot.Handle, 3*time.Second)
	if app.Exists("id:new-bot-group-lead") {
		t.Error("a group without members asks for its lead")
	}
	app.Type("id:new-bot-group-name", "Release crew")
	app.Press("id:bot-group-member-" + bot.Handle)
	app.WaitFor("id:new-bot-group-lead", 3*time.Second)
	app.Press("id:new-bot-group-submit")
	app.WaitUntil(5*time.Second, func() bool {
		groups := st.Bots.Groups.GetUntracked()
		return len(groups) == 1 && groups[0].Name == "Release crew" && slices.Equal(groups[0].MemberBotIDs, []string{bot.ID})
	})
}

// TestPromptSheets writes a saved prompt with a choice, fills it in and removes it again.
func TestPromptSheets(t *testing.T) {
	app, st, _ := startPhone(t, core.Size{Width: 390, Height: 844}, 1)
	app.Post(func() {
		st.Prompts.OpenEditor(protocol.SavedPrompt{})
	})
	app.WaitFor("id:prompt-editor-name", 3*time.Second)
	app.Type("id:prompt-editor-name", "triage")
	app.Type("id:prompt-editor-body", "Triage the {{area}} issues")
	app.Press("id:prompt-editor-add-field")
	app.WaitFor("id:prompt-editor-field-name", 3*time.Second)
	app.Clear("id:prompt-editor-field-name")
	app.Type("id:prompt-editor-field-name", "area")
	app.Press("id:prompt-editor-field-type")
	app.WaitFor("id:prompt-editor-field-type-sheet >> text:Choice", 3*time.Second)
	app.Press("id:prompt-editor-field-type-sheet >> text:Choice")
	app.WaitFor("id:prompt-editor-field-options", 3*time.Second)
	app.Type("id:prompt-editor-field-options", "login, billing")
	app.Back()
	app.WaitForGone("id:prompt-editor-field-name", 3*time.Second)
	app.WaitFor("id:prompt-editor-field-0 >> text:Choice", 3*time.Second)
	app.Press("id:prompt-editor-field-0")
	app.WaitFor("id:prompt-editor-field-options", 3*time.Second)
	if got := app.Find("id:prompt-editor-field-options").Text; got != "login, billing" {
		t.Errorf("choices when the field is opened again %q", got)
	}
	app.Back()
	app.WaitForGone("id:prompt-editor-field-name", 3*time.Second)
	app.Press("id:prompt-editor-save")
	app.WaitForGone("id:prompt-editor-save", 5*time.Second)
	var saved protocol.SavedPrompt
	app.WaitUntil(5*time.Second, func() bool {
		var ok bool
		saved, ok = st.Prompts.Find("triage")
		return ok
	})
	if len(saved.Fields) != 1 || saved.Fields[0].Name != "area" || !slices.Equal(saved.Fields[0].Options, []string{"login", "billing"}) {
		t.Fatalf("saved fields %+v", saved.Fields)
	}

	app.Post(func() { st.Prompts.Start("triage", state.PromptInsert, nil) })
	app.WaitFor("id:prompt-form-field-area", 3*time.Second)
	app.Press("id:prompt-form-field-area")
	app.WaitFor("id:prompt-form-field-area-sheet >> text:billing", 3*time.Second)
	app.Press("id:prompt-form-field-area-sheet >> text:billing")
	app.WaitFor("id:prompt-form-field-area >> text:billing", 3*time.Second)
	app.Press("id:prompt-form-submit")
	app.WaitForGone("id:prompt-form-submit", 3*time.Second)

	app.Post(func() { st.Prompts.PendingDelete.Set(&saved) })
	app.WaitFor("id:prompt-delete-confirm", 3*time.Second)
	app.Press("id:prompt-delete-confirm")
	app.WaitUntil(5*time.Second, func() bool { _, ok := st.Prompts.Find("triage"); return !ok })
}

// TestPromptFileSheet fills in a day and takes a photo and a file along with a prompt.
func TestPromptFileSheet(t *testing.T) {
	app, st, cl := startPhone(t, core.Size{Width: 390, Height: 844}, 1)
	ctx := t.Context()
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "intake"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.UpsertPrompt(ctx, protocol.SavedPrompt{Name: "triage", Title: "Triage a report", Description: "Finds what the pictures show", Body: "Since {{since}}: {{shots}} {{logfile}}", Fields: []protocol.PromptField{
		{Name: "since", Label: "Since", Type: protocol.PromptFieldDate}, {Name: "shots", Label: "Screenshots", Type: protocol.PromptFieldImage, Required: true}, {Name: "logfile", Label: "Log", Type: protocol.PromptFieldFile},
	}}); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(5*time.Second, func() bool { _, ok := st.Prompts.Find("triage"); return ok && len(st.Workspaces.GetUntracked()) == 1 })
	app.Post(func() { st.SelectedWorkspaceID.Set(res.Workspace.ID) })
	app.Post(func() { st.Prompts.Start("triage", state.PromptInsert, nil) })
	app.WaitFor("id:prompt-form-field-since", 3*time.Second)
	day := time.Date(time.Now().Year(), 6, 15, 12, 0, 0, 0, time.Local)
	app.Clock.SetWallTime(day)
	app.Press("id:prompt-form-field-since")
	app.WaitFor("id:prompt-form-field-since-calendar", 3*time.Second)
	app.Press("id:prompt-form-field-since-calendar >> text:15")
	app.WaitFor("id:prompt-form-field-since >> text:"+day.Format(time.DateOnly), 3*time.Second)

	var dot bytes.Buffer
	if err := png.Encode(&dot, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	if app.Enabled("id:prompt-form-submit") {
		t.Error("a prompt goes without the picture it needs")
	}
	app.PickImages = func(nsgotest.ImagePick) []core.PickedFile {
		return []core.PickedFile{{Name: "step 1.png", MIME: "image/png", Data: dot.Bytes()}, {Name: "step 2.png", MIME: "image/png", Data: dot.Bytes()}}
	}
	app.Press("id:prompt-form-field-shots")
	app.WaitFor("text:step 2.png", 5*time.Second)
	log := filepath.Join(t.TempDir(), "server.log")
	if err := os.WriteFile(log, []byte("started"), 0o600); err != nil {
		t.Fatal(err)
	}
	app.PickFiles = func(nsgotest.FilePick) []core.File { return []core.File{{Name: "server.log", Path: log}} }
	app.Press("id:prompt-form-field-logfile")
	app.WaitFor("text:server.log", 5*time.Second)
	app.Settle()
	app.Screenshot("prompt-files/phone")
	app.Press("id:prompt-form-field-shots-remove >> nth=0")
	app.WaitForGone("text:step 1.png", 3*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return app.Enabled("id:prompt-form-submit") })
	app.Press("id:prompt-form-submit")
	app.WaitForGone("id:prompt-form-submit", 3*time.Second)
	key := st.Chat.ActiveDraftKey()
	app.WaitUntil(5*time.Second, func() bool {
		e := st.Chat.Draft(key)
		return strings.HasPrefix(e.Text, "Since "+day.Format(time.DateOnly)+": ") && len(e.Attachments) == 2 && e.Attachments[0].Name == "step 2.png" && e.Attachments[0].Data != "" && e.Attachments[1].Name == "server.log"
	})
}

// TestShareSheetSends sends what another app shared to a new session. A swipe leaves the sheet open, so that the share is not lost.
func TestShareSheetSends(t *testing.T) {
	app, st, cl := startPhone(t, core.Size{Width: 390, Height: 844}, 1)
	if _, err := cl.CreateWorkspace(context.Background(), protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "intake"}); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(5*time.Second, func() bool { return len(st.Workspaces.GetUntracked()) == 1 })
	app.Post(func() { st.Shares.Receive([]core.SharedItem{{Text: "The login page crashes"}}) })
	app.WaitFor("id:share-target-dialog", 3*time.Second)
	app.WaitFor("id:share-workspace >> text:intake", 3*time.Second)
	if got := app.Find("id:share-text").Text; got != "The login page crashes" {
		t.Errorf("shared text %q", got)
	}
	app.Back()
	app.Settle()
	if !app.Exists("id:share-send") {
		t.Fatal("going back dropped the share")
	}
	app.Press("id:share-send")
	app.WaitForGone("id:share-send", 5*time.Second)
	app.WaitUntil(10*time.Second, func() bool { return len(st.Sessions.GetUntracked()) == 1 })
}

// TestShareSheetKeepsItsButtonsInSight shares a long text and files on small phones: what is shared scrolls, and Send and Discard stay where a thumb finds them.
func TestShareSheetKeepsItsButtonsInSight(t *testing.T) {
	for _, size := range []core.Size{{Width: 320, Height: 568}, {Width: 375, Height: 667}} {
		t.Run(fmt.Sprintf("%.0fx%.0f", size.Width, size.Height), func(t *testing.T) {
			app, st, cl := startPhone(t, size, 1)
			ws, err := cl.CreateWorkspace(context.Background(), protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "intake"})
			if err != nil {
				t.Fatal(err)
			}
			app.WaitUntil(5*time.Second, func() bool { return len(st.Workspaces.GetUntracked()) == 1 })
			items := []core.SharedItem{{Text: strings.Repeat("The login page crashes after the update.\n", 12)}}
			for i := range 3 {
				path := filepath.Join(t.TempDir(), fmt.Sprintf("crash-%d.log", i))
				if err := os.WriteFile(path, []byte("log"), 0o600); err != nil {
					t.Fatal(err)
				}
				items = append(items, core.SharedItem{Path: path, Name: filepath.Base(path), MIME: "text/plain"})
			}
			app.Post(func() {
				var sessions []protocol.SessionSnapshot
				for i := range 6 {
					sessions = append(sessions, protocol.SessionSnapshot{ID: fmt.Sprintf("s%d", i), WorkspaceID: ws.Workspace.ID, Provider: "demo", Title: fmt.Sprintf("Session %d", i)})
				}
				st.Sessions.Set(sessions)
				st.Shares.Receive(items)
			})
			app.WaitFor("id:share-target-dialog >> text:crash-2.log", 5*time.Second)
			for _, target := range []string{"existing", "new"} {
				app.Press("id:share-target-" + target)
				app.Settle()
				app.Screenshot(fmt.Sprintf("share-sheet/%.0fx%.0f-%s", size.Width, size.Height, target))
				for _, id := range []string{"share-send", "share-discard"} {
					if f := app.Find("id:" + id).WindowFrame(); f.Origin.Y+f.Size.Height > size.Height {
						t.Errorf("%s: %s ends at %.0f, below the screen of %.0f", target, id, f.Origin.Y+f.Size.Height, size.Height)
					}
				}
			}
		})
	}
}

// TestStartSheetsFitNarrowPhone opens each sheet on the narrowest phone in large text, where every control keeps a finger's height and none leaves the screen.
func TestStartSheetsFitNarrowPhone(t *testing.T) {
	app, st, cl := startPhone(t, core.Size{Width: 320, Height: 640}, 1.3)
	if _, err := cl.CreateWorkspace(context.Background(), protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "A workspace with a long title that does not fit"}); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(5*time.Second, func() bool { return len(st.Workspaces.GetUntracked()) == 1 })
	sh := st.Shell
	prompt := protocol.SavedPrompt{Name: "triage", Body: "{{area}} {{deep}} {{note}}", Description: "Sorts the open issues", Fields: []protocol.PromptField{
		{Name: "area", Type: protocol.PromptFieldSelect, Options: []string{"login", "billing"}, Required: true}, {Name: "deep", Type: protocol.PromptFieldBool}, {Name: "note", Type: protocol.PromptFieldMultiline},
		{Name: "since", Type: protocol.PromptFieldDate}, {Name: "shots", Label: "Screenshots of every step before and after", Type: protocol.PromptFieldImage}, {Name: "logfile", Type: protocol.PromptFieldFile},
	}}
	for _, c := range []struct {
		id, last string
		open     func()
	}{
		{"new-workspace-dialog", "new-ws-submit", func() { st.NewWorkspaceOpen.Set(true) }},
		{"add-project-dialog", "add-project-submit", func() { sh.AddProjectTab.Set(state.AddProjectClone); sh.AddProjectOpen.Set(true) }},
		{"new-bot-dialog", "new-bot-create-submit", func() { st.Bots.OpenNewBot("scratch") }},
		{"new-bot-group-dialog", "new-bot-group-submit", func() { st.Bots.NewBotGroupOpen.Set(true) }},
		{"arena-launcher-dialog", "arena-launch-submit", func() { st.ArenaLauncherOpen.Set(true) }},
		{"rewind-modal-dialog", "rewind-confirm-btn", func() { st.RewindTargetRow.Set(&protocol.TimelineRow{}) }},
		{"replace-draft-dialog", "replace-draft-confirm", func() { st.Chat.PendingReplacement.Set(&state.DraftReplacement{Key: "home"}) }},
		{"prompt-form-dialog", "prompt-form-submit", func() { st.Prompts.Form.Set(&state.PromptForm{Prompt: prompt}) }},
		{"prompt-editor-dialog", "prompt-editor-save", func() { st.Prompts.OpenEditor(prompt) }},
		{"prompt-import-dialog", "prompt-import-confirm", func() {
			st.Prompts.Replacing.Set(&state.PromptImport{Conflicts: []string{"triage", "release-notes"}})
		}},
		{"changelog-dialog", "changelog-release-" + changelog.Latest() + " >> id:changelog-group-0", func() { sh.ChangelogOpen.Set(true) }},
		{"pair-device-dialog", "pair-device-copy", func() { st.PairDialogOpen.Set(true) }},
	} {
		app.Post(c.open)
		app.WaitFor("id:"+c.id+" >> id:"+c.last, 5*time.Second)
		app.Settle()
		for _, b := range app.Query("id:" + c.id + " >> role:button") {
			if f := b.WindowFrame(); f.Size.Height < 43.5 || f.Size.Width < 43.5 || f.Origin.X < -.5 || f.Origin.X+f.Size.Width > 320.5 {
				t.Errorf("%s: %q is at %+v", c.id, b.Props.TestID, f)
			}
		}
		app.Back()
		app.WaitForGone("id:"+c.last, 3*time.Second)
	}
}

// TestOnboardingTourOnPhone walks the tour Settings replays to its end, and finds none of the wizard's desktop controls in it.
func TestOnboardingTourOnPhone(t *testing.T) {
	app, st, _ := startPhone(t, core.Size{Width: 390, Height: 844}, 1)
	app.Post(func() {
		st.Shell.OnboardingStep.Set(state.OnboardingAppearance)
		st.Shell.OnboardingOpen.Set(true)
	})
	app.WaitFor("id:theme-picker", 3*time.Second)
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-provider-demo", 3*time.Second)
	app.Press("id:onboarding-provider-demo")
	app.WaitUntil(5*time.Second, func() bool { return st.Home.Config.GetUntracked().Provider == "demo" })
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-add-project", 3*time.Second)
	app.Press("id:onboarding-back")
	app.WaitFor("id:onboarding-providers", 3*time.Second)
	app.Press("id:onboarding-next")
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-summary-agent >> text:Kaji Demo Agent", 3*time.Second)
	app.Press("id:onboarding-pair")
	app.WaitFor("id:pair-device-dialog", 3*time.Second)
	app.Back()
	app.WaitForGone("id:pair-device-copy", 3*time.Second)
	app.Press("id:onboarding-next")
	app.WaitForGone("id:onboarding-next", 3*time.Second)
	if !st.Shell.OnboardingCompleted.GetUntracked() {
		t.Error("the tour did not end")
	}
}

// TestPromptHistoryOnPhone fills a prompt in as it was before, and removes that from its history.
func TestPromptHistoryOnPhone(t *testing.T) {
	app, st, cl := startPhone(t, core.Size{Width: 390, Height: 844}, 1)
	ctx := t.Context()
	prompt := protocol.SavedPrompt{Name: "greet", Title: "Greet", Body: "Greet {{who}}.", Fields: []protocol.PromptField{{Name: "who", Label: "Who"}}}
	if _, err := cl.UpsertPrompt(ctx, prompt); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.RenderPrompt(ctx, protocol.PromptRenderRequest{Name: "greet", Fields: map[string]string{"who": "Ada"}, Keep: true}); err != nil {
		t.Fatal(err)
	}
	app.Post(func() { st.Prompts.Form.Set(&state.PromptForm{Prompt: prompt}) })
	app.WaitFor("id:prompt-form-used", 5*time.Second)
	app.Press("id:prompt-form-used")
	app.WaitFor("id:prompt-form-uses >> text:Ada", 3*time.Second)
	app.Press("id:prompt-form-use")
	app.WaitForGone("id:prompt-form-use", 3*time.Second)
	if got := app.Find("id:prompt-form-field-who").Text; got != "Ada" {
		t.Fatalf("who = %q, want what it was before", got)
	}
	app.Press("id:prompt-form-used")
	app.WaitFor("id:prompt-form-use-forget", 3*time.Second)
	app.Press("id:prompt-form-use-forget")
	app.WaitForGone("id:prompt-form-used", 5*time.Second)
	if uses, err := cl.PromptUses(ctx, protocol.PromptUsesRequest{Name: "greet"}); err != nil || len(uses) != 0 {
		t.Fatalf("history = %+v, %v", uses, err)
	}
	app.Press("id:prompt-form-submit")
	app.WaitForGone("id:prompt-form-submit", 3*time.Second)
}

// TestNewBotGroupLeavesOutADeletedBot picks two bots, deletes one, and creates the group with the other.
func TestNewBotGroupLeavesOutADeletedBot(t *testing.T) {
	app, st, cl := startPhone(t, core.Size{Width: 390, Height: 844}, 1)
	// The lists the app reads when it connects come with the templates.
	app.WaitUntil(10*time.Second, func() bool { return len(st.Bots.Templates.GetUntracked()) > 0 })
	var ids []string
	for _, name := range []string{"Ada", "Ben"} {
		b, err := cl.CreateBot(t.Context(), protocol.BotCreateRequest{Handle: name, Name: name, Provider: "demo", Model: "kaji-fast"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, b.ID)
	}
	has := func(id string) bool {
		return slices.ContainsFunc(st.Bots.Bots.GetUntracked(), func(b protocol.Bot) bool { return b.ID == id })
	}
	app.WaitUntil(10*time.Second, func() bool { return has(ids[0]) && has(ids[1]) })
	app.Post(func() { st.Bots.NewBotGroupOpen.Set(true) })
	app.WaitFor("id:new-bot-group-name", 3*time.Second)
	app.Type("id:new-bot-group-name", "Reviewers")
	for _, b := range st.Bots.Bots.GetUntracked() {
		if slices.Contains(ids, b.ID) {
			app.Press("id:bot-group-member-" + b.Handle)
		}
	}
	if err := cl.DeleteBot(t.Context(), ids[1], false); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(10*time.Second, func() bool { return !has(ids[1]) })
	app.Settle()
	app.Press("id:new-bot-group-submit")
	app.WaitUntil(10*time.Second, func() bool { return !st.Bots.Busy.GetUntracked() })
	groups := st.Bots.Groups.GetUntracked()
	if i := slices.IndexFunc(groups, func(g protocol.BotGroup) bool { return g.Name == "Reviewers" }); i < 0 || !slices.Equal(groups[i].MemberBotIDs, ids[:1]) {
		t.Errorf("groups = %+v, want one with the bot that is left", groups)
	}
}
