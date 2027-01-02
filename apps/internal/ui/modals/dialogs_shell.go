package modals

import (
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/changelog"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// bulkArchiveDialog confirms archiving several workspaces when some could lose work (Paseo confirmRiskyBulkWorktreeArchive).
func bulkArchiveDialog(cx *core.Scope, app *state.AppState) core.Node {
	if s := sheetViews.Use(cx); s != nil {
		return s.BulkArchive(cx, app)
	}
	sh := app.Shell
	return motion.AlertDialog{
		TestID:    "bulk-archive-dialog",
		Open:      func() bool { return len(sh.BulkArchiveRisks.Get()) > 0 },
		TitleFunc: func() string { return locales.ShellArchiveCountTitle(cx, len(sh.BulkArchiveRisks.Get())) },
		DescriptionFunc: func() string {
			var lines []string
			for _, r := range sh.BulkArchiveRisks.Get() {
				if reasons := formdata.ArchiveRiskReasons(cx, r); len(reasons) > 0 {
					lines = append(lines, r.Workspace.Title+": "+strings.Join(reasons, ", "))
				}
			}
			return strings.Join(lines, "\n")
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				sh.BulkArchiveRisks.Set(nil)
			}
		},
		Actions: []ui.AlertAction{
			{
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Role:     core.AlertCancel,
				Variant:  ui.ButtonGhost,
				OnPress:  func() { sh.BulkArchiveRisks.Set(nil) },
			},
			{
				TestID: "bulk-archive-confirm",
				TextFunc: func() string {
					return formdata.ArchiveDeleteLabel(cx, slices.ContainsFunc(sh.BulkArchiveRisks.Get(), func(r state.ArchiveRisk) bool { return r.LocalFiles.Risky() }), locales.SessionArchive)
				},
				Role:    core.AlertDestructive,
				Variant: ui.ButtonDanger,
				OnPress: sh.ConfirmBulkArchive,
			},
		},
	}
}

// dirtyCloseDialog confirms closing editor tabs with unsaved edits.
func dirtyCloseDialog(cx *core.Scope, app *state.AppState) core.Node {
	if s := sheetViews.Use(cx); s != nil {
		return s.DirtyClose(cx, app)
	}
	sh := app.Shell
	return motion.AlertDialog{
		TestID:    "dirty-close-dialog",
		Open:      func() bool { return sh.DirtyClose.Get() != nil },
		TitleFunc: func() string { return locales.ShellDiscardTitle(cx) },
		DescriptionFunc: func() string {
			req := sh.DirtyClose.Get()
			if req == nil {
				return ""
			}
			names := make([]string, 0, len(req.Dirty))
			for _, p := range req.Dirty {
				names = append(names, filepath.Base(p))
			}
			return strings.Join(names, ", ")
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				sh.DirtyClose.Set(nil)
			}
		},
		Actions: []ui.AlertAction{
			{
				TestID:   "dirty-close-cancel",
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Role:     core.AlertCancel,
				Variant:  ui.ButtonGhost,
				OnPress:  func() { sh.DirtyClose.Set(nil) },
			},
			{
				TestID:   "dirty-close-discard",
				TextFunc: func() string { return locales.ShellDiscard(cx) },
				Role:     core.AlertDestructive,
				Variant:  ui.ButtonDanger,
				OnPress:  sh.ConfirmDirtyClose,
			},
		},
	}
}

// terminalCloseDialog confirms closing a terminal that still runs something.
func terminalCloseDialog(cx *core.Scope, app *state.AppState) core.Node {
	return motion.AlertDialog{
		TestID:    "terminal-close-dialog",
		Open:      func() bool { return app.TerminalClose.Get() != nil },
		TitleFunc: func() string { return locales.TerminalCloseTitle(cx) },
		DescriptionFunc: func() string {
			req := app.TerminalClose.Get()
			switch {
			case req == nil:
				return ""
			case len(req.Programs) == 0:
				return locales.TerminalCloseRunning(cx)
			}
			return locales.TerminalCloseRunningNamed(cx, strings.Join(req.Programs, ", "))
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				app.TerminalClose.Set(nil)
			}
		},
		Actions: []ui.AlertAction{
			{
				TestID:   "terminal-close-cancel",
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Role:     core.AlertCancel,
				Variant:  ui.ButtonGhost,
				OnPress:  func() { app.TerminalClose.Set(nil) },
			},
			{
				TestID:   "terminal-close-confirm",
				TextFunc: func() string { return locales.ActionClose(cx) },
				Role:     core.AlertDestructive,
				Variant:  ui.ButtonDanger,
				OnPress:  app.ConfirmTerminalClose,
			},
		},
	}
}

// Host suggestions work remotely. The native picker can only return paths for this computer.
func hostFolderField(cx *core.Scope, app *state.AppState, value *core.Signal[string], id string, placeholder func(*core.Scope) string) core.Node {
	return core.View{Style: core.Style{Direction: core.Row, Gap: 6, AlignItems: core.AlignStart}, Children: []core.Node{
		core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
			shellkit.PathField(cx, app, value, id, func() string { return placeholder(cx) }),
		}},
		core.Show{When: func() bool {
			idiom := cx.Env().Idiom()
			return app.ActiveHostID.Get() == "local" && (idiom == core.IdiomDesktop || idiom == core.IdiomMac)
		}, Then: func(cx *core.Scope) core.Node {
			return motion.Action{
				TestID: id + "-browse", TextFunc: func() string { return locales.WorkspaceMirrorBrowse(cx) },
				Variant: ui.ButtonOutline,
				OnPress: func() {
					cx.PickDirectories(core.PickDirectoriesOptions{}, func(dirs []core.Directory, err error) {
						if err != nil {
							app.NotifyError(err.Error())
						} else if len(dirs) > 0 && dirs[0].Path != "" && app.ActiveHostID.GetUntracked() == "local" {
							value.Set(dirs[0].Path)
						}
					})
				},
			}
		}},
	}}
}

