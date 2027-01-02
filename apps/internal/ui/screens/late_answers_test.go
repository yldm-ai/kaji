//go:build !js

package screens

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// refuseOnce refuses the first request of type kind and answers the later ones with v.
func refuseOnce(h *fakehost.Host, kind string, v any) {
	refused := false
	h.Answer(kind, func(json.RawMessage) (any, string) {
		if !refused {
			refused = true
			return nil, "the disk is full"
		}
		return v, ""
	})
}

// TestBoardKeepsWhatTheHostRefused writes a card and a message that sends a card back, and the host takes neither at first.
func TestBoardKeepsWhatTheHostRefused(t *testing.T) {
	started := time.Now()
	card := protocol.BoardCard{ID: "c1", BoardID: "b1", Title: "Login", Status: protocol.BoardInReview, SessionID: "s1", WorkspaceID: "w1", StartedAt: &started, LastMessage: "Done"}
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgBoardListReq, protocol.BoardListResponse{Boards: []protocol.Board{{ID: "b1", ProjectID: "kaji", Name: "Board"}}})
		h.Always(protocol.MsgBoardCardListReq, protocol.BoardCardListResponse{Board: protocol.Board{ID: "b1", ProjectID: "kaji"}, Cards: []protocol.BoardCard{card}})
		refuseOnce(h, protocol.MsgBoardCardUpsertReq, protocol.BoardCard{ID: "c2", BoardID: "b1"})
		refuseOnce(h, protocol.MsgBoardCardSendBackReq, card)
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		return fleetKanbanBoard(cx, s, func() []fleetWorkspace { return nil }, func() map[string]fleetWSStats { return nil }, func() bool { return false })
	})
	r.State.Boards.Load("kaji")
	r.WaitFor("id:board-card-send-back-c1", 5*time.Second)

	r.Press("id:board-add-card")
	r.WaitFor("id:board-card-title", 5*time.Second)
	r.Type("id:board-card-title", "Sign in with a key")
	r.Press("id:board-card-save")
	r.WaitFor("text:the disk is full", 5*time.Second)
	r.Settle()
	if !r.Exists("id:board-card-form") {
		t.Error("the card the host refused is gone")
	} else {
		r.Press("id:board-card-save")
		r.WaitForGone("id:board-card-form", 5*time.Second)
		if got := r.Host.Got(protocol.MsgBoardCardUpsertReq); len(got) != 2 || !strings.Contains(string(got[1]), "Sign in with a key") {
			t.Errorf("sent %s", got)
		}
	}

	r.Press("id:board-card-send-back-c1")
	r.WaitFor("id:board-card-send-back-input-c1", 5*time.Second)
	r.Type("id:board-card-send-back-input-c1", "Also on the phone")
	r.Press("id:board-card-send-back-submit-c1")
	// The host has the message before the app has its answer, and until then the button takes no press.
	r.WaitUntil(5*time.Second, func() bool {
		return len(r.Host.Got(protocol.MsgBoardCardSendBackReq)) == 1 && (!r.Exists("id:board-card-send-back-submit-c1") || !r.Find("id:board-card-send-back-submit-c1").Props.Disabled)
	})
	if !r.Exists("id:board-card-send-back-input-c1") {
		t.Fatal("the message the host refused is gone")
	}
	r.Press("id:board-card-send-back-submit-c1")
	r.WaitForGone("id:board-card-send-back-input-c1", 5*time.Second)
	if got := r.Host.Got(protocol.MsgBoardCardSendBackReq); len(got) != 2 || !strings.Contains(string(got[1]), "Also on the phone") {
		t.Errorf("sent %s", got)
	}
}

// TestBoardFollowsARenamedBranch renames the branch of a workspace that the board shows.
func TestBoardFollowsARenamedBranch(t *testing.T) {
	var shown *core.Signal[string]
	r := fakehost.Start(t, nil, func(cx *core.Scope, s *state.AppState) core.Node {
		shown = core.NewSignal(cx, "main")
		return dragdrop.Area{Children: []core.Node{fleetWorkspaceKanbanCard(cx, s, func() fleetWorkspace {
			return fleetWorkspace{Workspace: protocol.Workspace{ID: "w1", Title: "Payments", Branch: shown.Get()}}
		}, func() fleetWSStats { return fleetWSStats{} }, "", "")}}
	})
	shown.Set("release")
	r.Settle()
	if !r.Exists("text:release") {
		t.Error("the card still names the old branch")
	}
}

