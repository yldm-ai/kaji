package screens

import (
	"cmp"
	"strings"

	"github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	uiterm "github.com/nsgo-dev/nsgo/ui/terminal"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// signsIn reports whether the agent id has a sign-in command.
func signsIn(id string) bool {
	login, _ := state.AgentLoginCommand(id)
	return len(login) > 0
}

// AgentLogin signs in to an agent with its own command, in a terminal when the agent is on this computer. A profile with an account of its own signs in to that one.
func AgentLogin(cx *core.Scope, app *state.AppState, p protocol.ProviderSnapshotEntry, busy func(bool), disabled func() bool, clearResult, refresh func()) core.Node {
	if p.NeedsNoProgram() {
		return core.Group{}
	}
	colors := ui.ColorsOf(cx)
	agent, env := state.AgentAccount(p)
	login, status := state.AgentLoginCommand(agent)
	if len(login) == 0 {
		return theme.Textf(func() string { return locales.ShellAgentLoginManual(cx) }, 13, ui.Regular, colors.Muted)
	}
	command := strings.Join(login, " ")
	if len(env) > 0 {
		command = protocol.ProviderAccountEnv(agent) + "=" + p.AccountDir + " " + command
	}
	if len(login) == 1 {
		if p.Provider == "gemini" {
			command += "  →  /auth"
		} else {
			command += "  →  /login"
		}
	}
	canRun := func() bool { return app.CanSignInHere(p.Provider) }
	if !canRun() {
		return theme.Textf(func() string { return locales.ShellAgentLoginHost(cx) + " · " + command }, 13, ui.Regular, colors.Text)
	}
	session := core.NewSignal[*terminal.Terminal](cx, nil)
	info := core.NewSignal(cx, "")
	// refused is a sign-in that failed. Its terminal stays, as only the agent's command says why.
	refused := core.NewSignal(cx, false)
	stop := func() {
		if term := session.GetUntracked(); term != nil {
			session.Set(nil)
			_ = term.Close()
			if !refused.GetUntracked() {
				busy(false)
			}
			refused.Set(false)
		}
	}
	checking := false
	cx.Cleanup(func() {
		stop()
		// The answer finds nothing here any more, and the buttons around this one wait for it.
		if checking {
			busy(false)
		}
	})
	check := func() {
		if disabled() || !canRun() {
			return
		}
		clearResult()
		stop()
		busy(true)
		checking = true
		info.Set("")
		app.AskSignIn(p.Provider, func(result state.SignIn) {
			cx.Post(func() {
				checking = false
				busy(false)
				switch result {
				case state.SignInUnknown:
					info.Set(locales.ShellAgentNotSignedIn(cx))
				case state.SignedIn:
					if agent == "codex" || p.Provider == protocol.EveryAPICodexProviderID || p.SignedOut {
						refresh()
					}
				}
			})
		})
	}
	cx.Effect(func() {
		if len(status) > 0 && canRun() {
			cx.Untrack(func() { app.CheckSignIn(p.Provider) })
		}
	})
	// What the agent's own command said stays in view, and an action's outcome goes before it.
	said := func() string {
		if text := info.Get(); text != "" {
			return text
		}
		switch app.SignInOf(p.Provider) {
		case state.SignedIn:
			return locales.ShellAgentSignedIn(cx)
		case state.SignedOut:
			return locales.AgentSignedOut(cx, cmp.Or(p.Label, p.Provider))
		}
		return ""
	}
	start := func() {
		if disabled() || !canRun() {
			return
		}
		clearResult()
		stop()
		info.Set("")
		term, err := terminal.New(terminal.Options{Command: login, Env: env, Scrollback: -1})
		if err != nil {
			info.Set(locales.ShellAgentNotSignedIn(cx))
			return
		}
		busy(true)
		session.Set(term)
		go func() {
			<-term.Done()
			cx.Post(func() {
				if term != session.GetUntracked() {
					return
				}
				if term.ExitCode() != 0 {
					refused.Set(true)
					busy(false)
					info.Set(locales.ShellAgentNotSignedIn(cx))
					return
				}
				stop()
				if len(status) > 0 {
					check()
				} else {
					info.Set(locales.ShellAgentLoginDone(cx))
				}
			})
		}()
	}
	return core.View{Style: core.Style{Gap: 8}, Children: []core.Node{
		theme.Textf(func() string { return command }, 12, ui.Regular, colors.Muted),
		core.View{Style: core.Style{Direction: core.Row, Gap: 8, Wrap: core.Wrap}, Children: []core.Node{
			mainWhen(cx, func() bool { return app.SignInOf(p.Provider) == state.SignedOut }, motion.Action{TestID: "onboarding-agent-login", TextFunc: func() string { return locales.ShellAgentLogin(cx) }, Disabled: disabled, OnPress: start}),
			core.Show{When: func() bool { return len(status) > 0 }, Then: func(cx *core.Scope) core.Node {
				return motion.Action{TestID: "onboarding-agent-auth-status", TextFunc: func() string { return locales.ShellAgentCheckLogin(cx) }, Disabled: disabled, Variant: ui.ButtonSecondary, OnPress: check}
			}},
			core.Show{When: func() bool { return session.Get() != nil }, Then: func(cx *core.Scope) core.Node {
				return motion.Action{TestID: "onboarding-agent-close-login", TextFunc: func() string { return locales.ActionClose(cx) }, OnPress: stop}
			}},
		}},
		core.Dynamic(func(cx *core.Scope) core.Node {
			term := session.Get()
			if term == nil {
				return theme.Textf(said, 12, ui.Regular, colors.Text)
			}
			return core.View{Style: core.Style{Gap: 8}, Children: []core.Node{
				uiterm.View{TestID: "onboarding-login-terminal", Label: locales.TerminalInteractive(cx), Terminal: term, Theme: terminal.DarkTheme(), Font: core.Font{Size: 12}, AutoFocus: true, Style: core.Style{Height: core.Pt(244), MinWidth: core.Pt(0)}},
				core.Show{When: refused.Get, Then: func(*core.Scope) core.Node { return theme.Textf(said, 12, ui.Regular, colors.Text) }},
			}}
		}),
	}}
}

// mainWhen shows button as the main action of its place while on says so, and as a secondary one otherwise.
func mainWhen(cx *core.Scope, on func() bool, button motion.Action) core.Node {
	main := core.NewMemo(cx, on)
	return core.Dynamic(func(*core.Scope) core.Node {
		button.Variant = ui.ButtonSecondary
		if main.Get() {
			button.Variant = ui.ButtonPrimary
		}
		return button
	})
}

// SignedOutNotice says that the agent new sessions start with is not signed in, and leads to its sign-in. It asks the agent's own command in the background and shows nothing until that says so.
func SignedOutNotice(cx *core.Scope, app *state.AppState, signIn func(id string)) core.Node {
	colors := ui.ColorsOf(cx)
	agent := func() string { return app.Home.Config.Get().Provider }
	cx.Effect(func() {
		if id := agent(); app.CanSignInHere(id) {
			cx.Untrack(func() { app.CheckSignIn(id) })
		}
	})
	return core.Show{When: func() bool { return app.SignInOf(agent()) == state.SignedOut }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "agent-signed-out", Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
			theme.Textf(func() string {
				id := agent()
				if p := app.ProviderByID(id); p != nil {
					id = cmp.Or(p.Label, id)
				}
				return locales.AgentSignedOut(cx, id)
			}, 13, ui.Regular, colors.Text),
			motion.Action{TestID: "agent-signed-out-login", TextFunc: func() string { return locales.ShellAgentLogin(cx) }, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: func() { signIn(agent()) }},
		}}
	}}
}