// addProjectDialog is Paseo's add-project flow: a folder on the connected host, a repository of the user's GitHub account that the host finds a folder for, a GitHub repository to clone into a chosen folder, or a new folder, with suggestions from session history.
func addProjectDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	folder := core.NewSignal(cx, "")
	repo := core.NewSignal(cx, "")
	cloneDir := core.NewSignal(cx, "")
	parent := core.NewSignal(cx, "")
	name := core.NewSignal(cx, "")
	errText := core.NewSignal(cx, "")
	busy := core.NewSignal(cx, false)
	github := newGitHubImport(cx, app)
	cx.Effect(func() {
		if r := sh.AddProjectRepo.Get(); r != "" {
			cx.Untrack(func() {
				repo.Set(r)
				sh.AddProjectRepo.Set("")
			})
		}
	})

	// closed counts how often the dialog was closed. Closing it leaves what it started, such as a long clone, to run on its own, so the dialog is free for the next addition.
	closed := 0
	// adding is whether the dialog that shows began an addition. Closed without one, it takes along the prompt link that opened it.
	shown, adding := false, false
	cx.Effect(func() {
		open := sh.AddProjectOpen.Get()
		cx.Untrack(func() {
			if open {
				shown, adding = true, false
				cloneDir.Set(sh.CloneParent())
				return
			}
			if shown && !adding {
				app.ForgetPromptLink()
			}
			shown = false
			closed++
			busy.Set(false)
		})
	})

	// finish ends an addition, and shows the project with land. One the user no longer waits for neither takes them away from where they are nor touches a dialog they opened since.
	finish := func(waiting bool, err error, land func()) {
		if err != nil {
			if waiting {
				adding = false
				busy.Set(false)
				errText.Set(app.UserError(err))
			} else {
				app.NotifyError(err.Error())
			}
			return
		}
		if !waiting && sh.AddProjectOpen.GetUntracked() {
			return
		}
		busy.Set(false)
		errText.Set("")
		folder.Set("")
		repo.Set("")
		cloneDir.Set("")
		name.Set("")
		github.Clear()
		adding = true
		sh.AddProjectOpen.Set(false)
		if waiting && !sh.OnboardingOpen.GetUntracked() {
			land()
		}
	}
	listed := func() { app.OpenProjects(state.ProjectsTabList) }
	added := func() { finish(sh.AddProjectOpen.GetUntracked(), nil, listed) }
	submit := func() {
		if busy.GetUntracked() {
			return
		}
		since := closed
		waiting := func() bool { return closed == since }
		made := func(err error) { finish(waiting(), err, func() { app.Home.Show(true) }) }
		errText.Set("")
		switch sh.AddProjectTab.GetUntracked() {
		case state.AddProjectClone:
			r := strings.TrimSpace(repo.GetUntracked())
			if r == "" {
				errText.Set(locales.ShellRepoRequired(cx))
				return
			}
			adding = true
			busy.Set(true)
			app.NotifyInfo(locales.ShellCloning(cx, r))
			sh.CloneProject(r, strings.TrimSpace(cloneDir.GetUntracked()), waiting, made)
		case state.AddProjectGitHub:
			// Return in the field for the OAuth app signs in.
			if !github.Status.GetUntracked().Connected {
				if github.CanSignIn() {
					github.SignIn()
				}
				return
			}
			r := github.Repo()
			if r == "" {
				errText.Set(locales.ShellGithubPick(cx))
				return
			}
			adding = true
			busy.Set(true)
			app.NotifyInfo(locales.ShellCloning(cx, r))
			sh.ImportProject(github.Address(), waiting, made)
		case state.AddProjectNewFolder:
			adding = true
			busy.Set(true)
			sh.CreateProjectFolder(strings.TrimSpace(parent.GetUntracked()), name.GetUntracked(), waiting, made)
		default:
			p := strings.TrimSpace(folder.GetUntracked())
			if p == "" {
				errText.Set(locales.ShellFolderRequired(cx))
				return
			}
			adding = true
			busy.Set(true)
			sh.AddProjects([]string{p}, func(added []protocol.Project, failed map[string]string) {
				if msg, bad := failed[p]; bad {
					finish(waiting(), errorString(msg), listed)
					return
				}
				if !sh.OnboardingOpen.GetUntracked() {
					app.Home.PickProject(p)
				}
				finish(waiting(), nil, func() {
					app.SelectedProjID.Set(added[0].ID)
					listed()
				})
			})
		}
	}
	tab := func(id string, build func(cx *core.Scope) core.Node) core.Node {
		return core.Show{When: func() bool { return sh.AddProjectTab.Get() == id }, Then: build}
	}
	tabs := func() []ui.Option[string] {
		out := []ui.Option[string]{{Value: state.AddProjectFolder, Label: locales.ShellTabFolder(cx), TestID: "add-project-tab-folder"}}
		if app.ServerInfo.Get().Features.ProjectImport {
			out = append(out, ui.Option[string]{Value: state.AddProjectGitHub, Label: "GitHub", TestID: "add-project-tab-github"})
		}
		return append(out, []ui.Option[string]{
			{Value: state.AddProjectClone, Label: locales.ShellTabClone(cx), TestID: "add-project-tab-clone"},
			{Value: state.AddProjectNewFolder, Label: locales.ShellTabNewFolder(cx), TestID: "add-project-tab-new-folder"},
		}...)
	}
	setTab := func(v string) { errText.Set(""); sh.AddProjectTab.Set(v) }
	setOpen := func(open bool) {
		sh.AddProjectOpen.Set(open)
		if !open {
			errText.Set("")
		}
	}
	submitLabel := func() string {
		switch sh.AddProjectTab.Get() {
		case state.AddProjectGitHub:
			return locales.ShellImport(cx)
		case state.AddProjectClone:
			return locales.ShellClone(cx)
		case state.AddProjectNewFolder:
			return locales.ActionCreate(cx)
		}
		return locales.ShellAddProject(cx)
	}

	if s := sheetViews.Use(cx); s != nil {
		return s.AddProject(cx, app, formdata.AddProjectForm{
			Folder: folder, Repo: repo, CloneDir: cloneDir, Parent: parent, Name: name, Github: github,
			Err: errText.Get, Busy: busy.Get, Tabs: tabs, SetTab: setTab, Tab: tab,
			Submit: submit, SubmitLabel: submitLabel, Close: func() { setOpen(false) }, Added: added,
		})
	}
	return motion.Dialog{
		TestID:       "add-project-dialog",
		Open:         sh.AddProjectOpen.Get,
		TitleFunc:    func() string { return locales.ShellAddProject(cx) },
		OnOpenChange: func(open bool, _ base.Reason) { setOpen(open) },
		OnConfirm:    submit,
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 12, MinWidth: core.Pt(0)},
				Children: []core.Node{
					motion.Tabs[string]{
						TestID:      "add-project-tabs",
						OptionsFunc: tabs,
						Value:       sh.AddProjectTab.Get,
						OnChange:    setTab,
					},
					tab(state.AddProjectFolder, func(cx *core.Scope) core.Node {
						return core.View{
							Style: core.Style{Gap: 12},
							Children: []core.Node{
								formdata.ModalField(cx, func() string { return locales.ProjectsPath(cx) }, "",
									hostFolderField(cx, app, folder, "add-project-path", locales.ShellFolderPlaceholder)),
								theme.Textf(func() string { return locales.ShellSuggested(cx) }, 12.5, ui.Medium, colors.Text),
								core.Scroll{TestID: "add-project-suggestions", StyleFunc: func() core.Style {
									// Keep the centered dialog steady as provider history arrives.
									return core.Style{Height: core.Pt(min(208, max(72, cx.Env().Window().Height-420))), MinHeight: core.Pt(0)}
								}, Children: []core.Node{shellkit.SuggestionList(cx, app, added)}},
							},
						}
					}),
					tab(state.AddProjectGitHub, github.View),
					tab(state.AddProjectClone, func(cx *core.Scope) core.Node {
						return core.View{
							Style: core.Style{Gap: 12},
							Children: []core.Node{
								formdata.ModalField(cx, func() string { return locales.ShellRepository(cx) }, "", shellkit.RepoField(cx, app, repo, "add-project-repo")),
								formdata.ModalField(cx, func() string { return locales.ShellCloneInto(cx) }, "",
									hostFolderField(cx, app, cloneDir, "add-project-clone-dir", locales.ShellCloneIntoPlaceholder)),
							},
						}
					}),
					tab(state.AddProjectNewFolder, func(cx *core.Scope) core.Node {
						return core.View{
							Style: core.Style{Gap: 12},
							Children: []core.Node{
								formdata.ModalField(cx, func() string { return locales.ShellParentFolder(cx) }, "",
									hostFolderField(cx, app, parent, "add-project-parent", locales.ShellFolderPlaceholder)),
								formdata.ModalField(cx, func() string { return locales.ProjectsName(cx) }, "",
									motion.Input{
										TestID:    "add-project-name",
										Value:     name.Get,
										OnChange:  name.Set,
										LabelFunc: func() string { return locales.ProjectsName(cx) },
									}),
							},
						}
					}),
					core.Show{
						When: func() bool { return errText.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return theme.Textf(errText.Get, 12, ui.Regular, colors.Danger)
						},
					},
				},
			},
		},
		Footer: []core.Node{
			motion.Action{
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Variant:  ui.ButtonSecondary,
				OnPress:  func() { setOpen(false) },
			},
			motion.Action{
				TestID:   "add-project-submit",
				TextFunc: submitLabel,
				Variant:  ui.ButtonPrimary,
				Disabled: func() bool {
					return busy.Get() || sh.AddProjectTab.Get() == state.AddProjectGitHub && github.Repo() == ""
				},
				OnPress: submit,
			},
		},
	}
}

