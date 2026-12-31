//go:build !js

package sheets

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startCommit mounts the commit dialog in its form for idiom, on a host with three workspaces, each with changed files, of which notes.md in the workspace s looks like a secret. The host refuses every commit, knows the last one, which is pushed in b, writes a commit message once written has a value, and says in index which files are staged.
func startCommit(t *testing.T, idiom core.Idiom) (app *nsgotest.App, st *state.AppState, writing chan struct{}, written chan string, index func() []string) {
	t.Helper()
	var mu sync.Mutex
	staged := map[string]bool{}
	index = func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Sorted(maps.Keys(staged))
	}
	writing, written = make(chan struct{}, 4), make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		send := func(typ protocol.EnvelopeType, payload any) {
			raw, _ := json.Marshal(payload)
			b, _ := json.Marshal(protocol.Envelope{Type: typ, Payload: raw})
			_ = conn.Write(r.Context(), websocket.MessageText, b)
		}
		answer := func(req protocol.SessionMessage, v any) {
			data, _ := json.Marshal(v)
			send(protocol.EnvelopeSession, protocol.SessionMessage{Type: "answer", RequestID: req.RequestID, Data: data})
		}
		for {
			_, raw, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var env protocol.Envelope
			var req protocol.SessionMessage
			if json.Unmarshal(raw, &env) != nil {
				continue
			}
			if env.Type == protocol.EnvelopeHello {
				send(protocol.EnvelopeStatus, protocol.ServerInfoPayload{Status: "server_info", ProtocolVersion: protocol.ProtocolVersion, ServerID: "commit-host", Features: protocol.ServerFeatures{AmendCommit: true}, Access: &protocol.SessionAccess{Permissions: []protocol.DaemonPermission{protocol.PermWorkspaceRead, protocol.PermWorkspaceWrite}}})
				continue
			}
			if env.Type != protocol.EnvelopeSession || json.Unmarshal(env.Payload, &req) != nil {
				continue
			}
			switch req.Type {
			case protocol.MsgCheckoutDiffReq:
				answer(req, protocol.CheckoutDiffResponse{Files: []protocol.CheckoutDiffFile{{Path: "main.go", Additions: 1}, {Path: "notes.md", Additions: 1}}})
			case protocol.MsgCheckoutStageReq, protocol.MsgCheckoutUnstageReq:
				var in protocol.CheckoutStageRequest
				_ = json.Unmarshal(req.Data, &in)
				if in.Cwd == "/s" && (len(in.Paths) == 0 || slices.Contains(in.Paths, "notes.md")) {
					switch in.SecretFiles {
					case protocol.SecretFilesRefuse:
						why := protocol.CheckoutError{Code: protocol.CheckoutErrSecretFiles, Message: "notes.md looks like a secret", SecretFiles: []string{"notes.md"}}
						data, _ := json.Marshal(why)
						send(protocol.EnvelopeSession, protocol.SessionMessage{Type: protocol.MsgRPCError, RequestID: req.RequestID, Error: why.Message, Data: data})
						continue
					case protocol.SecretFilesLeaveOut:
						in.Paths = []string{"main.go"}
					}
				}
				if req.Type == protocol.MsgCheckoutStageReq && len(in.Paths) == 0 {
					in.Paths = []string{"main.go", "notes.md"}
				}
				mu.Lock()
				for _, p := range in.Paths {
					if staged[p] = true; req.Type == protocol.MsgCheckoutUnstageReq {
						delete(staged, p)
					}
				}
				mu.Unlock()
				answer(req, nil)
			case protocol.MsgCheckoutLastCommitReq:
				var in protocol.CheckoutLastCommitRequest
				_ = json.Unmarshal(req.Data, &in)
				last := protocol.CheckoutLastCommit{Cwd: in.Cwd, Hash: "abc", Message: "feat: the last\n\nWhy."}
				if in.Cwd == "/b" {
					last.Refused = &protocol.CheckoutError{Code: protocol.CheckoutErrCommitShared, Branch: "origin/b", Message: "no"}
				}
				answer(req, last)
			case protocol.MsgCheckoutAmendReq:
				var in protocol.CheckoutAmendRequest
				_ = json.Unmarshal(req.Data, &in)
				answer(req, protocol.CheckoutOpResponse{Error: &protocol.CheckoutError{Code: protocol.CheckoutErrUnknown, Message: "amend " + in.Hash + ": " + in.Message}})
			case protocol.MsgMetadataCommitMessageReq:
				writing <- struct{}{}
				go func() {
					select {
					case text := <-written:
						answer(req, protocol.MetadataCommitMessageResponse{Message: text})
					case <-r.Context().Done():
					}
				}()
			default:
				send(protocol.EnvelopeSession, protocol.SessionMessage{Type: protocol.MsgRPCError, RequestID: req.RequestID, Error: "the hook says no"})
			}
		}
	}))
	t.Cleanup(srv.Close)
	app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cx.SetTheme(theme.CampusTheme(""))
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws" + strings.TrimPrefix(srv.URL, "http"), SkipFirstRun: true})
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{dialogs(idiom)(cx, st)}}
	}, nsgotest.Size(1100, 860), nsgotest.Environment(core.Environment{Idiom: idiom, Locale: "en"}))
	app.WaitUntil(10*time.Second, func() bool { return st.ConnStatus.GetUntracked() == "connected" })
	st.Workspaces.Set([]protocol.Workspace{{ID: "a", Title: "A", Cwd: "/a"}, {ID: "b", Title: "B", Cwd: "/b"}, {ID: "s", Title: "S", Cwd: "/s"}})
	st.SelectedWorkspaceID.Set("a")
	app.Settle()
	return app, st, writing, written, index
}

