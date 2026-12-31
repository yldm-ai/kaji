package modals

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"

	// Saved prompt dialogs: the form sheet that collects a prompt's fields before it is inserted or run, the editor of the daemon's prompts, and the confirmation before one is deleted or reset.
	formdata "github.com/yldm-ai/kaji/apps/internal/ui/modals/forms"
)

// promptFormOf is the state of a form that collects a saved prompt's field values. form is the open one and workspaceID the workspace it is for. submit gets the values.
func promptFormOf(cx *core.Scope, app *state.AppState, form func() *state.PromptForm, workspaceID func() string, submit func(map[string]string)) formdata.PromptForm {
	values := core.NewSignalFunc(cx, map[string]string(nil), nil)
	used, listing := core.NewSignalFunc(cx, []protocol.PromptUse(nil), nil), core.NewSignal(cx, false)
	cx.Effect(func() {
		f := form()
		cx.Untrack(func() {
			if f != nil {
				values.Set(maps.Clone(f.Values))
			}
		})
	})
	// The quick task panel changes the workspace of an open form, and with it the repository whose history counts.
	cx.Effect(func() {
		f, wsID := form(), workspaceID()
		cx.Untrack(func() {
			app.Scope.Batch(func() {
				used.Set(nil)
				listing.Set(false)
			})
			if f == nil || len(f.Prompt.Fields) == 0 {
				return
			}
			app.Prompts.Uses(f.Prompt, wsID, func(uses []protocol.PromptUse) {
				if core.Untracked(cx, form) == f && core.Untracked(cx, workspaceID) == wsID {
					used.Set(uses)
				}
			})
		})
	})
	set := func(name, v string) {
		next := maps.Clone(values.GetUntracked())
		if next == nil {
			next = map[string]string{}
		}
		next[name] = v
		values.Set(next)
	}
	missing := func() []string {
		f := form()
		if f == nil {
			return nil
		}
		return f.MissingFields(values.Get())
	}
	ready := func() bool { return len(missing()) == 0 && len(app.Prompts.Sending.Get()) == 0 && !listing.Get() }
	return formdata.PromptForm{
		Values: values.Get, Set: set, Missing: missing, Ready: ready,
		Attach: func(field protocol.PromptField, files []state.CardFile) {
			app.Prompts.AttachFiles(form, core.Untracked(cx, workspaceID), field, files, func(path string) {
				set(field.Name, strings.Join(append(protocol.PromptFieldPaths(values.GetUntracked()[field.Name]), path), "\n"))
			})
		},
		Detach: func(field protocol.PromptField, path string) {
			set(field.Name, strings.Join(slices.DeleteFunc(protocol.PromptFieldPaths(values.GetUntracked()[field.Name]), func(p string) bool { return p == path }), "\n"))
		},
		Submit: func() {
			if core.Untracked(cx, ready) {
				submit(values.GetUntracked())
			}
		},
		SubmitLabel: func() string {
			if f := form(); f != nil && f.Action == state.PromptRun {
				return locales.SavedPromptRun(cx)
			}
			return locales.SavedPromptInsert(cx)
		},
		Used: used.Get, Listing: listing, First: &core.Ref{},
		Use: func(u protocol.PromptUse) {
			f := core.Untracked(cx, form)
			if f == nil {
				return
			}
			app.Scope.Batch(func() {
				values.Set(f.UseValues(u, core.Untracked(cx, workspaceID)))
				listing.Set(false)
			})
		},
		Forget: func(u protocol.PromptUse) {
			app.Prompts.ForgetUse(u.Prompt, u.ID, func() {
				left := slices.DeleteFunc(slices.Clone(used.GetUntracked()), func(o protocol.PromptUse) bool { return o.ID == u.ID })
				app.Scope.Batch(func() {
					used.Set(left)
					if len(left) == 0 {
						listing.Set(false)
					}
				})
			})
		},
	}
}

// promptFormBody has the fields of the form, or its earlier uses.
func promptFormBody(cx *core.Scope, app *state.AppState, form func() *state.PromptForm, workspaceID func() string, f formdata.PromptForm, open func(sessionID string)) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		current := form()
		if current == nil {
			return nil
		}
		return core.Show{When: f.Listing.Get, Then: func(cx *core.Scope) core.Node {
			return promptUses(cx, app, current.Prompt, f, open)
		}, Else: func(cx *core.Scope) core.Node {
			rows, first := make([]core.Node, 0, len(current.Prompt.Fields)), f.First
			for _, field := range current.Prompt.Fields {
				value := func() string { return f.Values()[field.Name] }
				if field.TakesFiles() {
					rows = append(rows, promptFilesControl(cx, app, workspaceID, field, value, f.Attach, f.Detach))
					continue
				}
				ref := (*core.Ref)(nil)
				switch field.EffectiveType() {
				case protocol.PromptFieldText, protocol.PromptFieldMultiline, protocol.PromptFieldNumber:
					ref, first = first, nil
				}
				rows = append(rows, promptFieldControl(cx, field, ref, value, func(v string) { f.Set(field.Name, v) }, func(ev core.PasteEvent) {
					files := state.PastedCardFiles(ev)
					if to, ok := current.PasteField(core.Untracked(cx, f.Values), files); ok && len(files) > 0 {
						f.Attach(to, files)
					}
				}))
			}
			return core.View{Style: core.Style{Gap: 12}, Children: rows}
		}}
	})
}

