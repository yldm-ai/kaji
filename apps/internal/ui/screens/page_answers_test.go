//go:build !js

package screens

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/system/windowshot"
	companydata "github.com/yldm-ai/kaji/apps/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestWorkflowWithoutSourceIsNotEdited has a workflow made without YAML below one that has it. Its editor would hold the other one and save over it.
func TestWorkflowWithoutSourceIsNotEdited(t *testing.T) {
	list := []protocol.WorkflowSpec{{ID: "nightly", Name: "Nightly", YAMLSource: "name: Nightly\n"}, {ID: "made", Name: "Made by a session"}}
	r := fakehost.Start(t, func(h *fakehost.Host) { h.Always(protocol.MsgWorkflowListReq, list) }, func(cx *core.Scope, s *state.AppState) core.Node {
		_, body := workflowsTab(cx, s)
		return body
	})
	r.State.Workflows.Set(list)
	r.WaitFor("id:wf-run-made", 5*time.Second)
	if !r.Enabled("role:button YAML Workflow Editor >> nth=0") {
		t.Error("a workflow with YAML cannot be edited")
	}
	if r.Enabled("role:button YAML Workflow Editor >> nth=1") {
		t.Error("a workflow without YAML opens the editor of another one")
	}
}

func startPluginForm(t *testing.T, plugin protocol.PluginManifest, ready func(*fakehost.Host)) *fakehost.App {
	t.Helper()
	return fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgPluginListReq, []protocol.PluginManifest{plugin})
		ready(h)
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		return core.Show{When: func() bool { return s.ConnStatus.Get() == "connected" && len(s.Plugins.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
			return pluginSettingsForm(cx, s, plugin.ID, func() {})
		}}
	})
}

// TestPluginSettingsAreReadAgain has the host fail to read the settings of a plugin once.
func TestPluginSettingsAreReadAgain(t *testing.T) {
	r := startPluginForm(t, protocol.PluginManifest{ID: "deploy", Name: "Deploy", Settings: []protocol.PluginSettingField{{Key: "region"}}}, func(h *fakehost.Host) {
		refuseOnce(h, protocol.MsgPluginSettingsGetReq, map[string]any{"region": "east"})
	})
	r.WaitFor("text:the disk is full", 5*time.Second)
	if !r.Exists("id:plugin-settings-retry") {
		t.Fatal("the settings cannot be read again")
	}
	r.Press("id:plugin-settings-retry")
	r.WaitUntil(5*time.Second, func() bool { return r.Enabled("id:plugin-settings-save-btn") })
	if got := r.Find("id:plugin-setting-region").Text; got != "east" {
		t.Errorf("the region is %q", got)
	}
	if r.Exists("id:plugin-settings-retry") {
		t.Error("the settings are there and still offered to be read again")
	}
}

// TestPluginSettingsStayWithTheirComputer goes to another computer with the same plugin while the settings and the details of the first one's are open.
func TestPluginSettingsStayWithTheirComputer(t *testing.T) {
	plugin := protocol.PluginManifest{ID: "deploy", Name: "Deploy", Settings: []protocol.PluginSettingField{{Key: "token", Type: "secret"}}}
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgPluginListReq, []protocol.PluginManifest{plugin})
		h.Always(protocol.MsgPluginSettingsGetReq, map[string]any{"token": "of the first"})
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		return core.Show{When: func() bool { return len(s.Plugins.Get()) > 0 }, Then: func(cx *core.Scope) core.Node { return settingsPlugins(cx, s) }}
	})
	r.WaitFor("id:plugin-settings-deploy", 5*time.Second)
	r.Press("id:plugin-detail-btn-deploy")
	r.WaitFor("id:plugin-detail-deploy", 3*time.Second)
	r.Press("id:plugin-settings-deploy")
	r.WaitUntil(5*time.Second, func() bool { return r.Enabled("id:plugin-settings-save-btn") })

	r.Post(func() { r.State.ActiveHostID.Set("second") })
	r.Settle()
	if r.Exists("id:plugin-settings-save-btn") {
		t.Error("the settings of the first computer can be saved on the second")
	}
	if r.Exists("id:plugin-detail-deploy") {
		t.Error("the output of the first computer's plugin shows for the second")
	}
	r.Press("id:plugin-settings-deploy")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgPluginSettingsGetReq)) == 2 })
}