const (
	commitMsg    = "id:ship-commit-msg"
	commitSubmit = "id:ship-commit-submit"
)

// TestRefusedCommitKeepsItsMessage has a hook refuse a commit, and opens the dialog again to retry it.
func TestRefusedCommitKeepsItsMessage(t *testing.T) {
	for form, idiom := range map[string]core.Idiom{"desktop": core.IdiomDesktop, "phone": core.IdiomPhone} {
		t.Run(form, func(t *testing.T) {
			app, st, _, _, _ := startCommit(t, idiom)
			reopen := func(id string) {
				t.Helper()
				st.SelectedWorkspaceID.Set(id)
				app.Settle()
				st.Ship.CommitOpen.Set(true)
				app.WaitFor("id:ship-commit-file-notes.md", 5*time.Second)
			}
			reopen("a")
			app.Press("id:ship-commit-file-notes.md")
			app.Type(commitMsg, "fix: keep the draft")
			app.Press(commitSubmit)
			app.WaitUntil(5*time.Second, func() bool { return st.Ship.Current().Phase == state.ShipFailed })
			app.WaitForGone(commitSubmit, 3*time.Second)

			reopen("b")
			if got := app.Find(commitMsg).Text; got != "" {
				t.Errorf("another workspace starts with %q", got)
			}
			st.Ship.CommitOpen.Set(false)
			app.WaitForGone(commitSubmit, 3*time.Second)

			reopen("a")
			if got := app.Find(commitMsg).Text; got != "fix: keep the draft" {
				t.Errorf("after the refusal the message reads %q", got)
			}
			app.WaitFor(commitSubmit+" >> text:1 file", 3*time.Second)
		})
	}
}

// TestWrittenMessageStaysWithItsWorkspace asks for a commit message, goes to another workspace before it arrives, and opens the dialog there.
func TestWrittenMessageStaysWithItsWorkspace(t *testing.T) {
	for form, idiom := range map[string]core.Idiom{"desktop": core.IdiomDesktop, "phone": core.IdiomPhone} {
		t.Run(form, func(t *testing.T) {
			app, st, writing, written, _ := startCommit(t, idiom)
			st.Ship.CommitOpen.Set(true)
			app.WaitFor("id:ship-commit-file-main.go", 5*time.Second)
			app.Press("id:ship-commit-generate")
			app.WaitUntil(5*time.Second, func() bool { return len(writing) == 1 })
			st.SelectedWorkspaceID.Set("b")
			app.WaitForGone(commitSubmit, 3*time.Second)
			st.Ship.CommitOpen.Set(true)
			app.WaitFor("id:ship-commit-file-main.go", 5*time.Second)
			if !app.Enabled(commitSubmit) {
				t.Error("the commit of one workspace waits for the message of another")
			}
			app.Type(commitMsg, "docs: b")
			written <- "feat: a"
			// The message for this workspace is asked for after the other was written, so its answer comes last.
			app.WaitUntil(5*time.Second, func() bool { return len(written) == 0 })
			app.Settle()
			app.Press("id:ship-commit-generate")
			app.WaitUntil(5*time.Second, func() bool { return len(writing) == 2 })
			if got := app.Find(commitMsg).Text; got != "docs: b" {
				t.Errorf("the message reads %q", got)
			}
			written <- "docs: the b way"
			app.WaitUntil(5*time.Second, func() bool { return app.Find(commitMsg).Text == "docs: the b way" })
		})
	}
}