// promptUses lists what sp was filled in with before. A press fills it in again, and open shows the session that got it.
func promptUses(cx *core.Scope, app *state.AppState, sp protocol.SavedPrompt, f formdata.PromptForm, open func(sessionID string)) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{TestID: "prompt-form-uses", Style: core.Style{Gap: 2}, Children: []core.Node{
		core.Each(f.Used, func(u protocol.PromptUse) string { return u.ID }, func(cx *core.Scope, item func() protocol.PromptUse, _ func() int) core.Node {
			use := core.Untracked(cx, item)
			summary := cmp.Or(use.Summary(sp), "—")
			detail := func() string {
				if use.SessionTitle == "" {
					return formdata.SearchDate(cx, use.At)
				}
				return formdata.SearchDate(cx, use.At) + " · " + use.SessionTitle
			}
			var trailing []core.Node
			if use.SessionTitle != "" {
				trailing = append(trailing, motion.IconButton{TestID: "prompt-form-use-open", Icon: lucide.ArrowUpRight, Size: 26, LabelFunc: func() string { return locales.SavedPromptUsedOpen(cx) }, OnPress: func() { open(use.SessionID) }})
			}
			trailing = append(trailing, motion.IconButton{TestID: "prompt-form-use-forget", Icon: lucide.Trash, Size: 26, LabelFunc: func() string { return locales.SavedPromptUsedForget(cx) }, OnPress: func() { f.Forget(use) }})
			return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2}, Children: append([]core.Node{
				base.Button{
					TestID: "prompt-form-use", LabelFunc: func() string { return summary + ", " + detail() }, OnPress: func(core.PressEvent) { f.Use(use) },
					Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 2, Padding: core.Symmetric(6, 8), CornerRadius: 6, Hover: &core.Style{Background: core.RGBA(0x808080, .12)}, FocusVisible: ui.FocusRing(-2)},
					Children: []core.Node{
						core.Text{Content: summary, MaxLines: 1, Style: core.Style{FontSize: 13}, StyleFunc: theme.Colored(colors.Text)},
						core.Text{ContentFunc: detail, MaxLines: 1, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Muted)},
					},
				},
			}, trailing...)}
		}),
	}}
}

// promptUsesButton shows the earlier uses of the form's prompt, and the fields again. A prompt without any has none.
func promptUsesButton(cx *core.Scope, f formdata.PromptForm) core.Node {
	return core.Show{When: func() bool { return len(f.Used()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return motion.Action{
			TestID: "prompt-form-used",
			TextFunc: func() string {
				if f.Listing.Get() {
					return locales.SavedPromptUsedBack(cx)
				}
				return locales.SavedPromptUsed(cx)
			},
			Icon: lucide.RotateCcwClock, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { f.Listing.Set(!f.Listing.GetUntracked()) },
		}
	}}
}

// promptFormDialog collects a saved prompt's field values, then inserts the rendered prompt into the composer or runs it.
func promptFormDialog(cx *core.Scope, app *state.AppState) core.Node {
	form := app.Prompts.Form
	f := promptFormOf(cx, app, form.Get, app.SelectedWorkspaceID.Get, app.Prompts.Submit)
	if s := sheetViews.Use(cx); s != nil {
		return s.PromptForm(cx, app, f)
	}
	return motion.Dialog{
		TestID:    "prompt-form-dialog",
		Open:      func() bool { return form.Get() != nil },
		StyleFunc: responsiveDialogStyle(cx, core.Pt(440), core.Pt(520)),
		TitleFunc: func() string {
			if f := form.Get(); f != nil {
				return f.Prompt.DisplayTitle()
			}
			return ""
		},
		DescriptionFunc: func() string {
			if f := form.Get(); f != nil {
				return f.Prompt.Description
			}
			return ""
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				form.Set(nil)
			}
		},
		OnConfirm: f.Submit,
		Children: []core.Node{promptFormBody(cx, app, form.Get, app.SelectedWorkspaceID.Get, f, func(id string) {
			form.Set(nil)
			app.OpenSession(id)
		})},
		Footer: []core.Node{
			promptUsesButton(cx, f),
			core.View{Style: core.Style{FlexGrow: 1}},
			motion.Action{
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Variant:  ui.ButtonGhost,
				Size:     ui.SizeSmall,
				OnPress:  func() { form.Set(nil) },
			},
			motion.Action{
				TestID:   "prompt-form-submit",
				TextFunc: f.SubmitLabel,
				Variant:  ui.ButtonPrimary,
				Size:     ui.SizeSmall,
				Disabled: func() bool { return !f.Ready() },
				OnPress:  f.Submit,
			},
		},
	}
}

