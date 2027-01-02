//go:build !js

package state

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/workspace"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestUserErrorTranslatesDaemonPermissionDenials(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))
	userErr := func(raw string) string {
		var got string
		app.Post(func() {
			// Set each time: the app dials its own daemon in the background, which makes that one the active computer whenever it gets to it.
			s.Hosts.Set([]HostEntry{{ID: "gcp-71bb020a86cc", Name: "gcp-71bb020a86cc"}})
			s.ActiveHostID.Set("gcp-71bb020a86cc")
			got = s.UserError(errors.New(raw))
		})
		app.Settle()
		return got
	}

	for _, tc := range []struct {
		name      string
		raw       string
		wantSub   string
		forbidSub []string
	}{
		{
			name:      "remote desktop start",
			raw:       "permission denied: remote_desktop.start.request requires daemon.manage",
			wantSub:   "gcp-71bb020a86cc",
			forbidSub: []string{"remote_desktop.start.request", "daemon.manage", "permission denied:"},
		},
		{
			name:      "daemon config set",
			raw:       "permission denied: set_daemon_config_request requires daemon.manage",
			wantSub:   "Owner",
			forbidSub: []string{"set_daemon_config_request", "daemon.manage", "permission denied:"},
		},
		{
			name:      "labeled daemon config set",
			raw:       "Save failed: permission denied: set_daemon_config_request requires daemon.manage",
			wantSub:   "Owner",
			forbidSub: []string{"set_daemon_config_request", "daemon.manage", "permission denied:"},
		},
		{
			name:      "remote simulator set",
			raw:       "permission denied: remote_desktop.simulator.set.request requires daemon.manage",
			wantSub:   "Owner",
			forbidSub: []string{"remote_desktop.simulator.set.request", "daemon.manage"},
		},
		{
			name:      "generic daemon permission denial",
			raw:       "permission denied: create_project_request requires workspace.manage",
			wantSub:   "gcp-71bb020a86cc",
			forbidSub: []string{"create_project_request", "workspace.manage", "permission denied:"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := userErr(tc.raw)
			if !strings.Contains(got, tc.wantSub) {
				t.Fatalf("UserError(%q) = %q, want substring %q", tc.raw, got, tc.wantSub)
			}
			for _, bad := range tc.forbidSub {
				if strings.Contains(got, bad) {
					t.Fatalf("UserError(%q) = %q, must not expose raw token %q", tc.raw, got, bad)
				}
			}
		})
	}

	// OS filesystem permission errors are not daemon RPC denials and stay verbatim.
	if got := userErr("sales.csv: permission denied"); got != "sales.csv: permission denied" {
		t.Fatalf("filesystem error was rewritten to %q", got)
	}
	// Neither is what a shell says of a file it may not run.
	const shell = "Setup failed: zsh:1: permission denied: ./scripts/setup.sh"
	if got := userErr(shell); got != shell {
		t.Fatalf("the error of a shell was rewritten to %q", got)
	}
	// A request without an answer is told in words; what a daemon waited for itself is its answer and stays.
	for raw, want := range map[string]string{
		"context deadline exceeded":                                    "The computer did not answer in time.",
		"the computer stopped answering":                               "The computer did not answer in time.",
		"connection closed while awaiting RPC response":                "The connection was lost before the computer answered.",
		"connection closed while awaiting RPC response: not connected": "The connection was lost before the computer answered.",
		"not connected":                        "Not connected to a daemon",
		"Not connected to daemon":              "Not connected to a daemon",
		"git fetch: context deadline exceeded": "git fetch: context deadline exceeded",
	} {
		if got := userErr(raw); got != want {
			t.Errorf("UserError(%q) = %q, want %q", raw, got, want)
		}
	}
	if got := userErr("connection refused"); got != "connection refused" {
		t.Fatalf("ordinary error was rewritten to %q", got)
	}
}