// TestPluginPathOfAnotherComputerStaysOut has the first computer answer with its path only after the same plugin was opened on the second.
func TestPluginPathOfAnotherComputerStaysOut(t *testing.T) {
	asked, answer := make(chan struct{}, 4), make(chan struct{})
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgPluginListReq, []protocol.PluginManifest{{ID: "deploy", Name: "Deploy", Source: "builtin", Metadata: map[string]string{"hasSettings": "true"}}})
		first := true
		h.Answer(protocol.MsgPluginSettingsGetReq, func(json.RawMessage) (any, string) {
			if !first {
				return map[string]any{}, ""
			}
			first = false
			asked <- struct{}{}
			<-answer
			return map[string]any{"binaryPath": "/first/deploy"}, ""
		})
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		return core.Show{When: func() bool { return len(s.Plugins.Get()) > 0 }, Then: func(cx *core.Scope) core.Node { return settingsPlugins(cx, s) }}
	})
	r.WaitFor("id:plugin-settings-deploy", 5*time.Second)
	r.Press("id:plugin-settings-deploy")
	<-asked
	r.Post(func() { r.State.ActiveHostID.Set("second") })
	r.Settle()
	r.Press("id:plugin-settings-deploy")
	r.WaitFor("id:plugin-settings-binary-input", 3*time.Second)
	close(answer)
	for range 20 {
		time.Sleep(50 * time.Millisecond)
		r.Settle()
		if got := r.Find("id:plugin-settings-binary-input").Text; got != "" {
			t.Fatalf("the form of the second computer holds %q of the first", got)
		}
	}
}

// TestWorkflowEditorStaysWithItsComputer goes to another computer while a workflow of the first is edited, and while a new one is written, which belongs to neither yet.
func TestWorkflowEditorStaysWithItsComputer(t *testing.T) {
	list := []protocol.WorkflowSpec{{ID: "nightly", Name: "Nightly", YAMLSource: "name: Nightly\n", Paused: true}}
	r := fakehost.Start(t, func(h *fakehost.Host) { h.Always(protocol.MsgWorkflowListReq, list) }, func(cx *core.Scope, s *state.AppState) core.Node {
		actions, body := workflowsTab(cx, s)
		return core.Group{actions, body}
	})
	r.Post(func() { r.State.Workflows.Set(list) })
	r.WaitFor("role:button YAML Workflow Editor", 5*time.Second)
	r.Press("role:button YAML Workflow Editor")
	r.WaitFor("id:workflow-save-btn", 3*time.Second)
	r.Post(func() { r.State.ActiveHostID.Set("second") })
	r.WaitForGone("id:workflow-save-btn", 3*time.Second)

	r.Press("id:workflow-new-btn")
	r.WaitFor("id:workflow-save-btn", 3*time.Second)
	r.Post(func() { r.State.ActiveHostID.Set("third") })
	r.Settle()
	if !r.Exists("id:workflow-save-btn") {
		t.Error("a new workflow is lost")
	}
}

// TestPluginNumberIsANumber types words into a number of a plugin's settings, then a number, then nothing.
func TestPluginNumberIsANumber(t *testing.T) {
	r := startPluginForm(t, protocol.PluginManifest{ID: "deploy", Name: "Deploy", Settings: []protocol.PluginSettingField{{Key: "limit", Label: "Limit", Type: "number"}}}, func(h *fakehost.Host) {
		h.Always(protocol.MsgPluginSettingsGetReq, map[string]any{})
	})
	save := func(text string) (values map[string]any) {
		sent := len(r.Host.Got(protocol.MsgPluginSettingsSetReq))
		r.Clear("id:plugin-setting-limit")
		if text != "" {
			r.Type("id:plugin-setting-limit", text)
		}
		r.Press("id:plugin-settings-save-btn")
		r.WaitUntil(5*time.Second, func() bool {
			return len(r.Host.Got(protocol.MsgPluginSettingsSetReq)) > sent || r.Exists(`text:Limit: "ten"`)
		})
		got := r.Host.Got(protocol.MsgPluginSettingsSetReq)
		if len(got) == sent {
			return nil
		}
		var req struct {
			Values map[string]any `json:"values"`
		}
		if err := json.Unmarshal(got[sent], &req); err != nil {
			t.Fatal(err)
		}
		return req.Values
	}
	r.WaitUntil(5*time.Second, func() bool {
		return r.Exists("id:plugin-settings-save-btn") && r.Enabled("id:plugin-settings-save-btn")
	})
	if v := save("12"); v["limit"] != 12.0 {
		t.Errorf("12 was saved as %#v", v["limit"])
	}
	if v, ok := save("")["limit"]; ok {
		t.Errorf("an empty number was saved as %#v", v)
	}
	if v := save("ten"); v != nil {
		t.Errorf("words were saved: %v", v)
	}
}