// TestAnswersOfOneProviderStayWithIt looks for an update of one provider, and opens the next one before the answer is there.
func TestAnswersOfOneProviderStayWithIt(t *testing.T) {
	answer := make(chan struct{})
	var provider *core.Signal[string]
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Answer(protocol.MsgProviderUpdateCheckReq, func(json.RawMessage) (any, string) {
			<-answer
			return protocol.ProviderUpdateCheck{Provider: "codex", Status: "available", LatestVersion: "9.9.9", CanUpdate: true}, ""
		})
		h.Answer(protocol.MsgProviderDiagnosticReq, func(json.RawMessage) (any, string) {
			// After the answer about the first provider, which nothing on the page tells of.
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
	r.WaitFor("id:provider-check-update-btn", 5*time.Second)
	r.Press("id:provider-check-update-btn")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgProviderUpdateCheckReq)) == 1 })
	r.Key("escape")
	r.WaitUntil(5*time.Second, func() bool { return provider.GetUntracked() == "" })
	r.Settle()
	provider.Set("gemini")
	r.WaitFor("id:provider-diagnostic-btn", 5*time.Second)
	r.Press("id:provider-diagnostic-btn")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgProviderDiagnosticReq)) == 1 })
	close(answer)
	r.WaitFor("id:provider-diagnostic-output", 5*time.Second)
	if r.Exists("id:provider-update-btn") {
		t.Error("the update of Codex is offered for Gemini")
	}
}

// TestSavedProfileLeavesTheNextOneOpen opens another profile while the host still saves the first.
func TestSavedProfileLeavesTheNextOneOpen(t *testing.T) {
	answer := make(chan struct{})
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Answer(protocol.MsgProfileSaveReq, func(json.RawMessage) (any, string) { <-answer; return map[string]any{"id": "a"}, "" })
	}, settingsProfilesAndSkills)
	r.State.Profiles.Set([]protocol.SessionProfile{{ID: "b", Name: "Reviewer", Provider: "codex"}})
	r.WaitFor("id:profile-name-input", 5*time.Second)
	r.Type("id:profile-name-input", "Writer")
	r.Press("id:profile-save")
	r.Press("id:profile-save")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgProfileSaveReq)) > 0 })
	r.Press("id:profile-edit-b")
	r.WaitFor("id:profile-cancel-edit", 5*time.Second)
	close(answer)
	r.WaitFor("text:Writer >> nth=0", 5*time.Second)
	r.Settle()
	if n := len(r.Host.Got(protocol.MsgProfileSaveReq)); n != 1 {
		t.Errorf("two presses saved %d profiles", n)
	}
	if !r.Exists("id:profile-cancel-edit") {
		t.Error("the profile that was opened since is closed")
	}
}

// TestGateNoteStaysWithItsGate leaves a note at the first gate of a run, which goes on to a second gate with choices of the same names.
func TestGateNoteStaysWithItsGate(t *testing.T) {
	gate := func(step, label string) protocol.WorkflowRun {
		return protocol.WorkflowRun{ID: "r1", Name: "Release", Status: "waiting_gate", PendingGate: &protocol.WorkflowGateState{StepID: step, Prompt: step, Options: []protocol.WorkflowGateChoice{{ID: "yes", Label: label}}}}
	}
	r := fakehost.Start(t, nil, func(cx *core.Scope, s *state.AppState) core.Node {
		_, body := workflowsTab(cx, s)
		return body
	})
	r.State.UpsertWorkflowRun(gate("build", "Build it"))
	r.WaitFor("id:wf-gate-note", 5*time.Second)
	r.Type("id:wf-gate-note", "only the Mac build")
	r.State.UpsertWorkflowRun(gate("ship", "Ship it"))
	r.Settle()
	if !r.Exists("text:Ship it") {
		t.Error("the second gate shows the choice of the first")
	}
	r.Press("id:wf-gate-choice-yes")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgWorkflowGateResolveReq)) == 1 })
	if got := string(r.Host.Got(protocol.MsgWorkflowGateResolveReq)[0]); strings.Contains(got, "only the Mac build") {
		t.Errorf("the second gate got the note of the first: %s", got)
	}
}