func TestNotifyErrorDeduplicatesIdenticalCards(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
		s.ActiveHostID.Set("gcp-71bb020a86cc")
		s.Hosts.Set([]HostEntry{{ID: "gcp-71bb020a86cc", Name: "gcp-71bb020a86cc"}})
		return ui.Toasts{Toaster: s.Toasts}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))

	app.Post(func() {
		s.Toasts.Limit = 1
		s.Toasts.Show(ui.ToastContent{Title: "sentinel", Duration: -1})
		// Repeated taps on Enable or identical errors must not stack duplicate toast cards.
		s.NotifyError("permission denied: set_daemon_config_request requires daemon.manage")
		s.NotifyError("permission denied: set_daemon_config_request requires daemon.manage")
		s.NotifyError("permission denied: set_daemon_config_request requires daemon.manage")
	})
	app.Settle()
	if waiting := core.Untracked(s.Scope, s.Toasts.Waiting); waiting != 1 {
		t.Fatalf("identical errors stacked %d waiting toasts, want 1", waiting)
	}
	// A distinct error still queues normally.
	app.Post(func() {
		s.NotifyError("connection refused")
	})
	app.Settle()
	if waiting := core.Untracked(s.Scope, s.Toasts.Waiting); waiting != 2 {
		t.Fatalf("distinct error waiting count = %d, want 2", waiting)
	}
}

// A paired device without the right to manage the computer reads why it cannot sign in, not the name of the request.
func TestSignInRefusalIsPlain(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
		return core.View{}
	})
	raw := "permission denied: provider_auth.start.request requires daemon.manage"
	app.Post(func() { s.ProviderAuth.setError(protocol.ProviderAuthGitHub, raw) })
	app.Settle()
	got := s.ProviderAuth.Errors.GetUntracked()[protocol.ProviderAuthGitHub]
	if want := core.Untracked(s.Scope, func() string { return s.friendlyErrorText(raw) }); got != want || strings.Contains(got, "daemon.manage") {
		t.Errorf("the refusal reads %q, want %q", got, want)
	}
}