// TestPluginPanelShowsTheLatest refreshes a panel whose first answer is slow.
func TestPluginPanelShowsTheLatest(t *testing.T) {
	first := make(chan struct{})
	r := fakehost.Start(t, func(h *fakehost.Host) {
		asked := make(chan struct{}, 1)
		asked <- struct{}{}
		h.Answer(protocol.MsgPluginInvokeReq, func(json.RawMessage) (any, string) {
			text := "three jobs"
			select {
			case <-asked:
				<-first
				text = "two jobs"
			default:
			}
			return protocol.PluginView{Blocks: []protocol.PluginViewBlock{{Type: "text", Text: text}}}, ""
		})
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		return core.Show{When: func() bool { return s.ConnStatus.Get() == "connected" }, Then: func(cx *core.Scope) core.Node {
			return pluginPanel(cx, s, "ci", protocol.PluginPanel{ID: "jobs", Title: "Jobs", Method: "jobs"})
		}}
	})
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgPluginInvokeReq)) == 1 })
	r.Press("id:plugin-panel-ci-jobs >> role:button")
	r.WaitFor("text:three jobs", 5*time.Second)
	close(first)
	for range 10 {
		time.Sleep(30 * time.Millisecond)
		r.Settle()
	}
	if !r.Exists("text:three jobs") {
		t.Error("the slow first answer took the place of the later one")
	}
}

// TestPluginDetailsFollowAnUpdate updates a plugin whose details are open.
func TestPluginDetailsFollowAnUpdate(t *testing.T) {
	plugin := func(revision, button string) []protocol.PluginManifest {
		return []protocol.PluginManifest{{ID: "ci", Name: "CI", Source: "user", Installation: &protocol.PluginInstallation{Kind: "npm", Spec: "ci", Revision: revision}, Buttons: []protocol.PluginButton{{ID: "run", Label: button, Method: "run"}}}}
	}
	r := fakehost.Start(t, func(h *fakehost.Host) { h.Always(protocol.MsgPluginListReq, plugin("1.0.0", "Run it")) }, settingsPlugins)
	r.WaitFor("id:plugin-detail-btn-ci", 5*time.Second)
	r.Press("id:plugin-detail-btn-ci")
	r.WaitFor("text:Run it", 5*time.Second)
	r.State.Plugins.Set(plugin("2.0.0", "Run all"))
	r.Settle()
	if !r.Exists("text:Run all") || !r.Exists("id:plugin-detail-ci >> text:/2\\.0\\.0/") {
		t.Error("the details are those of the version before")
	}
}

// TestAgentIDsAreTakenOnce adds an agent under the ID of one that is there.
func TestAgentIDsAreTakenOnce(t *testing.T) {
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgDaemonConfigGetReq, protocol.DaemonConfig{CustomACP: []protocol.CustomACPProviderConfig{{ID: "mine", Command: "mine"}}})
		h.Always(protocol.MsgDaemonConfigSetReq, protocol.DaemonConfig{})
	}, settingsProviders)
	r.WaitUntil(5*time.Second, func() bool { return len(r.State.DaemonConfig.GetUntracked().CustomACP) == 1 })
	for id, used := range map[string]string{"codex": "Codex", "mine": "mine"} {
		r.Clear("label:Provider ID")
		r.Type("label:Provider ID", id)
		r.Clear("label:Command")
		r.Type("label:Command", "other --acp")
		r.Press("role:button Create")
		r.WaitUntil(5*time.Second, func() bool {
			return len(r.Host.Got(protocol.MsgDaemonConfigSetReq)) > 0 || r.Exists("text:"+locales.ShellShortcutTaken(r.State.Scope, id, used))
		})
		if got := r.Host.Got(protocol.MsgDaemonConfigSetReq); len(got) > 0 {
			t.Fatalf("a second agent took the ID %s", id)
		}
	}
}

// TestDeletedProfileLeavesTheForm deletes the profile that is being edited. Saving it would bring it back.
func TestDeletedProfileLeavesTheForm(t *testing.T) {
	r := fakehost.Start(t, nil, settingsProfilesAndSkills)
	r.State.Profiles.Set([]protocol.SessionProfile{{ID: "b", Name: "Reviewer", Provider: "codex"}})
	r.WaitFor("id:profile-edit-b", 5*time.Second)
	r.Press("id:profile-edit-b")
	r.WaitFor("id:profile-cancel-edit", 5*time.Second)
	r.Press("role:button Delete")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgProfileDeleteReq)) == 1 })
	for range 20 {
		if !r.Exists("id:profile-cancel-edit") {
			break
		}
		time.Sleep(30 * time.Millisecond)
		r.Advance(100 * time.Millisecond)
	}
	if r.Exists("id:profile-cancel-edit") || r.Find("id:profile-name-input").Text != "" {
		t.Error("the deleted profile is still being edited")
	}
}

