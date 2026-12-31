//go:build !js

package screens

import (
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/mcpview"
	"github.com/yldm-ai/kaji/apps/internal/ui/secretsview"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestSchedulesAndWorkflowsSaveOnce presses the button again before the host has answered.
func TestSchedulesAndWorkflowsSaveOnce(t *testing.T) {
	for _, c := range []struct {
		name, kind, open, submit string
		page                     func(*core.Scope, *state.AppState) (core.Node, core.Node)
		fill                     func(*fakehost.App)
	}{
		{"schedule", protocol.MsgScheduleCreateReq, "id:schedules-new-btn", "id:sched-create-submit", schedulesTab, func(r *fakehost.App) {
			r.Type("id:sched-name", "Morning")
			r.Type("id:sched-prompt", "Read the logs")
		}},
		{"workflow", protocol.MsgWorkflowSaveReq, "id:workflow-new-btn", "id:workflow-save-btn", workflowsTab, func(*fakehost.App) {}},
	} {
		t.Run(c.name, func(t *testing.T) {
			// answer gives the host's next answer, "" when it saves.
			answer := make(chan string)
			r := fakehost.Start(t, func(h *fakehost.Host) {
				h.Always(protocol.MsgScheduleListReq, []protocol.Schedule{{ID: "other", Name: "Other"}})
				h.Always(protocol.MsgWorkflowListReq, []protocol.WorkflowSpec{{ID: "other", Name: "Other"}})
				h.Answer(c.kind, func(json.RawMessage) (any, string) {
					if refusal := <-answer; refusal != "" {
						return nil, refusal
					}
					return map[string]any{"id": "new", "name": "Morning"}, ""
				})
			}, func(cx *core.Scope, s *state.AppState) core.Node {
				actions, body := c.page(cx, s)
				return core.Group{actions, body}
			})
			r.WaitFor(c.open, 5*time.Second)
			r.Press(c.open)
			r.WaitFor(c.submit, 5*time.Second)
			c.fill(r)
			r.Press(c.submit)
			r.Press(c.submit)
			r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(c.kind)) > 0 })
			answer <- "the disk is full"
			r.WaitFor("text:the disk is full", 5*time.Second)
			if n := len(r.Host.Got(c.kind)); n != 1 {
				t.Fatalf("two presses saved %d times", n)
			}
			// A refusal leaves the form to try again.
			r.Press(c.submit)
			answer <- ""
			r.WaitForGone(c.submit, 5*time.Second)
			if n := len(r.Host.Got(c.kind)); n != 2 {
				t.Fatalf("saved %d times, want the refused one and the one after it", n)
			}
		})
	}
}

// TestPluginSettingsKeepWhatWasSaved saves the form only once it shows what the host has, as saving replaces all of it.
func TestPluginSettingsKeepWhatWasSaved(t *testing.T) {
	plugin := protocol.PluginManifest{ID: "deploy", Name: "Deploy", Settings: []protocol.PluginSettingField{{Key: "region", Label: "Region"}, {Key: "account", Label: "Account"}}}
	start := func(t *testing.T, load func(json.RawMessage) (any, string)) *fakehost.App {
		r := fakehost.Start(t, func(h *fakehost.Host) {
			h.Always(protocol.MsgPluginListReq, []protocol.PluginManifest{plugin})
			h.Answer(protocol.MsgPluginSettingsGetReq, load)
		}, func(cx *core.Scope, s *state.AppState) core.Node {
			return core.Show{When: func() bool { return s.ConnStatus.Get() == "connected" && len(s.Plugins.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
				return pluginSettingsForm(cx, s, plugin.ID, func() {})
			}}
		})
		r.WaitFor("id:plugin-setting-region", 5*time.Second)
		return r
	}
	t.Run("slow", func(t *testing.T) {
		answer := make(chan struct{})
		r := start(t, func(json.RawMessage) (any, string) {
			<-answer
			return map[string]any{"region": "east", "account": "main"}, ""
		})
		r.Type("id:plugin-setting-region", "west")
		if r.Enabled("id:plugin-settings-save-btn") {
			t.Error("the form can be saved before it knows the account that is set")
		}
		close(answer)
		r.WaitUntil(5*time.Second, func() bool { return r.Find("id:plugin-setting-account").Text == "main" })
		r.Press("id:plugin-settings-save-btn")
		r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgPluginSettingsSetReq)) == 1 })
		var saved struct {
			Values map[string]any `json:"values"`
		}
		if err := json.Unmarshal(r.Host.Got(protocol.MsgPluginSettingsSetReq)[0], &saved); err != nil {
			t.Fatal(err)
		}
		if saved.Values["region"] != "west" || saved.Values["account"] != "main" {
			t.Errorf("saved %v", saved.Values)
		}
	})
	t.Run("failed", func(t *testing.T) {
		r := start(t, func(json.RawMessage) (any, string) { return nil, "the settings cannot be read" })
		r.WaitFor("text:the settings cannot be read", 5*time.Second)
		if r.Enabled("id:plugin-settings-save-btn") {
			t.Error("the form can be saved without the settings the host has")
		}
	})
}

