package state

import (
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func dispatchHome(t *testing.T, disk mapBackend) *HomeState {
	t.Helper()
	s := newComposerTestState(disk)
	s.Projects = core.NewSignalFunc(s.Scope, []protocol.Project{{ID: "a", Name: "Atlas", Path: "/a"}, {ID: "b", Name: "Books", Path: "/b"}}, nil)
	s.ActiveNav = core.NewSignal(s.Scope, NavHome)
	s.Home = newHomeState(s.Scope, s)
	return s.Home
}

func TestProjectTeamTasks(t *testing.T) {
	s := dispatchHome(t, mapBackend{}).app
	id := "a"
	group := protocol.BotGroup{ID: "team", ProjectID: &id}
	s.Boards = newBoardsState(s.Scope, s)
	s.Workspaces.Set([]protocol.Workspace{{ID: "w", ProjectID: id}, {ID: "other", ProjectID: "b"}, {ID: "old", ProjectID: id, Archived: true}})
	labels := map[string]string{"kaji.project_team": "team", "kaji.bot_handle": "dev"}
	s.Sessions.Set([]protocol.SessionSnapshot{{ID: "one", WorkspaceID: "w", Labels: labels}, {ID: "two", WorkspaceID: "w", Labels: labels, Status: protocol.SessionStatusRunning, UpdatedAt: time.Now()}, {ID: "three", WorkspaceID: "other", Labels: labels}, {ID: "four", WorkspaceID: "old", Labels: labels}})
	tasks := s.ProjectTeamTasks(group)
	if len(tasks) != 1 || tasks[0].SessionID != "two" || tasks[0].Status != protocol.BoardInProgress || tasks[0].Reviewable {
		t.Fatalf("tasks: %+v", tasks)
	}
}

func TestProjectTeamTaskTitles(t *testing.T) {
	s := dispatchHome(t, mapBackend{}).app
	s.Boards = newBoardsState(s.Scope, s)
	id := "atlas"
	group := protocol.BotGroup{ID: "team", ProjectID: &id}
	labels := map[string]string{"kaji.project_team": group.ID}
	s.Sessions.Set([]protocol.SessionSnapshot{{ID: "a", WorkspaceID: "first", Title: "Release checklist", Labels: labels}, {ID: "b", WorkspaceID: "second", Title: "Review rollback", Labels: labels}})
	first := protocol.Workspace{ID: "first", ProjectID: id, Cwd: "/src/atlas", Title: "atlas"}
	second := protocol.Workspace{ID: "second", ProjectID: id, Cwd: "/src/atlas", Title: "main", Branch: "main"}
	s.Workspaces.Set([]protocol.Workspace{first, second})
	tasks := s.ProjectTeamTasks(group)
	if len(tasks) != 2 || tasks[0].Title != "Release checklist" || tasks[1].Title != "Review rollback" {
		t.Fatalf("the directory or branch hid the task: %+v", tasks)
	}
	first.TitleSource = protocol.TitleSourceUser
	second.Title = "Release approval"
	s.Workspaces.Set([]protocol.Workspace{first, second})
	tasks = s.ProjectTeamTasks(group)
	if len(tasks) != 2 || tasks[0].Title != first.Title || tasks[1].Title != second.Title {
		t.Fatalf("a session replaced a named workspace: %+v", tasks)
	}
}

func TestProjectTeamDispatch(t *testing.T) {
	h := dispatchHome(t, mapBackend{})
	s := h.app
	info := s.ServerInfo.GetUntracked()
	info.Features.BotSessions = true
	info.Features.ProjectTeams = true
	s.ServerInfo.Set(info)
	s.Bots.Bots.Set([]protocol.Bot{{ID: "main", IsPrimary: true, Provider: "demo"}, {ID: "lead", Provider: "demo"}, {ID: "dev", Provider: "demo"}})
	id := "a"
	s.Bots.Groups.Set([]protocol.BotGroup{{ID: "team", ProjectID: &id, MemberBotIDs: []string{"dev", "lead"}, LeadBotID: "lead"}})
	s.Projects.Set([]protocol.Project{{ID: "a", Path: "/a", IsGitRepo: true}, {ID: "b", Path: "/b", IsGitRepo: true}})
	if !s.ProjectWorktreePreference("/a") || s.ProjectWorktreePreference("/b") {
		t.Fatal("only team projects start in isolation")
	}
	s.RememberProjectWorktree("/a", false)
	if s.ProjectWorktreePreference("/a") {
		t.Fatal("the team overrode an explicit checkout choice")
	}
	h.SetDraft("Build")
	first, ok := h.takeDispatch()
	if !ok || first.BotID != "lead" {
		t.Fatalf("first bot=%q", first.BotID)
	}
	h.ChooseBot(s.Bots.Bots.GetUntracked()[2])
	h.SetDraft("Review")
	second, ok := h.takeDispatch()
	if !ok || second.BotID != "dev" {
		t.Fatalf("picked bot=%q", second.BotID)
	}
	h.SetProject("b")
	h.SetDraft("Other")
	third, ok := h.takeDispatch()
	if !ok || third.BotID != "main" {
		t.Fatalf("other project got %q", third.BotID)
	}
}

func TestSessionRecipientStaysWithReceipt(t *testing.T) {
	h := dispatchHome(t, mapBackend{})
	s := h.app
	info := s.ServerInfo.GetUntracked()
	info.Features.BotSessions = true
	s.ServerInfo.Set(info)
	s.Bots.Bots.Set([]protocol.Bot{{ID: "main", IsPrimary: true, Provider: "demo"}, {ID: "reviewer", Provider: "codex"}})
	h.SetDraft("Review")
	first, ok := h.takeDispatch()
	if !ok || first.BotID != "main" || first.Provider != "demo" {
		t.Fatalf("default = %+v", first)
	}
	if !h.RestoreDispatch(first.Key) {
		t.Fatal("restore failed")
	}
	s.Bots.SessionRecipient.Set("reviewer")
	next, ok := h.takeDispatch()
	if !ok || next.Key == first.Key || next.BotID != "reviewer" || next.Provider != "codex" {
		t.Fatalf("selection = %+v", next)
	}
	s.Bots.SessionRecipient.Set("")
	if !h.RestoreDispatch(next.Key) {
		t.Fatal("restore failed")
	}
	replayed, ok := h.takeDispatch()
	if !ok || replayed.Key != next.Key || replayed.BotID != next.BotID {
		t.Fatalf("replay = %+v", replayed)
	}
}

func TestNewTaskWaitsForDirectory(t *testing.T) {
	for _, action := range []string{"existing", "empty", "navigate", "switch"} {
		t.Run(action, func(t *testing.T) {
			h := dispatchHome(t, mapBackend{})
			s := h.app
			s.NewWorkspaceOpen = core.NewSignal(s.Scope, false)
			s.Projects.Set(nil)
			h.Show(true)
			if h.DirectoryReady() || s.NewWorkspaceOpen.GetUntracked() {
				t.Fatal("opened a dialog before the first directory arrived")
			}
			switch action {
			case "existing":
				s.Projects.Set([]protocol.Project{{ID: "first", Path: "/first"}})
			case "navigate":
				s.ActiveNav.Set(NavSettings)
			case "switch":
				s.ActiveHostID.Set("remote")
			}
			h.directoryLoaded()
			if !h.DirectoryReady() || s.NewWorkspaceOpen.GetUntracked() != (action == "empty") || h.FocusDispatch.GetUntracked() != (action == "existing") {
				t.Fatal("new task did not respect the loaded directory or newer navigation")
			}
		})
	}
}

func TestHomeUnassignedAndAttachmentRecovery(t *testing.T) {
	disk := mapBackend{}
	h := dispatchHome(t, disk)
	projects := h.app.Projects.GetUntracked()
	h.app.Projects.Set(nil)
	h.SetDraft("first")
	if _, ok := h.takeDispatch(); ok {
		t.Fatal("sent without a target")
	}
	h.app.Projects.Set(projects)
	h.SetProject("a")
	if h.Draft() != "first" {
		t.Fatal("lost unassigned draft")
	}
	att := protocol.SessionAttachment{Type: "uploaded_file", Name: "spec.md", Path: "/a/.kaji/uploads/one-spec.md"}
	h.addAttachment(homeKey("local", h.Project()), att)
	h.SetProject("b")
	h.SetDraft("other")
	if len(h.Attachments()) > 0 {
		t.Fatal("attachment leaked into B")
	}
	h = dispatchHome(t, disk)
	h.SetProject("a")
	if len(h.Attachments()) != 1 || h.Attachments()[0] != att {
		t.Fatal("lost attachment after restart")
	}
	r, ok := h.takeDispatch()
	if !ok || len(h.Attachments()) != 0 || len(r.Attachments) != 1 {
		t.Fatal("dispatch did not snapshot attachments")
	}
	if !h.RestoreDispatch(r.Key) {
		t.Fatal("could not restore")
	}
	next, ok := h.takeDispatch()
	if !ok || next.Key != r.Key || next.Attachments[0] != att {
		t.Fatal("recovery changed the dispatch identity")
	}
	h.SetProject("b")
	if h.Draft() != "other" {
		t.Fatal("lost B")
	}
}

func TestHomeDraftFollowsProjectAndHost(t *testing.T) {
	disk := mapBackend{}
	h := dispatchHome(t, disk)
	h.SetDraft("Atlas only")
	h.app.Workspaces.Set([]protocol.Workspace{{ProjectID: "b", UpdatedAt: time.Now()}})
	if h.Draft() != "Atlas only" || h.Project().ID != "a" {
		t.Fatal("recent activity took the composer away from its target")
	}
	h.SetProject("b")
	if h.Draft() != "" {
		t.Fatal("project B saw project A's draft")
	}
	h.SetDraft("Books only")
	h.app.ActiveHostID.Set("build")
	if h.Draft() != "" {
		t.Fatal("project IDs reused across hosts shared input")
	}
	h.SetProject("a")
	h.SetDraft("Remote Atlas")
	h = dispatchHome(t, disk)
	h.SetProject("a")
	if h.Draft() != "Atlas only" {
		t.Fatalf("lost A after relaunch: %q", h.Draft())
	}
	h.SetProject("b")
	if h.Draft() != "Books only" {
		t.Fatal("lost B after relaunch")
	}
	h.app.ActiveHostID.Set("build")
	h.SetProject("a")
	if h.Draft() != "Remote Atlas" {
		t.Fatal("lost remote A after relaunch")
	}
}

func TestHomeDispatchRecoveryNeverOverwrites(t *testing.T) {
	disk := mapBackend{}
	h := dispatchHome(t, disk)
	h.SetDraft("first")
	record, ok := h.takeDispatch()
	if !ok || record.Key == "" || h.Draft() != "" {
		t.Fatal("send must record before clearing")
	}
	h.SetDraft("second")
	h.SetProject("b")
	h = dispatchHome(t, disk)
	h.SetProject("b")
	if h.RestoreDispatch(record.Key) || h.Draft() != "" {
		t.Fatal("an occupied destination was overwritten or restored to B")
	}
	h.SetProject("a")
	if h.Draft() != "second" {
		t.Fatal("lost newer input")
	}
	h.SetDraft("")
	if !h.RestoreDispatch(record.Key) || h.Draft() != "first" {
		t.Fatal("could not recover interrupted dispatch at its original target")
	}
	if h.RestoreDispatch(record.Key) {
		t.Fatal("record was recovered twice")
	}
}

func TestDispatchInPlaceOnlyAfterACertainFailure(t *testing.T) {
	failed := protocol.CreationSnapshot{Phase: protocol.CreationFailed, FailedStage: protocol.CreationStageWorkspace, Revision: 1, Error: "hook failed"}
	unknown, session := failed, failed
	unknown.OutcomeUnknown = true
	session.FailedStage = protocol.CreationStageSession
	for name, tc := range map[string]struct {
		snap     protocol.CreationSnapshot
		worktree bool
		want     bool
	}{
		"worktree failed":     {failed, true, true},
		"outcome unknown":     {unknown, true, false},
		"session failed":      {session, true, false},
		"no worktree wanted":  {failed, false, false},
		"no answer came back": {protocol.CreationSnapshot{}, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			h := dispatchHome(t, mapBackend{})
			h.SetWorktree(tc.worktree)
			h.SetDraft("first")
			r, ok := h.takeDispatch()
			if !ok {
				t.Fatal("missing record")
			}
			h.running.Set(map[string]bool{r.Key: true})
			tc.snap.IdempotencyKey = r.Key
			h.progress(tc.snap)
			h.running.Set(map[string]bool{})
			b, i := h.lookup(r.Key)
			if i < 0 || b.Records[i].NoWorktree() != tc.want {
				t.Fatalf("NoWorktree = %v, want %v", !tc.want, tc.want)
			}
			h.app.ActiveHostID.Set("elsewhere")
			if h.DispatchInPlace(r.Key) {
				t.Fatal("started on another host")
			}
			h.app.ActiveHostID.Set("local")
			if !tc.want && h.DispatchInPlace(r.Key) {
				t.Fatal("started a second time beside a task that may run")
			}
		})
	}
}