type errorString string

func (e errorString) Error() string { return string(e) }

// onboardingDialog lets a new client configure the host and start a first task. Returning clients can set up just the company or replay the tools tour.
func onboardingDialog(cx *core.Scope, app *state.AppState, openDesk func(state.NavSection)) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	step := sh.OnboardingStep
	company := app.StudioCompany
	managing := core.NewSignal(cx, false)
	setup := core.NewSignal(cx, "")
	settingUp := core.NewSignal(cx, false)
	canAdvance := func() bool {
		if id := setup.Get(); step.Get() == state.OnboardingProviders && id != "" {
			p := app.ProviderByID(id)
			return !settingUp.Get() && p != nil && p.Enabled && p.Status == protocol.ProviderStatusReady && app.HostStart().Provider == id
		}
		// From the agents on every step needs the host.
		return step.Get() != state.OnboardingProviders || !app.Home.Starting()
	}
	manageProviders := func() bool {
		return managing.Get() && step.Get() == state.OnboardingProviders && app.ServerInfo.Get().Access.Allows(protocol.PermDaemonManage)
	}
	stepTitle := func() string {
		switch step.Get() {
		case state.OnboardingLanguage:
			return locales.ShellOnboardLanguage(cx)
		case state.OnboardingCompany:
			return locales.ShellOnboardCompany(cx)
		case state.OnboardingProviders:
			if p := app.ProviderByID(setup.Get()); p != nil {
				return formdata.ProviderTitle(*p)
			}
			if manageProviders() {
				return locales.ShellProviderSettings(cx)
			}
			return locales.ShellOnboardProviders(cx)
		case state.OnboardingProjects:
			return locales.ShellOnboardProjects(cx)
		case state.OnboardingPhone:
			return locales.ShellOnboardPhone(cx)
		}
		return locales.ShellOnboardAppearance(cx)
	}
	page := func(n int, build func(cx *core.Scope) core.Node) core.Node {
		return motion.Reveal{When: func() bool { return step.Get() == n }, Then: build}
	}
	complete := func() { sh.FinishOnboarding(changelog.Latest()) }

	draft := newCompanyDraft(cx, app)
	busy := core.NewSignal(cx, false)
	failure := core.NewSignal(cx, "")
	rebase := false
	// Each opening starts from the host's company as it is now.
	cx.Effect(func() {
		if sh.OnboardingOpen.Get() {
			cx.Untrack(func() {
				draft.reset(company.Profile.Get())
				managing.Set(false)
				setup.Set("")
				rebase = false
				busy.Set(false)
				failure.Set("")
			})
		}
	})
	// rebase is set when the host refused the draft; once the host's company is read again at another revision, the step shows it, and the next save is checked against it.
	cx.Effect(func() {
		p := company.Profile.Get()
		if rebase && sh.OnboardingOpen.GetUntracked() && p.Revision != draft.base.Revision {
			rebase = false
			cx.Untrack(func() { draft.reset(p) })
		}
	})
	// saveCompany saves p and, when limits is set, the budget and turn ceiling the user typed; then runs after both are saved. A refusal stays on the step, and a wizard closed meanwhile does not move.
	saveCompany := func(p protocol.StudioProfile, limits bool, then func()) {
		monthly := strings.TrimSpace(draft.monthly.GetUntracked())
		turns := strings.TrimSpace(draft.turns.GetUntracked())
		var change func(*protocol.StudioLimits)
		if limits {
			var ok bool
			if change, ok = draft.limits(monthly, turns); !ok {
				failure.Set(locales.StudioInvalidLimits(cx))
				return
			}
		}
		settle := func(err error) {
			busy.Set(false)
			switch {
			case !sh.OnboardingOpen.GetUntracked():
			case err != nil:
				failure.Set(app.UserError(err))
			default:
				then()
			}
		}
		busy.Set(true)
		failure.Set("")
		saveLimits := func() {
			if change == nil {
				settle(nil)
				return
			}
			company.SaveLimits(change, func(err error) {
				if err == nil {
					draft.savedMonthly, draft.savedTurns = monthly, turns
				}
				settle(err)
			})
		}
		if draft.saved && reflect.DeepEqual(p, draft.base) && company.Profile.GetUntracked().Revision == draft.base.Revision {
			saveLimits()
			return
		}
		company.Save(p, func(saved protocol.StudioProfile, err error) {
			if err != nil {
				// A company another client saved meanwhile shows now if it is already here, or when the host's re-read brings it.
				if cur := company.Profile.GetUntracked(); cur.Revision != draft.base.Revision {
					draft.reset(cur)
				} else {
					rebase = true
				}
				settle(err)
				return
			}
			draft.base = saved
			draft.saved = true
			saveLimits()
		})
	}
	next := func() {
		if busy.GetUntracked() || !canAdvance() {
			return
		}
		advance := func() {
			managing.Set(false)
			setup.Set("")
			if sh.MoveOnboarding(1) {
				return
			}
			full := !sh.OnboardingOneStep()
			complete()
			if full {
				app.Home.Show(len(app.Projects.GetUntracked()) > 0)
				openDesk(state.NavHome)
			}
		}
		if step.GetUntracked() == state.OnboardingCompany {
			saveCompany(draft.profile(draft.base), true, advance)
			return
		}
		advance()
	}
	runDemo := func() {
		if busy.GetUntracked() || !sh.OnboardingOpen.GetUntracked() {
			return
		}
		busy.Set(true)
		failure.Set("")
		app.StartDemoWorkspace(func(err error) {
			busy.Set(false)
			if err != nil {
				failure.Set(app.UserError(err))
				return
			}
			complete()
			app.ActivePane.Set(state.PaneChat)
			openDesk(state.NavWorkspace)
		})
	}
	// Skipping a host's company setup saves the default company, so the host stops asking.
	skip := func() {
		if busy.GetUntracked() {
			return
		}
		if current := company.Profile.GetUntracked(); step.GetUntracked() == state.OnboardingCompany && current.Revision == 0 {
			p := protocol.DefaultStudioProfile()
			p.Language = draft.language()
			saveCompany(p, false, complete)
			return
		}
		complete()
	}
	steps := func() int { return len(sh.OnboardingSteps.Get()) }
	nextLabel := func() string {
		if sh.OnboardingPosition() >= steps()-1 {
			return locales.ShellFinish(cx)
		}
		return locales.ShellNext(cx)
	}
	closeWizard := func() {
		if !busy.GetUntracked() {
			complete()
		}
	}

	if s := sheetViews.Use(cx); s != nil {
		return s.Onboarding(cx, app, formdata.OnboardingForm{
			Title: stepTitle, Busy: busy.Get, Failure: failure.Get, NextLabel: nextLabel, Next: next, RunDemo: runDemo, Close: closeWizard,
			Back: func() { failure.Set(""); sh.MoveOnboarding(-1) },
		})
	}
	return motion.Dialog{
		TestID: "onboarding-dialog",
		Open:   sh.OnboardingOpen.Get,
		TitleFunc: func() string {
			if sh.OnboardingOneStep() {
				return stepTitle()
			}
			return locales.ShellOnboardWelcome(cx, core.App().Name)
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeWizard()
			}
		},
		Children: []core.Node{
			core.Scroll{TestID: "onboarding-pages", Style: core.Style{MinHeight: core.Pt(0), FlexShrink: core.Shrink(1)}, Children: []core.Node{
				core.View{
					Style: core.Style{Gap: 12, MinWidth: core.Pt(0)},
					Children: []core.Node{
						// A single step is named by the dialog's title.
						core.Dynamic(func(*core.Scope) core.Node {
							n := steps()
							if n < 2 {
								return core.Group{}
							}
							plain := shellkit.Plain(cx, app)
							heading := shellkit.Heading(cx, app, "onboarding-route", lucide.Compass, func() string { return locales.CampusMap(cx) + "  ◆  " + stepTitle() }, func() string {
								of := locales.ShellStepOf(cx, strconv.Itoa(sh.OnboardingPosition()+1), strconv.Itoa(steps()))
								if plain {
									return stepTitle() + "  ·  " + of
								}
								return of
							})
							var segments []core.Node
							for i := 0; i < n; i++ {
								segments = append(segments, core.View{Style: core.Style{Height: core.Pt(5), CornerRadius: 3, FlexGrow: 1}, StyleFunc: func() core.Style {
									if i <= sh.OnboardingPosition() {
										return core.Style{Background: colors.Accent()}
									}
									return core.Style{Background: colors.Line()}
								}})
							}
							return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{heading, core.View{Style: core.Style{Direction: core.Row, Gap: 5}, Children: segments}}}
						}),
						page(state.OnboardingLanguage, func(cx *core.Scope) core.Node {
							return onboardingLanguages(cx, app)
						}),
						page(state.OnboardingCompany, func(cx *core.Scope) core.Node {
							return onboardingCompany(cx, draft, failure.Get)
						}),
						page(state.OnboardingAppearance, func(cx *core.Scope) core.Node {
							return shellkit.ThemeModes(cx, app)
						}),
						page(state.OnboardingProviders, func(cx *core.Scope) core.Node {
							return core.Show{
								When: manageProviders,
								Then: func(cx *core.Scope) core.Node { return screens.OnboardingProviderSettings(cx, app) },
								Else: func(cx *core.Scope) core.Node {
									return core.Show{
										When: func() bool { return setup.Get() != "" },
										Then: func(cx *core.Scope) core.Node {
											return onboardingAgentSetup(cx, app, setup.GetUntracked(), settingUp, func() {
												setup.Set("")
												managing.Set(true)
											})
										},
										Else: func(cx *core.Scope) core.Node {
											return onboardingProviders(cx, app, func() { managing.Set(true) }, func(id string) {
												settingUp.Set(false)
												setup.Set(id)
											})
										},
									}
								},
							}
						}),
						page(state.OnboardingProjects, func(cx *core.Scope) core.Node { return onboardingProjects(cx, app) }),
						page(state.OnboardingPhone, func(cx *core.Scope) core.Node {
							return onboardingSummary(cx, app, busy.Get, failure.Get, runDemo, next, func(id string) {
								settingUp.Set(false)
								setup.Set(id)
								step.Set(state.OnboardingProviders)
							})
						}),
					},
				},
			}},
		},
		Footer: []core.Node{
			motion.Action{
				TestID:   "onboarding-skip",
				TextFunc: func() string { return locales.ShellSkip(cx) },
				Variant:  ui.ButtonGhost,
				Disabled: busy.Get,
				OnPress:  skip,
			},
			core.Show{
				When: func() bool { return sh.OnboardingPosition() > 0 || setup.Get() != "" || managing.Get() },
				Then: func(cx *core.Scope) core.Node {
					return motion.Action{
						TestID:   "onboarding-back",
						TextFunc: func() string { return locales.ShellBack(cx) },
						Variant:  ui.ButtonSecondary,
						Disabled: busy.Get,
						OnPress: func() {
							failure.Set("")
							if setup.GetUntracked() != "" {
								setup.Set("")
								return
							}
							if managing.GetUntracked() {
								managing.Set(false)
								return
							}
							sh.MoveOnboarding(-1)
						},
					}
				},
			},
			motion.Action{
				TestID:   "onboarding-next",
				TextFunc: nextLabel,
				Variant:  ui.ButtonPrimary,
				Disabled: func() bool { return busy.Get() || !canAdvance() },
				OnPress:  next,
			},
		},
	}
}