// TestAccessRowsFollowTheHost reads the lists again while their rows are on screen.
func TestAccessRowsFollowTheHost(t *testing.T) {
	owner, err := protocol.PresetPermissions(protocol.PresetOwner)
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := protocol.PresetPermissions(protocol.PresetViewer)
	if err != nil {
		t.Fatal(err)
	}
	device := protocol.AccessPrincipal{ID: "tablet", Name: "Tablet", Permissions: viewer}
	agent := protocol.AccessPrincipal{ID: "agent", Name: "Agent", Kind: protocol.PrincipalKindMCPClient, Permissions: viewer}
	client := protocol.ConnectedClient{SessionID: "one", PrincipalName: "Tablet", Permissions: viewer}
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgAccessPrincipalsListReq, []protocol.AccessPrincipal{device, agent})
		h.Always(protocol.MsgDaemonClientsListReq, protocol.ConnectedClientsSnapshot{Sessions: []protocol.ConnectedClient{client}})
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		return core.Show{When: func() bool { return s.ConnStatus.Get() == "connected" }, Then: func(cx *core.Scope) core.Node {
			s.ServerInfo.Update(func(info protocol.ServerInfoPayload) protocol.ServerInfoPayload {
				info.Access = &protocol.SessionAccess{Permissions: owner}
				return info
			})
			return settingsAccess(cx, s)
		}}
	})
	r.WaitFor("id:access-device-tablet >> text:Offline", 5*time.Second)
	r.WaitFor("id:access-mcp-client-agent", 5*time.Second)
	r.WaitFor("id:access-client-one", 5*time.Second)

	past := time.Now().Add(-time.Hour)
	device.Online, device.Name, agent.ExpiresAt, client.PrincipalName = true, "Kitchen tablet", &past, "Kitchen tablet"
	r.Host.Always(protocol.MsgAccessPrincipalsListReq, []protocol.AccessPrincipal{device, agent})
	r.Host.Always(protocol.MsgDaemonClientsListReq, protocol.ConnectedClientsSnapshot{Sessions: []protocol.ConnectedClient{client}})
	// Closing the dialog of an outside agent reads the lists again.
	r.State.MCPClientDialogOpen.Set(true)
	r.Settle()
	r.State.MCPClientDialogOpen.Set(false)
	r.WaitFor("id:access-device-tablet >> text:Online", 5*time.Second)
	r.WaitFor("id:access-device-tablet >> text:Kitchen tablet", 5*time.Second)
	r.WaitFor("id:access-mcp-client-agent >> text:Expired", 5*time.Second)
	r.WaitFor("id:access-client-one >> text:Kitchen tablet", 5*time.Second)
}

// TestProviderRowFollowsAnUpdate changes the program's version while its row is on screen.
func TestProviderRowFollowsAnUpdate(t *testing.T) {
	r := fakehost.Start(t, nil, settingsProviders)
	version := func(v string) {
		list := []protocol.ProviderSnapshotEntry{{Provider: "codex", Label: "Codex", Enabled: true, Status: protocol.ProviderStatusReady, BinaryPath: "/opt/bin/codex", Version: v}}
		r.State.Providers.Set(list)
		r.Settle()
	}
	version("1.0.0")
	r.WaitFor("id:provider-row-codex >> text:1.0.0", 5*time.Second)
	version("1.1.0")
	r.WaitFor("id:provider-row-codex >> text:1.1.0", 5*time.Second)
}