func TestDispatchChangedHostDoesNotRebind(t *testing.T) {
	h := dispatchHome(t, mapBackend{})
	h.SetDraft("first")
	r, ok := h.takeDispatch()
	if !ok {
		t.Fatal("missing record")
	}
	h.app.ActiveHostID.Set("elsewhere")
	if h.RestoreDispatch(r.Key) || h.RetryDispatch(r.Key) {
		t.Fatal("cross-host restore or resend")
	}
	h.app.ActiveHostID.Set("local")
	h.app.Projects.Set([]protocol.Project{{ID: "a", Name: "Other", Path: "/other"}})
	if h.RetryDispatch(r.Key) {
		t.Fatal("retargeted a pending dispatch")
	}
}

func TestArenaReceiptSurvivesReopenAndBindsSlots(t *testing.T) {
	storage := mapBackend{}
	h := dispatchHome(t, storage)
	req := protocol.ArenaLaunchRequest{BaseWorkspaceID: "base", Prompt: "inspect", Slots: []protocol.ArenaSlot{{Provider: "demo", Model: "a"}, {Provider: "demo", Model: "b"}}}
	saved, ok := h.app.reserveArena(req)
	if !ok || saved.IdempotencyKey == "" {
		t.Fatal("missing receipt")
	}
	h.running.Set(map[string]bool{saved.IdempotencyKey: true})
	if _, ok = h.app.reserveArena(req); ok {
		t.Fatal("double submit")
	}
	h = dispatchHome(t, storage)
	retry, ok := h.app.reserveArena(req)
	if !ok || retry.IdempotencyKey != saved.IdempotencyKey {
		t.Fatal("reopened arena lost its key")
	}
	h.app.ActiveHostID.Set("remote")
	if _, ok = h.app.PendingArena("base"); ok {
		t.Fatal("foreign receipt")
	}
	h.app.ActiveHostID.Set("local")
	req.Slots[1].Model = "new"
	changed, ok := h.app.reserveArena(req)
	if !ok || changed.IdempotencyKey == saved.IdempotencyKey {
		t.Fatal("retargeted previous key")
	}
}