// promptFilesControl is the input for a field that takes files or pictures, which are picked, dropped on it or, for a picture, pasted.
func promptFilesControl(cx *core.Scope, app *state.AppState, workspaceID func() string, f protocol.PromptField, value func() string, attach func(protocol.PromptField, []state.CardFile), detach func(protocol.PromptField, string)) core.Node {
	colors := ui.ColorsOf(cx)
	testID := "prompt-form-field-" + f.Name
	picture := f.Type == protocol.PromptFieldImage
	add, icon, options := locales.SavedPromptAddFiles, lucide.Paperclip, core.PickFilesOptions{Multiple: true}
	if picture {
		add, icon, options.Types = locales.SavedPromptAddPictures, lucide.Image, []string{"image/*"}
	}
	label := f.DisplayLabel()
	if f.Required {
		label += " *"
	}
	dropping := core.NewSignal(cx, false)
	cwd := app.Prompts.WorkspaceDir(core.Untracked(cx, workspaceID))
	return formdata.ModalField(cx, func() string { return label }, "", core.View{
		TestID:          testID + "-files",
		OnFileDragEnter: func() { dropping.Set(true) },
		OnFileDragLeave: func() { dropping.Set(false) },
		OnFileDrop: func(uris []string) {
			dropping.Set(false)
			attach(f, state.CardFilesAt(uris))
		},
		Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6, Padding: core.All(6), CornerRadius: 8, BorderWidth: 1},
		StyleFunc: func() core.Style {
			if dropping.Get() {
				return core.Style{BorderColor: colors.Accent(), Background: colors.Raised()}
			}
			return core.Style{BorderColor: colors.Border()}
		},
		Children: []core.Node{
			core.Each(func() []string { return protocol.PromptFieldPaths(value()) }, func(path string) string { return path }, func(cx *core.Scope, item func() string, _ func() int) core.Node {
				path := core.Untracked(cx, item)
				return workspace.ComposerAttachmentChip(cx, app, cwd, app.Prompts.FieldFile(path), nil, func() { detach(f, path) })
			}),
			core.Show{When: func() bool { return slices.Contains(app.Prompts.Sending.Get(), f.Name) }, Then: func(cx *core.Scope) core.Node {
				return ui.Spinner{Size: 14, LineWidth: 2, Tint: colors.Muted}
			}},
			motion.Action{
				TestID:   testID,
				TextFunc: func() string { return add(cx) },
				Icon:     icon,
				Variant:  ui.ButtonGhost,
				Size:     ui.SizeSmall,
				OnPress: func() {
					options.Title = add(cx)
					cx.PickFiles(options, func(files []core.File, err error) {
						if err != nil {
							app.NotifyError(err.Error())
							return
						}
						var picked []state.CardFile
						for _, file := range files {
							picked = append(picked, state.CardFileOf(file))
						}
						attach(f, picked)
					})
				},
			},
			core.Show{When: func() bool { return picture }, Then: func(cx *core.Scope) core.Node {
				return motion.IconButton{
					TestID:    testID + "-paste",
					Icon:      lucide.ClipboardPaste,
					Size:      26,
					LabelFunc: func() string { return locales.MenuPaste(cx) },
					OnPress: func() {
						cx.ReadClipboardImage(func(img core.ClipboardImage, ok bool, err error) {
							switch {
							case err != nil:
								app.NotifyError(err.Error())
							case !ok:
								app.NotifyError(locales.SavedPromptNoPicture(cx))
							default:
								attach(f, []state.CardFile{{Name: "pasted.png", MIME: "image/png", Data: img.PNG}})
							}
						})
					},
				}
			}},
		},
	})
}