// TestRefusedRemovalsSaySo removes a thing the host keeps.
func TestRefusedRemovalsSaySo(t *testing.T) {
	for _, c := range []struct {
		name, kind, press string
		page              func(*core.Scope, *state.AppState) core.Node
	}{
		{"profile", protocol.MsgProfileDeleteReq, "label:Delete", settingsProfilesAndSkills},
		{"tunnel", protocol.MsgTunnelStopReq, "text:Stop tunnel", settingsTunnelsAndHub},
		{"host", protocol.MsgHubRemoveReq, "label:Delete", settingsTunnelsAndHub},
		{"device", protocol.MsgPushUnregisterReq, "label:Delete", settingsTunnelsAndHub},
		{"run", protocol.MsgWorkflowCancelReq, "text:Cancel", func(cx *core.Scope, s *state.AppState) core.Node {
			_, body := workflowsTab(cx, s)
			return body
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := fakehost.Start(t, func(h *fakehost.Host) {
				switch c.name {
				case "profile":
					h.Always(protocol.MsgProfileListReq, []protocol.SessionProfile{{ID: "p", Name: "Reviewer", Provider: "codex"}})
				case "tunnel":
					h.Always(protocol.MsgTunnelStatusReq, []protocol.TunnelStatus{{Provider: "cloudflared", Installed: true, Running: true}})
				case "host":
					h.Always(protocol.MsgHubHostsReq, []protocol.ConnectedHost{{ID: "h", Name: "Studio", URL: "ws://127.0.0.1:1/ws"}})
				case "device":
					h.Always(protocol.MsgPushListReq, []protocol.PushDevice{{Token: "device", Platform: "web", DeviceName: "Tablet"}})
				case "run":
					h.Always(protocol.MsgWorkflowListReq, []protocol.WorkflowSpec{{ID: "w", Name: "Release"}})
					h.Always(protocol.MsgWorkflowRunsReq, []protocol.WorkflowRun{{ID: "r", WorkflowID: "w", Name: "Release", Status: "running"}})
				}
				h.Answer(c.kind, func(json.RawMessage) (any, string) { return nil, "the host says no" })
			}, func(cx *core.Scope, s *state.AppState) core.Node { return c.page(cx, s) })
			r.State.RefreshTunnelsAndHub()
			r.State.RefreshWorkflows()
			r.WaitFor(c.press, 5*time.Second)
			r.Press(c.press)
			if c.name == "host" {
				// Its credential goes with it, so it asks first.
				r.WaitFor("id:hub-host-remove-ask-go", 5*time.Second)
				r.Press("id:hub-host-remove-ask-go")
			}
			r.WaitFor("text:the host says no", 5*time.Second)
		})
	}
}

// startScoped mounts section for the project a signal names, on a host that lists what list says for each project.
func startScoped(t *testing.T, kind string, list func(project string) any, section func(cx *core.Scope, s *state.AppState, project func() string) core.Node) (*fakehost.App, *core.Signal[protocol.Project]) {
	t.Helper()
	owner, err := protocol.PresetPermissions(protocol.PresetOwner)
	if err != nil {
		t.Fatal(err)
	}
	var project *core.Signal[protocol.Project]
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Answer(kind, func(raw json.RawMessage) (any, string) {
			var req struct {
				ScopeID string `json:"scopeId"`
			}
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err.Error()
			}
			return list(req.ScopeID), ""
		})
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		project = core.NewSignalFunc(cx, protocol.Project{ID: "one"}, nil)
		return core.Show{When: func() bool { return s.ConnStatus.Get() == "connected" }, Then: func(cx *core.Scope) core.Node {
			s.ServerInfo.Update(func(info protocol.ServerInfoPayload) protocol.ServerInfoPayload {
				info.Access = &protocol.SessionAccess{Permissions: owner}
				return info
			})
			return section(cx, s, func() string { return project.Get().ID })
		}}
	})
	return r, project
}