// TestEditedWorkflowKeepsItsFolder edits a workflow of one project while a workspace of another is selected.
func TestEditedWorkflowKeepsItsFolder(t *testing.T) {
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgWorkflowListReq, []protocol.WorkflowSpec{{ID: "nightly", Name: "Nightly", Cwd: "/site", Trigger: "cron:0 3 * * *", YAMLSource: "name: Nightly\n"}})
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		_, body := workflowsTab(cx, s)
		return body
	})
	r.State.Workspaces.Set([]protocol.Workspace{{ID: "w1", ProjectID: "kaji", Cwd: "/kaji"}})
	r.State.SelectedWorkspaceID.Set("w1")
	r.State.Workflows.Set([]protocol.WorkflowSpec{{ID: "nightly", Name: "Nightly", Cwd: "/site", Trigger: "cron:0 3 * * *", YAMLSource: "name: Nightly\n"}})
	r.WaitFor("id:wf-run-nightly", 5*time.Second)
	r.Press("role:button YAML Workflow Editor")
	r.WaitFor("id:workflow-save-btn", 5*time.Second)
	r.Press("id:workflow-save-btn")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgWorkflowSaveReq)) == 1 })
	var got protocol.WorkflowSpec
	if err := json.Unmarshal(r.Host.Got(protocol.MsgWorkflowSaveReq)[0], &got); err != nil || got.ID != "nightly" || got.Cwd != "/site" {
		t.Errorf("saved %+v, %v", got, err)
	}
}

// TestHostRowFollowsItsHost renames a saved host while the settings show it.
func TestHostRowFollowsItsHost(t *testing.T) {
	r := fakehost.Start(t, nil, settingsHosts)
	r.State.Hosts.Set(append(r.State.Hosts.GetUntracked(), state.HostEntry{ID: "mini", Name: "Mini", URL: "ws://mini.example"}))
	r.WaitFor("text:ws://mini.example", 5*time.Second)
	hosts := append([]state.HostEntry(nil), r.State.Hosts.GetUntracked()...)
	hosts[len(hosts)-1].Name, hosts[len(hosts)-1].URL = "Studio", "ws://studio.example"
	r.State.Hosts.Set(hosts)
	r.Settle()
	if r.Exists("text:Mini") || !r.Exists("text:ws://studio.example") {
		t.Error("the row still shows the old name or address")
	}
}

// TestAddedModelStaysUntilItIsThere types the ID of a model, and the host refuses to save it at first.
func TestAddedModelStaysUntilItIsThere(t *testing.T) {
	entry := protocol.ProviderSnapshotEntry{Provider: "codex", Label: "Codex", Enabled: true, Status: protocol.ProviderStatusReady}
	r := fakehost.Start(t, func(h *fakehost.Host) {
		refuseOnce(h, protocol.MsgDaemonConfigSetReq, protocol.DaemonConfig{})
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		return providerModelForm(cx, s, func() *protocol.ProviderSnapshotEntry { return s.ProviderByID("codex") })
	})
	r.Type("id:provider-model-id", "gpt-next")
	r.Press("id:provider-model-add")
	r.WaitFor("text:/the disk is full/", 5*time.Second)
	r.Settle()
	if got := r.Find("id:provider-model-id").Text; got != "gpt-next" {
		t.Fatalf("the field holds %q after the host refused the model", got)
	}
	r.Press("id:provider-model-add")
	entry.Models = []protocol.AgentModelDefinition{{ID: "gpt-next"}}
	r.State.Providers.Set([]protocol.ProviderSnapshotEntry{entry})
	r.WaitUntil(5*time.Second, func() bool { return r.Find("id:provider-model-id").Text == "" })
}

// saveLater has the host save the config only once answer is closed.
func saveLater(h *fakehost.Host, answer <-chan struct{}) {
	h.Answer(protocol.MsgDaemonConfigSetReq, func(sent json.RawMessage) (any, string) {
		<-answer
		return sent, ""
	})
}