func TestHomeKeepsAFileThatDidNotArrive(t *testing.T) {
	s, d, q := newPromptTestState(t)
	s.Projects = core.NewSignalFunc(s.Scope, []protocol.Project{{ID: "a", Name: "Atlas", Path: "/a"}, {ID: "b", Name: "Books", Path: "/b"}}, nil)
	s.ActiveNav = core.NewSignal(s.Scope, NavHome)
	s.Home = newHomeState(s.Scope, s)
	h := s.Home
	h.SetProject("a")
	h.SetDraft("Rebuild this page")
	h.AttachFiles([]CardFile{{Name: "shot.png", MIME: "image/png", Data: []byte("png")}})
	if up := h.Uploads(); len(up) != 1 || up[0].Name != "shot.png" || !h.Uploading() || len(s.Chat.Uploads()) != 0 {
		t.Fatalf("on its way: %+v", up)
	}
	d.upload(t, "disk full")
	q.drainUntil(t, "the failure", func() bool { up := h.Uploads(); return len(up) == 1 && up[0].Error != "" })
	if _, ok := h.takeDispatch(); ok || h.Draft() == "" {
		t.Fatal("the task went out without its picture")
	}
	h.SetProject("b")
	if h.Uploading() {
		t.Fatal("the file shows in another project's draft")
	}
	h.SetProject("a")

	s.Chat.RetryUpload(h.Uploads()[0].ID)
	d.upload(t, "")
	q.drainUntil(t, "the picture", func() bool { return len(h.Attachments()) == 1 })
	if h.Uploading() || h.Attachments()[0].Name != "shot.png" || h.Attachments()[0].Data != "" {
		t.Fatalf("attached %+v", h.Attachments())
	}

	h.AttachFiles([]CardFile{{Name: "notes.txt", MIME: "text/plain", Data: []byte("notes")}})
	d.upload(t, "disk full")
	q.drainUntil(t, "the second failure", func() bool { up := h.Uploads(); return len(up) == 1 && up[0].Error != "" })
	s.Chat.CancelUpload(h.Uploads()[0].ID)
	if r, ok := h.takeDispatch(); !ok || len(r.Attachments) != 1 {
		t.Fatalf("after the file was removed: %v with %d files", ok, len(r.Attachments))
	}
}