// TestSecretFormKeepsToItsProject chooses another project while a secret is being typed, and has the first project's list arrive after the second's.
func TestSecretFormKeepsToItsProject(t *testing.T) {
	late := make(chan struct{})
	r, project := startScoped(t, protocol.MsgSecretListReq, func(project string) any {
		if project == "one" {
			<-late
		}
		return protocol.SecretListResponse{Secrets: []protocol.SecretInfo{{Name: "OF_" + strings.ToUpper(project), Scope: protocol.SecretScopeProject, ScopeID: project}}}
	}, func(cx *core.Scope, s *state.AppState, project func() string) core.Node {
		return secretsview.Section(cx, s, secretsview.Options{TestID: "secrets", Scope: protocol.SecretScopeProject, ScopeID: project})
	})
	r.Press("id:secrets-add")
	r.WaitFor("id:secrets-name", 3*time.Second)
	r.Type("id:secrets-name", "API_TOKEN")
	r.Type("id:secrets-value", "for the first project")
	// The host sending the same project again is no other project.
	project.Set(protocol.Project{ID: "one", Name: "One"})
	r.Settle()
	if !r.Exists("id:secrets-name") || r.Find("id:secrets-name").Text != "API_TOKEN" {
		t.Fatal("a refresh took the secret being typed")
	}

	project.Set(protocol.Project{ID: "two"})
	r.WaitFor("id:secrets-row-OF_TWO", 5*time.Second)
	if r.Exists("id:secrets-name") {
		t.Error("the secret typed for the first project is about to be saved in the second")
	}
	close(late)
	// Its answer comes after the late ones, which were let go before it was asked.
	if _, err := r.State.Client().ListSecrets(t.Context(), protocol.SecretScopeProject, "three"); err != nil {
		t.Fatal(err)
	}
	r.Settle()
	if r.Exists("id:secrets-row-OF_ONE") || !r.Exists("id:secrets-row-OF_TWO") {
		t.Error("the second project lists the secrets of the first")
	}
}

// TestMcpFormOutlivesARefresh has the host send its projects and its own description again while a server is being written, and then another project chosen.
func TestMcpFormOutlivesARefresh(t *testing.T) {
	r, project := startScoped(t, protocol.MsgMcpServerListReq, func(project string) any {
		return protocol.McpServerListResponse{Servers: []protocol.SharedMcpServer{{Name: "of-" + project, Scope: protocol.SecretScopeProject, ScopeID: project}}}
	}, func(cx *core.Scope, s *state.AppState, project func() string) core.Node {
		return mcpview.Section(cx, s, mcpview.Options{TestID: "mcp", Title: func() string { return "Servers" }, Scope: protocol.SecretScopeProject, ScopeID: project})
	})
	r.Press("id:mcp-add")
	r.WaitFor("id:mcp-name", 3*time.Second)
	r.Type("id:mcp-name", "docs")
	project.Set(protocol.Project{ID: "one", Name: "One"})
	r.Settle()
	r.State.ServerInfo.Update(func(info protocol.ServerInfoPayload) protocol.ServerInfoPayload {
		info.Hostname = "Studio"
		return info
	})
	r.Settle()
	if !r.Exists("id:mcp-name") || r.Find("id:mcp-name").Text != "docs" {
		t.Fatal("a refresh took the server being written")
	}
	project.Set(protocol.Project{ID: "two"})
	r.WaitFor("id:mcp-row-of-two", 5*time.Second)
	if r.Exists("id:mcp-name") {
		t.Error("the server written for the first project is about to be saved in the second")
	}
}

// startMcp is the section of the MCP servers of a project that has none.
func startMcp(t *testing.T) *fakehost.App {
	t.Helper()
	r, _ := startScoped(t, protocol.MsgMcpServerListReq, func(string) any { return protocol.McpServerListResponse{} }, func(cx *core.Scope, s *state.AppState, project func() string) core.Node {
		return mcpview.Section(cx, s, mcpview.Options{TestID: "mcp", Title: func() string { return "Servers" }, Scope: protocol.SecretScopeProject, ScopeID: project})
	})
	return r
}

