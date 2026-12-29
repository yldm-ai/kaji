//go:build !js

package thread

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/companion/internal/phone"
	"github.com/yldm-ai/kaji/apps/companion/internal/phone/navigation"
	"github.com/yldm-ai/kaji/apps/companion/internal/phone/palette"
	reviewui "github.com/yldm-ai/kaji/apps/companion/internal/phone/review"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// phoneScene is a workspace with one session, mounted as the phone shows it and marked as connected.
type phoneScene struct {
	*nsgotest.App
	state *state.AppState
	conn  *string // the connection status the page is kept at
}

func startPhone(t *testing.T, env core.Environment, size core.Size, rows []protocol.TimelineItem, page func(*core.Scope, *state.AppState) core.Node) phoneScene {
	t.Helper()
	return startPhoneOn(t, "ws://127.0.0.1:1", env, size, rows, page)
}

// startPhoneOn is startPhone on the host at url.
func startPhoneOn(t *testing.T, url string, env core.Environment, size core.Size, rows []protocol.TimelineItem, page func(*core.Scope, *state.AppState) core.Node) phoneScene {
	t.Helper()
	conn := "connected"
	s := phoneScene{conn: &conn}
	env.OS, env.Idiom = core.OSIOS, core.IdiomPhone
	s.App = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(palette.PhoneTheme(""))
		app := state.NewAppState(cx, state.BootOptions{DaemonURL: url, SkipFirstRun: true})
		s.state = app
		cx.Effect(func() {
			if app.ConnStatus.Get() != conn {
				cx.Untrack(func() { app.ConnStatus.Set(conn) })
			}
		})
		navigation.Mount(app)
		workspace.RuleView.Provide(cx, reviewui.RuleSheet)
		workspace.SkillView.Provide(cx, reviewui.SkillSheet)
		app.Workspaces.Set([]protocol.Workspace{{ID: "w", Title: "Fix the login on phones", Cwd: "/work", CreatedAt: cx.WallTime()}})
		app.Sessions.Set([]protocol.SessionSnapshot{{ID: "a", WorkspaceID: "w", Cwd: "/work", Title: "Fix the login on phones", Provider: "claude", Status: protocol.SessionStatusIdle, CreatedAt: cx.WallTime(), UpdatedAt: cx.WallTime()}})
		start := cx.WallTime().Add(-5 * time.Minute)
		timeline := make([]protocol.TimelineRow, len(rows))
		for i, it := range rows {
			it.TurnID = "t"
			timeline[i] = protocol.TimelineRow{SessionID: "a", Sequence: int64(i + 1), Timestamp: start.Add(time.Duration(i) * 20 * time.Second), Item: it}
		}
		app.TimelineSignal("a").Set(timeline)
		return page(cx, app)
	}, nsgotest.Size(size.Width, size.Height), nsgotest.Environment(env), nsgotest.Idiom(core.IdiomPhone))
	s.state.OpenSession("a")
	s.Settle()
	return s
}