// onboardingChoice is one selectable card of a wizard step: a title, and a line about it when detail is set.
func onboardingChoice(cx *core.Scope, testID string, basis core.Points, title, detail func() string, selected func() bool, choose func()) core.Node {
	colors := ui.ColorsOf(cx)
	children := []core.Node{core.Text{ContentFunc: title, MaxLines: 1, Style: core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(colors.Text)}}
	if detail != nil {
		children = append(children, core.Text{ContentFunc: detail, MaxLines: 2, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Muted)})
	}
	return motion.Button{
		TestID:    testID,
		LabelFunc: title,
		Selected:  selected,
		OnPress:   func(core.PressEvent) { choose() },
		Style:     core.Style{FlexGrow: 1, FlexBasis: core.Pt(basis), MinWidth: core.Pt(0), Gap: 4, Padding: core.Symmetric(10, 12), CornerRadius: 10, BorderWidth: 1.5},
		StyleFunc: func() core.Style {
			if selected() {
				return core.Style{BorderColor: colors.Accent(), Background: colors.Now().Selection}
			}
			return core.Style{BorderColor: colors.Line()}
		},
		Children: children,
	}
}

// languageChoices are the app's languages in their own names, after following the system (the Settings language select).
func languageChoices(cx *core.Scope) []ui.Option[string] {
	return []ui.Option[string]{
		{Value: "", LabelFunc: func() string { return locales.LanguageSystem(cx) }, TestID: "system"},
		{Value: "en", Label: "English", TestID: "en"},
		{Value: "zh-Hans", Label: "简体中文", TestID: "zh-Hans"},
		{Value: "ja", Label: "日本語", TestID: "ja"},
	}
}