// TestPastedMcpServersKeepWhatWasRefused saves three servers at once, of which the host takes one.
func TestPastedMcpServersKeepWhatWasRefused(t *testing.T) {
	const pasted = `{"mcpServers": {"docs": {"url": "https://docs.example/mcp"}, "files": {"command": "files-mcp"}, "wiki": {"url": "https://wiki.example/mcp"}}}`
	r := startMcp(t)
	r.Host.Answer(protocol.MsgMcpServerSetReq, func(req json.RawMessage) (any, string) {
		if strings.Contains(string(req), `"files"`) {
			return protocol.McpServerSetResponse{}, ""
		}
		return nil, "the disk is full"
	})
	r.WaitFor("id:mcp-add", 5*time.Second)
	r.Press("id:mcp-add")
	r.WaitFor("id:mcp-name", 3*time.Second)
	r.Type("id:mcp-target", pasted)
	r.Press("id:mcp-save")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgMcpServerSetReq)) == 3 })
	r.WaitUntil(5*time.Second, func() bool { return len(r.Query("text:/the disk is full/")) == 2 })
	if !r.Exists("id:mcp-name") {
		t.Fatal("the servers the host refused are gone")
	}
	if got := r.Find("id:mcp-name").Text; got != "docs, wiki" {
		t.Errorf("the form keeps %q", got)
	}
	r.Press("id:mcp-save")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgMcpServerSetReq)) == 5 })
}

// TestSavedMcpServerClosesOnlyItsOwnForm cancels the form of a server on its way to the host and writes the next one.
func TestSavedMcpServerClosesOnlyItsOwnForm(t *testing.T) {
	saved := make(chan struct{})
	r := startMcp(t)
	r.Host.Answer(protocol.MsgMcpServerSetReq, func(json.RawMessage) (any, string) {
		<-saved
		return protocol.McpServerSetResponse{}, ""
	})
	write := func(name string) {
		r.WaitFor("id:mcp-add", 5*time.Second)
		r.Press("id:mcp-add")
		r.WaitFor("id:mcp-name", 3*time.Second)
		r.Type("id:mcp-name", name)
	}
	write("docs")
	r.Type("id:mcp-target", "https://docs.example/mcp")
	r.Press("id:mcp-save")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgMcpServerSetReq)) == 1 })
	r.Press("id:mcp-cancel")
	write("wiki")
	lists := len(r.Host.Got(protocol.MsgMcpServerListReq))
	close(saved)
	// The list is read again once the server is saved.
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgMcpServerListReq)) > lists })
	r.Settle()
	if !r.Exists("id:mcp-name") || r.Find("id:mcp-name").Text != "wiki" {
		t.Error("the answer about one server took the next one being written")
	}
}

// TestProjectDraftOutlivesARefresh has the host send the projects again while one is being changed.
func TestProjectDraftOutlivesARefresh(t *testing.T) {
	r := fakehost.Start(t, nil, func(cx *core.Scope, s *state.AppState) core.Node { return ProjectsScreen(cx, s, true) })
	projects := func() []protocol.Project {
		return []protocol.Project{{ID: "one", Name: "One", Path: "/one", SharedPaths: []string{"vendor"}}, {ID: "two", Name: "Two", Path: "/two"}}
	}
	r.State.Projects.Set(projects())
	r.State.SelectedProjID.Set("one")
	const field = "id:projects-shared-paths"
	r.WaitFor(field, 5*time.Second)
	r.Clear(field)
	r.Type(field, "node_modules, .venv")
	r.State.Projects.Set(projects())
	r.Settle()
	if got := r.Find(field).Text; got != "node_modules, .venv" {
		t.Errorf("after a refresh the field reads %q", got)
	}
	r.State.SelectedProjID.Set("two")
	r.Settle()
	if got := r.Find(field).Text; got != "" {
		t.Errorf("the second project starts with %q", got)
	}
}