// TestSavedPathLeavesTheNextOneOpen saves the path of one agent and is at the path of the next when the answer comes.
func TestSavedPathLeavesTheNextOneOpen(t *testing.T) {
	answer := make(chan struct{})
	r := fakehost.Start(t, func(h *fakehost.Host) { saveLater(h, answer) }, settingsProviders)
	ready := protocol.ProviderStatusReady
	r.State.Providers.Set([]protocol.ProviderSnapshotEntry{{Provider: "codex", Label: "Codex", Enabled: true, Status: ready}, {Provider: "pi", Label: "Pi", Enabled: true, Status: ready}})
	r.WaitFor("id:provider-config-pi", 5*time.Second)
	r.Press("id:provider-config-codex")
	r.WaitFor("id:provider-binary-input", 5*time.Second)
	r.Type("id:provider-binary-input", "/opt/codex")
	r.Press("id:provider-binary-save")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgDaemonConfigSetReq)) == 1 })
	r.Press("id:provider-config-pi")
	r.Type("id:provider-binary-input", "/opt/pi")
	close(answer)
	r.WaitFor("text:/Saved the binary path of codex/", 5*time.Second)
	r.Settle()
	if !r.Exists("id:provider-binary-input") {
		t.Fatal("the path of the next agent is closed")
	}
	if got := r.Find("id:provider-binary-input").Text; got != "/opt/pi" {
		t.Errorf("the path of the next agent is %q", got)
	}
}

// TestAddedAgentLeavesTheNextOneTyped adds an agent by its command and types the next while the host saves the first.
func TestAddedAgentLeavesTheNextOneTyped(t *testing.T) {
	answer := make(chan struct{})
	r := fakehost.Start(t, func(h *fakehost.Host) { saveLater(h, answer) }, settingsProviders)
	id, command := "role:textbox Provider ID", "role:textbox Command"
	r.Type(id, "one")
	r.Type(command, "one --acp")
	r.Press("text:Create")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgDaemonConfigSetReq)) == 1 })
	r.Clear(id)
	r.Type(id, "two")
	close(answer)
	r.WaitFor("text:/Added custom ACP provider one/", 5*time.Second)
	r.Settle()
	if got := r.Find(id).Text; got != "two" {
		t.Errorf("the field holds %q", got)
	}
}

// TestSearchKeyStaysUntilItIsSaved types the key of a search service, and the host refuses to save it at first.
func TestSearchKeyStaysUntilItIsSaved(t *testing.T) {
	r := fakehost.Start(t, func(h *fakehost.Host) {
		refuseOnce(h, protocol.MsgDaemonConfigSetReq, protocol.DaemonConfig{})
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		return agentWebForm(cx, s, protocol.KajiAgentProviderID)
	})
	r.Press("id:kaji-agent-search")
	r.Press("id:kaji-agent-search-" + protocol.KajiAgentSearchBrave)
	r.Type("id:kaji-agent-search-key", "abc")
	r.Press("id:kaji-agent-search-save")
	r.WaitFor("text:/the disk is full/", 5*time.Second)
	r.Settle()
	if !r.Enabled("id:kaji-agent-search-save") {
		t.Fatal("the key is gone after the host refused it")
	}
	r.Press("id:kaji-agent-search-save")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgDaemonConfigSetReq)) == 2 })
	if got := string(r.Host.Got(protocol.MsgDaemonConfigSetReq)[1]); !strings.Contains(got, "abc") {
		t.Errorf("the second save went without the key: %s", got)
	}
	r.WaitUntil(5*time.Second, func() bool { return r.Find("id:kaji-agent-search-key").Text == "" })
}

// TestModelFactsStayUntilTheyAreSaved enters the context of a model, and the host refuses to save it at first.
func TestModelFactsStayUntilTheyAreSaved(t *testing.T) {
	r := fakehost.Start(t, func(h *fakehost.Host) {
		refuseOnce(h, protocol.MsgDaemonConfigSetReq, protocol.DaemonConfig{})
	}, settingsProviders)
	r.State.Providers.Set([]protocol.ProviderSnapshotEntry{{Provider: protocol.KajiAgentProviderID, Label: "Kaji", Enabled: true, Status: protocol.ProviderStatusReady, Models: []protocol.AgentModelDefinition{{ID: "small", Label: "Small"}}}})
	info := r.State.ServerInfo.GetUntracked()
	info.Features.ModelFacts = true
	r.State.ServerInfo.Set(info)
	r.State.ProviderDetails.Set(protocol.KajiAgentProviderID)
	r.WaitFor("id:provider-model-facts-small", 5*time.Second)
	r.Press("id:provider-model-facts-small")
	r.WaitFor("id:model-facts-context", 5*time.Second)
	r.Type("id:model-facts-context", "32000")
	r.Press("id:model-facts-save")
	r.WaitFor("text:/the disk is full/", 5*time.Second)
	r.Settle()
	if !r.Exists("id:model-facts-context") {
		t.Fatal("the form is closed after the host refused it")
	}
	r.Press("id:model-facts-save")
	r.WaitForGone("id:model-facts-context", 5*time.Second)
}

