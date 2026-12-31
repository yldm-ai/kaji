package screens

import (
	"cmp"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// daemonClusterSection shows the version of the active host's daemon and its last change, with the actions to update and roll back.
func daemonClusterSection(cx *core.Scope, app *state.AppState) core.Node {
	app.WatchDaemonCluster(cx)
	c := app.Lifecycle.Cluster
	status := func() protocol.DaemonVersions {
		if st := c.Status.Get(); st != nil {
			return *st
		}
		return protocol.DaemonVersions{}
	}
	canAct := func() bool {
		return !status().Managed && app.ServerInfo.Get().Access.Allows(protocol.PermDaemonManage)
	}
	rolling := func() bool {
		r := status().Rollout
		return r != nil && r.State == protocol.RolloutRunning
	}
	blocked := func() bool { return app.ConnStatus.Get() != "connected" || c.Sending.Get() || rolling() }
	return core.Show{
		When: func() bool { return c.Status.Get() != nil },
		Then: func(cx *core.Scope) core.Node {
			return core.Group{
				motion.FormSection{
					TitleFunc: func() string { return locales.ClusterTitle(cx) },
					Children: []core.Node{
						core.Show{
							When: func() bool { return status().Rollout != nil },
							Then: func(cx *core.Scope) core.Node {
								return motion.FormRow{
									TestID:     "cluster-rollout",
									TitleFunc:  func() string { return locales.ClusterLastChange(cx) },
									DetailFunc: func() string { return clusterRolloutText(cx, status().Rollout) },
									Control:    clusterRolloutBadge(cx, "cluster-rollout-state", func() *protocol.DaemonRollout { return status().Rollout }),
								}
							},
						},
						settingItem(cx, app, "daemon.cluster", motion.FormRow{
							TestID:    "cluster-updates",
							TitleFunc: func() string { return locales.ClusterUpdates(cx) },
							DetailFunc: func() string {
								if status().Managed {
									return locales.ClusterUnmanaged(cx)
								}
								return clusterUpdateText(cx, status().Update)
							},
							Control: core.Show{
								When: canAct,
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Direction: core.Row, Gap: 6},
										Children: []core.Node{
											core.Show{
												When: func() bool { return status().Previous != "" },
												Then: func(cx *core.Scope) core.Node {
													return motion.Action{
														TestID:   "cluster-rollback",
														TextFunc: func() string { return locales.ClusterRollBack(cx) },
														Variant:  ui.ButtonOutline,
														Size:     ui.SizeSmall,
														Disabled: blocked,
														OnPress:  func() { c.Confirm.Set(&protocol.DaemonVersionAction{Action: protocol.DaemonRollBack}) },
													}
												},
											},
											core.Show{
												When: func() bool { return status().Update != nil },
												Then: func(cx *core.Scope) core.Node {
													return motion.Action{
														TestID:   "cluster-update",
														TextFunc: func() string { return locales.ClusterUpdateNow(cx) },
														Icon:     lucide.RefreshCw,
														Variant:  ui.ButtonOutline,
														Size:     ui.SizeSmall,
														Disabled: func() bool { return blocked() || clusterChecking(status().Update) },
														OnPress:  func() { app.RunClusterAction(protocol.DaemonVersionAction{Action: protocol.DaemonUpdate}) },
													}
												},
											},
										},
									}
								},
							},
						}),
					},
				},
				clusterConfirmDialog(cx, clusterConfirm{
					TestID:  "cluster-confirm",
					Request: c.Confirm.Get,
					Status:  func(protocol.DaemonVersionAction) protocol.DaemonVersions { return status() },
					Close:   func() { c.Confirm.Set(nil) },
					Run: func() {
						if req := c.Confirm.GetUntracked(); req != nil {
							app.RunClusterAction(*req)
						}
					},
				}),
			}
		},
	}
}

// clusterRolloutBadge marks a rollout that is not done.
func clusterRolloutBadge(cx *core.Scope, id string, rollout func() *protocol.DaemonRollout) core.Node {
	return core.Show{
		When: func() bool { r := rollout(); return r != nil && r.State != protocol.RolloutDone },
		Then: func(cx *core.Scope) core.Node {
			return motion.State{
				TestID: id,
				TextFunc: func() string {
					switch r := rollout(); {
					case r != nil && r.State == protocol.RolloutFailed:
						return locales.ClusterFailed(cx)
					case r != nil && r.State == protocol.RolloutWaiting:
						return locales.ClusterWaiting(cx)
					}
					return locales.ClusterUpdating(cx)
				},
				VariantFunc: func() ui.BadgeVariant {
					if r := rollout(); r != nil && r.State == protocol.RolloutFailed {
						return ui.BadgeDanger
					}
					return ui.BadgeAccent
				},
			}
		},
	}
}

