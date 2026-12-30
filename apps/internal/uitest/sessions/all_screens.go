//go:build !js

package sessions

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func AllScreensVisualAcceptance(t *testing.T) {
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Seed a real project + workspace + bot + group so every core screen renders populated state.
	projDir := t.TempDir()
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: projDir, Name: "Kaji Demo"})
	if err != nil {
		t.Fatal(err)
	}
	wsCreated, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		ProjectID: proj.ID,
		Cwd:       projDir,
		Title:     "Acceptance Workspace",
	})
	if err != nil {
		t.Fatal(err)
	}
	botA, err := cl.CreateBot(ctx, protocol.BotCreateRequest{TemplateID: "pr-review", Provider: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	grp, err := cl.UpsertBotGroup(ctx, protocol.BotGroup{
		Name:         "发布协同群",
		Description:  "多机器人协作频道",
		MemberBotIDs: []string{botA.ID},
	})
	if err != nil {
		t.Fatal(err)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return fixture.Root(cx, state.BootOptions{
			DaemonURL:      d.WSURL(),
			AutoStartLocal: false,
			SkipFirstRun:   true,
		})
	}, nsgotest.Size(1280, 860), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{
		"kaji.activeNav":  `{"version":0,"value":"home"}`,
		"kaji.language":   `{"version":0,"value":"zh-Hans"}`,
		"kaji.appearance": `{"version":0,"value":"dark"}`,
	}))
	fixture.OpenJournal(app)

	// 1. Home
	app.WaitFor("id:home-surface", 10*time.Second)
	app.Settle()
	app.Screenshot("all-screens/01-home")

	// 2. Session Fleet (Lanes + Kanban)
	app.Press("id:nav-fleet")
	app.WaitFor("id:screen-fleet", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/02-fleet")

	app.Press("id:fleet-tab-kanban")
	app.Settle()
	app.Screenshot("all-screens/02b-fleet-kanban")

	// 3. Automations (Schedules + Workflows)
	app.Press("id:nav-automations")
	app.WaitFor("id:automations-surface", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/03-automations")

	app.Press("id:automations-tab-workflows")
	app.Settle()
	app.Screenshot("all-screens/03b-automations-workflows")

	// 4. Projects (List + Cleanup + Archived)
	app.Press("id:nav-more")
	app.WaitFor("id:nav-projects", 5*time.Second)
	app.Press("id:nav-projects")
	app.WaitFor("id:screen-projects", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/04-projects")

	app.Press("id:projects-tab-cleanup")
	app.Settle()
	app.Screenshot("all-screens/04b-projects-cleanup")

	// 5. Workspace View (Chat + Header + Composer). The sidebar lists the workspace once the daemon's event reaches it.
	app.WaitFor("id:ws-row-"+wsCreated.Workspace.ID, 5*time.Second)
	app.Press("id:ws-row-" + wsCreated.Workspace.ID)
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/04c-workspace")

	// 6. Usage Modal (Quotas + Resources)
	app.Press("id:sidebar-usage-summary")
	app.WaitFor("id:usage-modal", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/04d-usage-quotas")
	app.Press("id:usage-tab-resources")
	app.WaitFor("id:usage-resources", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/04e-usage-resources")
	app.Key("Escape")
	app.WaitForGone("id:usage-modal", 5*time.Second)

	// 7. New Workspace Dialog (localized zh-Hans fields)
	app.Press("id:nav-home")
	app.WaitFor("id:home-project", 5*time.Second)
	app.Press("id:home-project")
	app.WaitFor("id:home-project-other", 5*time.Second)
	app.Press("id:home-project-other")
	app.WaitFor("id:new-ws-title", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/04f-new-workspace-dialog")
	app.Key("Escape")
	app.WaitForGone("id:new-ws-title", 5*time.Second)

	// 8. Settings (General, Appearance, Providers, Worktrees, Secrets, Daemon, About)
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/05-settings-general")

	app.Press("id:settings-nav-appearance")
	app.WaitFor("id:settings-page-appearance", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/05b-settings-appearance")

	fixture.SelectSettingsSection(app, "providers")
	app.WaitFor("id:settings-page-providers", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/06-settings-providers")

	fixture.SelectSettingsSection(app, "daemon")
	app.WaitFor("id:settings-page-daemon", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/06b-settings-daemon")

	// 9. Command Center (works across macOS Cmd+K and headless/Linux Ctrl+K)
	fixture.LeaveSettings(app)
	app.Press("id:workbench-command")
	app.WaitFor("id:command-center-dialog", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/07-command-center")
	app.Key("Escape")
	app.WaitForGone("id:command-center-dialog", 5*time.Second)

	// 10. Create Bot from Chinese template -> verify localized bot name ("安全审计") & handle (@security-check)
	app.Press("id:sidebar-bots-new")
	app.WaitFor("id:bot-template-use-security-check", 5*time.Second)
	app.Press("id:bot-template-use-security-check")
	app.WaitFor("id:sidebar-bot-security-check", 10*time.Second)
	app.WaitFor("id:bot-header >> text:安全审计", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/08-bot-workspace-localized")

	app.Press("id:sidebar-bot-group-" + grp.ID)
	app.WaitFor("id:bot-group-screen", 5*time.Second)
	app.Press("id:bot-group-tab-settings")
	app.WaitFor("id:bot-group-members-panel", 5*time.Second)
	app.Settle()
	app.Screenshot("all-screens/09-bot-group-members")
}

// CompleteCoverageVisualAudit sweeps every remaining Settings section (all 16 not yet
// visually audited), every remaining core modal (Pair Device, Add Host, Import Session, Parallel
// Arena, New Schedule), and live Bot Chat -> Open Full Chat workspace jump.
func CompleteCoverageVisualAudit(t *testing.T) {
	fixture.SeedSessionHistory(t)
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	projDir := t.TempDir()
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: projDir, Name: "Kaji Full Audit"})
	if err != nil {
		t.Fatal(err)
	}
	baseWS, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		ProjectID: proj.ID,
		Cwd:       projDir,
		Title:     "Audit Base Workspace",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.CreateBot(ctx, protocol.BotCreateRequest{
		TemplateID: "pr-review",
		Name:       "PR 代码审查",
		Purpose:    "自动审查待你审阅的 Pull Request。",
		Provider:   "demo",
	}); err != nil {
		t.Fatal(err)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return fixture.Root(cx, state.BootOptions{
			DaemonURL:      d.WSURL(),
			AutoStartLocal: false,
			SkipFirstRun:   true,
		})
	}, nsgotest.Size(1280, 860), nsgotest.Idiom(core.IdiomDesktop), nsgotest.Storage(map[string]string{
		"kaji.language":   `{"version":0,"value":"zh-Hans"}`,
		"kaji.appearance": `{"version":0,"value":"dark"}`,
	}))
	fixture.OpenJournal(app)

	// 1. Live Bot Chat -> inline Permission approval, reactive streaming messages, and Provider/Model controls
	app.WaitFor("id:sidebar-bot-pr-review", 10*time.Second)
	app.Press("id:sidebar-bot-pr-review")
	app.WaitFor("id:bot-chat-input", 5*time.Second)
	app.WaitFor("id:bot-header-provider-badge", 5*time.Second)
	app.Type("id:bot-chat-input", "Run shell verification with permission")
	app.Press("id:bot-chat-send-btn")
	app.WaitFor("id:bot-home-session-card", 10*time.Second)
	app.WaitFor("id:bot-home-messages", 10*time.Second)
	app.WaitFor("id:bot-home-permissions", 10*time.Second)
	app.Settle()
	app.Screenshot("complete-audit/01-bot-live-session-permission")

	// Approve inline permission and verify it clears cleanly and renders full assistant reply
	allowBtns := app.Query("id:bot-home-permissions >> role:button")
	if len(allowBtns) == 0 {
		t.Fatal("expected inline permission buttons inside bot-home-permissions")
	}
	app.Advance(state.CardGuard)
	app.Press("id:bot-home-permissions >> text:仅允许一次")
	app.WaitForGone("id:bot-home-permissions", 10*time.Second)
	app.WaitFor("id:bot-home-messages >> text:Analysis for", 10*time.Second)
	app.Settle()
	app.Screenshot("complete-audit/02-bot-live-session-replied")
	// What the bot did is beside the conversation, not in it.
	app.Press("id:bot-tab-activity")
	app.WaitFor("id:bot-activity-feed >> text:Bash", 10*time.Second)
	app.WaitFor("id:bot-activity-feed >> id:tool-status-completed >> nth=0", 10*time.Second)

	// Verify Provider & Model selectors exist in Bot Settings (Access tab) and New Bot dialog
	app.Press("id:bot-tab-access")
	app.WaitFor("id:bot-provider-select", 5*time.Second)
	app.WaitFor("id:bot-model-select", 5*time.Second)
	app.Settle()
	app.Screenshot("complete-audit/02b-bot-provider-settings")

	app.Press("id:sidebar-bots-new")
	app.WaitFor("id:new-bot-dialog", 5*time.Second)
	app.WaitFor("id:new-bot-provider", 5*time.Second)
	app.Settle()
	app.Screenshot("complete-audit/02c-new-bot-provider-picker")
	app.Key("Escape")
	app.WaitForGone("id:new-bot-dialog", 5*time.Second)

	// 2. Parallel Arena launcher modal
	app.Press("id:nav-fleet")
	app.WaitFor("id:btn-fleet-launch-arena", 5*time.Second)
	app.Press("id:btn-fleet-launch-arena")
	app.WaitFor("id:arena-launcher-dialog", 5*time.Second)
	app.Settle()
	app.Screenshot("complete-audit/03-arena-dialog")
	app.Key("Escape")
	app.WaitForGone("id:arena-launcher-dialog", 5*time.Second)

	// 3. Automations -> New Schedule form
	app.Press("id:nav-automations")
	app.WaitFor("id:schedules-new-btn", 5*time.Second)
	app.Press("id:schedules-new-btn")
	app.WaitFor("id:sched-name", 5*time.Second)
	app.Settle()
	app.Screenshot("complete-audit/04-new-schedule")

	// 4. More modals: Pair Device, Add Host, Import Session
	app.Press("id:nav-more")
	app.WaitFor("id:nav-more-pair", 5*time.Second)
	app.Press("id:nav-more-pair")
	app.WaitFor("id:pair-device-dialog", 5*time.Second)
	app.Settle()
	app.Screenshot("complete-audit/05-pair-device")
	app.Key("Escape")
	app.WaitForGone("id:pair-device-dialog", 5*time.Second)

	app.Press("id:nav-more")
	app.WaitFor("id:nav-more-add-host", 5*time.Second)
	app.Press("id:nav-more-add-host")
	app.WaitFor("id:add-host-dialog", 5*time.Second)
	app.Settle()
	app.Screenshot("complete-audit/06-add-host")
	app.Key("Escape")
	app.WaitForGone("id:add-host-dialog", 5*time.Second)

	app.Press("id:nav-more")
	app.WaitFor("id:nav-import-session", 5*time.Second)
	app.Press("id:nav-import-session")
	app.WaitFor("id:import-session-dialog", 5*time.Second)
	app.Settle()
	app.Screenshot("complete-audit/07-import-session")
	app.Key("Escape")
	app.WaitForGone("id:import-session-dialog", 5*time.Second)

	// 5. Verify Settings -> Providers column alignment across Ready / Not installed / Demo rows
	// The rows are the tools' Settings; opened from the map, Settings shows the providers as tiles instead, so the tools are unfolded first.
	app.Press("id:ws-row-" + baseWS.Workspace.ID)
	fixture.ShowTools(app)
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 5*time.Second)
	fixture.SelectSettingsSection(app, "providers")
	app.WaitFor("id:settings-page-providers", 5*time.Second)
	app.WaitFor("id:provider-row-claude", 5*time.Second)
	app.Settle()
	app.Screenshot("complete-audit/settings-providers")

	absX := func(v *nsgotest.View) core.Points {
		var x core.Points
		for cur := v; cur != nil; cur = cur.Parent {
			x += cur.Frame.Origin.X
		}
		return x
	}
	var baseDetailX, baseConfigX, baseStatusX, baseStatusW, baseInstallX core.Points
	var haveDetail, haveConfig, haveStatus, haveInstall bool
	for _, pid := range []string{"claude", "codex", "opencode", "cursor", "kimi", "pi", "omp", "gemini", "kaji", "demo"} {
		if nodes := app.Query("id:provider-detail-" + pid); len(nodes) > 0 {
			x := absX(nodes[0])
			if !haveDetail {
				baseDetailX, haveDetail = x, true
			} else if diff := x - baseDetailX; diff > 0.5 || diff < -0.5 {
				t.Fatalf("provider-detail-%s absX=%.1f does not align with base absX=%.1f", pid, x, baseDetailX)
			}
		}
		if nodes := app.Query("id:provider-config-" + pid); len(nodes) > 0 {
			x := absX(nodes[0])
			if !haveConfig {
				baseConfigX, haveConfig = x, true
			} else if diff := x - baseConfigX; diff > 0.5 || diff < -0.5 {
				t.Fatalf("provider-config-%s absX=%.1f does not align with base absX=%.1f", pid, x, baseConfigX)
			}
		}
		if nodes := app.Query("id:provider-status-" + pid); len(nodes) > 0 {
			x := absX(nodes[0])
			w := nodes[0].Frame.Size.Width
			if !haveStatus {
				baseStatusX, baseStatusW, haveStatus = x, w, true
			} else {
				if diff := x - baseStatusX; diff > 0.5 || diff < -0.5 {
					t.Fatalf("provider-status-%s absX=%.1f does not align with base absX=%.1f", pid, x, baseStatusX)
				}
				if diff := w - baseStatusW; diff > 0.5 || diff < -0.5 {
					t.Fatalf("provider-status-%s width=%.1f does not match base width=%.1f", pid, w, baseStatusW)
				}
			}
		}
		if nodes := app.Query("id:provider-install-" + pid); len(nodes) > 0 {
			x := absX(nodes[0])
			if !haveInstall {
				baseInstallX, haveInstall = x, true
			} else if diff := x - baseInstallX; diff > 0.5 || diff < -0.5 {
				t.Fatalf("provider-install-%s absX=%.1f does not align with base absX=%.1f", pid, x, baseInstallX)
			}
		}
	}
	if !haveDetail || !haveConfig || !haveStatus {
		t.Fatalf("expected provider rows to render detail/config/status controls")
	}

	// 6. Sweep ALL 16 remaining Settings sections (every single page rendered & verified)
	sections := []string{
		"notifications",
		"shortcuts",
		"voice",
		"models",
		"profiles",
		"prompts",
		"session-tools",
		"worktrees",
		"integrations",
		"secrets",
		"hosts",
		"devices",
		"access",
		"tunnels",
		"plugins",
		"about",
	}
	for _, sec := range sections {
		fixture.SelectSettingsSection(app, sec)
		app.WaitFor("id:settings-page-"+sec, 5*time.Second)
		app.Settle()
		app.Screenshot("complete-audit/settings-" + sec)
	}
}