// startModelFacts shows the models "small" and "large" of Kaji's own agent, whose settings the host saves only once answer is closed. It reads the models again then, as the daemon does, and names none until somebody says so. startModelFacts returns what the host says of the agent with its models.
func startModelFacts(t *testing.T, answer <-chan struct{}) (*fakehost.App, protocol.ProviderSnapshotEntry) {
	t.Helper()
	agent := protocol.ProviderSnapshotEntry{Provider: protocol.KajiAgentProviderID, Label: "Kaji", Enabled: true, Status: protocol.ProviderStatusReady, Models: []protocol.AgentModelDefinition{{ID: "small", Label: "Small"}, {ID: "large", Label: "Large"}}}
	reading := agent
	reading.Models, reading.CatalogPending = nil, true
	r := fakehost.Start(t, func(h *fakehost.Host) {
		saveLater(h, answer)
		h.Answer(protocol.MsgProvidersListReq, func(json.RawMessage) (any, string) {
			if len(h.Got(protocol.MsgDaemonConfigSetReq)) == 0 {
				return []protocol.ProviderSnapshotEntry{agent}, ""
			}
			return []protocol.ProviderSnapshotEntry{reading}, ""
		})
	}, settingsProviders)
	r.State.Providers.Set([]protocol.ProviderSnapshotEntry{agent})
	info := r.State.ServerInfo.GetUntracked()
	info.Features.ModelFacts = true
	r.State.ServerInfo.Set(info)
	r.State.ProviderDetails.Set(protocol.KajiAgentProviderID)
	r.WaitFor("id:provider-model-facts-small", 5*time.Second)
	r.Press("id:provider-model-facts-large")
	r.WaitFor("id:model-facts-context", 5*time.Second)
	r.Type("id:model-facts-context", "64000")
	r.Press("id:model-facts-save")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgDaemonConfigSetReq)) == 1 })
	return r, agent
}

// readsModels waits until the app shows that the host reads the models again.
func readsModels(r *fakehost.App) {
	r.WaitUntil(5*time.Second, func() bool {
		list := r.State.Providers.GetUntracked()
		return len(list) == 1 && list[0].CatalogPending
	})
}

// TestModelsByHandShowWhileTheHostReads adds a model and takes it away again while the host has not read the models of the service yet.
func TestModelsByHandShowWhileTheHostReads(t *testing.T) {
	answer := make(chan struct{})
	close(answer)
	r, agent := startModelFacts(t, answer)
	readsModels(r)
	reading := agent
	reading.CatalogPending = true
	// The daemon names the models that were listed by hand also while it reads.
	set := func(byHand ...string) {
		conf := r.State.DaemonConfig.GetUntracked()
		providers := map[string]protocol.ProviderUserConf{}
		mine := conf.Providers[protocol.KajiAgentProviderID]
		mine.AdditionalModels, reading.Models = nil, nil
		for _, id := range byHand {
			mine.AdditionalModels = append(mine.AdditionalModels, protocol.ProviderProfileModel{ID: id})
			reading.Models = append(reading.Models, protocol.AgentModelDefinition{ID: id, Label: id})
		}
		providers[protocol.KajiAgentProviderID] = mine
		conf.Providers = providers
		r.State.DaemonConfig.Set(conf)
		r.State.Providers.Set([]protocol.ProviderSnapshotEntry{reading})
	}
	set("preview")
	r.WaitFor("id:provider-model-preview", 5*time.Second)
	if !r.Exists("id:provider-model-small") || !r.Exists("id:provider-model-large") {
		t.Fatal("the models of the service are gone while the host reads them")
	}
	set()
	r.WaitForGone("id:provider-model-preview", 5*time.Second)
	if !r.Exists("id:provider-model-small") || !r.Exists("id:provider-model-large") {
		t.Fatal("the models of the service went with the one that was taken away")
	}
}