// promptFieldControl is the input for one prompt field, by its type. ref is that of an input that is typed in, or nil. Files pasted into a text go to paste.
func promptFieldControl(cx *core.Scope, f protocol.PromptField, ref *core.Ref, value func() string, set func(string), paste func(core.PasteEvent)) core.Node {
	label := f.DisplayLabel()
	if f.Required {
		label += " *"
	}
	testID := "prompt-form-field-" + f.Name
	var control core.Node
	switch f.EffectiveType() {
	case protocol.PromptFieldBool:
		return motion.FormSection{Children: []core.Node{motion.FormRow{
			Title: f.DisplayLabel(),
			Control: motion.Switch{
				TestID:   testID,
				Checked:  func() bool { b, _ := strconv.ParseBool(value()); return b },
				OnChange: func(v bool) { set(strconv.FormatBool(v)) },
			},
		}}}
	case protocol.PromptFieldSelect:
		control = motion.Select[string]{TestID: testID, Value: value, OnChange: set, Options: formdata.PromptFieldChoices(f), Label: f.DisplayLabel()}
	case protocol.PromptFieldMultiline:
		control = motion.Input{TestID: testID, Ref: ref, Value: value, OnChange: set, OnPaste: paste, Multiline: true, Label: f.DisplayLabel(), Style: core.Style{MinHeight: core.Pt(84)}}
	case protocol.PromptFieldNumber:
		control = motion.Input{TestID: testID, Ref: ref, Value: value, OnChange: set, KeyboardType: core.KeyboardDecimal, Label: f.DisplayLabel(), Invalid: func() bool {
			v := strings.TrimSpace(value())
			_, err := strconv.ParseFloat(v, 64)
			return v != "" && err != nil
		}}
	case protocol.PromptFieldDate:
		control = ui.DatePicker{
			TestID:    testID,
			Value:     func() base.DateValue { return formdata.PromptDate(value()) },
			OnChange:  func(day base.DateValue) { set(formdata.PromptDay(day)) },
			Presets:   []base.DatePreset{{Label: locales.ChatDayToday(cx), Value: formdata.PromptDate(time.Now().Format(time.DateOnly))}},
			Cleanable: !f.Required,
			Label:     f.DisplayLabel(),
			Style:     core.Style{Width: core.Pct(100)},
		}
	default:
		control = motion.Input{TestID: testID, Ref: ref, Value: value, OnChange: set, OnPaste: paste, Label: f.DisplayLabel()}
	}
	return formdata.ModalField(cx, func() string { return label }, "", control)
}