// A project's own agent goes before the primary bot's, and the bot still gets the task. A bot picked for the task brings its own.
func TestProjectAgentGoesBeforeThePrimaryBots(t *testing.T) {
	h := dispatchHome(t, mapBackend{})
	s := h.app
	info := s.ServerInfo.GetUntracked()
	info.Features.BotSessions = true
	s.ServerInfo.Set(info)
	s.Providers.Set([]protocol.ProviderSnapshotEntry{{Provider: "claude", Enabled: true, Status: protocol.ProviderStatusReady}, {Provider: "codex", Enabled: true, Status: protocol.ProviderStatusReady}, {Provider: "gemini", Enabled: true, Status: protocol.ProviderStatusReady}})
	s.Projects.Set([]protocol.Project{{ID: "a", Name: "Atlas", Path: "/a"}, {ID: "b", Name: "Books", Path: "/b", Agent: protocol.ProjectAgent{Provider: "codex", Model: "small"}}})
	reviewer := protocol.Bot{ID: "reviewer", Provider: "gemini"}
	s.Bots.Bots.Set([]protocol.Bot{{ID: "main", IsPrimary: true, Provider: "claude"}, reviewer})
	want := func(project, bot, provider, model string, override bool) {
		t.Helper()
		h.SetProject(project)
		if cfg := h.Config.GetUntracked(); cfg.Provider != provider || cfg.Model != model {
			t.Errorf("project %s: Home shows %q %q, want %q %q", project, cfg.Provider, cfg.Model, provider, model)
		}
		h.SetDraft("Review")
		r, ok := h.takeDispatch()
		if !ok || r.BotID != bot || r.Provider != provider || r.Model != model || r.BotModelOverride != override {
			t.Errorf("project %s: the task goes to %q on %q %q (override %v), want %q on %q %q (override %v)", project, r.BotID, r.Provider, r.Model, r.BotModelOverride, bot, provider, model, override)
		}
	}
	want("a", "main", "claude", "", false)
	want("b", "main", "codex", "small", true)
	h.ChooseBot(reviewer)
	want("b", "reviewer", "gemini", "", false)
}