// TestModelFactsOfTheNextModelStayTyped saves the facts of one model and types those of the next. The host reads the models again after a save and names none until then, or says that it could not.
func TestModelFactsOfTheNextModelStayTyped(t *testing.T) {
	answer := make(chan struct{})
	r, agent := startModelFacts(t, answer)
	r.Press("id:provider-model-facts-small")
	r.WaitUntil(5*time.Second, func() bool { return r.Find("id:model-facts-context").Text == "" })
	r.Type("id:model-facts-context", "32000")
	typed := func(when string) {
		t.Helper()
		r.Settle()
		if !r.Exists("id:model-facts-context") {
			t.Fatalf("the form of the next model is closed %s", when)
		}
		if got := r.Find("id:model-facts-context").Text; got != "32000" {
			t.Fatalf("the field holds %q %s", got, when)
		}
	}
	close(answer)
	r.WaitUntil(5*time.Second, func() bool {
		return r.State.DaemonConfig.GetUntracked().Providers[protocol.KajiAgentProviderID].ModelFacts["large"].ContextWindow == 64000
	})
	readsModels(r)
	typed("while the host reads the models")
	failed := agent
	failed.Models, failed.CatalogPending, failed.CatalogError = nil, true, "offline"
	r.State.Providers.Set([]protocol.ProviderSnapshotEntry{failed})
	r.WaitForGone("id:provider-model-facts-small", 5*time.Second)
	r.State.Providers.Set([]protocol.ProviderSnapshotEntry{agent})
	r.WaitFor("id:provider-model-facts-small", 5*time.Second)
	typed("after the host read the models again")
}

// TestModelFactsChangedWhileTheyAreSavedStay types another number before the host has saved the first.
func TestModelFactsChangedWhileTheyAreSavedStay(t *testing.T) {
	answer := make(chan struct{})
	r, _ := startModelFacts(t, answer)
	r.Clear("id:model-facts-context")
	r.Type("id:model-facts-context", "48000")
	close(answer)
	r.WaitUntil(5*time.Second, func() bool {
		return r.State.DaemonConfig.GetUntracked().Providers[protocol.KajiAgentProviderID].ModelFacts["large"].ContextWindow == 64000
	})
	readsModels(r)
	r.Settle()
	if !r.Exists("id:model-facts-context") {
		t.Fatal("the form is closed though it says something else than what was saved")
	}
	if got := r.Find("id:model-facts-context").Text; got != "48000" {
		t.Errorf("the field holds %q", got)
	}
	r.Press("id:model-facts-save")
	r.WaitForGone("id:model-facts-context", 5*time.Second)
}

// TestIntervalsOfferWhatIsSet: the command line takes any number of hours, which the list has to show too.
func TestIntervalsOfferWhatIsSet(t *testing.T) {
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgDaemonConfigGetReq, protocol.DaemonConfig{Bots: protocol.BotsConfig{DefaultLookAroundHours: 24}})
	}, settingsBots)
	r.WaitFor("id:settings-bots-lookaround-select >> text:24h", 5*time.Second)
}

// TestGitHubAccountsOfTheHostBefore switches to a host that cannot say which accounts it has.
func TestGitHubAccountsOfTheHostBefore(t *testing.T) {
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgForgeAccountsReq, protocol.ForgeAccounts{CLIInstalled: true, Accounts: []protocol.ForgeAccount{{Host: "git.example"}}})
	}, settingsGitHubAccounts)
	r.WaitFor("id:settings-github-git.example", 5*time.Second)
	r.Host.Answer(protocol.MsgForgeAccountsReq, func(json.RawMessage) (any, string) { return nil, "gh is not there" })
	r.State.ActiveHostID.Set("other")
	r.WaitFor("text:gh is not there", 5*time.Second)
	if r.Exists("id:settings-github-git.example") {
		t.Error("the accounts of the host before are still shown")
	}
}

