package screens

import (
	"cmp"
	"errors"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// refusedText is err in the user's words when the account of the provider id was refused, else as app.UserError has it.
func refusedText(cx *core.Scope, app *state.AppState, id string, err error) string {
	if refused, ok := errors.AsType[*protocol.ProviderError](err); ok {
		switch refused.Code {
		case protocol.ProviderErrSignIn:
			return locales.TurnSignIn(cx, providerName(app, id))
		case protocol.ProviderErrAccountFolder:
			return locales.AgentAccountFolderFailed(cx)
		}
	}
	return app.UserError(err)
}

// catalogRefusal is why the models of p could not be read, "" when they were.
func catalogRefusal(cx *core.Scope, p protocol.ProviderSnapshotEntry) string {
	if p.CatalogErrorCode == protocol.ProviderErrSignIn {
		return locales.TurnSignIn(cx, cmp.Or(p.Label, p.Provider))
	}
	return p.CatalogError
}

// providerName is what the lists call the provider id.
func providerName(app *state.AppState, id string) string {
	if p := app.ProviderByID(id); p != nil {
		return cmp.Or(p.Label, id)
	}
	return id
}

// firstRunes cuts s to its first n characters.
func firstRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// agentAccountForm adds a further account of the agent id, or a further model service of Kaji's own agent, which becomes a provider of its own; added gets that provider. opened returns whether the dialog still shows what it showed then, as a late answer says nothing about the next provider.
func agentAccountForm(cx *core.Scope, app *state.AppState, id string, busy *core.Signal[string], opened func() (still func() bool), failed, added func(string)) core.Node {
	name := core.NewSignal(cx, "")
	add := func() {
		still := opened()
		busy.Set("account")
		failed("")
		app.AddProviderAccount(id, strings.TrimSpace(name.GetUntracked()), func(provider string, err error) {
			if !still() {
				return
			}
			busy.Set("")
			if err != nil {
				failed(refusedText(cx, app, id, err))
				return
			}
			name.Set("")
			added(provider)
		})
	}
	title, hint := locales.AgentAccountAnother, locales.AgentAccountHint
	if id == protocol.KajiAgentProviderID {
		title, hint = locales.KajiAgentServiceAnother, locales.KajiAgentServiceAnotherHint
	}
	return motion.FormSection{
		TitleFunc: func() string { return title(cx) },
		Children: []core.Node{
			motion.FormRow{
				TitleFunc:  func() string { return locales.AgentAccountName(cx) },
				DetailFunc: func() string { return hint(cx) },
				Control: core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
					Children: []core.Node{
						core.View{
							StyleFunc: fieldWidth(cx, 160),
							Children: []core.Node{motion.Input{
								TestID:    "agent-account-name",
								Value:     name.Get,
								OnChange:  func(s string) { name.Set(firstRunes(s, protocol.MaxProviderAccountName)) },
								LabelFunc: func() string { return locales.AgentAccountName(cx) },
							}},
						},
						motion.Action{
							TestID:   "agent-account-add",
							TextFunc: func() string { return locales.AgentAccountAdd(cx) },
							Variant:  ui.ButtonPrimary,
							Size:     ui.SizeSmall,
							Disabled: func() bool { return busy.Get() != "" || strings.TrimSpace(name.Get()) == "" },
							OnPress:  add,
						},
					},
				},
			},
		},
	}
}

// agentAccount signs in to the provider p, and shows where the account is when p has one of its own.
func agentAccount(cx *core.Scope, app *state.AppState, p protocol.ProviderSnapshotEntry, busy *core.Signal[string], opened func() (still func() bool), begin func(string), failed func(string)) core.Node {
	colors := ui.ColorsOf(cx)
	refresh := func() {
		still := opened()
		busy.Set("refresh")
		app.RefreshProviderCatalog(p.Provider, func(err error) {
			if !still() {
				return
			}
			busy.Set("")
			if err != nil {
				failed(refusedText(cx, app, p.Provider, err))
			}
		})
	}
	folder := core.Node(core.Group{})
	if p.AccountDir != "" {
		folder = motion.FormRow{
			TitleFunc: func() string { return locales.AgentAccountFolder(cx) },
			Control:   core.View{TestID: "agent-account-folder", Children: []core.Node{theme.Textf(func() string { return p.AccountDir }, 13, ui.Regular, colors.Muted)}},
		}
	}
	return motion.FormSection{
		TitleFunc: func() string { return locales.AgentAccount(cx) },
		Children: []core.Node{
			folder,
			core.View{
				Style: core.Style{Padding: core.All(12)},
				Children: []core.Node{AgentLogin(cx, app, p, func(on bool) {
					if on {
						begin("sign-in")
					} else {
						busy.Set("")
					}
				}, func() bool { return busy.Get() != "" }, func() { failed("") }, refresh)},
			},
		},
	}
}
