package modals

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// commitRequestTimeout covers a commit or message generation whose model turn runs up to the daemon's five minute deadline.
const commitRequestTimeout = 6 * time.Minute

// commitDialog is Ship's Commit…: the working tree's changed files, each of which can be left out of the commit, and the message, which is generated from the chosen files when left blank. On computers it can also write the last commit anew with them, or only its message. The commit runs on the Ship button, which shows its progress and result.
func commitDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	open := app.Ship.CommitOpen
	files := core.NewSignalFunc(cx, []protocol.CheckoutDiffFile(nil), nil)
	excluded := core.NewSignalFunc(cx, map[string]bool{}, nil)
	message := core.NewSignal(cx, "")
	loading := core.NewSignal(cx, false)
	generating := core.NewSignal(cx, false)
	last := core.NewSignalFunc[*protocol.CheckoutLastCommit](cx, nil, nil)
	amend := core.NewSignal(cx, false)
	sheet := sheetViews.Use(cx)

	// at is the checkout the dialog opened in: its files, its message and the commit stay there.
	var at protocol.Workspace
	// visit counts the times the dialog opened: what one asked for is no answer to the next, which may be another checkout's.
	visit := 0
	// refused is the last commit that failed, so the dialog opens with its message and its choice of files again.
	var refused struct {
		workspace, cwd, message string
		excluded                map[string]bool
		amend                   bool
	}
	// wanted are the files the user has ticked by hand.
	wanted := map[string]bool{}
	setAmend := func(on bool) {
		amend.Set(on)
		commit, written := last.GetUntracked(), strings.TrimSpace(message.GetUntracked())
		switch {
		case on && written == "":
			message.Set(commit.Message)
		case !on && written == commit.Message:
			message.Set("")
		}
	}

	// Opening the dialog lists the working tree's changes, all of them chosen.
	cx.Effect(func() {
		if !open.Get() {
			return
		}
		cx.Untrack(func() {
			visit++
			now := visit
			files.Set(nil)
			excluded.Set(map[string]bool{})
			message.Set("")
			loading.Set(false)
			generating.Set(false)
			last.Set(nil)
			amend.Set(false)
			clear(wanted)
			cl := app.Client()
			ws := app.GitWorkspace()
			if cl == nil || ws == nil {
				return
			}
			at = *ws
			cwd := at.Cwd
			if refused.workspace == at.ID && refused.cwd == cwd {
				excluded.Set(refused.excluded)
				message.Set(refused.message)
			}
			loading.Set(true)
			again, amends := refused.amend && refused.workspace == at.ID && refused.cwd == cwd, sheet == nil && app.CanAmend()
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				var commit *protocol.CheckoutLastCommit
				if amends {
					// Without it the window only commits.
					if got, err := cl.LastCommit(ctx, cwd); err == nil && got.Hash != "" {
						commit = &got
					}
				}
				resp, err := cl.CheckoutDiff(ctx, protocol.CheckoutDiffRequest{Cwd: cwd, Mode: protocol.DiffModeWorkingTree})
				app.Scope.Post(func() {
					if visit != now {
						return
					}
					loading.Set(false)
					last.Set(commit)
					if err != nil {
						app.NotifyError(app.UserError(err))
						return
					}
					files.Set(commitFiles(resp.Files))
					if commit != nil && commit.Refused == nil && (again || len(resp.Files) == 0) {
						setAmend(true)
					}
				})
			}()
		})
	})

	// selection is the chosen files: every change when none is left out, else the chosen paths, with the ones left out unstaged.
	selection := func() state.CommitSelection {
		out := excluded.GetUntracked()
		var sel state.CommitSelection
		for _, f := range files.GetUntracked() {
			paths := []string{app.CheckoutPath(f.Path)}
			if f.OldPath != "" && f.OldPath != f.Path {
				paths = append(paths, app.CheckoutPath(f.OldPath))
			}
			if out[f.Path] {
				// Also when the diff the dialog opened with had it unstaged: writing a message stages what was chosen then, and an agent may stage files at any time.
				sel.Exclude = append(sel.Exclude, paths...)
			} else {
				sel.Paths = append(sel.Paths, paths...)
			}
		}
		if !anyExcluded(out) {
			return state.CommitSelection{All: true}
		}
		return sel
	}
	chosen := func() int {
		n := 0
		for _, f := range files.Get() {
			if !excluded.Get()[f.Path] {
				n++
			}
		}
		return n
	}
	// ready reports that there is something to commit: files, or the last commit with its message.
	ready := func() bool {
		if amend.Get() {
			return strings.TrimSpace(message.Get()) != ""
		}
		return chosen() > 0
	}
	include := func(path string, on bool) {
		wanted[path] = on
		excluded.Update(func(m map[string]bool) map[string]bool {
			out := make(map[string]bool, len(m)+1)
			for k, v := range m {
				out[k] = v
			}
			if on {
				delete(out, path)
			} else {
				out[path] = true
			}
			return out
		})
	}
	var generateWith func(protocol.SecretFiles)
	generateWith = func(secrets protocol.SecretFiles) {
		cl := app.AskedClient()
		if cl == nil || at.Cwd == "" {
			return
		}
		cwd, sel, now, before := at.Cwd, selection(), visit, message.GetUntracked()
		sel.Secrets = secrets
		generating.Set(true)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), commitRequestTimeout)
			defer cancel()
			// The daemon describes the staged changes, so the chosen files are staged first.
			msg, err := "", state.StageSelection(ctx, cl, cwd, sel)
			if err == nil {
				msg, err = cl.GenerateCommitMessage(ctx, cwd)
			}
			app.Scope.Post(func() {
				if visit != now {
					return
				}
				generating.Set(false)
				var ce *protocol.CheckoutError
				if errors.As(err, &ce) && ce.Code == protocol.CheckoutErrSecretFiles {
					// The model would read them, so those that were ticked from the start are taken out of the choice, where the user sees it.
					ticked := slices.DeleteFunc(slices.Clone(ce.SecretFiles), func(path string) bool { return wanted[path] })
					if len(ticked) == 0 {
						generateWith(protocol.SecretFilesInclude)
						return
					}
					excluded.Update(func(m map[string]bool) map[string]bool {
						out := maps.Clone(m)
						for _, path := range ticked {
							out[path] = true
						}
						return out
					})
					if core.Untracked(cx, chosen) > 0 {
						generateWith("")
					}
					return
				}
				if err != nil {
					app.NotifyError(app.UserError(err))
					return
				}
				// What the user wrote while the message was on its way stays.
				if message.GetUntracked() == before {
					message.Set(msg)
				}
			})
		}()
	}
	generate := func() { generateWith("") }
	commit := func() {
		if !core.Untracked(cx, ready) {
			return
		}
		sel, msg, left := selection(), strings.TrimSpace(message.GetUntracked()), excluded.GetUntracked()
		hash := ""
		if amend.GetUntracked() {
			hash = last.GetUntracked().Hash
			if len(files.GetUntracked()) == 0 {
				sel = state.CommitSelection{}
			}
		}
		kind, push := state.ShipCommitDialog, core.Untracked(cx, app.Ship.PushesAfterCommit)
		if push {
			kind = state.ShipCommitPush
		}
		open.Set(false)
		app.Ship.RunCommitIn(at, kind, commitRequestTimeout, func(secrets protocol.SecretFiles) state.ShipOp {
			sel := sel
			sel.Secrets = secrets
			return func(ctx context.Context, cl *client.Client, ws protocol.Workspace, stage func(state.ShipStage)) (state.ShipResult, error) {
				stage(state.ShipStageCommit)
				var err error
				if hash != "" {
					err = state.AmendChanges(ctx, cl, ws.Cwd, sel, hash, msg)
				} else {
					err = state.CommitChanges(ctx, cl, ws.Cwd, sel, msg)
				}
				app.Scope.Post(func() {
					if err != nil {
						refused.workspace, refused.cwd, refused.message, refused.excluded, refused.amend = ws.ID, ws.Cwd, msg, left, hash != ""
					} else if refused.workspace == ws.ID && refused.cwd == ws.Cwd {
						refused.workspace = ""
					}
				})
				if err != nil || !push {
					return state.ShipResult{Stage: state.ShipStageCommit, CommitMessage: msg, Amended: hash != ""}, err
				}
				stage(state.ShipStagePush)
				n, err := workspace.ShipPush(ctx, cl, ws)
				return state.ShipResult{Stage: state.ShipStagePush, Pushed: n}, err
			}
		})
	}

	if sheet != nil {
		return sheet.Commit(cx, app, formdata.CommitForm{Files: files, Message: message, Loading: loading, Generating: generating, Included: func(path string) bool { return !excluded.Get()[path] }, Include: include, Chosen: chosen, Generate: generate, Commit: commit, Pushes: app.Ship.PushesAfterCommit})
	}
	return motion.Dialog{
		TestID:    "ship-commit-dialog",
		Open:      open.Get,
		TitleFunc: func() string { return locales.ShipCommitTitle(cx) },
		StyleFunc: responsiveDialogStyle(cx, core.Pt(560), core.Pt(640)),
		OnOpenChange: func(o bool, _ base.Reason) {
			if !o {
				open.Set(false)
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 10, Width: core.Pct(100)},
				Children: []core.Node{
					core.Show{
						When: loading.Get,
						Then: func(cx *core.Scope) core.Node { return ui.Spinner{} },
						Else: func(cx *core.Scope) core.Node {
							return core.Show{
								When: func() bool { return len(files.Get()) == 0 },
								Then: func(cx *core.Scope) core.Node {
									return theme.Textf(func() string { return locales.ShipBlockNoChanges(cx) }, 12.5, ui.Regular, colors.Muted)
								},
								Else: func(cx *core.Scope) core.Node {
									return core.Scroll{
										TestID: "ship-commit-files",
										Style:  core.Style{MaxHeight: core.Pt(260)},
										Children: []core.Node{
											core.View{
												Style: core.Style{Gap: 2},
												Children: []core.Node{
													core.Each(files.Get, func(f protocol.CheckoutDiffFile) string { return f.Path },
														func(cx *core.Scope, item func() protocol.CheckoutDiffFile, _ func() int) core.Node {
															f := item()
															return core.View{
																Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(3, 2)},
																Children: []core.Node{
																	motion.Checkbox{
																		TestID:    "ship-commit-file-" + f.Path,
																		Checked:   func() bool { return !excluded.Get()[f.Path] },
																		LabelFunc: func() string { return locales.ShipCommitFileToggle(cx, f.Path) },
																		OnChange:  func(on bool) { include(f.Path, on) },
																	},
																	core.Text{Content: f.Path, MaxLines: 1, Style: core.Style{FontFamily: ui.Mono, FontSize: 12, FlexGrow: 1, FlexShrink: core.Shrink(1)}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
																	core.Text{Content: formdata.CommitFileStat(f), Style: core.Style{FontFamily: ui.Mono, FontSize: 11}, StyleFunc: func() core.Style { return core.Style{Color: colors.Faint()} }},
																},
															}
														}),
												},
											},
										},
									}
								},
							}
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 6},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
								Children: []core.Node{
									motion.Input{
										TestID:          "ship-commit-msg",
										Value:           message.Get,
										OnChange:        message.Set,
										Multiline:       true,
										PlaceholderFunc: func() string { return locales.MetadataCommitPlaceholder(cx) },
										LabelFunc:       func() string { return locales.DiffCommit(cx) },
									},
								},
							},
							motion.Action{
								TestID:    "ship-commit-generate",
								Icon:      lucide.Sparkles,
								Variant:   ui.ButtonGhost,
								Size:      ui.SizeSmall,
								LabelFunc: func() string { return locales.MetadataGenerateCommit(cx) },
								Busy:      generating.Get,
								// The model sees only the staged changes, not the rest of the commit.
								Disabled: func() bool { return chosen() == 0 || amend.Get() },
								OnPress:  generate,
							},
						},
					},
					core.Show{
						When: func() bool { return last.Get() != nil },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
								Children: []core.Node{
									motion.Checkbox{
										TestID:   "ship-commit-amend",
										TextFunc: func() string { return locales.ShipAmend(cx) },
										Checked:  amend.Get,
										Disabled: func() bool { return amendRefused(cx, last.Get()) != "" || generating.Get() },
										OnChange: setAmend,
									},
									theme.Textf(func() string { return amendRefused(cx, last.Get()) }, 12, ui.Regular, colors.Muted),
								},
							}
						},
					},
				},
			},
		},
		Footer: []core.Node{
			motion.Action{TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonGhost, OnPress: func() { open.Set(false) }},
			motion.Action{
				TestID: "ship-commit-submit",
				TextFunc: func() string {
					label := formdata.CommitLabel(cx, app.Ship.PushesAfterCommit())
					if amend.Get() && !app.Ship.PushesAfterCommit() {
						label = locales.ShipAmend(cx)
					}
					if chosen() == 0 && amend.Get() {
						return label
					}
					return label + " · " + locales.GitCommitFiles(cx, chosen())
				},
				Icon:     lucide.GitCommitHorizontal,
				Variant:  ui.ButtonPrimary,
				Disabled: func() bool { return !ready() || generating.Get() },
				OnPress:  commit,
			},
		},
	}
}