// TestRefusedAccountStaysWithItsAgent adds an account to one agent, and opens the next one before the host refuses it.
func TestRefusedAccountStaysWithItsAgent(t *testing.T) {
	answer := make(chan struct{})
	var provider *core.Signal[string]
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Answer(protocol.MsgProviderAccountAddReq, func(json.RawMessage) (any, string) { <-answer; return nil, "the name is taken" })
		h.Answer(protocol.MsgProviderDiagnosticReq, func(json.RawMessage) (any, string) {
			<-answer
			time.Sleep(200 * time.Millisecond)
			return protocol.ProviderDiagnostic{Provider: "gemini", Text: "Gemini is installed"}, ""
		})
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		provider = core.NewSignal(cx, "")
		return providerDetailDialog(cx, s, provider, providerActions{})
	})
	r.State.Providers.Set([]protocol.ProviderSnapshotEntry{{Provider: "codex", Label: "Codex", Enabled: true}, {Provider: "gemini", Label: "Gemini", Enabled: true}})
	provider.Set("codex")
	r.WaitFor("id:agent-account-name", 5*time.Second)
	r.Type("id:agent-account-name", "Work")
	r.Press("id:agent-account-add")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgProviderAccountAddReq)) == 1 })
	r.Key("escape")
	r.WaitUntil(5*time.Second, func() bool { return provider.GetUntracked() == "" })
	r.Settle()
	provider.Set("gemini")
	r.WaitFor("id:provider-diagnostic-btn", 5*time.Second)
	r.Press("id:provider-diagnostic-btn")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgProviderDiagnosticReq)) == 1 })
	close(answer)
	r.WaitFor("id:provider-diagnostic-output", 5*time.Second)
	if r.Exists("text:the name is taken") {
		t.Error("what the host said about Codex is shown for Gemini")
	}
}

// TestCheckedHostsStayWithTheirComputer checks the hosts of one computer and changes to another before the answer is there.
func TestCheckedHostsStayWithTheirComputer(t *testing.T) {
	answer := make(chan struct{})
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Answer(protocol.MsgHubProbeReq, func(json.RawMessage) (any, string) {
			<-answer
			return []protocol.ConnectedHost{{ID: "attic", Name: "Attic"}}, ""
		})
	}, settingsTunnelsAndHub)
	r.WaitFor("id:hub-probe-btn", 5*time.Second)
	r.Press("id:hub-probe-btn")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgHubProbeReq)) == 1 })
	r.State.ActiveHostID.Set("other")
	r.Settle()
	close(answer)
	for range 10 {
		time.Sleep(30 * time.Millisecond)
		r.Settle()
		for _, h := range r.State.HubHosts.GetUntracked() {
			if h.ID == "attic" {
				t.Fatal("the other computer shows the hosts of the one before")
			}
		}
	}
}

// TestScheduleFormStaysWithItsComputer goes to another computer while a schedule of the first one is being edited.
func TestScheduleFormStaysWithItsComputer(t *testing.T) {
	list := []protocol.Schedule{{ID: "morning", Name: "Morning", Prompt: "Read the logs", Cron: "0 9 * * *"}}
	r := fakehost.Start(t, func(h *fakehost.Host) { h.Always(protocol.MsgScheduleListReq, list) }, func(cx *core.Scope, s *state.AppState) core.Node {
		actions, body := schedulesTab(cx, s)
		return core.Group{actions, body}
	})
	r.State.Schedules.Set(list)
	r.WaitFor("id:schedule-edit-morning", 5*time.Second)
	r.Press("id:schedule-edit-morning")
	r.WaitFor("id:sched-name", 5*time.Second)
	r.State.ActiveHostID.Set("other")
	r.WaitForGone("id:sched-name", 5*time.Second)
}