// onboardingLanguages switches the app's language as soon as one is chosen, so the rest of the wizard reads in it.
func onboardingLanguages(cx *core.Scope, app *state.AppState) core.Node {
	var nodes []core.Node
	for _, o := range languageChoices(cx) {
		label := func() string {
			if o.LabelFunc != nil {
				return o.LabelFunc()
			}
			return o.Label
		}
		nodes = append(nodes, onboardingChoice(cx, "onboarding-language-"+o.TestID, 150, label, nil,
			func() bool { return app.LanguagePref.Get() == o.Value },
			func() { _ = app.LanguagePref.Set(o.Value) }))
	}
	return core.View{TestID: "onboarding-languages", Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8}, Children: nodes}
}

// companyDraft is the company the wizard edits before it saves it to the host.
type companyDraft struct {
	app *state.AppState
	// base is the host's company the draft started from. Saving on top of it lets the host refuse a draft that another client's change overtook.
	base                     protocol.StudioProfile
	saved                    bool
	savedMonthly, savedTurns string
	kind                     *core.Signal[string]
	floors                   *core.Signal[int]
	hires                    *core.Signal[int]
	// work is the chosen work language; until chosen it follows the app's language (language).
	work    *core.Signal[string]
	chosen  *core.Signal[bool]
	monthly *core.Signal[string]
	turns   *core.Signal[string]
}

func newCompanyDraft(cx *core.Scope, app *state.AppState) *companyDraft {
	p := protocol.DefaultStudioProfile()
	return &companyDraft{app: app, kind: core.NewSignal(cx, p.Kind), floors: core.NewSignal(cx, p.Floors), hires: core.NewSignal(cx, p.Hires), work: core.NewSignal(cx, ""), chosen: core.NewSignal(cx, false), monthly: core.NewSignal(cx, ""), turns: core.NewSignal(cx, "")}
}

// reset starts the draft from the host's company. A company the host already saved keeps its work language; a new one follows the app's language.
func (d *companyDraft) reset(p protocol.StudioProfile) {
	d.base = p
	d.saved = false
	d.savedMonthly, d.savedTurns = "", ""
	d.kind.Set(p.Kind)
	d.floors.Set(p.Floors)
	d.hires.Set(p.Hires)
	d.work.Set(p.Language)
	d.chosen.Set(p.Revision > 0)
	d.monthly.Set("")
	d.turns.Set("")
}

// language is the work language to save: the chosen one, else the app's language when sessions can write in it, else the owner's language ("").
func (d *companyDraft) language() string {
	if d.chosen.Get() {
		return d.work.Get()
	}
	if lang := d.app.LanguagePref.Get(); slices.Contains(protocol.StudioLanguages[:], lang) {
		return lang
	}
	return ""
}

// profile is base, the host's company the draft started from, with the draft's choices.
func (d *companyDraft) profile(base protocol.StudioProfile) protocol.StudioProfile {
	p := base
	p.Leads = slices.Clone(base.Leads)
	p.Kind = d.kind.GetUntracked()
	p.Floors = d.floors.GetUntracked()
	p.Hires = d.hires.GetUntracked()
	p.Seats = min(p.Seats, p.Hires)
	p.Language = core.Untracked(d.app.Scope, d.language)
	return p
}

// headcount is how many people the draft company can staff.
func (d *companyDraft) headcount() int {
	return protocol.StudioProfile{Floors: d.floors.Get(), Hires: d.hires.Get()}.Headcount()
}

// limits parses the typed budget and turn ceiling into a change of the host's limits. An empty field leaves its limit alone; nil means neither was typed.
func (d *companyDraft) limits(monthly, turns string) (func(*protocol.StudioLimits), bool) {
	if monthly == d.savedMonthly {
		monthly = ""
	}
	if turns == d.savedTurns {
		turns = ""
	}
	if monthly == "" && turns == "" {
		return nil, true
	}
	usd, daily := -1.0, -1
	if monthly != "" {
		n, err := strconv.ParseFloat(monthly, 64)
		if err != nil || !protocol.ValidStudioBudget(n) {
			return nil, false
		}
		usd = n
	}
	if turns != "" {
		n, err := strconv.Atoi(turns)
		if err != nil || n < 0 || n > 1000000 {
			return nil, false
		}
		daily = n
	}
	return func(v *protocol.StudioLimits) {
		if usd >= 0 {
			v.MonthlyUSD = usd
		}
		if daily >= 0 {
			v.DailyTurns = daily
		}
	}, true
}