// TestSavedProjectFollowsTheHostAgain saves texts with blanks around them, which another client changes afterwards.
func TestSavedProjectFollowsTheHostAgain(t *testing.T) {
	var kept atomic.Pointer[protocol.Project]
	kept.Store(&protocol.Project{ID: "kaji", Name: "kaji", Path: "/kaji"})
	r := fakehost.Start(t, func(h *fakehost.Host) {
		// The app reads the projects again after it saved one.
		h.Answer(protocol.MsgDirectoryChangesReq, func(json.RawMessage) (any, string) {
			return protocol.DirectoryChangesResponse{Mode: protocol.DirectoryModeSnapshot, Projects: []protocol.Project{*kept.Load()}}, ""
		})
		h.Answer(protocol.MsgProjectUpdateReq, func(raw json.RawMessage) (any, string) {
			var p protocol.Project
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err.Error()
			}
			kept.Store(&p)
			return p, ""
		})
	}, func(cx *core.Scope, s *state.AppState) core.Node { return ProjectsScreen(cx, s, true) })
	const setup, shared = "id:projects-setup", "id:projects-shared-paths"
	r.WaitFor(setup, 5*time.Second)
	r.Type(setup, "make ")
	r.Type(shared, "vendor,")
	r.Press("role:button Save >> nth=0")
	r.WaitUntil(5*time.Second, func() bool {
		list := r.State.Projects.GetUntracked()
		return len(list) == 1 && list[0].WorktreeSetup == "make"
	})
	r.Settle()
	saved := *kept.Load()
	saved.WorktreeSetup, saved.SharedPaths = "make deps", []string{"vendor", "node_modules"}
	kept.Store(&saved)
	r.State.Projects.Set([]protocol.Project{saved})
	r.Settle()
	if got := r.Find(setup).Text; got != "make deps" {
		t.Errorf("the setup of another client is not shown but %q", got)
	}
	if got := r.Find(shared).Text; got != "vendor, node_modules" {
		t.Errorf("the shared paths of another client are not shown but %q", got)
	}
}

// TestBoardSettingsFollowTheBoard leaves the settings of a board open while another board is chosen.
func TestBoardSettingsFollowTheBoard(t *testing.T) {
	boards := []protocol.Board{{ID: "main", ProjectID: "one", Name: "Main"}, {ID: "ideas", ProjectID: "one", Name: "Ideas"}}
	saved := make(chan protocol.Board, 4)
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgBoardListReq, protocol.BoardListResponse{Boards: boards})
		h.Answer(protocol.MsgBoardUpsertReq, func(raw json.RawMessage) (any, string) {
			var req protocol.BoardUpsertRequest
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err.Error()
			}
			saved <- req.Board
			return req.Board, ""
		})
	}, FleetBoardHeader)
	r.State.Projects.Set([]protocol.Project{{ID: "one", Name: "One", Path: "/one"}})
	r.State.Boards.ProjectID.Set("one")
	r.State.Boards.Load("one")
	r.WaitFor("id:board-settings", 5*time.Second)
	r.Press("id:board-settings")
	r.WaitFor("id:board-name", 3*time.Second)
	r.Clear("id:board-name")
	r.Type("id:board-name", "Main plan")
	// The host sending the same boards again is no other board.
	r.State.Boards.Load("one")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgBoardCardListReq)) == 4 })
	r.Settle()
	if got := r.Find("id:board-name").Text; got != "Main plan" {
		t.Errorf("a refresh turned the name being typed into %q", got)
	}
	r.State.Boards.BoardID.Set("ideas")
	r.Settle()
	if got := r.Find("id:board-name").Text; got != "Ideas" {
		t.Errorf("the settings of the second board show the name %q", got)
	}
	r.Press("id:board-settings-save")
	r.WaitForGone("id:board-settings-panel", 3*time.Second)
	r.WaitUntil(5*time.Second, func() bool { return len(saved) > 0 })
	if got := <-saved; got.ID != "ideas" || got.Name != "Ideas" {
		t.Errorf("saving under the second board changes %q to %q", got.ID, got.Name)
	}
}

