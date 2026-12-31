package modals

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// dataFileMinPassword is the shortest password a data file is encrypted with, as in packages/daemon/system/datafile.
const dataFileMinPassword = 8

// dataFileDialog writes all data of the local daemon to one encrypted file, and brings such a file in after it said what the file is.
func dataFileDialog(cx *core.Scope, app *state.AppState) core.Node {
	f := app.Lifecycle.Data
	colors := ui.ColorsOf(cx)
	password, again, moved := core.NewSignal(cx, ""), core.NewSignal(cx, ""), core.NewSignal(cx, false)
	cx.Effect(func() {
		if f.Step.Get() == state.DataFileClosed {
			password.Set("")
			again.Set("")
			moved.Set(false)
		}
	})
	step := f.Step.Get
	is := func(s state.DataFileStep) func() bool { return func() bool { return step() == s } }
	text := func(id string, content func() string, color func() core.Color) core.Node {
		return core.View{TestID: id, Children: []core.Node{theme.Textf(content, 12.5, ui.Regular, color)}}
	}
	secret := func(id string, value *core.Signal[string], label func() string, focus bool, submit func()) core.Node {
		return motion.Input{
			TestID: id, Value: value.Get, OnChange: value.Set, Masked: true, NoAutoCorrect: true, AutoFocus: focus,
			PlaceholderFunc: label, LabelFunc: label, OnSubmit: func(string) { submit() },
		}
	}
	action := func(id string, label func() string, variant ui.ButtonVariant, disabled func() bool, press func()) core.Node {
		return motion.Action{TestID: id, TextFunc: label, Variant: variant, Size: ui.SizeSmall, Disabled: disabled, Busy: f.Busy.Get, OnPress: press}
	}
	passwordLabel := func() string { return locales.DataFilePassword(cx) }

	weak := func() bool { return len(password.Get()) < dataFileMinPassword || password.Get() != again.Get() }
	export := func() {
		if core.Untracked(cx, weak) || f.Busy.GetUntracked() {
			return
		}
		pw := password.GetUntracked()
		name := "kaji-" + time.Now().Format("2006-01-02") + ".age"
		cx.ChooseSaveDestination(core.SaveOptions{Name: name, Title: locales.DataFileExport(cx)}, func(path string, err error) {
			switch {
			case err != nil:
				f.Err.Set(app.UserError(err))
			case path != "":
				app.ExportData(path, pw)
			}
		})
	}
	check := func() {
		if password.GetUntracked() != "" {
			app.CheckDataFile(password.GetUntracked())
		}
	}
	closeLabel := func() string {
		if s := step(); s == state.DataFileExported || s == state.DataFileImported || s == state.DataFileUndone {
			return locales.ActionClose(cx)
		}
		return locales.ActionCancel(cx)
	}

	return motion.Dialog{
		TestID: "data-file-dialog",
		Open:   func() bool { return step() != state.DataFileClosed },
		TitleFunc: func() string {
			switch step() {
			case state.DataFileExport, state.DataFileExported:
				return locales.DataFileExport(cx)
			}
			return locales.DataFileImport(cx)
		},
		StyleFunc: responsiveDialogStyle(cx, core.Pt(420), core.Pt(460)),
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				app.CloseDataFile()
			}
		},
		Children: []core.Node{core.View{Style: core.Style{Gap: 12, Width: core.Pct(100)}, Children: []core.Node{
			core.Show{When: is(state.DataFileExport), Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Gap: 10}, Children: []core.Node{
					text("data-file-hint", func() string { return locales.DataFileExportHint(cx) }, colors.Muted),
					secret("data-file-password", password, passwordLabel, true, export),
					secret("data-file-again", again, func() string { return locales.DataFileAgain(cx) }, false, export),
				}}
			}},
			core.Show{When: is(state.DataFileExported), Then: func(cx *core.Scope) core.Node {
				return text("data-file-exported", func() string { return locales.DataFileExported(cx, filepath.Base(f.Path.Get())) }, colors.Text)
			}},
			core.Show{When: is(state.DataFilePassword), Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Gap: 10}, Children: []core.Node{
					text("data-file-name", func() string { return filepath.Base(f.Path.Get()) }, colors.Text),
					secret("data-file-password", password, passwordLabel, true, check),
				}}
			}},
			core.Show{When: is(state.DataFileConfirm), Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
					text("data-file-made", func() string {
						m := f.Info.Get().Manifest
						return locales.DataFileMade(cx, m.MadeAt.Local().Format("2006-01-02 15:04"), m.Version)
					}, colors.Text),
					text("data-file-replaces", func() string { return locales.DataFileReplaces(cx) }, colors.Muted),
					core.Show{When: func() bool { return !f.Info.Get().SameComputer }, Then: func(cx *core.Scope) core.Node {
						return motion.FormRow{
							TitleFunc:  func() string { return locales.DataFileMoved(cx) },
							DetailFunc: func() string { return locales.DataFileMovedDetail(cx) },
							Control: motion.Switch{
								TestID: "data-file-moved", Checked: moved.Get, OnChange: moved.Set,
								LabelFunc: func() string { return locales.DataFileMoved(cx) },
							},
						}
					}},
					core.Show{When: app.LocalDaemonBusy, Then: func(cx *core.Scope) core.Node {
						return text("data-file-busy", func() string { return locales.DataFileBusy(cx) }, colors.Danger)
					}},
				}}
			}},
			core.Show{When: is(state.DataFileImported), Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Gap: 10}, Children: []core.Node{
					text("data-file-imported", func() string { return locales.DataFileImported(cx) }, colors.Text),
					core.Show{When: func() bool { return dataFileStopped(cx, f.Result.Get()) != "" }, Then: func(cx *core.Scope) core.Node {
						return text("data-file-stopped", func() string { return dataFileStopped(cx, f.Result.Get()) }, colors.Muted)
					}},
					core.Show{When: func() bool { return len(f.Result.Get().MissingProjects) > 0 }, Then: func(cx *core.Scope) core.Node {
						return text("data-file-missing", func() string {
							return locales.DataFileMissing(cx) + "\n" + strings.Join(f.Result.Get().MissingProjects, "\n")
						}, colors.Muted)
					}},
				}}
			}},
			core.Show{When: is(state.DataFileUndone), Then: func(cx *core.Scope) core.Node {
				return text("data-file-undone", func() string { return locales.DataFileUndone(cx) }, colors.Text)
			}},
			core.Show{When: func() bool { return f.Err.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				return core.View{TestID: "data-file-error", LiveRegion: core.LiveRegionAssertive, Children: []core.Node{theme.Textf(f.Err.Get, 12.5, ui.Regular, colors.Danger)}}
			}},
			core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8}, Children: []core.Node{
				core.Show{When: is(state.DataFileImported), Then: func(cx *core.Scope) core.Node {
					return action("data-file-undo", func() string { return locales.ActionUndo(cx) }, ui.ButtonGhost, func() bool { return !app.DataImportPossible() || app.LocalDaemonBusy() }, app.UndoDataImport)
				}},
				motion.Action{TestID: "data-file-close", TextFunc: closeLabel, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: app.CloseDataFile,
					Disabled: func() bool { return f.Busy.Get() && step() != state.DataFileExport }},
				core.Show{When: is(state.DataFileExport), Then: func(cx *core.Scope) core.Node {
					return action("data-file-export", func() string { return locales.DataFileChoose(cx) }, ui.ButtonPrimary, weak, export)
				}},
				core.Show{When: is(state.DataFilePassword), Then: func(cx *core.Scope) core.Node {
					return action("data-file-check", func() string { return locales.DataFileOpen(cx) }, ui.ButtonPrimary, func() bool { return password.Get() == "" }, check)
				}},
				core.Show{When: is(state.DataFileConfirm), Then: func(cx *core.Scope) core.Node {
					return action("data-file-import", func() string { return locales.DataFileReplace(cx) }, ui.ButtonDanger, app.LocalDaemonBusy, func() { app.ImportData(moved.GetUntracked()) })
				}},
			}},
		}}},
	}
}

// dataFileStopped says what an import stopped, so that it does not run on two computers.
func dataFileStopped(cx *core.Scope, res state.DataFileResult) string {
	st := res.Stopped
	if st == nil {
		return ""
	}
	var parts []string
	for _, p := range []struct {
		n    int
		text func(*core.Scope, int) string
	}{
		{st.Schedules, locales.DataFileSchedules}, {st.Bots, locales.DataFileBots}, {st.Boards, locales.DataFileBoards},
		{st.Goals, locales.DataFileGoals}, {st.WorkflowRuns, locales.DataFileWorkflows}, {st.Workflows, locales.DataFileTimedWorkflows}, {st.Messages, locales.DataFileMessages},
	} {
		if p.n > 0 {
			parts = append(parts, p.text(cx, p.n))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return locales.DataFileStopped(cx, strings.Join(parts, " · "))
}