func TestNewWorkspaceRunsOnTheAgentItNames(t *testing.T) {
	s := dispatchHome(t, mapBackend{}).app
	info := s.ServerInfo.GetUntracked()
	info.Features.BotSessions = true
	s.ServerInfo.Set(info)
	s.Bots.Bots.Set([]protocol.Bot{{ID: "main", IsPrimary: true, Provider: "claude"}})
	named := &protocol.SessionConfig{Provider: "codex"}
	req := protocol.CreateWorkspaceRequest{ProjectID: "a", InitialSession: named}
	s.giveToSessionBot(&req)
	if req.BotID != "main" || !req.InitialSession.BotModelOverride || named.BotModelOverride {
		t.Errorf("a named agent: %+v, %+v", req, *req.InitialSession)
	}
	req = protocol.CreateWorkspaceRequest{ProjectID: "a", InitialSession: &protocol.SessionConfig{}}
	s.giveToSessionBot(&req)
	if req.BotID != "main" || req.InitialSession.BotModelOverride {
		t.Errorf("no agent named: %+v, %+v", req, *req.InitialSession)
	}
}

// A computer the user chooses takes the next task, whatever the daemon would have chosen, and only that one.
func TestHomeSendsATaskToAChosenComputer(t *testing.T) {
	h := dispatchHome(t, mapBackend{})
	s := h.app
	s.HubHosts.Set([]protocol.ConnectedHost{{ID: "host-build", ServerID: "kaji-build"}})
	s.ServerInfo.Set(protocol.ServerInfoPayload{ServerID: "kaji-laptop", Features: protocol.ServerFeatures{Placement: true}})
	s.Projects.Set([]protocol.Project{{ID: "a", Name: "Atlas", Path: "/a", IsGitRepo: true}})
	h.SetProject("a")
	h.SetDraft("Say hello")

	h.SendTo("kaji-laptop")
	if h.Placed() || h.Target() != "" {
		t.Errorf("a task for this computer is passed on to %q", h.Target())
	}
	h.Count.Set(3)
	h.SendTo("kaji-build")
	if !h.Placed() || h.Target() != "kaji-build" || !h.Worktree.GetUntracked() || h.Count.GetUntracked() != 1 {
		t.Errorf("the task is passed on %v to %q, with a worktree %v, %d times", h.Placed(), h.Target(), h.Worktree.GetUntracked(), h.Count.GetUntracked())
	}
	r, ok := h.takeDispatch()
	if !ok || !r.Automatic || r.Target != "kaji-build" {
		t.Fatalf("dispatch = %+v, %v", r, ok)
	}
	if h.Target() != "" || !h.Automatic.GetUntracked() {
		t.Errorf("the choice stays for the next task: %q, automatic %v", h.Target(), h.Automatic.GetUntracked())
	}
	if !h.RestoreDispatch(r.Key) || h.Target() != "kaji-build" {
		t.Errorf("the task was restored for %q", h.Target())
	}
	h.SetAutomatic(true)
	if !h.Placed() || h.Target() != "" {
		t.Errorf("an automatic task goes to %q", h.Target())
	}
}