// TestASavedWebhookStaysWithItsComputer goes to another computer before the first one has made the address of a webhook, which the form would come back to show.
func TestASavedWebhookStaysWithItsComputer(t *testing.T) {
	list := []protocol.Schedule{{ID: "push", Name: "Push", Prompt: "Read the change", Webhook: &protocol.ScheduleWebhookTrigger{Preset: protocol.WebhookPresetGitHub}}}
	answer := make(chan struct{})
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgScheduleListReq, list)
		h.Answer(protocol.MsgScheduleUpdateReq, func(json.RawMessage) (any, string) {
			<-answer
			saved := list[0]
			saved.Webhook = &protocol.ScheduleWebhookTrigger{EndpointID: "in-1", Preset: protocol.WebhookPresetGitHub}
			return saved, ""
		})
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		actions, body := schedulesTab(cx, s)
		return core.Group{actions, body}
	})
	r.State.Schedules.Set(list)
	r.WaitFor("id:schedule-edit-push", 5*time.Second)
	r.Press("id:schedule-edit-push")
	r.WaitFor("id:sched-create-submit", 5*time.Second)
	r.Press("id:sched-create-submit")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgScheduleUpdateReq)) == 1 })
	r.State.ActiveHostID.Set("other")
	r.WaitForGone("id:sched-create-submit", 5*time.Second)
	before := len(r.Host.Got(protocol.MsgScheduleListReq))
	close(answer)
	// The lists are read again once the answer is there.
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgScheduleListReq)) > before })
	r.Settle()
	if r.Exists("id:sched-create-submit") {
		t.Error("the schedule of the computer before opens on the next one")
	}
}

// TestLocalModelsAreThoseOfTheComputer opens the page for speech, whose models are read again on the next computer.
func TestLocalModelsAreThoseOfTheComputer(t *testing.T) {
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgSpeechLocalModelsListReq, []protocol.LocalSpeechModel{{ID: "small", Status: "ready"}})
	}, settingsVoiceAndSpeech)
	r.WaitFor("id:local-model-row-small", 5*time.Second)
	asked := len(r.Host.Got(protocol.MsgSpeechLocalModelsListReq))
	r.State.ActiveHostID.Set("other")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgSpeechLocalModelsListReq)) > asked })
}

// TestALaneSaysWhenItsGitStateIsUnknown has a lane on another computer that has not told its changes.
func TestALaneSaysWhenItsGitStateIsUnknown(t *testing.T) {
	lane := fleetWorkspace{HostID: "attic", HostName: "Attic", Workspace: protocol.Workspace{ID: "w", Title: "Login"}}
	r := fakehost.Start(t, nil, func(cx *core.Scope, s *state.AppState) core.Node {
		return fleetRemoteArenaLaneCard(cx, s, func() fleetWorkspace { return lane }, func() bool { return false })
	})
	if diff := "id:arena-diff-" + lane.Key() + " >> text:"; !r.Exists(diff+locales.CleanupKeepGitUnknown(r.State.Scope)) || r.Exists(diff+locales.CleanupGitClean(r.State.Scope)) {
		t.Errorf("the lane says %q", r.Texts())
	}
}

// TestAccessSaysWhatItCannotRead has a host that cannot list its devices, which is not the same as having none.
func TestAccessSaysWhatItCannotRead(t *testing.T) {
	owner, err := protocol.PresetPermissions(protocol.PresetOwner)
	if err != nil {
		t.Fatal(err)
	}
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Answer(protocol.MsgAccessPrincipalsListReq, func(json.RawMessage) (any, string) { return nil, "the device list is damaged" })
		h.Answer(protocol.MsgDaemonClientsListReq, func(json.RawMessage) (any, string) { return nil, "the client list is damaged" })
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		return core.Show{When: func() bool { return s.ConnStatus.Get() == "connected" }, Then: func(cx *core.Scope) core.Node {
			s.ServerInfo.Update(func(info protocol.ServerInfoPayload) protocol.ServerInfoPayload {
				info.Access = &protocol.SessionAccess{Permissions: owner}
				return info
			})
			return settingsAccess(cx, s)
		}}
	})
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgAccessInvitesListReq)) > 0 })
	for range 20 {
		if r.Exists("id:access-devices >> text:the device list is damaged") {
			break
		}
		time.Sleep(30 * time.Millisecond)
		r.Settle()
	}
	if !r.Exists("id:access-devices >> text:the device list is damaged") || !r.Exists("id:access-mcp-clients >> text:the device list is damaged") {
		t.Error("the page says that there are no devices")
	}
	if !r.Exists("id:access-clients >> text:the client list is damaged") {
		t.Error("the page does not say why it lists nobody")
	}

	r.Host.Always(protocol.MsgAccessPrincipalsListReq, []protocol.AccessPrincipal{})
	r.State.MCPClientDialogOpen.Set(true)
	r.Settle()
	r.State.MCPClientDialogOpen.Set(false)
	r.WaitFor("id:access-devices >> text:"+locales.AccessNoDevices(r.State.Scope), 5*time.Second)
}