// loginTurn is a turn with a prompt, a dozen steps, a failed command and an answer.
func loginTurn() []protocol.TimelineItem {
	tool := func(name string, status protocol.ToolCallStatus, d protocol.ToolCallDetail) protocol.TimelineItem {
		return protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: name, CallID: name + d.FilePath + d.Command, ToolStatus: status, Detail: &d}
	}
	read := func(file string) protocol.TimelineItem {
		return tool("Read", protocol.ToolCallCompleted, protocol.ToolCallDetail{Type: protocol.ToolDetailRead, FilePath: file})
	}
	return []protocol.TimelineItem{
		{Type: protocol.TimelineUserMessage, Text: "Login on phones sometimes answers 401 and works on the next try. Find the cause, do not just retry."},
		read("session/refresh.go"), read("session/store.go"), read("session/client.go"),
		tool("Grep", protocol.ToolCallCompleted, protocol.ToolCallDetail{Type: protocol.ToolDetailSearch, Query: "refresh_token"}),
		tool("Bash", protocol.ToolCallFailed, protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test ./session -run TestConcurrent", Description: "Reproduce it", Output: "--- FAIL: TestConcurrentRefresh\n    got 401, want 200\n    token used after rotation"}),
		tool("Edit", protocol.ToolCallCompleted, protocol.ToolCallDetail{Type: protocol.ToolDetailEdit, FilePath: "session/refresh.go", OldString: "a\nb\n", NewString: "a\nc\nd\n"}),
		tool("Bash", protocol.ToolCallCompleted, protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test ./session/... -race -count=20", Output: "ok kaji/session 4.2s"}),
		{Type: protocol.TimelineAssistantMessage, ID: "m1", Text: "Found it: two requests refresh at once, and the later one holds a `refresh_token` that is no longer valid, so the server answers 401.\n\nNow only one refresh runs at a time and the others share its result."},
	}
}

func TestPhoneThreadTitleDoesNotRepeatTheProject(t *testing.T) {
	s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 414, Height: 896}, loginTurn(), PhoneView)
	s.Post(func() {
		s.state.Projects.Set([]protocol.Project{{ID: "p", Name: "Fix the login on phones"}})
		s.state.Workspaces.Set([]protocol.Workspace{{ID: "w", ProjectID: "p", Title: "Fix the login on phones", Cwd: "/work"}})
	})
	s.Settle()
	if n := len(s.Query("id:thread-contact >> text:Fix the login on phones")); n != 1 {
		t.Fatalf("title appears %d times", n)
	}
	s.Post(func() { s.state.Projects.Set([]protocol.Project{{ID: "p", Name: "Accounts"}}) })
	s.Settle()
	s.Find("id:thread-contact >> text:Accounts")
}

func TestPhoneReplyUpdatesInPlace(t *testing.T) {
	items := loginTurn()
	last := len(items) - 1
	items[last].Streaming = true
	items[last].Text = "> preface"
	s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 414, Height: 896}, items, PhoneView)
	s.WaitFor("id:assistant-message >> text:preface", time.Second)
	for _, part := range []string{"intermediate", "712"} {
		s.Post(func() {
			// Live events replace an existing row in the same backing slice.
			sig := s.state.TimelineSignal("a")
			rows := sig.GetUntracked()
			next := rows[last]
			next.Item.Text += "\n\n" + part
			next.Item.Streaming = part != "712"
			rows[last] = next
			sig.Set(rows)
		})
		s.Settle()
		s.WaitFor("id:assistant-message >> text:"+part, time.Second)
	}
}

// TestPhoneThreadFitsANarrowPhone lays the conversation out at 320 points in large text, where nothing may leave the screen and every control is a full target.
func TestPhoneThreadFitsANarrowPhone(t *testing.T) {
	for _, lang := range []string{"en", "ja", "zh-Hans"} {
		t.Run(lang, func(t *testing.T) {
			app := startPhone(t, core.Environment{Locale: lang, FontScale: 1.3}, core.Size{Width: 320, Height: 640}, loginTurn(), PhoneView)
			for _, id := range []string{"mobile-workspace-header", "user-message", "thread-steps", "assistant-message", "session-composer-input"} {
				if !app.Exists("id:" + id) {
					t.Errorf("%s is missing", id)
				}
			}
			if w := app.FindMounted("id:session-composer-input").WindowFrame().Size.Width; w < 120 {
				t.Errorf("the closed composer leaves %.0f points to write in", w)
			}
			for _, role := range []string{"button", "tab", "switch"} {
				for _, v := range app.Query("role:" + role) {
					f, slop := v.WindowFrame(), v.Props.HitSlop
					if w, h := f.Size.Width+slop.Left+slop.Right, f.Size.Height+slop.Top+slop.Bottom; w < 43.5 || h < 43.5 {
						t.Errorf("%s %q is %.0fx%.0f", v.Props.TestID, v.Props.Label, w, h)
					}
					if f.Origin.X < -1 || f.Origin.X+f.Size.Width > 321 {
						t.Errorf("%s %q leaves the screen: %+v", v.Props.TestID, v.Props.Label, f)
					}
				}
			}
		})
	}
}