// The projects of other computers are offered where this one has no clone, each repository once, and a computer that no task can be passed on to is still chosen with a project of its own.
func TestHomeProjectsOfOtherComputers(t *testing.T) {
	h := dispatchHome(t, mapBackend{})
	s := h.app
	now := time.Now()
	remote := func(id string, status RemoteHostStatus, projects ...protocol.Project) RemoteHost {
		return RemoteHost{ID: id, Name: id, ServerID: "kaji-" + id, Hub: true, Status: status, Projects: projects}
	}
	books := protocol.Project{ID: "p1", Name: "Books", Path: "/srv/books", IsGitRepo: true, RemoteURL: "https://github.com/me/books.git"}
	studio := remote("studio", RemoteOnline, protocol.Project{ID: "p1", Name: "Atlas", Path: "/srv/atlas", RemoteURL: "git@github.com:me/atlas.git"}, books, protocol.Project{ID: "p9", Name: "Notes", Path: "/srv/notes"})
	studio.Workspaces = []protocol.Workspace{{ID: "w", ProjectID: "p9", UpdatedAt: now}}
	studio.Projects[1].ID = "p2"
	build := remote("build", RemoteOnline, books)
	build.Workspaces = []protocol.Workspace{{ID: "w", ProjectID: "p1", UpdatedAt: now.Add(-time.Hour)}}
	s.RemoteSessions.Set(map[string]RemoteHost{"studio": studio, "build": build, "attic": remote("attic", RemoteOffline, protocol.Project{ID: "x", Name: "Lost"})})
	s.ServerInfo.Set(protocol.ServerInfoPayload{ServerID: "kaji-laptop"})
	s.Projects.Set([]protocol.Project{{ID: "a", Name: "Atlas", Path: "/a", IsGitRepo: true, RemoteURL: "https://github.com/me/atlas"}})

	list := func(query string) (keys []string) {
		for _, p := range h.ProjectsElsewhere(query) {
			keys = append(keys, p.Host+"/"+p.Project.Name)
		}
		return keys
	}
	if got := list(""); !slices.Equal(got, []string{"studio/Notes", "build/Books"}) {
		t.Errorf("projects elsewhere = %v", got)
	}
	if got := list("build boo"); !slices.Equal(got, []string{"build/Books"}) {
		t.Errorf("found %v", got)
	}

	h.SetProject("a")
	h.SetDraft("Say hello")
	h.SendTo("kaji-studio")
	if p := h.Project(); p.Path != "/srv/atlas" || h.Draft() != "Say hello" {
		t.Errorf("the task goes to %+v with the text %q", p, h.Draft())
	}
	if on, ok := h.Elsewhere(); !ok || on.ID != "studio" || h.Placed() {
		t.Errorf("it runs on %q, placed %v", on.ID, h.Placed())
	}
	r, ok := h.takeDispatch()
	if !ok || r.ProjectID != RemoteHostKey("studio", "p1") || r.ProjectName != "Atlas" || r.Automatic {
		t.Errorf("dispatch = %+v, %v", r, ok)
	}
	h.SendTo("kaji-laptop")
	if p := h.Project(); p == nil || p.ID != "a" {
		t.Errorf("back on this computer the project is %+v", p)
	}
	if h.CanSendTo("kaji-attic") || h.CanSendTo("") {
		t.Error("work can go to a computer that does not answer")
	}
}