// TestALostConnectionIsToldInTheUsersLanguage asks for things over a connection that has just ended, or on a computer that is not connected.
func TestALostConnectionIsToldInTheUsersLanguage(t *testing.T) {
	app, s, _ := startSurfaceApp(t)
	app.SetEnvironment(core.Environment{Locale: "ja", Idiom: core.IdiomDesktop})
	app.Settle()
	words := locales.In("ja")
	why, lost := words.DaemonNotConnected(), words.RequestConnectionLost()
	if got := core.Untracked(s.Scope, func() string { return locales.DaemonNotConnected(s.Scope) }); got != why {
		t.Fatalf("the app speaks another language: %q", got)
	}
	ended := s.Client()
	_ = ended.Close()
	projects := make(chan map[string]string, 1)
	updates := make(chan ProviderUpdates, 1)
	for _, tc := range []struct {
		name string
		do   func()
		want string
	}{
		{"stop a session elsewhere", func() {
			s.RemoteSessions.Set(map[string]RemoteHost{"studio": {ID: "studio", ServerID: "studio", Status: RemoteOnline, Sessions: []protocol.SessionSnapshot{{ID: "far"}}}})
			s.abortSession("far")
		}, words.SessionStopFailed(why)},
		{"archive", func() { s.Shell.ArchiveWorkspacesNow([]protocol.Workspace{{ID: "a", Title: "Shop"}}, false, false) }, "Shop: " + lost},
		{"delete a worktree", func() {
			s.retryWorktreeRemoval(s.ActiveHostID.GetUntracked(), protocol.Workspace{ID: "b", Title: "Docs"}, false)
		}, lost},
		{"save tool servers", func() {
			s.SaveMcpServers([]protocol.SharedMcpServer{{Name: "wiki"}, {Name: "mail"}}, func(_, _ []protocol.SharedMcpServer) {})
		}, "mail: " + lost},
		{"give a prompt back", func() { s.notifyRestorablePrompt(errNotConnected, "session:session-a", "go on", nil) }, why},
		{"attach a file", func() {
			s.trackUpload("session:session-a", "a.txt", "text/plain", CardFile{Name: "a.txt", Data: []byte("a")}, func() (func([]byte) error, error) {
				return func([]byte) error { return errNotConnected }, nil
			}, func(string, []byte) {})
		}, words.ComposerAttachmentFailed("a.txt", why)},
		{"drag a file out", func() {
			_, ios := s.DragCopy(func() string { return "b.txt" }, func(context.Context) ([]byte, error) { return nil, errNotConnected })
			go func() { _ = ios.LoadDragFile(context.Background(), filepath.Join(t.TempDir(), "b.txt")) }()
		}, words.ExplorerShareFailed("b.txt", why)},
		{"create a workspace", func() {
			s.mu.Lock()
			s.client = nil
			s.mu.Unlock()
			s.CreateWorkspaceInBackground(protocol.CreateWorkspaceRequest{Cwd: "/a"}, nil)
		}, why},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app.Post(s.Toasts.DismissAll)
			app.Advance(time.Second)
			app.Settle()
			app.Post(tc.do)
			app.WaitFor("text:"+tc.want, 10*time.Second)
		})
	}

	app.Post(func() {
		s.mu.Lock()
		s.client = ended
		s.mu.Unlock()
		s.Shell.AddProjects([]string{"/shop"}, func(_ []protocol.Project, failed map[string]string) { projects <- failed })
		s.Providers.Set([]protocol.ProviderSnapshotEntry{{Provider: "codex", Label: "Codex", Enabled: true, UpdateAvailable: true}})
		s.UpdateAllProviders(func(string) {}, func(out ProviderUpdates) { updates <- out })
	})
	app.WaitUntil(10*time.Second, func() bool { return len(projects) == 1 && len(updates) == 1 })
	if got := (<-projects)["/shop"]; got != lost {
		t.Errorf("a folder was not added: %q", got)
	}
	if got := (<-updates).Failed; len(got) != 1 || got[0] != lost {
		t.Errorf("an agent was not updated: %q", got)
	}

	desk := &TerminalDesk{app: s, key: deskKey{host: "gone"}}
	if _, err := desk.open(context.Background(), workspace.OpenRequest{}); err == nil || err.Error() != why {
		t.Errorf("a terminal was not opened: %v", err)
	}
}

// TestANoticeSaysWhyInTheAppsWords breaks the connection under requests whose failure is told in a sentence or beside something else, and has the others run out of time.
func TestANoticeSaysWhyInTheAppsWords(t *testing.T) {
	const lost, late = "The connection was lost before the computer answered.", "no answer in time"
	app, s, d := startSurfaceApp(t)
	d.fail(context.DeadlineExceeded.Error(), protocol.MsgPromptImportReq, protocol.MsgMetadataImprovePromptReq, protocol.MsgMetadataTranslateReq)
	notice := func(what, want string) {
		t.Helper()
		app.WaitFor("text:"+strconv.Quote(want), 5*time.Second)
		if app.Exists("text:/context deadline exceeded|awaiting RPC response/") {
			t.Errorf("%s shows the words of the program", what)
		}
	}
	s.Prompts.importFiles([]protocol.PromptFile{{Name: "a.md"}}, false)
	notice("an import", "Nothing was imported: The computer did not answer in time.")
	s.Translations.TranslatePassage("session-a", "Offen.")
	notice("a passage", "This text could not be translated: The computer did not answer in time.")

	app, s, d = startSurfaceApp(t)
	d.hold(protocol.MsgMetadataTranslateReq, surfaceUpload)
	s.Translations.Toggle("session-a", "reply", "Fertig.")
	s.attachFileTo("session:session-a", "/a", CardFile{Name: "notes.txt", MIME: "text/plain", Data: []byte("notes")})
	app.WaitUntil(5*time.Second, func() bool {
		return d.times(protocol.MsgMetadataTranslateReq) == 1 && d.times(surfaceUpload) == 1
	})
	_ = d.Close(0, "")
	notice("a reply", "This reply could not be translated: "+lost)
	notice("a file", "notes.txt was not attached: "+lost)

	for _, tc := range []struct {
		err  error
		want string
	}{
		{context.DeadlineExceeded, late},
		{client.ErrSilent, late},
		{client.ErrConnectionLost, lost},
		{fmt.Errorf("%w: write tcp: broken pipe", client.ErrConnectionLost), lost},
		{client.ErrDownloadLost, lost},
		{errors.New("no model"), "no model"},
	} {
		if got := s.FailureReason(tc.err); got != tc.want {
			t.Errorf("FailureReason(%q) = %q, want %q", tc.err, got, tc.want)
		}
	}
	s.Pulls.apply([]pullSource{{id: "a", name: "kit", remote: "acme/kit"}}, make([][]protocol.PullRequestInfo, 1), []error{client.ErrConnectionLost})
	if f := s.Pulls.Failures.GetUntracked(); len(f) != 1 || f[0].Message != lost {
		t.Errorf("a repository that was not read says %+v", f)
	}
}