// TestPhoneFoldedStepsSayHowManyFailed reads the line of a finished turn in which a command failed: the number is there whole on the narrowest screen, and a page without a list of the steps has it too.
func TestPhoneFoldedStepsSayHowManyFailed(t *testing.T) {
	for lang, want := range map[string]string{"en": "1 failed", "ja": "1件失敗", "zh-Hans": "1 个失败"} {
		for _, scale := range []float32{1, 1.3} {
			t.Run(fmt.Sprintf("%s/%v", lang, scale), func(t *testing.T) {
				var scope *core.Scope
				s := startPhone(t, core.Environment{Locale: lang, FontScale: scale}, core.Size{Width: 320, Height: 640}, loginTurn(), func(cx *core.Scope, app *state.AppState) core.Node {
					scope = cx
					return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{PhoneView(cx, app), WorkLine(cx, "work", app.TimelineSignal("a").Get)}}
				})
				for _, id := range []string{"thread-steps", "work"} {
					var got *nsgotest.View
					for _, v := range s.Query("id:" + id + " >> text:" + want) {
						if v.Kind == nsgotest.KindText {
							got = v
						}
					}
					if got == nil {
						t.Errorf("%s does not say %q", id, want)
						continue
					}
					need := scope.MeasureText(got.Text, core.Font{Size: phone.TypeMeta.FontSize * core.Points(scale), Weight: phone.TypeMeta.FontWeight}).Width
					if f := got.WindowFrame(); float32(f.Size.Width) < need-.5 || f.Origin.X+f.Size.Width > 320 {
						t.Errorf("%s cuts %q short: %+v, needs %.1f", id, got.Text, f, need)
					}
				}
			})
		}
	}

	rows := loginTurn()
	rows[5].ToolStatus = protocol.ToolCallCompleted
	s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 390, Height: 700}, rows, PhoneView)
	if len(s.Query("id:thread-steps >> text:failed")) > 0 || len(s.Query("id:thread-steps >> text:Changed 1 file, ran 2 commands")) == 0 {
		t.Errorf("without a failed step the line reads %+v", s.Query("id:thread-steps >> text:/./"))
	}
}

// TestPhoneComposerNeverCutsAWord writes to a session at work, when the composer's last line holds the most.
func TestPhoneComposerNeverCutsAWord(t *testing.T) {
	for _, lang := range []string{"en", "ja", "zh-Hans"} {
		for _, width := range []core.Points{320, 390} {
			for _, scale := range []float32{1, 1.3} {
				for _, model := range []string{"Opus", "Kaji Demo Agent", "Claude Opus 5.5 (1M context)"} {
					t.Run(fmt.Sprintf("%s/%v/%v/%s", lang, width, scale, model), func(t *testing.T) {
						var scope *core.Scope
						s := startPhone(t, core.Environment{Locale: lang, FontScale: scale}, core.Size{Width: width, Height: 700}, loginTurn(), func(cx *core.Scope, app *state.AppState) core.Node {
							scope = cx
							app.Providers.Set([]protocol.ProviderSnapshotEntry{{Provider: "claude", Label: "Claude", Enabled: true, Status: protocol.ProviderStatusReady, Models: []protocol.AgentModelDefinition{{ID: "m", Label: model, IsDefault: true, ThinkingOptions: []protocol.AgentSelectOption{{ID: "medium", Label: "Medium"}}}}}})
							return PhoneView(cx, app)
						})
						s.state.Sessions.Update(func(all []protocol.SessionSnapshot) []protocol.SessionSnapshot {
							a := all[0]
							a.Status = protocol.SessionStatusRunning
							return []protocol.SessionSnapshot{a}
						})
						s.state.ComposerModel.Set("m")
						s.state.ComposerThinking.Set("medium")
						s.state.ComposerDraft.Set("Wait five seconds")
						s.Settle()
						words := 0
						for _, id := range []string{"composer-config-face", "composer-send-how"} {
							for _, v := range s.Query("id:" + id + " >> text:/./") {
								if v.Kind != nsgotest.KindText {
									continue
								}
								words++
								want := scope.MeasureText(v.Text, core.Font{Size: toolType.FontSize * core.Points(scale), Weight: toolType.FontWeight}).Width
								if got := float32(v.WindowFrame().Size.Width); got < want-.5 {
									t.Errorf("%q has %.1f of the %.1f points it needs", v.Text, got, want)
								}
							}
						}
						if model == "Opus" && width == 390 && scale == 1 && words != 3 {
							t.Errorf("%d choices are in words, want the model, its effort and how it sends", words)
						}
						end := core.Points(0)
						for _, id := range []string{"composer-add", "composer-config", "composer-send-how", "composer-stop", "composer-send"} {
							f := s.Find("id:" + id).WindowFrame()
							if f.Size.Width < 43.5 || f.Size.Height < 43.5 || f.Origin.X < end-.5 || f.Origin.X+f.Size.Width > width {
								t.Errorf("%s is at %+v, after %v", id, f, end)
							}
							end = f.Origin.X + f.Size.Width
						}
					})
				}
			}
		}
	}
}