// amendRefused says why the last commit cannot be amended, "" when it can be.
func amendRefused(cx *core.Scope, last *protocol.CheckoutLastCommit) string {
	switch {
	case last == nil || last.Refused == nil:
		return ""
	case last.Refused.Code == protocol.CheckoutErrCommitShared:
		return locales.ShipAmendShared(cx, last.Refused.Branch)
	case last.Refused.Code == protocol.CheckoutErrUnfinished:
		return locales.ShipAmendUnfinished(cx)
	}
	return last.Refused.Message
}

// commitFiles lists each changed path once: the working tree diff gives a partly staged file a staged and an unstaged entry, which the commit takes or leaves together, so they merge into one row, staged, with both entries' line counts.
func commitFiles(diff []protocol.CheckoutDiffFile) []protocol.CheckoutDiffFile {
	out := make([]protocol.CheckoutDiffFile, 0, len(diff))
	at := make(map[string]int, len(diff))
	for _, f := range diff {
		i, seen := at[f.Path]
		if !seen {
			at[f.Path] = len(out)
			out = append(out, f)
			continue
		}
		m := &out[i]
		m.Staged = m.Staged || f.Staged
		m.Binary = m.Binary || f.Binary
		m.Additions += f.Additions
		m.Deletions += f.Deletions
		if m.OldPath == "" {
			m.OldPath = f.OldPath
		}
	}
	return out
}

func anyExcluded(m map[string]bool) bool {
	for _, v := range m {
		if v {
			return true
		}
	}
	return false
}