// onboardingCompany sets the host's company type, size and work language, with an optional budget and turn ceiling. failure is the host's refusal of the last save.
func onboardingCompany(cx *core.Scope, d *companyDraft, failure func() string) core.Node {
	colors := ui.ColorsOf(cx)
	kinds := map[string][2]func(*core.Scope) string{
		protocol.StudioKindGame:     {locales.StudioKindGameTitle, locales.StudioKindGameBlurb},
		protocol.StudioKindSoftware: {locales.StudioKindSoftwareTitle, locales.StudioKindSoftwareBlurb},
		protocol.StudioKindAgency:   {locales.StudioKindAgencyTitle, locales.StudioKindAgencyBlurb},
		protocol.StudioKindContent:  {locales.StudioKindContentTitle, locales.StudioKindContentBlurb},
	}
	var cards []core.Node
	for _, kind := range protocol.StudioKinds {
		text := kinds[kind]
		cards = append(cards, onboardingChoice(cx, "onboarding-kind-"+kind, 200,
			func() string { return text[0](cx) }, func() string { return text[1](cx) },
			func() bool { return d.kind.Get() == kind },
			func() { d.kind.Set(kind) }))
	}
	counts := func(prefix string, n int) []ui.Option[int] {
		out := make([]ui.Option[int], n)
		for i := range out {
			out[i] = ui.Option[int]{Value: i + 1, Label: strconv.Itoa(i + 1), TestID: prefix + strconv.Itoa(i+1)}
		}
		return out
	}
	work := []ui.Option[string]{{Value: "", LabelFunc: func() string { return locales.ShellOnboardWorkLanguageOwner(cx) }, TestID: "onboarding-work-language-owner"}}
	for _, o := range languageChoices(cx)[1:] {
		o.TestID = "onboarding-work-language-" + o.TestID
		work = append(work, o)
	}
	limit := func(id string, label func(*core.Scope) string, value *core.Signal[string], keys core.KeyboardType) core.Node {
		return core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(180), MinWidth: core.Pt(0)}, Children: []core.Node{
			formdata.ModalField(cx, func() string { return label(cx) }, "", motion.Input{
				TestID:          "onboarding-" + id,
				Value:           value.Get,
				OnChange:        value.Set,
				LabelFunc:       func() string { return label(cx) },
				PlaceholderFunc: func() string { return locales.ShellOnboardNoLimit(cx) },
				KeyboardType:    keys,
			}),
		}}
	}
	return core.View{
		TestID: "onboarding-company",
		Style:  core.Style{Gap: 14, MinWidth: core.Pt(0)},
		Children: []core.Node{
			formdata.ModalField(cx, func() string { return locales.ShellOnboardCompanyType(cx) }, "",
				core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8}, Children: cards}),
			formdata.ModalField(cx, func() string { return locales.ShellOnboardFloors(cx) }, "",
				motion.Tabs[int]{TestID: "onboarding-floors", Variant: ui.TabsSegmented, Equal: true, Options: counts("onboarding-floors-", protocol.StudioFloors), Value: d.floors.Get, OnChange: d.floors.Set, LabelFunc: func() string { return locales.ShellOnboardFloors(cx) }}),
			formdata.ModalField(cx, func() string { return locales.ShellOnboardSpecialists(cx) }, "",
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, MinWidth: core.Pt(0)}, Children: []core.Node{
					core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
						motion.Tabs[int]{TestID: "onboarding-hires", Variant: ui.TabsSegmented, Equal: true, Options: counts("onboarding-hires-", protocol.MaxStudioHires), Value: d.hires.Get, OnChange: d.hires.Set, LabelFunc: func() string { return locales.ShellOnboardSpecialists(cx) }},
					}},
					motion.Badge{TestID: "onboarding-headcount", TextFunc: func() string { return locales.ShellOnboardHeadcount(cx, d.headcount()) }},
				}}),
			formdata.ModalField(cx, func() string { return locales.ShellOnboardWorkLanguage(cx) }, "",
				motion.Select[string]{
					TestID:    "onboarding-work-language",
					Value:     d.language,
					OnChange:  func(v string) { d.work.Set(v); d.chosen.Set(true) },
					LabelFunc: func() string { return locales.ShellOnboardWorkLanguage(cx) },
					Options:   work,
				}),
			core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 12}, Children: []core.Node{
				limit("monthly-budget", locales.StudioDeskMonthly, d.monthly, core.KeyboardDecimal),
				limit("daily-turns", locales.StudioDeskTurnLimit, d.turns, core.KeyboardNumber),
			}},
			core.Show{
				When: func() bool { return failure() != "" },
				Then: func(cx *core.Scope) core.Node {
					return theme.Textf(failure, 12, ui.Regular, colors.Danger)
				},
			},
		},
	}
}

func onboardingProviders(cx *core.Scope, app *state.AppState, manage func(), configure func(string)) core.Node {
	colors := ui.ColorsOf(cx)
	canManage := func() bool { return app.ServerInfo.Get().Access.Allows(protocol.PermDaemonManage) }
	return core.View{TestID: "onboarding-providers", Style: core.Style{Gap: 6}, Children: []core.Node{
		core.Show{When: func() bool { return len(app.Providers.Get()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return core.Show{When: app.Home.Starting, Then: func(cx *core.Scope) core.Node { return shellkit.Starting(cx, app, colors.Muted) }, Else: func(cx *core.Scope) core.Node {
				return core.Show{When: func() bool { return shellkit.ConnProblem(cx, app) == "" }, Then: func(cx *core.Scope) core.Node {
					return theme.Textf(func() string { return locales.ShellOnboardNoAgents(cx) }, 13, ui.Regular, colors.Muted)
				}, Else: func(cx *core.Scope) core.Node {
					// Without its host the wizard has no agents to offer: it says why and how to bring the host back.
					return core.View{TestID: "onboarding-host-problem", Style: core.Style{Gap: 8, AlignItems: core.AlignStart}, Children: []core.Node{
						theme.Textf(func() string { return shellkit.ConnProblem(cx, app) }, 13, ui.Regular, colors.Danger),
						motion.Action{TestID: "onboarding-host-retry", Variant: ui.ButtonOutline, Size: ui.SizeSmall,
							TextFunc: func() string { label, _ := shellkit.ConnRemedy(cx, app); return label },
							OnPress:  func() { _, run := shellkit.ConnRemedy(cx, app); run() }},
					}}
				}}
			}}
		}},
		core.Each(app.AgentsToSetUp, func(p protocol.ProviderSnapshotEntry) string { return p.Provider },
			func(cx *core.Scope, item func() protocol.ProviderSnapshotEntry, _ func() int) core.Node {
				id := item().Provider
				ready := func() bool { return item().Enabled && item().Status == protocol.ProviderStatusReady }
				chosen := func() bool { return ready() && app.HostStart().Provider == id }
				label := func() string { return formdata.ProviderTitle(item()) }
				return motion.Button{
					TestID: "onboarding-provider-" + id, LabelFunc: label, Selected: chosen, Disabled: func() bool { return !ready() && !canManage() },
					OnPress: func(core.PressEvent) {
						if ready() {
							app.Home.SetDefaultProvider(id)
						}
						if id != "demo" && canManage() {
							configure(id)
						}
					},
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(6, 8), CornerRadius: 8, BorderWidth: 1},
					StyleFunc: func() core.Style {
						if chosen() {
							return core.Style{BorderColor: colors.Accent(), Background: colors.Now().Selection}
						}
						return core.Style{BorderColor: colors.Line()}
					},
					Children: []core.Node{
						theme.ProviderMark{Provider: id, Extends: item().Extends, Size: 16, TestID: "provider-icon-" + id},
						core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: 13}, StyleFunc: theme.Colored(colors.Text)},
						core.Show{When: chosen, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.Check, 16, colors.Accent) }},
						motion.Badge{TextFunc: func() string { return formdata.ProviderStatusText(cx, item()) }},
						core.Show{When: func() bool { return id != "demo" && canManage() }, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.ChevronRight, 14, colors.Muted) }},
					},
				}
			}),
		core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6, JustifyContent: core.JustifyCenter}, Children: []core.Node{
			motion.Action{TestID: "onboarding-refresh-providers", TextFunc: func() string { return locales.ExplorerRefresh(cx) }, Icon: lucide.RefreshCw, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: app.RefreshProviders},
			core.Show{When: func() bool { return app.ServerInfo.Get().Access.Allows(protocol.PermDaemonManage) }, Then: func(cx *core.Scope) core.Node {
				return motion.Action{TestID: "onboarding-open-providers", TextFunc: func() string { return locales.ShellProviderSettings(cx) }, Icon: lucide.Settings, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: manage}
			}},
		}},
	}}
}