// TestWrittenCommitMessageLeavesWhatWasTyped types a commit message while the one asked for is on its way.
func TestWrittenCommitMessageLeavesWhatWasTyped(t *testing.T) {
	for form, idiom := range map[string]core.Idiom{"desktop": core.IdiomDesktop, "phone": core.IdiomPhone} {
		t.Run(form, func(t *testing.T) {
			app, st, writing, written, _ := startCommit(t, idiom)
			st.Ship.CommitOpen.Set(true)
			app.WaitFor("id:ship-commit-file-main.go", 5*time.Second)
			app.Press("id:ship-commit-generate")
			app.WaitUntil(5*time.Second, func() bool { return len(writing) == 1 })
			app.Type(commitMsg, "fix: my own words")
			written <- "feat: written"
			app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:ship-commit-generate") && app.Enabled("id:ship-commit-generate") })
			if got := app.Find(commitMsg).Text; got != "fix: my own words" {
				t.Errorf("the message reads %q", got)
			}
		})
	}
}

// TestCommitLeavesOutAFileUntickedAfterTheMessage has Kaji write the message, which stages the chosen files, and then takes one of them out of the commit.
func TestCommitLeavesOutAFileUntickedAfterTheMessage(t *testing.T) {
	for form, idiom := range map[string]core.Idiom{"desktop": core.IdiomDesktop, "phone": core.IdiomPhone} {
		t.Run(form, func(t *testing.T) {
			app, st, writing, written, index := startCommit(t, idiom)
			st.Ship.CommitOpen.Set(true)
			app.WaitFor("id:ship-commit-file-main.go", 5*time.Second)
			app.Press("id:ship-commit-generate")
			app.WaitUntil(5*time.Second, func() bool { return len(writing) == 1 })
			written <- "feat: both"
			app.WaitUntil(5*time.Second, func() bool { return app.Find(commitMsg).Text == "feat: both" })
			app.Press("id:ship-commit-file-main.go")
			app.Press(commitSubmit)
			app.WaitUntil(5*time.Second, func() bool { return st.Ship.Current().Phase == state.ShipFailed })
			if got := index(); !slices.Equal(got, []string{"notes.md"}) {
				t.Errorf("the commit takes %q, want notes.md alone", got)
			}
		})
	}
}

// TestCommitWindowAmends writes the last commit anew from the window on computers, starting from its message, which a refusal keeps. A pushed commit cannot be, and phones do not offer it.
func TestCommitWindowAmends(t *testing.T) {
	const box = "id:ship-commit-amend"
	app, st, _, _, _ := startCommit(t, core.IdiomDesktop)
	st.Ship.CommitOpen.Set(true)
	app.WaitFor(box, 5*time.Second)
	app.Press(box)
	if got := app.Find(commitMsg).Text; got != "feat: the last\n\nWhy." {
		t.Fatalf("the message reads %q", got)
	}
	app.Press(box)
	if got := app.Find(commitMsg).Text; got != "" {
		t.Fatalf("without amending the message reads %q", got)
	}
	app.Type(commitMsg, "fix: mine")
	app.Press(box)
	if got := app.Find(commitMsg).Text; got != "fix: mine" {
		t.Fatalf("what was written became %q", got)
	}
	if app.Enabled("id:ship-commit-generate") {
		t.Error("a message for the staged changes alone is offered")
	}
	app.Press("id:ship-commit-file-main.go")
	app.WaitFor(commitSubmit+" >> text:Amend last commit · 1 file", 3*time.Second)
	app.Press("id:ship-commit-file-notes.md")
	app.WaitFor(commitSubmit+" >> text:Amend last commit", 3*time.Second)
	app.Press(commitSubmit)
	app.WaitUntil(5*time.Second, func() bool { return st.Ship.Current().Phase == state.ShipFailed })
	if got := st.Ship.Current().Err.Error(); got != "amend abc: fix: mine" {
		t.Fatalf("the host was asked for %q", got)
	}
	st.Ship.CommitOpen.Set(true)
	app.WaitUntil(5*time.Second, func() bool {
		return app.Exists(commitSubmit+" >> text:Amend last commit") && app.Find(commitMsg).Text == "fix: mine"
	})
	st.Ship.CommitOpen.Set(false)
	app.WaitForGone(commitSubmit, 3*time.Second)

	st.SelectedWorkspaceID.Set("b")
	app.Settle()
	st.Ship.CommitOpen.Set(true)
	app.WaitFor("id:ship-commit-dialog >> text:Already on origin/b", 5*time.Second)
	if app.Enabled(box) {
		t.Error("a pushed commit can be amended")
	}

	app, st, _, _, _ = startCommit(t, core.IdiomPhone)
	st.Ship.CommitOpen.Set(true)
	app.WaitFor("id:ship-commit-file-main.go", 5*time.Second)
	app.Settle()
	if app.Exists(box) {
		t.Error("the phone offers to amend")
	}
}