// TestPausedWorkflowSaysSoAndResumes shows a workflow that was paused with its project, which an edit leaves paused and the button starts again.
func TestPausedWorkflowSaysSoAndResumes(t *testing.T) {
	paused := protocol.WorkflowSpec{ID: "nightly", Name: "Nightly", Cwd: "/site", Trigger: "cron:0 3 * * *", YAMLSource: "name: Nightly", Steps: []protocol.WorkflowStep{{ID: "a", Kind: "shell"}}, Paused: true}
	running := paused
	running.ID, running.Name, running.Paused = "hourly", "Hourly", false
	list := []protocol.WorkflowSpec{paused, running}
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgWorkflowListReq, list)
		h.Always(protocol.MsgWorkflowSaveReq, paused)
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		_, body := workflowsTab(cx, s)
		return body
	})
	r.State.Workflows.Set(list)
	r.WaitFor("text:1 step · cron:0 3 * * * · Paused", 5*time.Second)
	if r.Exists("id:wf-resume-hourly") {
		t.Fatal("a workflow that is not paused can be resumed")
	}
	saved := func(n int) (wf protocol.WorkflowSpec) {
		t.Helper()
		r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgWorkflowSaveReq)) == n })
		if err := json.Unmarshal(r.Host.Got(protocol.MsgWorkflowSaveReq)[n-1], &wf); err != nil {
			t.Fatal(err)
		}
		return wf
	}
	r.Press("role:button YAML Workflow Editor >> nth=0")
	r.WaitFor("id:workflow-save-btn", 5*time.Second)
	r.Press("id:workflow-save-btn")
	if got := saved(1); got.ID != "nightly" || !got.Paused {
		t.Fatalf("an edit started the workflow again: %+v", got)
	}
	r.Press("id:wf-resume-nightly")
	if got := saved(2); got.ID != "nightly" || got.Paused || len(got.Steps) != 1 || got.Cwd != "/site" {
		t.Fatalf("resumed: %+v", got)
	}
}

// TestSavedFormLeavesTheNextOneOpen opens another schedule, workflow or plugin while the host still saves the first.
func TestSavedFormLeavesTheNextOneOpen(t *testing.T) {
	tab := func(page func(*core.Scope, *state.AppState) (core.Node, core.Node)) func(*core.Scope, *state.AppState) core.Node {
		return func(cx *core.Scope, s *state.AppState) core.Node {
			actions, body := page(cx, s)
			return core.Group{actions, body}
		}
	}
	for _, c := range []struct {
		name, kind, open, submit, next, saved string
		page                                  func(*core.Scope, *state.AppState) core.Node
		fill                                  func(*fakehost.App)
		still                                 func(*fakehost.App) bool
	}{
		{"schedule", protocol.MsgScheduleCreateReq, "id:schedules-new-btn", "id:sched-create-submit", "id:schedule-edit-other", "", tab(schedulesTab), func(r *fakehost.App) {
			r.Type("id:sched-name", "Morning")
			r.Type("id:sched-prompt", "Read the logs")
		}, func(r *fakehost.App) bool {
			return r.Exists("id:sched-name") && r.Find("id:sched-name").Text == "Other"
		}},
		{"workflow", protocol.MsgWorkflowSaveReq, "id:workflow-new-btn", "id:workflow-save-btn", "role:button YAML Workflow Editor", "text:Morning", tab(workflowsTab), nil, func(r *fakehost.App) bool {
			return r.Exists("id:workflow-save-btn")
		}},
		{"plugin", protocol.MsgPluginSettingsSetReq, "id:plugin-settings-a", "id:plugin-settings-save-btn", "id:plugin-settings-b", "text:a: Save", settingsPlugins, nil, func(r *fakehost.App) bool {
			return r.Exists("id:plugin-settings-save-btn")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			answer := make(chan struct{})
			r := fakehost.Start(t, func(h *fakehost.Host) {
				h.Always(protocol.MsgScheduleListReq, []protocol.Schedule{{ID: "other", Name: "Other", Prompt: "Look around", Cron: "0 9 * * *"}})
				h.Always(protocol.MsgWorkflowListReq, []protocol.WorkflowSpec{{ID: "other", Name: "Other", YAMLSource: "name: Other\n"}})
				h.Always(protocol.MsgPluginListReq, []protocol.PluginManifest{
					{ID: "a", Name: "First", Source: "builtin", Metadata: map[string]string{"hasSettings": "true"}},
					{ID: "b", Name: "Second", Source: "builtin", Metadata: map[string]string{"hasSettings": "true"}},
				})
				h.Always(protocol.MsgPluginSettingsGetReq, map[string]any{})
				h.Answer(c.kind, func(json.RawMessage) (any, string) {
					<-answer
					return map[string]any{"id": "new", "name": "Morning"}, ""
				})
			}, c.page)
			r.WaitFor(c.next, 5*time.Second)
			r.Press(c.open)
			r.WaitFor(c.submit, 5*time.Second)
			if c.fill != nil {
				c.fill(r)
			}
			r.Press(c.submit)
			r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(c.kind)) == 1 })
			r.Press(c.next)
			r.Settle()
			if !c.still(r) {
				t.Fatal("the next one did not open")
			}
			close(answer)
			if c.saved != "" {
				r.WaitFor(c.saved, 5*time.Second)
			} else {
				r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgScheduleListReq)) > 1 || !c.still(r) })
			}
			r.Settle()
			if !c.still(r) {
				t.Error("the one that was opened since is closed")
			}
		})
	}
}