// TestPhoneCopyButtonIsClearOfTheCode checks that the code scrolls beside its copy button, not under it.
func TestPhoneCopyButtonIsClearOfTheCode(t *testing.T) {
	const line = "// Ready for follow-up edits, terminal checks and a review of all of it"
	for _, width := range []core.Points{320, 390} {
		s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: width, Height: 700}, []protocol.TimelineItem{
			{Type: protocol.TimelineUserMessage, Text: "Go on"},
			{Type: protocol.TimelineAssistantMessage, ID: "m1", Text: "```go\n" + line + "\n```"},
		}, PhoneView)
		copies := s.Find("id:assistant-message >> label:Copy").WindowFrame()
		code := s.Find("id:assistant-message >> text:/Ready for follow-up/")
		for code != nil && code.Kind != nsgotest.KindScroll {
			code = code.Parent
		}
		if code == nil {
			t.Fatal("the code does not scroll")
		}
		f := code.WindowFrame()
		if end := f.Origin.X + f.Size.Width; end > copies.Origin.X+.5 || f.Size.Width < width/2 {
			t.Errorf("at %v the code ends at %v and the button starts at %v", width, end, copies.Origin.X)
		}
		if copies.Size.Width < 43.5 || copies.Size.Height < 43.5 || copies.Origin.X+copies.Size.Width > width-15 {
			t.Errorf("at %v the button is at %+v", width, copies)
		}
	}
}

// TestPhoneThreadOpensChangesWithoutLines has a picture as the only change of the checkout, which adds and removes no lines.
func TestPhoneThreadOpensChangesWithoutLines(t *testing.T) {
	s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 390, Height: 844}, loginTurn(), PhoneView)
	show := func(st protocol.CheckoutStatus) {
		st.Cwd, st.IsGitRepo = "/work", true
		s.state.CheckoutStatus.Set(&st)
		s.Settle()
	}
	show(protocol.CheckoutStatus{})
	if s.Exists("id:thread-diff") {
		t.Fatal("a checkout without changes offers to show them")
	}
	show(protocol.CheckoutStatus{Dirty: true, ModifiedCount: 2, Additions: 3, Deletions: 1})
	if got := s.Find("id:thread-diff").Props.Label; got != "View changes, +3 −1" {
		t.Errorf("the button is called %q", got)
	}
	show(protocol.CheckoutStatus{Dirty: true, ModifiedCount: 1})
	if !s.Exists("id:thread-diff") {
		t.Fatal("no way to the changes of a picture")
	}
	if got := s.Find("id:thread-diff").Props.Label; got != "View changes" {
		t.Errorf("the button is called %q", got)
	}
	s.Press("id:thread-diff")
	s.Settle()
	if pane := s.state.ActivePane.GetUntracked(); pane != state.PaneDiff {
		t.Errorf("the button opened %q", pane)
	}
}