// TestAComputerThatIsAwayIsToldInTheUsersLanguage has a daemon refuse something for a linked computer it does not reach.
func TestAComputerThatIsAwayIsToldInTheUsersLanguage(t *testing.T) {
	app, s, _ := startSurfaceApp(t)
	app.SetEnvironment(core.Environment{Locale: "ja", Idiom: core.IdiomDesktop})
	s.RemoteSessions.Set(map[string]RemoteHost{
		"box":   {ID: "box", ServerID: "box", Name: "Box", Status: RemoteOffline},
		"box-2": {ID: "box-2", ServerID: "box-2", Name: "Box: 海", Status: RemoteOffline},
	})
	app.Settle()
	active := core.Untracked(s.Scope, s.ActiveHostName)
	words := locales.In("ja")
	refused := "no daemon listens at 10.0.0.2:6767 (connection refused)"
	for raw, want := range map[string]string{
		"connected host is not online: Box":                                  words.PhoneOffline("Box"),
		"connected host is not online: Box: " + refused:                      words.HostOfflineReason("Box", refused),
		"connected host is not online: Box: 海":                               words.PhoneOffline("Box: 海"),
		"connected host is not online: Box: 海: " + refused:                   words.HostOfflineReason("Box: 海", refused),
		"connected host is not online: " + active + ": " + refused:           words.HostOfflineReason(active, refused),
		"connected host is not online: only the control computer reaches it": "connected host is not online: only the control computer reaches it",
		"fetch: connected host is not online: Box":                           "fetch: connected host is not online: Box",
	} {
		if got := s.UserError(errors.New(raw)); got != want {
			t.Errorf("%q reads %q, want %q", raw, got, want)
		}
	}
}