// TestNewOpensWhileAnotherIsSaved presses New in the moment in which the host still saves an edited schedule or workflow, and once more to take the new one back.
func TestNewOpensWhileAnotherIsSaved(t *testing.T) {
	for _, c := range []struct {
		name, kind, edit, submit, open string
		page                           func(*core.Scope, *state.AppState) (core.Node, core.Node)
	}{
		{"schedule", protocol.MsgScheduleUpdateReq, "id:schedule-edit-other", "id:sched-create-submit", "id:schedules-new-btn", schedulesTab},
		{"workflow", protocol.MsgWorkflowSaveReq, "role:button YAML Workflow Editor", "id:workflow-save-btn", "id:workflow-new-btn", workflowsTab},
	} {
		t.Run(c.name, func(t *testing.T) {
			answer := make(chan struct{})
			r := fakehost.Start(t, func(h *fakehost.Host) {
				h.Always(protocol.MsgScheduleListReq, []protocol.Schedule{{ID: "other", Name: "Other", Prompt: "Look around", Cron: "0 9 * * *"}})
				h.Always(protocol.MsgWorkflowListReq, []protocol.WorkflowSpec{{ID: "other", Name: "Other", YAMLSource: "name: Other\n"}})
				h.Answer(c.kind, func(json.RawMessage) (any, string) {
					<-answer
					return map[string]any{"id": "other", "name": "Morning"}, ""
				})
			}, func(cx *core.Scope, s *state.AppState) core.Node {
				actions, body := c.page(cx, s)
				return core.Group{actions, body}
			})
			r.WaitFor(c.edit, 5*time.Second)
			r.Press(c.edit)
			r.WaitFor(c.submit, 5*time.Second)
			r.Press(c.submit)
			r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(c.kind)) == 1 })
			r.Press(c.open)
			r.Settle()
			if !r.Exists(c.submit) {
				t.Error("New closed the form instead of opening a new one")
			}
			lists := len(r.Host.Got(protocol.MsgScheduleListReq)) + len(r.Host.Got(protocol.MsgWorkflowListReq))
			close(answer)
			r.WaitUntil(5*time.Second, func() bool {
				return len(r.Host.Got(protocol.MsgScheduleListReq))+len(r.Host.Got(protocol.MsgWorkflowListReq)) > lists
			})
			r.Settle()
			if !r.Exists(c.submit) {
				t.Fatal("the answer closed the form that was opened since")
			}
			r.Press(c.open)
			r.WaitForGone(c.submit, 5*time.Second)
		})
	}
}

// TestSkillRowFollowsItsSkill changes what a skill is for while the settings list it.
func TestSkillRowFollowsItsSkill(t *testing.T) {
	r := fakehost.Start(t, nil, settingsProfilesAndSkills)
	r.State.Skills.Set([]protocol.AgentSkill{{ID: "pdf", Name: "pdf", Description: "Reads documents"}})
	r.WaitFor("text:Reads documents", 5*time.Second)
	r.State.Skills.Set([]protocol.AgentSkill{{ID: "pdf", Name: "pdf", Description: "Reads and fills documents"}})
	r.Settle()
	if !r.Exists("text:Reads and fills documents") {
		t.Error("the row still shows the old description")
	}
}