// TestBoardSettingsStayUntilTheyAreSaved changes the name and the pause of a board, which the host first refuses.
func TestBoardSettingsStayUntilTheyAreSaved(t *testing.T) {
	board := protocol.Board{ID: "main", ProjectID: "one", Name: "Main"}
	refuse := make(chan bool, 1)
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgBoardListReq, protocol.BoardListResponse{Boards: []protocol.Board{board}})
		h.Answer(protocol.MsgBoardUpsertReq, func(raw json.RawMessage) (any, string) {
			if <-refuse {
				return nil, "the disk is full"
			}
			return board, ""
		})
	}, FleetBoardHeader)
	r.State.Projects.Set([]protocol.Project{{ID: "one", Name: "One", Path: "/one"}})
	r.State.Boards.ProjectID.Set("one")
	r.State.Boards.Load("one")
	r.WaitFor("id:board-settings", 5*time.Second)
	r.Press("id:board-settings")
	r.WaitFor("id:board-name", 3*time.Second)
	r.Clear("id:board-name")
	r.Type("id:board-name", "Main plan")
	r.Press("id:board-settings-save")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgBoardUpsertReq)) == 1 })
	refuse <- true
	r.WaitFor("text:the disk is full", 5*time.Second)
	r.Advance(time.Second)
	r.Settle()
	if !r.Exists("id:board-name") || r.Find("id:board-name").Text != "Main plan" {
		t.Fatal("the name that the host refused is gone")
	}
	r.Press("id:board-settings-save")
	refuse <- false
	r.WaitForGone("id:board-settings-panel", 5*time.Second)
}

// TestProjectRemovalAsks presses Remove project, thinks better of it, and then goes through with it.
func TestProjectRemovalAsks(t *testing.T) {
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgProjectRemoveReq, map[string]bool{"removed": true})
	}, func(cx *core.Scope, s *state.AppState) core.Node { return ProjectsScreen(cx, s, true) })
	r.State.Projects.Set([]protocol.Project{{ID: "one", Name: "One", Path: "/one"}, {ID: "two", Name: "Two", Path: "/two"}})
	r.State.SelectedProjID.Set("two")
	const remove, dialog = "role:button >> text:Remove project", "id:project-remove-dialog"
	r.WaitFor(remove, 5*time.Second)
	r.Press(remove)
	r.WaitFor(dialog+" >> text:Remove Two?", 5*time.Second)
	r.Press("id:project-remove-cancel")
	r.WaitForGone(dialog, 5*time.Second)
	if got := r.Host.Got(protocol.MsgProjectRemoveReq); len(got) != 0 {
		t.Fatalf("the project was removed without an answer: %s", got)
	}
	r.Press(remove)
	r.WaitFor(dialog, 5*time.Second)
	r.Press("id:project-remove-confirm")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgProjectRemoveReq)) == 1 })
	var req struct {
		ProjectID string `json:"projectId"`
	}
	if err := json.Unmarshal(r.Host.Got(protocol.MsgProjectRemoveReq)[0], &req); err != nil || req.ProjectID != "two" {
		t.Errorf("removed %q (%v), want two", req.ProjectID, err)
	}
}

// TestWorktreeDefaultsStayWithTheirComputer types a folder that a computer without a connection cannot take, and goes to another computer.
func TestWorktreeDefaultsStayWithTheirComputer(t *testing.T) {
	const folder = "id:settings-worktree-folder"
	r, s := startAway(t, func(cx *core.Scope, s *state.AppState) core.Node {
		return core.Group{worktreeDefaults(cx, s), ui.Button{TestID: "elsewhere", Text: "Elsewhere"}}
	})
	r.WaitFor(folder, 5*time.Second)
	r.Type(folder, "/one/trees")
	r.Press("id:elsewhere")
	r.Settle()
	r.Post(func() { s.ActiveHostID.Set("second") })
	r.Settle()
	if got := r.Find(folder).Text; got != "" {
		t.Errorf("the second computer shows the folder %q of the first", got)
	}
}