func TestPhoneComposerShowsOnlyDistinctFileDetails(t *testing.T) {
	s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 390, Height: 844}, loginTurn(), PhoneView)
	s.Post(func() {
		s.state.WorkspaceFiles.Set([]protocol.FileEntry{{Name: "books.csv", Path: "books.csv"}, {Name: "books.csv", Path: "archive/books.csv"}})
	})
	s.Settle()
	s.Type("id:session-composer-input", "@books")
	const list = "id:session-composer-suggestions >> "
	s.WaitFor(list+"text:archive/books.csv", 3*time.Second)
	if got := len(s.Query(list + `text:"books.csv"`)); got != 2 {
		t.Fatalf("two files should show two names, got %d", got)
	}
}

func TestPhoneComposerInsertsTriggersAfterClosingTheSheet(t *testing.T) {
	s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 390, Height: 844}, loginTurn(), PhoneView)
	s.Post(func() {
		s.state.Commands.Set([]protocol.SlashCommand{{Name: "/review"}})
		s.state.WorkspaceFiles.Set([]protocol.FileEntry{{Name: "books.csv", Path: "books.csv"}})
	})
	s.Settle()
	for _, choice := range []struct{ action, draft, suggestion string }{{"mention", "@", "books.csv"}, {"command", "/", "/review"}} {
		s.Press("id:composer-add")
		s.WaitFor("id:composer-add-"+choice.action, 3*time.Second)
		s.Press("id:composer-add-" + choice.action)
		s.WaitForGone("id:composer-add-sheet", 3*time.Second)
		s.WaitFor("id:session-composer-suggestions >> text:"+choice.suggestion+" >> nth=0", 3*time.Second)
		if got := s.state.ComposerDraft.GetUntracked(); got != choice.draft {
			t.Fatalf("%s inserted %q", choice.action, got)
		}
		s.Clear("id:session-composer-input")
	}
}

func TestPhoneComposerSettingsStayOutOfAttachments(t *testing.T) {
	s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 390, Height: 700}, loginTurn(), PhoneView)
	s.Post(func() {
		s.state.Providers.Set([]protocol.ProviderSnapshotEntry{{
			Provider: "claude", Label: "Claude", Enabled: true, Status: protocol.ProviderStatusReady,
			Modes:  []protocol.SessionMode{{ID: "plan", Label: "Plan"}},
			Models: []protocol.AgentModelDefinition{{ID: "m", IsDefault: true, ThinkingOptions: []protocol.AgentSelectOption{{ID: "high", Label: "High"}}}},
		}})
		s.state.StartNewSessionDraft()
		s.state.ComposerProvider.Set("claude")
		s.state.ComposerModel.Set("m")
		s.state.ComposerDraft.Set("Keep this draft")
	})
	s.Settle()
	s.Press("id:composer-add")
	s.WaitFor("id:composer-add-video", 3*time.Second)
	for _, id := range []string{"composer-mode-plan", "composer-effort-high"} {
		if len(s.Query("id:"+id)) > 0 {
			t.Errorf("%s repeated in attachments", id)
		}
	}
	s.Press("id:composer-add-mention")
	s.WaitForGone("id:composer-add-sheet", 3*time.Second)
	draft := s.state.ComposerDraft.GetUntracked()
	s.Press("id:composer-config")
	for _, id := range []string{"composer-provider", "composer-model", "composer-mode", "composer-thinking"} {
		s.WaitFor("id:"+id, 3*time.Second)
	}
	s.Press("id:composer-thinking")
	s.WaitFor("id:composer-thinking-high", 3*time.Second)
	s.Press("id:composer-thinking-high")
	s.Settle()
	if s.state.ComposerThinking.GetUntracked() != "high" || s.state.ComposerDraft.GetUntracked() != draft {
		t.Fatal("changing the thinking level should keep the draft")
	}
}

func TestPhoneComposerSettingsWithoutTextOrFocus(t *testing.T) {
	s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 390, Height: 700}, loginTurn(), PhoneView)
	s.Post(func() { s.state.Chat.ConfigOpen.Set(true) })
	s.WaitFor("id:composer-model", 3*time.Second)
	s.Press("id:composer-model")
	s.WaitFor("id:composer-model-browser", 3*time.Second)
	s.Post(func() { s.state.Chat.ConfigOpen.Set(false) })
	s.WaitForGone("id:composer-config", 3*time.Second)
}