// TestNotificationPermissionIsReadOnReturn allows notifications in the system's settings while the page is open.
func TestNotificationPermissionIsReadOnReturn(t *testing.T) {
	r := fakehost.Start(t, nil, settingsNotifications)
	r.WaitFor("id:settings-notify-allow", 5*time.Second)
	r.BlurWindow()
	r.GrantPermission(core.PermissionNotifications)
	r.FocusWindow()
	r.Settle()
	if r.Exists("id:settings-notify-allow") {
		t.Error("the page still asks for what is allowed")
	}
}

// startAway shows page without a computer to connect to.
func startAway(t *testing.T, page func(*core.Scope, *state.AppState) core.Node) (*nsgotest.App, *state.AppState) {
	t.Helper()
	var s *state.AppState
	r := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{page(cx, s), ui.Toasts{Toaster: s.Toasts}}}
	}, nsgotest.Size(1100, 2400), nsgotest.Environment(core.Environment{Locale: "en"}))
	r.Settle()
	return r, s
}

// TestFormsSayThatNothingIsConnected saves a schedule and a project, removes the project, adds an agent and runs a workflow, without a connection.
func TestFormsSayThatNothingIsConnected(t *testing.T) {
	said := func(t *testing.T, r *nsgotest.App, s *state.AppState, press func()) {
		t.Helper()
		toast := "text:" + locales.DaemonNotConnected(s.Scope)
		if r.Exists(toast) {
			t.Fatal("it was said before")
		}
		press()
		r.Settle()
		if !r.Exists(toast) {
			t.Error("nothing says why nothing happens")
		}
	}
	t.Run("schedule", func(t *testing.T) {
		r, s := startAway(t, func(cx *core.Scope, s *state.AppState) core.Node {
			actions, body := schedulesTab(cx, s)
			return core.Group{actions, body}
		})
		r.Press("id:schedules-new-btn")
		r.WaitFor("id:sched-create-submit", 5*time.Second)
		r.Type("id:sched-name", "Morning")
		r.Type("id:sched-prompt", "Read the logs")
		said(t, r, s, func() { r.Press("id:sched-create-submit") })
	})
	t.Run("project", func(t *testing.T) {
		r, s := startAway(t, func(cx *core.Scope, s *state.AppState) core.Node { return ProjectsScreen(cx, s, true) })
		s.Projects.Set([]protocol.Project{{ID: "site", Name: "Site", Path: "/site"}})
		r.WaitFor("id:projects-setup", 5*time.Second)
		said(t, r, s, func() { r.Press("role:button Save >> nth=0") })
	})
	t.Run("removal", func(t *testing.T) {
		r, s := startAway(t, func(cx *core.Scope, s *state.AppState) core.Node { return ProjectsScreen(cx, s, true) })
		s.Projects.Set([]protocol.Project{{ID: "site", Name: "Site", Path: "/site"}})
		r.WaitFor("id:projects-setup", 5*time.Second)
		r.Press("role:button " + locales.ProjectsRemove(s.Scope))
		r.WaitFor("id:project-remove-confirm", 5*time.Second)
		said(t, r, s, func() { r.Press("id:project-remove-confirm") })
	})
	t.Run("agent", func(t *testing.T) {
		r, s := startAway(t, settingsProviders)
		r.Type("label:"+locales.SettingsAcpProviderId(s.Scope), "my-agent")
		r.Type("label:"+locales.SettingsAcpCommand(s.Scope), "my-agent --acp")
		said(t, r, s, func() { r.Press("role:button Create") })
	})
	t.Run("workflow", func(t *testing.T) {
		r, s := startAway(t, func(cx *core.Scope, s *state.AppState) core.Node {
			_, body := workflowsTab(cx, s)
			return body
		})
		r.Post(func() { s.Workflows.Set([]protocol.WorkflowSpec{{ID: "nightly", Name: "Nightly"}}) })
		r.WaitFor("id:wf-run-nightly", 5*time.Second)
		said(t, r, s, func() { r.Press("id:wf-run-nightly") })
	})
}

// TestProjectKeepsAName saves a project whose name was cleared.
func TestProjectKeepsAName(t *testing.T) {
	r := fakehost.Start(t, nil, func(cx *core.Scope, s *state.AppState) core.Node { return ProjectsScreen(cx, s, true) })
	r.WaitFor("id:projects-setup", 5*time.Second)
	r.Clear("label:" + locales.ProjectsName(r.State.Scope))
	r.Press("role:button Save >> nth=0")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgProjectUpdateReq)) == 1 })
	var got protocol.Project
	if err := json.Unmarshal(r.Host.Got(protocol.MsgProjectUpdateReq)[0], &got); err != nil || got.ID != "kaji" || got.Name != "kaji" {
		t.Errorf("saved %+v, %v", got, err)
	}
}