func onboardingProjects(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	canAdd := func() bool { return app.ServerInfo.Get().Access.Allows(protocol.PermWorkspaceManage) }
	return core.View{TestID: "onboarding-projects", Style: core.Style{Gap: 10}, Children: []core.Node{
		core.Show{When: func() bool { return len(app.Projects.Get()) != 0 }, Then: func(cx *core.Scope) core.Node {
			return motion.Select[string]{
				TestID: "onboarding-project", LabelFunc: func() string { return locales.HomeProject(cx) },
				Value: func() string {
					if p := app.Home.Project(); p != nil {
						return p.ID
					}
					return ""
				},
				OptionsFunc: func() []ui.Option[string] {
					var options []ui.Option[string]
					for _, p := range app.Projects.Get() {
						options = append(options, ui.Option[string]{Value: p.ID, Label: p.Name, TestID: "onboarding-project-" + p.ID})
					}
					return options
				},
				OnChange: app.Home.SetProject,
			}
		}, Else: func(cx *core.Scope) core.Node {
			return theme.Textf(func() string {
				if canAdd() {
					return locales.ShellOnboardProjectLater(cx)
				}
				return locales.ProjectsEmpty(cx)
			}, 13, ui.Regular, colors.Muted)
		}},
		core.Show{When: canAdd, Then: func(cx *core.Scope) core.Node {
			return core.Group{
				motion.Action{
					TestID: "onboarding-add-project", TextFunc: func() string { return locales.ShellAddProject(cx) },
					Icon: lucide.FolderPlus, Variant: ui.ButtonOutline, OnPress: func() {
						sh.AddProjectTab.Set(state.AddProjectFolder)
						sh.AddProjectOpen.Set(true)
					},
				},
				core.Show{When: func() bool {
					return app.ServerInfo.Get().Access.Allows(protocol.PermWorkspaceRead) && (!sh.ProjectSuggestionsLoaded.Get() || len(sh.ProjectSuggestions.Get()) > 0)
				}, Then: func(cx *core.Scope) core.Node { return shellkit.SuggestionList(cx, app, nil) }},
			}
		}},
	}}
}

func onboardingSummary(cx *core.Scope, app *state.AppState, busy func() bool, failure func() string, runDemo, finish func(), signIn func(id string)) core.Node {
	colors := ui.ColorsOf(cx)
	row := func(icon func() *core.SVG, label func(*core.Scope) string, value func() string) core.Node {
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, MinWidth: core.Pt(0)}, Children: []core.Node{
			theme.Icon(icon, 16, colors.Accent),
			theme.Textf(func() string { return label(cx) }, 12.5, ui.Regular, colors.Muted),
			core.View{Style: core.Style{FlexGrow: 1}},
			core.Text{ContentFunc: value, MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)}, StyleFunc: theme.Colored(colors.Text)},
		}}
	}
	return core.View{TestID: "onboarding-summary", Style: core.Style{Gap: 14}, Children: []core.Node{
		core.View{Style: core.Style{Gap: 12, Padding: core.All(12), CornerRadius: 10, BorderWidth: 1}, StyleFunc: func() core.Style { return core.Style{BorderColor: colors.Line()} }, Children: []core.Node{
			row(lucide.Bot, locales.ShellOnboardDefaultAgent, func() string {
				if p := app.ProviderByID(app.HostStart().Provider); p != nil && p.Enabled && p.Status == protocol.ProviderStatusReady {
					return formdata.ProviderTitle(*p)
				}
				return locales.ShellOnboardNoAgents(cx)
			}),
			row(lucide.FolderOpen, locales.HomeProject, func() string {
				if p := app.Home.Project(); p != nil {
					return p.Name
				}
				return locales.ShellNoProject(cx)
			}),
		}},
		core.Show{When: func() bool { return app.ServerInfo.Get().Access.Allows(protocol.PermWorkspaceManage) }, Then: func(cx *core.Scope) core.Node {
			return screens.FirstTask(cx, app, busy, runDemo, finish, signIn)
		}},
		core.Show{When: func() bool { return failure() != "" }, Then: func(cx *core.Scope) core.Node {
			return theme.Textf(failure, 12, ui.Regular, colors.Danger)
		}},
		core.Show{When: func() bool { return !busy() && app.ServerInfo.Get().Access.Allows(protocol.PermAccessManage) }, Then: func(cx *core.Scope) core.Node {
			return core.Show{When: func() bool { return app.ConnStatus.Get() == "connected" }, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Gap: 8}, Children: []core.Node{
					theme.Textf(func() string { return locales.ShellPhoneHint(cx) }, 12.5, ui.Regular, colors.Muted),
					motion.Action{TestID: "onboarding-pair", TextFunc: func() string { return locales.HostPair(cx) }, Icon: lucide.QrCode, Variant: ui.ButtonOutline, OnPress: func() { app.PairDialogOpen.Set(true) }},
				}}
			}, Else: func(cx *core.Scope) core.Node {
				return motion.Action{TestID: "onboarding-retry-pair", TextFunc: func() string { return locales.ShellOnboardPairUnavailable(cx) + " · " + locales.MediaRetry(cx) }, Icon: lucide.RefreshCw, Variant: ui.ButtonGhost, OnPress: app.RefreshAll}
			}}
		}},
	}}
}