// TestAnAgentIsInstalledOnce installs an agent, whose button waits until the host has done it.
func TestAnAgentIsInstalledOnce(t *testing.T) {
	answer := make(chan struct{})
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgProvidersListReq, []protocol.ProviderSnapshotEntry{{Provider: "codex", Label: "Codex", Enabled: true, Status: protocol.ProviderStatusUnavailable, InstallCommand: "npm i -g codex"}})
		h.Answer(protocol.MsgProviderInstallReq, func(json.RawMessage) (any, string) {
			<-answer
			return map[string]string{"output": "added"}, ""
		})
	}, settingsProviders)
	r.WaitFor("id:provider-install-codex", 5*time.Second)
	r.Press("id:provider-install-codex")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgProviderInstallReq)) == 1 })
	r.Settle()
	if !r.Find("id:provider-install-codex").Props.Busy {
		t.Error("the button does not show that the agent is being installed")
		r.Press("id:provider-install-codex")
		r.Settle()
	}
	close(answer)
	r.WaitFor("text:/OK: codex/", 5*time.Second)
	if n := len(r.Host.Got(protocol.MsgProviderInstallReq)); n != 1 {
		t.Errorf("the agent was installed %d times", n)
	}
	r.WaitUntil(5*time.Second, func() bool { return !r.Find("id:provider-install-codex").Props.Busy })
}

// TestServiceFormsKeepWhatIsTypedWhileTheySave types on in the form of an agent's service before the host has saved it.
func TestServiceFormsKeepWhatIsTypedWhileTheySave(t *testing.T) {
	for _, c := range []struct {
		name, address, secret, save string
		form                        func(cx *core.Scope, s *state.AppState, saving *core.Signal[string], opened func() func() bool, failed func(string)) core.Node
	}{
		{"kaji agent", "id:kaji-agent-url", "id:kaji-agent-key", "id:kaji-agent-save", func(cx *core.Scope, s *state.AppState, saving *core.Signal[string], opened func() func() bool, failed func(string)) core.Node {
			return KajiAgentServiceForm(cx, s, protocol.KajiAgentProviderID, saving, opened, failed)
		}},
		{"nsgo bot", "id:nsgo-bot-address", "id:nsgo-bot-access", "id:nsgo-bot-save", func(cx *core.Scope, s *state.AppState, saving *core.Signal[string], opened func() func() bool, failed func(string)) core.Node {
			return nsgoBotForm(cx, s, "nsgo-bot", saving, opened, failed)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			answer := make(chan struct{})
			r := fakehost.Start(t, func(h *fakehost.Host) {
				h.Always(protocol.MsgDaemonConfigGetReq, protocol.DaemonConfig{})
				h.Answer(protocol.MsgDaemonConfigSetReq, func(sent json.RawMessage) (any, string) { <-answer; return sent, "" })
			}, func(cx *core.Scope, s *state.AppState) core.Node {
				return c.form(cx, s, core.NewSignal(cx, ""), func() func() bool { return func() bool { return true } }, func(string) {})
			})
			r.WaitFor(c.address, 5*time.Second)
			r.Type(c.address, "https://one.example")
			r.Type(c.secret, "first")
			save := func(n int) {
				t.Helper()
				r.WaitUntil(5*time.Second, func() bool { return r.Enabled(c.save) })
				r.Press(c.save)
				r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgDaemonConfigSetReq)) == n })
			}
			save(1)
			r.Type(c.address, "/v2")
			r.Type(c.secret, "-changed")
			answer <- struct{}{}
			r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgProviderRefreshReq)) == 1 })
			r.Settle()
			if got := r.Find(c.address).Text; got != "https://one.example/v2" {
				t.Errorf("the address typed on reads %q", got)
			}
			if got := r.Find(c.secret).Text; got == "" {
				t.Error("the secret typed on is gone")
			}
			save(2)
			if sent := string(r.Host.Got(protocol.MsgDaemonConfigSetReq)[1]); !strings.Contains(sent, "https://one.example/v2") || !strings.Contains(sent, "first-changed") {
				t.Errorf("saved %s", sent)
			}
			answer <- struct{}{}
			r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgProviderRefreshReq)) == 2 })
			r.Settle()
			if got := r.Find(c.secret).Text; got != "" {
				t.Errorf("the secret that the host has still reads %q", got)
			}
		})
	}
}