// TestRemovedProjectClosesItsDetails removes the project whose details are open. Those of the first project would show in their place.
func TestRemovedProjectClosesItsDetails(t *testing.T) {
	r := fakehost.Start(t, nil, func(cx *core.Scope, s *state.AppState) core.Node { return ProjectsScreen(cx, s, false) })
	kaji, site := protocol.Project{ID: "kaji", Name: "kaji", Path: "/kaji"}, protocol.Project{ID: "site", Name: "Site", Path: "/site"}
	r.State.Projects.Set([]protocol.Project{kaji, site})
	r.WaitFor("id:projects-row-site", 5*time.Second)
	r.Press("id:projects-row-site")
	r.WaitFor("id:projects-setup", 5*time.Second)
	// A project that is read again stays open.
	site.WorktreeSetup = "make"
	r.State.Projects.Set([]protocol.Project{kaji, site})
	r.Settle()
	if !r.Exists("id:projects-setup") {
		t.Fatal("a change of the project closed its details")
	}
	r.State.Projects.Set([]protocol.Project{kaji})
	r.Settle()
	if r.Exists("id:projects-setup") {
		t.Error("the details of another project are open")
	}
}

// TestHeldButtonIsLetGo changes the way of touching the remote screen while a finger holds the button down.
func TestHeldButtonIsLetGo(t *testing.T) {
	for _, c := range []struct {
		name        string
		began, then state.RemoteTouch
		hold        func(*fakehost.App, *nsgotest.Finger)
	}{
		{"drag", state.RemoteTouchDrag, state.RemoteTouchPad, func(_ *fakehost.App, f *nsgotest.Finger) {
			f.Move(core.Point{X: 160, Y: 160})
			f.Move(core.Point{X: 220, Y: 220})
		}},
		{"pad", state.RemoteTouchPad, state.RemoteTouchDrag, func(_ *fakehost.App, f *nsgotest.Finger) { f.Hold(remotePadHold + 100*time.Millisecond) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := fakehost.Start(t, nil, func(cx *core.Scope, s *state.AppState) core.Node {
				return core.View{Style: core.Style{Width: core.Pt(800), Height: core.Pt(600)}, Children: []core.Node{remoteScreen(cx, s, true)}}
			})
			var down, up int
			rd := r.State.RemoteDesktop
			rd.VideoConnected(state.VideoSession{Input: func(in protocol.RemoteDesktopInput) {
				switch in.Kind {
				case protocol.RemoteInputDown:
					down++
				case protocol.RemoteInputUp:
					up++
				}
			}})
			rd.FrameSize.Set(core.Size{Width: 800, Height: 600})
			rd.Touch.Set(c.began)
			r.Settle()
			f := r.Touch("id:remote-desktop-screen", core.Point{X: 100, Y: 100})
			c.hold(r, f)
			if down != 1 || up != 0 {
				t.Fatalf("the finger pressed %d times and let go %d times", down, up)
			}
			rd.Touch.Set(c.then)
			r.Settle()
			f.Lift()
			r.Settle()
			if down != 1 || up != 1 {
				t.Errorf("after the finger is gone the button went down %d times and up %d times", down, up)
			}
		})
	}
}