// promptEditorDialog creates or edits one of the daemon's saved prompts: its name, title, description, template, fields and the settings of sessions it starts. Editing a built-in prompt saves the daemon's copy, which shadows it.
func promptEditorDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	editor := app.Prompts.Editor
	name, title, desc, body := core.NewSignal(cx, ""), core.NewSignal(cx, ""), core.NewSignal(cx, ""), core.NewSignal(cx, "")
	provider, model, mode, thinking := core.NewSignal(cx, ""), core.NewSignal(cx, ""), core.NewSignal(cx, ""), core.NewSignal(cx, "")
	rows := core.NewSignalFunc(cx, []formdata.PromptEditorRow(nil), nil)
	errText, saving := core.NewSignal(cx, ""), core.NewSignal(cx, false)
	cx.Effect(func() {
		sp := editor.Get()
		if sp == nil {
			return
		}
		cx.Untrack(func() {
			app.Scope.Batch(func() {
				name.Set(sp.Name)
				title.Set(sp.Title)
				desc.Set(sp.Description)
				body.Set(sp.Body)
				provider.Set(sp.Provider)
				model.Set(sp.Model)
				mode.Set(sp.ModeID)
				thinking.Set(sp.ThinkingOptionID)
				next := make([]formdata.PromptEditorRow, 0, len(sp.Fields))
				for _, f := range sp.Fields {
					next = append(next, formdata.PromptEditorRow{Key: uuid.NewString(), Field: f})
				}
				rows.Set(next)
				errText.Set("")
				saving.Set(false)
			})
		})
	})
	// Why it was not saved may no longer hold on another computer.
	cx.Effect(func() {
		app.ActiveHostID.Get()
		cx.Untrack(func() { errText.Set("") })
	})
	updateRow := func(key string, edit func(*protocol.PromptField)) {
		next := slices.Clone(rows.GetUntracked())
		for i := range next {
			if next[i].Key == key {
				edit(&next[i].Field)
			}
		}
		rows.Set(next)
	}
	draft := func() protocol.SavedPrompt {
		fields := make([]protocol.PromptField, 0, len(rows.Get()))
		for _, r := range rows.Get() {
			f := r.Field
			f.Name = strings.TrimSpace(f.Name)
			if f.EffectiveType() != protocol.PromptFieldSelect {
				f.Options = nil
			}
			fields = append(fields, f)
		}
		return protocol.SavedPrompt{
			Name:        strings.TrimSpace(name.Get()),
			Title:       strings.TrimSpace(title.Get()),
			Description: strings.TrimSpace(desc.Get()),
			Body:        body.Get(),
			Fields:      fields,
			PromptRunSettings: protocol.PromptRunSettings{
				Provider:         provider.Get(),
				Model:            model.Get(),
				ModeID:           mode.Get(),
				ThinkingOptionID: thinking.Get(),
			},
		}
	}
	invalid := func() string {
		if err := draft().Validate(); err != nil {
			return err.Error()
		}
		return ""
	}
	save := func() {
		if saving.GetUntracked() || core.Untracked(cx, invalid) != "" {
			return
		}
		saving.Set(true)
		app.Prompts.Save(core.Untracked(cx, draft), func(err error) {
			saving.Set(false)
			if err != nil {
				errText.Set(app.UserError(err))
			}
		})
	}
	providerEntry := func() *protocol.ProviderSnapshotEntry {
		for _, p := range app.Providers.Get() {
			if p.Provider == provider.Get() {
				return &p
			}
		}
		return nil
	}
	modelEntry := func() *protocol.AgentModelDefinition {
		if p := providerEntry(); p != nil {
			for _, m := range p.Models {
				if m.ID == model.Get() {
					return &m
				}
			}
		}
		return nil
	}
	fieldTypeOptions := func() []ui.Option[protocol.PromptFieldType] {
		labels := map[protocol.PromptFieldType]string{
			protocol.PromptFieldText:      locales.SavedPromptTypeText(cx),
			protocol.PromptFieldMultiline: locales.SavedPromptTypeMultiline(cx),
			protocol.PromptFieldSelect:    locales.SavedPromptTypeSelect(cx),
			protocol.PromptFieldBool:      locales.SavedPromptTypeBool(cx),
			protocol.PromptFieldNumber:    locales.SavedPromptTypeNumber(cx),
			protocol.PromptFieldDate:      locales.SavedPromptTypeDate(cx),
			protocol.PromptFieldFile:      locales.SavedPromptTypeFile(cx),
			protocol.PromptFieldImage:     locales.SavedPromptTypeImage(cx),
		}
		out := make([]ui.Option[protocol.PromptFieldType], 0, len(protocol.PromptFieldTypes))
		for _, t := range protocol.PromptFieldTypes {
			out = append(out, ui.Option[protocol.PromptFieldType]{Value: t, Label: labels[t]})
		}
		return out
	}
	variables := make([]string, 0, len(protocol.PromptVariables))
	for _, v := range protocol.PromptVariables {
		variables = append(variables, "{{"+v+"}}")
	}
	editorTitle := func() string {
		if app.Prompts.EditorNew.Get() {
			return locales.SavedPromptNew(cx)
		}
		if sp := editor.Get(); sp != nil {
			return locales.SavedPromptEditorEdit(cx, sp.Name)
		}
		return ""
	}
	// problem is why the prompt cannot be saved, once it has a name.
	problem := func() string {
		if e := errText.Get(); e != "" || name.Get() == "" {
			return e
		}
		return invalid()
	}
	addField := func() string {
		next := slices.Clone(rows.GetUntracked())
		next = append(next, formdata.PromptEditorRow{Key: uuid.NewString(), Field: protocol.PromptField{Name: "field" + strconv.Itoa(len(next)+1), Type: protocol.PromptFieldText}})
		rows.Set(next)
		return next[len(next)-1].Key
	}
	removeField := func(key string) {
		rows.Set(slices.DeleteFunc(slices.Clone(rows.GetUntracked()), func(r formdata.PromptEditorRow) bool { return r.Key == key }))
	}
	setProvider := func(v string) {
		app.Scope.Batch(func() {
			provider.Set(v)
			model.Set("")
			mode.Set("")
			thinking.Set("")
		})
	}
	providerOptions := func() []ui.Option[string] {
		out := []ui.Option[string]{{Value: "", Label: locales.SavedPromptProviderAny(cx)}}
		for _, p := range app.Providers.Get() {
			// The host refuses a message to an agent that is switched off. One the prompt has already still shows.
			if !p.Enabled && p.Provider != provider.Get() {
				continue
			}
			label := p.Label
			if label == "" {
				label = p.Provider
			}
			out = append(out, ui.Option[string]{Value: p.Provider, Label: label})
		}
		return out
	}
	setModel := func(v string) {
		model.Set(v)
		thinking.Set("")
	}
	modelOptions := func() []ui.Option[string] {
		out := []ui.Option[string]{{Value: "", Label: locales.ComposerModelDefault(cx)}}
		if p := providerEntry(); p != nil {
			for _, m := range p.Models {
				out = append(out, ui.Option[string]{Value: m.ID, Label: m.Label})
			}
		}
		return out
	}
	modeOptions := func() []ui.Option[string] {
		out := []ui.Option[string]{{Value: "", Label: locales.SavedPromptProviderAny(cx)}}
		if p := providerEntry(); p != nil {
			for _, m := range p.Modes {
				out = append(out, ui.Option[string]{Value: m.ID, Label: m.Label})
			}
		}
		return out
	}
	thinks := func() bool { m := modelEntry(); return m != nil && len(m.ThinkingOptions) > 0 }
	thinkingOptions := func() []ui.Option[string] {
		out := []ui.Option[string]{{Value: "", Label: locales.SavedPromptProviderAny(cx)}}
		if m := modelEntry(); m != nil {
			for _, o := range m.ThinkingOptions {
				out = append(out, ui.Option[string]{Value: o.ID, Label: o.Label})
			}
		}
		return out
	}

	if s := sheetViews.Use(cx); s != nil {
		return s.PromptEditor(cx, app, formdata.PromptEditorForm{
			Name: name, Title: title, Desc: desc, Body: body, Provider: provider, Model: model, Mode: mode, Thinking: thinking,
			Heading: editorTitle, Problem: problem, Variables: variables, Rows: rows.Get, UpdateRow: updateRow, AddField: addField, RemoveField: removeField, FieldTypes: fieldTypeOptions,
			SetProvider: setProvider, SetModel: setModel, Providers: providerOptions, Models: modelOptions, Modes: modeOptions, Thinkings: thinkingOptions,
			Known: func() bool { return providerEntry() != nil }, Thinks: thinks, Saving: saving.Get, Valid: func() bool { return invalid() == "" }, Save: save,
		})
	}
	return motion.Dialog{
		TestID:    "prompt-editor-dialog",
		Open:      func() bool { return editor.Get() != nil },
		StyleFunc: responsiveDialogStyle(cx, core.Pt(640), core.Pt(720)),
		TitleFunc: editorTitle,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				editor.Set(nil)
			}
		},
		Children: []core.Node{
			core.Scroll{
				Style: core.Style{MaxHeight: core.Pt(560), Width: core.Pct(100)},
				Children: []core.Node{core.View{
					Style: core.Style{Gap: 12, Padding: core.Edges{Right: 6}},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, Gap: 10},
							Children: []core.Node{
								core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)}, Children: []core.Node{
									formdata.ModalField(cx, func() string { return locales.SavedPromptName(cx) }, "", motion.Input{
										TestID:          "prompt-editor-name",
										Value:           name.Get,
										OnChange:        name.Set,
										PlaceholderFunc: func() string { return locales.SavedPromptNameHint(cx) },
										Disabled:        func() bool { return !app.Prompts.EditorNew.Get() },
										LabelFunc:       func() string { return locales.SavedPromptName(cx) },
									}),
								}},
								core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0)}, Children: []core.Node{
									formdata.ModalField(cx, func() string { return locales.SavedPromptTitle(cx) }, "", motion.Input{TestID: "prompt-editor-title", Value: title.Get, OnChange: title.Set, LabelFunc: func() string { return locales.SavedPromptTitle(cx) }}),
								}},
							},
						},
						formdata.ModalField(cx, func() string { return locales.SavedPromptDescription(cx) }, "", motion.Input{TestID: "prompt-editor-description", Value: desc.Get, OnChange: desc.Set, LabelFunc: func() string { return locales.SavedPromptDescription(cx) }}),
						formdata.ModalField(cx, func() string { return locales.SavedPromptBody(cx) }, "", motion.Input{
							TestID:    "prompt-editor-body",
							Value:     body.Get,
							OnChange:  body.Set,
							Multiline: true,
							LabelFunc: func() string { return locales.SavedPromptBody(cx) },
							Style:     core.Style{MinHeight: core.Pt(140), FontFamily: ui.Mono, FontSize: 12.5},
						}),
						core.View{
							Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6},
							Children: append([]core.Node{theme.Textf(func() string { return locales.SavedPromptVariables(cx) }, 12, ui.Medium, colors.Muted)},
								promptVariableChips(cx, variables)...),
						},
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Margin: core.Edges{Top: 4}},
							Children: []core.Node{
								theme.Textf(func() string { return locales.SavedPromptFields(cx) }, 12.5, ui.Medium, colors.Text),
								motion.Action{
									TestID:   "prompt-editor-add-field",
									TextFunc: func() string { return locales.SavedPromptAddField(cx) },
									Icon:     lucide.Plus,
									Variant:  ui.ButtonOutline,
									Size:     ui.SizeSmall,
									Disabled: func() bool { return len(rows.Get()) >= protocol.PromptFieldsMax },
									OnPress:  func() { addField() },
								},
							},
						},
						core.Each(rows.Get, func(r formdata.PromptEditorRow) string { return r.Key }, func(cx *core.Scope, item func() formdata.PromptEditorRow, index func() int) core.Node {
							key := item().Key
							field := func() protocol.PromptField { return item().Field }
							return core.View{
								TestID: "prompt-editor-field-" + strconv.Itoa(index()),
								Style:  core.Style{Gap: 8, Padding: core.All(10), CornerRadius: 8, BorderWidth: 1},
								StyleFunc: func() core.Style {
									return core.Style{BorderColor: colors.Border()}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignEnd},
										Children: []core.Node{
											core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
												formdata.ModalField(cx, func() string { return locales.SavedPromptName(cx) }, "", motion.Input{
													TestID:   "prompt-editor-field-name-" + strconv.Itoa(index()),
													Value:    func() string { return field().Name },
													OnChange: func(v string) { updateRow(key, func(f *protocol.PromptField) { f.Name = v }) },
													Style:    core.Style{FontFamily: ui.Mono},
												}),
											}},
											core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
												formdata.ModalField(cx, func() string { return locales.SavedPromptFieldLabel(cx) }, "", motion.Input{
													Value:    func() string { return field().Label },
													OnChange: func(v string) { updateRow(key, func(f *protocol.PromptField) { f.Label = v }) },
												}),
											}},
											core.View{Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
												formdata.ModalField(cx, func() string { return locales.SavedPromptFieldType(cx) }, "", motion.Select[protocol.PromptFieldType]{
													TestID: "prompt-editor-field-type-" + strconv.Itoa(index()),
													Value:  func() protocol.PromptFieldType { return field().EffectiveType() },
													OnChange: func(v protocol.PromptFieldType) {
														updateRow(key, func(f *protocol.PromptField) { formdata.SetPromptFieldType(f, v) })
													},
													OptionsFunc: fieldTypeOptions,
													Style:       core.Style{Width: core.Pct(100), MinWidth: core.Pt(0)},
												}),
											}},
										},
									},
									core.Show{
										When: func() bool { return field().EffectiveType() == protocol.PromptFieldSelect },
										Then: func(cx *core.Scope) core.Node {
											// The choices are kept as they are typed: read back from the field, a comma without a choice after it yet would go again.
											choices := core.NewSignal(cx, strings.Join(core.Untracked(cx, field).Options, ", "))
											return formdata.ModalField(cx, func() string { return locales.SavedPromptFieldOptions(cx) }, "", motion.Input{
												TestID: "prompt-editor-field-options-" + strconv.Itoa(index()),
												Value:  choices.Get,
												OnChange: func(v string) {
													choices.Set(v)
													updateRow(key, func(f *protocol.PromptField) { f.Options = formdata.SplitChoices(v) })
												},
											})
										},
									},
									core.View{
										Style: core.Style{Direction: core.Row, Gap: 12, AlignItems: core.AlignCenter},
										Children: []core.Node{
											core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{promptDefaultControl(cx, field, index, func(v string) {
												updateRow(key, func(f *protocol.PromptField) { f.Default = v })
											})}},
											motion.Checkbox{
												Checked:  func() bool { return field().Required },
												OnChange: func(v bool) { updateRow(key, func(f *protocol.PromptField) { f.Required = v }) },
												TextFunc: func() string { return locales.SavedPromptFieldRequired(cx) },
											},
											motion.IconButton{
												Icon:      lucide.Trash,
												Size:      28,
												LabelFunc: func() string { return locales.SavedPromptRemoveField(cx) },
												OnPress:   func() { removeField(key) },
											},
										},
									},
								},
							}
						}),
						motion.FormSection{
							TitleFunc:  func() string { return locales.SavedPromptRunSettings(cx) },
							FooterFunc: func() string { return locales.SavedPromptRunSettingsDetail(cx) },
							Children: []core.Node{
								motion.FormRow{
									TitleFunc: func() string { return locales.ComposerProvider(cx) },
									Control: motion.Select[string]{
										TestID:      "prompt-editor-provider",
										Value:       provider.Get,
										OnChange:    setProvider,
										OptionsFunc: providerOptions,
									},
								},
								core.Show{
									When: func() bool { return providerEntry() != nil },
									Then: func(cx *core.Scope) core.Node {
										return core.Group{
											motion.FormRow{
												TitleFunc: func() string { return locales.ComposerModel(cx) },
												Control: motion.Select[string]{
													Value:       model.Get,
													OnChange:    setModel,
													OptionsFunc: modelOptions,
													Searchable:  true,
												},
											},
											motion.FormRow{
												TitleFunc: func() string { return locales.ComposerMode(cx) },
												Control: motion.Select[string]{
													Value:       mode.Get,
													OnChange:    mode.Set,
													OptionsFunc: modeOptions,
												},
											},
											core.Show{
												When: thinks,
												Then: func(cx *core.Scope) core.Node {
													return motion.FormRow{
														TitleFunc: func() string { return locales.ComposerThinking(cx) },
														Control: motion.Select[string]{
															Value:       thinking.Get,
															OnChange:    thinking.Set,
															OptionsFunc: thinkingOptions,
														},
													}
												},
											},
										}
									},
								},
							},
						},
						core.Show{
							When: func() bool { return desktop.IsAvailable(cx) && !app.Prompts.EditorNew.Get() && editor.Get() != nil },
							Then: func(cx *core.Scope) core.Node {
								return motion.FormSection{
									FooterFunc: func() string { return locales.SavedPromptKeyDetail(cx) },
									Children:   []core.Node{screens.PromptKeyRow(cx, app, state.PromptKeyID(core.Untracked(cx, editor.Get).Name), func() string { return locales.SavedPromptKey(cx) })},
								}
							},
						},
						core.Show{
							When: func() bool { return problem() != "" },
							Then: func(cx *core.Scope) core.Node {
								return theme.Textf(problem, 12, ui.Regular, colors.Danger)
							},
						},
					},
				}},
			},
		},
		Footer: []core.Node{
			motion.Action{
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Variant:  ui.ButtonGhost,
				Size:     ui.SizeSmall,
				OnPress:  func() { editor.Set(nil) },
			},
			motion.Action{
				TestID:   "prompt-editor-save",
				TextFunc: func() string { return locales.ActionSave(cx) },
				Variant:  ui.ButtonPrimary,
				Size:     ui.SizeSmall,
				Disabled: func() bool { return saving.Get() || invalid() != "" },
				OnPress:  save,
			},
		},
	}
}