func clusterChecking(up *protocol.AutoUpdateStatus) bool {
	return up != nil && (up.State == protocol.AutoUpdateChecking || up.State == protocol.AutoUpdateInstalling)
}

func clusterRolloutText(cx *core.Scope, r *protocol.DaemonRollout) string {
	if r == nil {
		return ""
	}
	switch r.State {
	case protocol.RolloutRunning:
		return locales.ClusterRolloutRunning(cx, r.From, r.To)
	case protocol.RolloutWaiting:
		reason := r.Error
		if r.Busy != nil {
			reason = cmp.Or(shellkit.DaemonBusyText(cx, *r.Busy), reason)
		}
		return locales.ClusterRolloutWaiting(cx, r.To, reason)
	case protocol.RolloutFailed:
		return locales.ClusterRolloutFailed(cx, r.To, r.Error)
	}
	return locales.ClusterRolloutDone(cx, r.From, r.To)
}

func clusterUpdateText(cx *core.Scope, up *protocol.AutoUpdateStatus) string {
	if up == nil {
		return locales.ClusterUpdateOwnBuild(cx)
	}
	switch up.State {
	case protocol.AutoUpdateChecking:
		return locales.ClusterUpdateChecking(cx)
	case protocol.AutoUpdateInstalling:
		return locales.ClusterUpdateInstalling(cx, up.Latest)
	case protocol.AutoUpdateCurrent:
		return locales.ClusterUpdateCurrent(cx)
	case protocol.AutoUpdateWaiting:
		return locales.ClusterUpdateWaiting(cx, up.Latest)
	case protocol.AutoUpdateFailed:
		return locales.ClusterUpdateSkipped(cx, up.Latest)
	case protocol.AutoUpdateError:
		return locales.ClusterUpdateError(cx, up.Detail)
	case protocol.AutoUpdateOff:
		return locales.ClusterUpdateOff(cx)
	case protocol.AutoUpdatePinned:
		return locales.ClusterUpdatePinned(cx)
	}
	return locales.ClusterUpdateSoon(cx)
}

// clusterConfirm is a question before an action on a host's daemon.
type clusterConfirm struct {
	TestID string
	// Request is the action to confirm, nil while there is none.
	Request func() *protocol.DaemonVersionAction
	Status  func(protocol.DaemonVersionAction) protocol.DaemonVersions
	// Host names the host where the page shows several; nil otherwise.
	Host func() string
	// Harmless is for actions that stop nothing, whose button is not a warning.
	Harmless   bool
	Close, Run func()
}

// clusterConfirmDialog asks before an action and says what it does to the work that runs.
func clusterConfirmDialog(cx *core.Scope, c clusterConfirm) core.Node {
	// The words stay while the dialog closes.
	var last protocol.DaemonVersionAction
	request := func() protocol.DaemonVersionAction {
		if req := c.Request(); req != nil {
			last = *req
		}
		return last
	}
	rollback := func() bool { return request().Action == protocol.DaemonRollBack }
	role, variant := core.AlertDestructive, ui.ButtonDanger
	if c.Harmless {
		role, variant = core.AlertDefault, ui.ButtonPrimary
	}
	return motion.AlertDialog{
		TestID: c.TestID,
		Open:   func() bool { return c.Request() != nil },
		TitleFunc: func() string {
			switch req := request(); {
			case !rollback():
				return locales.NodeUpdateTitle(cx, c.Host())
			case c.Host != nil:
				return locales.NodeRollBackTitle(cx, c.Host(), c.Status(req).Previous)
			default:
				return locales.ClusterRollBackTitle(cx, c.Status(req).Previous)
			}
		},
		DescriptionFunc: func() string {
			if rollback() {
				return locales.ClusterRollBackText(cx)
			}
			return locales.NodeUpdateText(cx)
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				c.Close()
			}
		},
		Actions: []ui.AlertAction{
			{
				TestID:   c.TestID + "-cancel",
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Role:     core.AlertCancel,
				Variant:  ui.ButtonGhost,
				OnPress:  c.Close,
			},
			{
				TestID: c.TestID + "-go",
				TextFunc: func() string {
					if rollback() {
						return locales.ClusterRollBack(cx)
					}
					return locales.ClusterUpdateNow(cx)
				},
				Role:    role,
				Variant: variant,
				OnPress: c.Run,
			},
		},
	}
}