func TestDispatchTypingBeforeProjectList(t *testing.T) {
	for _, existing := range []string{"empty", "draft", "attachment"} {
		t.Run(existing, func(t *testing.T) {
			h := dispatchHome(t, mapBackend{})
			projects := h.app.Projects.GetUntracked()
			switch existing {
			case "draft":
				h.SetDraft("Prior task")
			case "attachment":
				h.addAttachment(homeKey("local", h.Project()), protocol.SessionAttachment{Name: "notes.md", Path: "/a/notes.md"})
			}

			h.app.Projects.Set(nil)
			h.SetDispatchDraft("Review")
			h.app.Projects.Set(projects)
			switch existing {
			case "empty":
				if h.Draft() != "Review" || h.HasUnassigned() {
					t.Fatalf("draft at project arrival = %q", h.Draft())
				}
				h.SetDispatchDraft(h.Draft() + " this")
				h.app.Projects.Set([]protocol.Project{projects[1], projects[0]})
				if h.Draft() != "Review this" {
					t.Fatalf("draft after list update = %q", h.Draft())
				}
			case "draft":
				if h.Draft() != "Prior task" || !h.HasUnassigned() {
					t.Fatal("combined separate tasks without confirmation")
				}
			case "attachment":
				if h.Draft() != "" || len(h.Attachments()) != 1 || !h.HasUnassigned() {
					t.Fatal("combined a task with an unrelated attachment")
				}
			}
		})
	}
}