// promptDefaultControl edits what a field starts with. A date field starts with no day or with today, and files are always picked.
func promptDefaultControl(cx *core.Scope, field func() protocol.PromptField, index func() int, set func(string)) core.Node {
	label := func() string { return locales.SavedPromptFieldDefault(cx) }
	value := func() string { return field().Default }
	return core.Show{When: func() bool { f := field(); return !f.TakesFiles() }, Then: func(cx *core.Scope) core.Node {
		return core.Show{When: func() bool { return field().Type == protocol.PromptFieldDate }, Then: func(cx *core.Scope) core.Node {
			return formdata.ModalField(cx, label, "", motion.Select[string]{
				TestID:      "prompt-editor-field-default-" + strconv.Itoa(core.Untracked(cx, index)),
				Value:       value,
				OnChange:    set,
				OptionsFunc: func() []ui.Option[string] { return formdata.PromptDateDefaults(cx, field()) },
				LabelFunc:   label,
			})
		}, Else: func(cx *core.Scope) core.Node {
			return formdata.ModalField(cx, label, "", motion.Input{Value: value, OnChange: set})
		}}
	}}
}

// promptImportDialog asks before imported prompts take the place of those the host has.
func promptImportDialog(cx *core.Scope, app *state.AppState) core.Node {
	pending := app.Prompts.Replacing
	names := func() []string {
		if in := pending.Get(); in != nil {
			return in.Conflicts
		}
		return nil
	}
	title := func() string { return locales.SavedPromptReplaceTitle(cx, len(names())) }
	description := func() string { return locales.SavedPromptReplaceDetail(cx, strings.Join(names(), ", ")) }
	if s := sheetViews.Use(cx); s != nil {
		return s.PromptImport(cx, app, title, description)
	}
	return motion.AlertDialog{
		TestID:          "prompt-import-dialog",
		Open:            func() bool { return pending.Get() != nil },
		TitleFunc:       title,
		DescriptionFunc: description,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				pending.Set(nil)
			}
		},
		Actions: []ui.AlertAction{
			{
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Role:     core.AlertCancel,
				Variant:  ui.ButtonGhost,
				OnPress:  func() { pending.Set(nil) },
			},
			{
				TestID:   "prompt-import-confirm",
				TextFunc: func() string { return locales.SavedPromptReplace(cx) },
				Role:     core.AlertDestructive,
				OnPress:  app.Prompts.ConfirmReplace,
			},
		},
	}
}