// changelogDialog is the what's-new sheet over the embedded release notes, the latest release first and older ones a page at a time (Paseo changelog-sheet.tsx and use-revealed-releases.ts).
func changelogDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	releases := changelog.Releases()
	shown := core.NewSignal(cx, 5)
	visible := func() []changelog.Release {
		n := shown.Get()
		if n > len(releases) {
			n = len(releases)
		}
		return releases[:n]
	}
	more := func() { shown.Update(func(v int) int { return v + 10 }) }
	if s := sheetViews.Use(cx); s != nil {
		return s.Changelog(cx, app, visible, func() bool { return shown.Get() < len(releases) }, more, func(cx *core.Scope) core.Node { return keymapComparison(cx, app) })
	}
	return motion.Dialog{
		TestID:    "changelog-dialog",
		Open:      sh.ChangelogOpen.Get,
		TitleFunc: func() string { return locales.ShellWhatsNew(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				sh.CloseChangelog(changelog.Latest())
			}
		},
		Children: []core.Node{
			core.Scroll{
				Style: core.Style{MinWidth: core.Pt(360), MaxHeight: core.Pt(520)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Gap: 18},
						Children: []core.Node{
							core.Show{
								When: sh.KeymapNotice.Get,
								Then: func(cx *core.Scope) core.Node { return keymapComparison(cx, app) },
							},
							core.Each(visible, func(r changelog.Release) string { return r.Version },
								func(cx *core.Scope, item func() changelog.Release, _ func() int) core.Node {
									r := item()
									children := []core.Node{
										core.View{
											Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 8},
											Children: []core.Node{
												theme.Textf(func() string { return r.Version }, 15, ui.Semibold, colors.Text),
												theme.Textf(func() string { return r.Date }, 12, ui.Regular, colors.Muted),
											},
										},
									}
									if r.Highlights != "" {
										children = append(children, ui.TextView{Markdown: r.Highlights, Selectable: true})
									}
									if len(r.Sections) > 0 {
										groups := make([]core.Node, len(r.Sections))
										for i, s := range r.Sections {
											open := core.NewSignal(cx, false)
											count := strconv.Itoa(s.Entries())
											groups[i] = ui.Collapsible{
												TestID: "changelog-group-" + strconv.Itoa(i), Open: open.Get, OnOpenChange: open.Set,
												Variant: ui.CollapsibleArrowLeft, Text: s.Title + ", " + count,
												Trigger: []core.Node{
													theme.Textf(func() string { return s.Title }, 13, ui.Semibold, colors.Text),
													theme.Textf(func() string { return count }, 12, ui.Regular, colors.Muted),
												},
												Content: ui.TextView{Markdown: s.Body, Selectable: true},
											}
										}
										children = append(children, core.View{Style: core.Style{Gap: 2, Padding: core.Edges{Left: 3}}, Children: groups}) // room for the focus ring, which the scroll view cuts
									}
									return core.View{TestID: "changelog-release-" + r.Version, Style: core.Style{Gap: 8}, Children: children}
								}),
							motion.Reveal{
								When: func() bool { return shown.Get() < len(releases) },
								Then: func(cx *core.Scope) core.Node {
									return motion.Action{
										TextFunc: func() string { return locales.ShellShowMore(cx) },
										Variant:  ui.ButtonGhost,
										Size:     ui.SizeSmall,
										OnPress:  more,
									}
								},
							},
						},
					},
				},
			},
		},
		Footer: []core.Node{
			motion.Action{
				TestID:   "changelog-close",
				TextFunc: func() string { return locales.ActionClose(cx) },
				Variant:  ui.ButtonPrimary,
				OnPress:  func() { sh.CloseChangelog(changelog.Latest()) },
			},
		},
	}
}

// keymapComparison is the top of the what's-new sheet after the update that changed the default keys: each changed action's old key beside its new one, and a switch that keeps the old ones (state.ChangedDefaults).
func keymapComparison(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	// The old keys lean on the arrow and the new ones start from it, so each pair reads as one move.
	keyCell := func(keys string, width core.Points, justify core.Justify) core.Node {
		cell := core.View{Style: core.Style{Width: core.Pt(width), Direction: core.Row, JustifyContent: justify}}
		if keys != "" {
			cell.Children = []core.Node{motion.Badge{Text: keys}}
		}
		return cell
	}
	label := func(text func() string) core.Node {
		return core.Text{ContentFunc: text, MaxLines: 1, Style: core.Style{FontSize: 12.5, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Text)}
	}
	rowStyle := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(5, 0), Borders: core.Edges{Bottom: 1}}
	rowColors := func() core.Style {
		return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
	}
	children := []core.Node{theme.Textf(func() string { return locales.ShellWhatsNewKeys(cx) }, 15, ui.Semibold, colors.Text)}
	for _, row := range keymapRows() {
		old, next := keyRange(cx, row, func(c state.ChangedDefault) string { return c.Old }), keyRange(cx, row, func(c state.ChangedDefault) string { return c.New })
		arrow := core.Node(core.View{Style: core.Style{Width: core.Pt(12)}})
		if old != "" {
			arrow = theme.Icon(lucide.ArrowRight, 12, colors.Faint)
		}
		first := row[0]
		children = append(children, core.View{
			TestID:    "whats-new-keys-" + first.Family,
			Style:     rowStyle,
			StyleFunc: rowColors,
			Children: []core.Node{
				label(func() string { return keymapRowLabel(cx, first) }),
				keyCell(old, 72, core.JustifyEnd),
				arrow,
				keyCell(next, 88, core.JustifyStart),
			},
		})
	}
	keep := &core.Ref{}
	children = append(children, core.View{
		LabelFor: keep,
		Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(8, 0)},
		Children: []core.Node{
			label(func() string { return locales.ShellKeepLegacyKeys(cx) }),
			motion.Switch{
				Ref:       keep,
				TestID:    "whats-new-keep-legacy",
				LabelFunc: func() string { return locales.ShellKeepLegacyKeys(cx) },
				Checked:   sh.LegacyKeysKept,
				OnChange: func(on bool) {
					if on {
						sh.KeepLegacyKeys()
					} else {
						sh.UseNewKeys()
					}
				},
			},
		},
	})
	return core.View{TestID: "whats-new-keys", Style: core.Style{Gap: 2}, Children: children}
}

// keymapRows gathers state.ChangedDefaults into the comparison's rows, one per family in the order they first appear.
func keymapRows() [][]state.ChangedDefault {
	var rows [][]state.ChangedDefault
	for _, c := range state.ChangedDefaults {
		if n := len(rows); n > 0 && rows[n-1][0].Family == c.Family {
			rows[n-1] = append(rows[n-1], c)
			continue
		}
		rows = append(rows, []state.ChangedDefault{c})
	}
	return rows
}

// keymapRowLabel names a comparison row after its family, or after its one action.
func keymapRowLabel(cx *core.Scope, c state.ChangedDefault) string {
	switch c.Family {
	case state.FamilyPanes:
		return locales.ShellPanes(cx)
	case state.FamilyJumps:
		return locales.ShortcutJumpWorkspace(cx, "1–9")
	case "nav.home":
		return locales.ShellWhatsNewKeysHome(cx)
	}
	return shortcuts.Label(cx, c.ActionID)
}

// keyRange shows the keys key picks from a row as the platform names them: one key, the first and last of several (⌘1–⌘7), or "" for none.
func keyRange(cx *core.Scope, row []state.ChangedDefault, key func(state.ChangedDefault) string) string {
	var keys []string
	for _, c := range row {
		if k := key(c); k != "" {
			keys = append(keys, shortcuts.Display(cx, k))
		}
	}
	switch len(keys) {
	case 0:
		return ""
	case 1:
		return keys[0]
	}
	return keys[0] + "–" + keys[len(keys)-1]
}