// TestARefusedArenaKeepsItsCode has a daemon refuse the arena of a task. The task that stays on the page says why in the app's words, and still leads to the settings that help.
func TestARefusedArenaKeepsItsCode(t *testing.T) {
	_, cl := startPairingDaemon(t)
	app, s, _ := startSurfaceApp(t)
	s.mu.Lock()
	s.client, s.clientHostID = cl, s.ActiveHostID.GetUntracked()
	s.mu.Unlock()
	h := s.Home
	repo := t.TempDir()
	if out, err := exec.Command("git", "-C", repo, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	launch := func(key, path, provider string) HomeDispatch {
		r := HomeDispatch{Key: key, HostID: s.ActiveHostID.GetUntracked(), Path: path, Text: "Compare two ways", Provider: provider, Count: 2}
		b := h.dispatches.GetUntracked().copy()
		b.Records = append(b.Records, r)
		h.save(b)
		h.launch(r, true)
		app.WaitUntil(20*time.Second, func() bool { return !h.Running(key) })
		b, i := h.lookup(key)
		if i < 0 {
			t.Fatalf("%s left the page", key)
		}
		return b.Records[i]
	}
	r := launch("plain", t.TempDir(), "demo")
	if got := h.DispatchError(r); r.Code != protocol.CheckoutErrNotGitRepo || !strings.HasPrefix(got, "This folder is not a Git repository.") {
		t.Errorf("an arena outside a repository says %q (%s)", got, r.Code)
	}
	r = launch("provider", repo, "nosuch")
	if got := h.DispatchError(r); got != "The computer does not have one of the chosen agents. Choose another one." || r.RepairTarget() != SettingsProviders {
		t.Errorf("an arena of an unknown provider says %q and leads to %q", got, r.RepairTarget())
	}
	r.Code, r.Error = "", client.ErrConnectionLost.Error()
	if got := h.DispatchError(r); got != "The connection was lost before the computer answered." {
		t.Errorf("a task whose answer was lost says %q", got)
	}
}

// TestWhatADaemonRefusesToCreateIsToldInTheUsersLanguage starts work in folders where a daemon cannot, with a key, as Home, the New workspace dialog and a pull request do.
func TestWhatADaemonRefusesToCreateIsToldInTheUsersLanguage(t *testing.T) {
	_, cl := startPairingDaemon(t)
	app, s, _ := startSurfaceApp(t)
	app.SetEnvironment(core.Environment{Locale: "ja", Idiom: core.IdiomDesktop})
	app.Settle()
	s.mu.Lock()
	s.client, s.clientHostID = cl, s.ActiveHostID.GetUntracked()
	s.mu.Unlock()
	m, h, plain := locales.In("ja"), s.Home, t.TempDir()
	r := HomeDispatch{Key: "plain", HostID: s.ActiveHostID.GetUntracked(), Path: plain, Text: "Fix the build", Provider: "demo", Worktree: true, Count: 1}
	b := h.dispatches.GetUntracked().copy()
	b.Records = append(b.Records, r)
	h.save(b)
	h.launch(r, true)
	app.WaitUntil(20*time.Second, func() bool { return !h.Running(r.Key) })
	b, i := h.lookup(r.Key)
	if i < 0 {
		t.Fatal("the task left the page")
	}
	if got := h.DispatchError(b.Records[i]); got != m.CheckoutNotGitRepo() {
		t.Errorf("a task in a folder without a repository says %q (%s)", got, b.Records[i].Code)
	}
	s.CreateWorkspaceInPane(protocol.CreateWorkspaceRequest{Cwd: filepath.Join(plain, "gone")}, "", nil)
	app.WaitFor("text:"+m.CheckoutFolderGone(), 20*time.Second)
	s.Workspaces.Set([]protocol.Workspace{{ID: "plain", Cwd: plain}})
	s.SelectedWorkspaceID.Set("plain")
	app.Settle()
	s.StartWorkspaceFromPR(protocol.PullRequestInfo{Number: 7, Title: "Rocket"})
	app.WaitFor("text:"+m.CheckoutNotGitRepo(), 20*time.Second)
}

func TestPhoneSaysThatATaskDidNotStart(t *testing.T) {
	app, s := startDictationWithToasts(t)
	s.Projects.Set([]protocol.Project{{ID: "a", Name: "Atlas", Path: "/a"}})
	s.Home.SetDraft("Fix the build")
	r, ok := s.Home.takeDispatch()
	if !ok {
		t.Fatal("missing record")
	}
	r.ProjectID = RemoteHostKey("gone", "a")
	s.Home.launch(r, false)
	app.WaitUntil(5*time.Second, func() bool { return !s.Home.Running(r.Key) })
	app.Settle()
	if b, i := s.Home.lookup(r.Key); i < 0 || b.Records[i].Error == "" {
		t.Fatal("the task that did not start is not kept")
	}
	app.Find("text:Not connected to a daemon")
}

// What keeps a task from a host is said while it waits, and not any more once it has one.
func TestDispatchSaysWhatItWaitsFor(t *testing.T) {
	h := dispatchHome(t, mapBackend{})
	h.app.Projects.Set([]protocol.Project{{ID: "a", Name: "Atlas", Path: "/a", IsGitRepo: true}})
	h.SetProject("a")
	h.SetDraft("Say hello")
	r, ok := h.takeDispatch()
	if !ok {
		t.Fatal("nothing to dispatch")
	}
	h.placing(r.Key, "Queued until a host has room")
	if got := h.DispatchWait(r.Key); got != "" {
		t.Fatalf("a task that is not on its way waits for %q", got)
	}
	h.running.Set(map[string]bool{r.Key: true})
	h.placing(r.Key, "Queued until a host has room")
	if got := h.DispatchWait(r.Key); got != "Queued until a host has room" {
		t.Fatalf("the task waits for %q", got)
	}
	h.progress(protocol.CreationSnapshot{IdempotencyKey: r.Key, Kind: protocol.CreationKindWorkspace, Revision: 1, Phase: protocol.CreationWorkspaceReady})
	if got := h.DispatchWait(r.Key); got != "" {
		t.Fatalf("the task has a host and still waits for %q", got)
	}
}