// promptVariableChips shows the built-in template variables as code.
func promptVariableChips(cx *core.Scope, variables []string) []core.Node {
	colors := ui.ColorsOf(cx)
	out := make([]core.Node, 0, len(variables))
	for _, v := range variables {
		out = append(out, core.View{
			Style:     core.Style{Padding: core.Symmetric(2, 6), CornerRadius: 5},
			StyleFunc: func() core.Style { return core.Style{Background: colors.Inset()} },
			Children: []core.Node{core.Text{
				Content:   v,
				Style:     core.Style{FontSize: 11.5, FontFamily: ui.Mono},
				StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
			}},
		})
	}
	return out
}

// promptDeleteDialog confirms deleting one of the daemon's prompts, or resetting a built-in prompt the daemon edited.
func promptDeleteDialog(cx *core.Scope, app *state.AppState) core.Node {
	pending := app.Prompts.PendingDelete
	reset := func() bool { sp := pending.Get(); return sp != nil && sp.ShadowsBuiltin() }
	title := func() string {
		sp := pending.Get()
		if sp == nil {
			return ""
		}
		if reset() {
			return locales.SavedPromptResetTitle(cx, sp.Name)
		}
		return locales.SavedPromptDeleteTitle(cx, sp.Name)
	}
	description := func() string {
		if reset() {
			return locales.SavedPromptResetDescription(cx)
		}
		return locales.SavedPromptDeleteDescription(cx)
	}
	confirm := func() string {
		if reset() {
			return locales.SavedPromptReset(cx)
		}
		return locales.ActionDelete(cx)
	}
	if s := sheetViews.Use(cx); s != nil {
		return s.PromptDelete(cx, app, title, description, confirm)
	}
	return motion.AlertDialog{
		TestID:          "prompt-delete-dialog",
		Open:            func() bool { return pending.Get() != nil },
		TitleFunc:       title,
		DescriptionFunc: description,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				pending.Set(nil)
			}
		},
		Actions: []ui.AlertAction{
			{
				TextFunc: func() string { return locales.ActionCancel(cx) },
				Role:     core.AlertCancel,
				Variant:  ui.ButtonGhost,
				OnPress:  func() { pending.Set(nil) },
			},
			{
				TestID:   "prompt-delete-confirm",
				TextFunc: confirm,
				Role:     core.AlertDestructive,
				OnPress:  app.Prompts.ConfirmDelete,
			},
		},
	}
}