// TestAHeldFingerWaitsForItsLift holds a finger on the single pictures of a remote screen: it right-clicks as it lifts, drags when it moves first, and does neither once a second finger has come.
func TestAHeldFingerWaitsForItsLift(t *testing.T) {
	const area = "id:remote-desktop-screen"
	for name, touch := range map[string]state.RemoteTouch{"scroll": state.RemoteTouchScroll, "drag": state.RemoteTouchDrag} {
		t.Run(name, func(t *testing.T) {
			r := fakehost.Start(t, nil, func(cx *core.Scope, s *state.AppState) core.Node {
				return core.View{Style: core.Style{Width: core.Pt(800), Height: core.Pt(600)}, Children: []core.Node{remoteScreen(cx, s, true)}}
			})
			var got []protocol.RemoteDesktopInput
			rd := r.State.RemoteDesktop
			rd.VideoConnected(state.VideoSession{Input: func(in protocol.RemoteDesktopInput) { got = append(got, in) }})
			rd.FrameSize.Set(core.Size{Width: 800, Height: 600})
			rd.Touch.Set(touch)
			r.Settle()
			kinds := func() string {
				var out []string
				for _, in := range got {
					out = append(out, strings.TrimSpace(in.Kind+" "+in.Button))
				}
				return strings.Join(slices.Compact(out), ", ")
			}
			at := core.Point{X: 100, Y: 100}
			hold := func() *nsgotest.Finger {
				got = nil
				f := r.Touch(area, at)
				f.Hold(600 * time.Millisecond)
				if len(got) > 0 {
					t.Fatalf("a finger that is still down sent %s", kinds())
				}
				return f
			}

			hold().Lift()
			if want := protocol.RemoteInputClick + " " + protocol.RemoteButtonRight; kinds() != want {
				t.Errorf("a held finger that lifts sent %q, want %q", kinds(), want)
			}

			f := hold()
			f.Move(core.Point{X: 130, Y: 140})
			f.Move(core.Point{X: 200, Y: 220})
			f.Lift()
			if want := protocol.RemoteInputDown + " " + protocol.RemoteButtonLeft + ", " + protocol.RemoteInputMove + ", " + protocol.RemoteInputUp + " " + protocol.RemoteButtonLeft; kinds() != want {
				t.Fatalf("a held finger that moves sent %q, want %q", kinds(), want)
			}
			if first, last := got[0], got[len(got)-1]; first.X >= last.X || first.Y >= last.Y {
				t.Errorf("it dragged from %v,%v to %v,%v", first.X, first.Y, last.X, last.Y)
			}

			f = hold()
			second := r.Touch(area, core.Point{X: 300, Y: 300})
			second.Lift()
			f.Lift()
			if k := kinds(); strings.Contains(k, protocol.RemoteButtonRight) || strings.Contains(k, protocol.RemoteInputDown) {
				t.Errorf("the held finger that a second one joined sent %q", k)
			}
		})
	}
}

// TestWindowPictureIsTakenOnce presses the key again while the system still answers whether Kaji may take the picture.
func TestWindowPictureIsTakenOnce(t *testing.T) {
	if !windowshot.Supported {
		t.Skip("pictures of windows are not supported here")
	}
	r := fakehost.Start(t, nil, func(cx *core.Scope, s *state.AppState) core.Node {
		WindowPicture(cx, s)
		return core.View{}
	})
	r.Permissions[core.PermissionScreenRecording] = core.PermissionDenied
	press := func(times int) {
		r.State.Scope.Post(func() {
			for range times {
				r.State.Shell.WindowPicture.GetUntracked()()
			}
		})
		r.Settle()
	}
	refused := func(n string) bool {
		return r.Exists("text:" + locales.WindowPictureRefused(r.State.Scope) + " >> nth=" + n)
	}
	press(2)
	if !refused("0") {
		t.Fatal("nothing says that the picture is not allowed")
	}
	if refused("1") {
		t.Error("two presses took two pictures")
	}
	press(1)
	if !refused("1") {
		t.Error("the key does nothing after a refusal")
	}
}

// TestALostConnectionReadsInTheUsersLanguage adds an account of an agent without a connection, and has a task that could not be sent for want of one.
func TestALostConnectionReadsInTheUsersLanguage(t *testing.T) {
	var provider *core.Signal[string]
	r, s := startAway(t, func(cx *core.Scope, s *state.AppState) core.Node {
		provider = core.NewSignal(cx, "")
		return core.Group{
			core.Text{TestID: "task", ContentFunc: func() string {
				return companydata.DispatchStatus(cx, s.Home, state.HomeDispatch{Key: "shop", Error: "Not connected to daemon"})
			}},
			providerDetailDialog(cx, s, provider, providerActions{}),
		}
	})
	r.SetEnvironment(core.Environment{Locale: "ja"})
	r.Settle()
	words := locales.In("ja")
	if got, want := r.Find("id:task").Text, words.CreatingWorkspace()+" · "+words.DaemonNotConnected(); got != want {
		t.Errorf("the task says %q, want %q", got, want)
	}
	s.Providers.Set([]protocol.ProviderSnapshotEntry{{Provider: "codex", Label: "Codex", Enabled: true}})
	provider.Set("codex")
	r.WaitFor("id:agent-account-name", 5*time.Second)
	r.Type("id:agent-account-name", "Work")
	r.Press("id:agent-account-add")
	r.Settle()
	if r.Exists("text:Not connected") || !r.Exists("text:"+words.DaemonNotConnected()) {
		t.Error("the refused account is told in English")
	}
}