// TestCommitAsksAboutSecrets commits every change with a file among them that looks like a secret. Nothing is staged before the answer, leaving it out is what Return does, and a message is written without it.
func TestCommitAsksAboutSecrets(t *testing.T) {
	for form, idiom := range map[string]core.Idiom{"desktop": core.IdiomDesktop, "phone": core.IdiomPhone} {
		t.Run(form, func(t *testing.T) {
			app, st, writing, written, index := startCommit(t, idiom)
			st.SelectedWorkspaceID.Set("s")
			app.Settle()
			submit := func() {
				t.Helper()
				st.Ship.CommitOpen.Set(true)
				app.WaitFor("id:ship-commit-file-notes.md", 5*time.Second)
				app.Clear(commitMsg)
				app.Type(commitMsg, "feat: all of it")
				app.Press(commitSubmit)
				app.WaitFor("id:ship-secrets-dialog >> text:notes.md", 5*time.Second)
				app.WaitForGone(commitSubmit, 3*time.Second)
			}
			submit()
			if got := index(); len(got) != 0 || st.Ship.Current().Phase != state.ShipIdle {
				t.Fatalf("before the answer %q is staged, run %+v", got, st.Ship.Current())
			}
			app.Press("id:ship-secrets-cancel")
			app.WaitForGone("id:ship-secrets-dialog", 3*time.Second)

			submit()
			app.Key("enter")
			app.WaitUntil(5*time.Second, func() bool { return st.Ship.Current().Phase == state.ShipFailed })
			if got := index(); !slices.Equal(got, []string{"main.go"}) {
				t.Fatalf("Return commits %q", got)
			}
			app.WaitForGone("id:ship-secrets-dialog", 3*time.Second)

			submit()
			app.Press("id:ship-secrets-include")
			app.WaitUntil(5*time.Second, func() bool { return len(index()) == 2 })
			app.WaitUntil(5*time.Second, func() bool { return st.Ship.Current().Phase == state.ShipFailed })

			st.Ship.CommitOpen.Set(true)
			app.WaitFor("id:ship-commit-file-notes.md", 5*time.Second)
			app.Press("id:ship-commit-generate")
			app.WaitUntil(5*time.Second, func() bool { return len(writing) == 1 })
			written <- "feat: only the code"
			app.WaitFor(commitSubmit+" >> text:1 file", 5*time.Second)
			if got := index(); !slices.Equal(got, []string{"main.go"}) {
				t.Fatalf("the message is written from %q", got)
			}

			// Leaving out another file does not choose the secret by hand.
			st.Ship.CommitOpen.Set(false)
			app.WaitForGone(commitSubmit, 3*time.Second)
			st.Ship.CommitOpen.Set(true)
			app.WaitFor("id:ship-commit-file-main.go", 5*time.Second)
			app.WaitUntil(5*time.Second, func() bool { return app.Exists(commitSubmit + " >> text:2 files") })
			app.Press("id:ship-commit-file-main.go")
			app.Clear(commitMsg)
			app.Type(commitMsg, "feat: the notes")
			app.Press(commitSubmit)
			app.WaitFor("id:ship-secrets-dialog >> text:notes.md", 5*time.Second)
			if got := index(); slices.Contains(got, "notes.md") {
				t.Fatalf("before the answer %q is staged", got)
			}
			app.Press("id:ship-secrets-cancel")
			app.WaitForGone("id:ship-secrets-dialog", 3*time.Second)

			// The user can have the model read it, by ticking it again.
			st.Ship.CommitOpen.Set(true)
			app.WaitFor("id:ship-commit-file-notes.md", 5*time.Second)
			app.Press("id:ship-commit-file-notes.md")
			app.Press("id:ship-commit-file-notes.md")
			app.Press("id:ship-commit-generate")
			app.WaitUntil(5*time.Second, func() bool { return slices.Contains(index(), "notes.md") })
			<-writing
			written <- "feat: with the notes"
			app.WaitUntil(5*time.Second, func() bool { return app.Find(commitMsg).Text == "feat: with the notes" })
			if idiom != core.IdiomDesktop {
				return
			}

			// The last commit is not amended with it before the answer either.
			st.Ship.CommitOpen.Set(false)
			app.WaitForGone(commitSubmit, 3*time.Second)
			st.Ship.CommitOpen.Set(true)
			app.WaitFor("id:ship-commit-amend", 5*time.Second)
			app.Press("id:ship-commit-amend")
			app.Press(commitSubmit)
			app.WaitFor("id:ship-secrets-dialog >> text:notes.md", 5*time.Second)
			app.Press("id:ship-secrets-include")
			app.WaitUntil(5*time.Second, func() bool {
				run := st.Ship.Current()
				return run.Phase == state.ShipFailed && strings.HasPrefix(run.Err.Error(), "amend abc: ")
			})
		})
	}
}
