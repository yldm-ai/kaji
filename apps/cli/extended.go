//go:build !js

package main

import (
	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/automationcmd"
	"github.com/yldm-ai/kaji/apps/cli/internal/daemoncmd"
	"github.com/yldm-ai/kaji/apps/cli/internal/gitcmd"
	"github.com/yldm-ai/kaji/apps/cli/internal/projectcmd"
	"github.com/yldm-ai/kaji/apps/cli/internal/sandboxcmd"
	"github.com/yldm-ai/kaji/apps/cli/internal/sessioncmd"
	"github.com/yldm-ai/kaji/apps/cli/internal/toolcmd"
)

func registerExtendedCommands(root *cobra.Command) {
	root.AddCommand(
		gitcmd.NewCloneCmd(),
		automationcmd.NewHeartbeatCmd(),
		automationcmd.NewLoopCmd(),
		automationcmd.NewHooksCmd(),
		daemoncmd.NewHostCmd(),
		daemoncmd.NewHubCmd(),
		daemoncmd.NewMachineCmd(),
		daemoncmd.NewPushCmd(),
		daemoncmd.NewClusterCmd(),
		daemoncmd.NewCloudCmd(),
		sandboxcmd.NewSandboxCmd(),
		daemoncmd.NewRolloutCmd(),
		daemoncmd.NewOnboardCmd(),
		projectcmd.NewOpenCmd(),
		projectcmd.NewScriptCmd(),
		projectcmd.NewDeployCmd(),
		toolcmd.NewSpeechCmd(),
		toolcmd.NewVideoCmd(),
		sessioncmd.NewUsageCmd(),
		sessioncmd.NewControlCmd(),
		sessioncmd.NewTasksCmd(),
		sessioncmd.NewSwarmCmd(),
		gitcmd.NewWorktreeCmd(),
		automationcmd.NewWorkflowCmd(),
		daemoncmd.NewTunnelCmd(),
		sessioncmd.NewSearchCmd(),
		toolcmd.NewProfileCmd(),
		automationcmd.NewSkillCmd(),
		daemoncmd.NewTailnetCmd(),
		daemoncmd.NewSSHTunnelCmd(),
		toolcmd.NewPTYWorkerCmd(),
		toolcmd.NewAgentWorkerCmd(),
		toolcmd.NewEveryAPIShimCmd(),
		toolcmd.NewToolHookCmd(),
		toolcmd.NewRemoteVideoCmd(),
		toolcmd.NewScreenGrantCmd(),
		toolcmd.NewIOSSimulatorCmd(),
		gitcmd.NewCheckoutCmd(),
		gitcmd.NewPRCmd(),
		automationcmd.NewArenaCmd(),
		automationcmd.NewBoardCmd(),
		automationcmd.NewLockCmd(),
		automationcmd.NewBotCmd(),
		daemoncmd.NewForwardCmd(),
		projectcmd.NewMirrorCmd(),
		toolcmd.NewSecretCmd(),
		toolcmd.NewGitHubTokenCmd(),
		toolcmd.NewPagesCmd(),
		toolcmd.NewMcpCmd(),
		toolcmd.NewRuleCmd(),
		toolcmd.NewKnowledgeCmd(),
	)
}