// TestRefusalsOfTheDaemonAreToldInTheUsersLanguage goes by the code of a refusal, and keeps the daemon's words for one without a code or with a code of a later daemon.
func TestRefusalsOfTheDaemonAreToldInTheUsersLanguage(t *testing.T) {
	app, s, _ := startSurfaceApp(t)
	checkout := func(code protocol.CheckoutErrorCode) *protocol.CheckoutError {
		return &protocol.CheckoutError{Code: code, Message: "gh repo view: as the daemon has it", Forge: "github"}
	}
	limited, noAnswer := checkout(protocol.CheckoutErrForgeRateLimited), &protocol.ProviderError{Code: protocol.ProviderErrNoAnswer, Message: "structured generation failed for all providers: codex: overloaded", Detail: "codex: overloaded"}
	at := time.Date(2026, 5, 4, 15, 20, 0, 0, time.Local)
	limited.RetryAt = &at
	enterprise, unknownForge, added := checkout(protocol.CheckoutErrForgeSignedOut), checkout(protocol.CheckoutErrForgeCLIMissing), checkout(protocol.CheckoutErrForgeSignedOut)
	enterprise.Host = "github.acme.com"
	unknownForge.Forge = "a forge of a later daemon"
	added.Message, added.Wrapped = "the card is in the project, but without a status: "+added.Message, true
	for _, lang := range []string{"ja", "zh-Hans"} {
		app.SetEnvironment(core.Environment{Locale: lang, Idiom: core.IdiomDesktop})
		app.Settle()
		m := locales.In(lang)
		for _, c := range []struct {
			err  error
			want string
		}{
			{checkout(protocol.CheckoutErrNotGitRepo), m.CheckoutNotGitRepo()},
			{checkout(protocol.CheckoutErrFolderGone), m.CheckoutFolderGone()},
			{checkout(protocol.CheckoutErrNoForge), m.CheckoutNoForge()},
			{checkout(protocol.CheckoutErrForgeUnknownHost), m.CheckoutForgeUnknownHost("gh")},
			{checkout(protocol.CheckoutErrForgeCLIMissing), m.CheckoutForgeCliMissing("gh")},
			{checkout(protocol.CheckoutErrForgeSignedOut), m.CheckoutForgeSignedOut("gh", "gh auth login")},
			{enterprise, m.CheckoutForgeSignedOut("gh", "gh auth login --hostname github.acme.com")},
			{unknownForge, unknownForge.Message},
			{limited, m.CheckoutForgeRateLimited("GitHub", "15:20")},
			{checkout(protocol.CheckoutErrNothingToCommit), m.CheckoutNothingToCommit()},
			{checkout(protocol.CheckoutErrNoIdentity), m.CheckoutNoIdentity()},
			{checkout(protocol.CheckoutErrNoRemote), m.ShipBlockNoRemote()},
			{&protocol.ProviderError{Code: protocol.ProviderErrNoModel, Message: "structured generation failed"}, m.ProviderNoModel()},
			{noAnswer, m.ProviderNoAnswer("codex: overloaded")},
			{&protocol.ProviderError{Code: protocol.ProviderErrTimeout, Message: "timed out"}, m.ProviderTimeout()},
			{&protocol.TailnetError{Code: protocol.TailnetErrDemo, Message: "a demo daemon does not join a Tailscale network"}, m.TailnetDemo()},
			{&protocol.TailnetError{Code: protocol.TailnetErrElsewhere, Message: "manage Tailscale from the host computer"}, m.TailnetElsewhere()},
			{checkout(protocol.CheckoutErrUnknown), "gh repo view: as the daemon has it"},
			{checkout("SOMETHING_NEW"), "gh repo view: as the daemon has it"},
			{errors.New("nothing to commit"), "nothing to commit"},
			// What was done before the refusal is said nowhere else.
			{added, added.Message},
			{fmt.Errorf("the card is in the project, but without a status: %w", checkout(protocol.CheckoutErrForgeSignedOut)), added.Message},
			{&protocol.ProviderError{Code: protocol.ProviderErrTimeout, Message: "the branch was pushed, but its text timed out", Wrapped: true}, "the branch was pushed, but its text timed out"},
		} {
			if got := s.UserError(c.err); got != c.want {
				t.Errorf("%s: %#v reads %q, want %q", lang, c.err, got, c.want)
			}
		}
		if got := SyncFailure(s.Scope, checkout(protocol.CheckoutErrNoForge), "gh repo view: no git remotes found"); got != m.CheckoutNoForge() {
			t.Errorf("%s: a board says %q", lang, got)
		}
		if got := SyncFailure(s.Scope, nil, "gh repo view: no git remotes found"); got != "gh repo view: no git remotes found" {
			t.Errorf("%s: a board of an older daemon says %q", lang, got)
		}
		if got := SyncFailure(s.Scope, added, added.Message); got != added.Message {
			t.Errorf("%s: a board whose sync did a part says %q", lang, got)
		}
	}
}
