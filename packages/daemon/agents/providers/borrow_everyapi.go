//go:build !js

package providers

import (
	"context"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// piNoKey is what Pi answers to a prompt without an account for the model.
const piNoKey = "No API key found for the selected model"

// everyAPIRouterModel lets the gateway choose the model. Without a choice EveryAPI starts Pi with the first model of its list, whether or not that one answers.
const everyAPIRouterModel = "smart-everyapi"

// canBorrowEveryAPI reports whether this provider can run through the everyapi CLI of this computer when it has no account of its own. That is Pi as Kaji offers it: with a command or a program of the user's, EveryAPI would start another one.
// Note: see .agents/notes/implemented/feature/2026-12-30-plain-pi-borrows-everyapi.md.
func (p *profileProvider) canBorrowEveryAPI() bool {
	if p.id != "pi" || p.kind != "pi" || len(p.launch.Command) > 0 || p.conf.BinaryPath != "" || !everyAPISignedIn() {
		return false
	}
	_, launcher := lookupBinary(everyAPICommand, "")
	_, program := lookupBinary(everyAPIPrograms["pi"], "")
	return launcher && program
}

// borrowedLaunch starts Pi through EveryAPI, with model unless the turn names one.
func (p *profileProvider) borrowedLaunch(model string) LaunchOverride {
	launch := p.launch
	launch.Command = []string{everyAPICommand, "use", "pi", "--"}
	if model != "" {
		launch.Env = MergeEnv(launch.Env, map[string]string{piEveryAPIModelEnv: model})
	}
	return launch
}

// preferRouterModel makes the router of the gateway the default of models, if the key may use it.
func preferRouterModel(models []protocol.AgentModelDefinition) {
	if findModel(models, everyAPIRouterModel) == nil {
		return
	}
	for i := range models {
		models[i].IsDefault = models[i].ID == everyAPIRouterModel
	}
}

// borrowsEveryAPI reports whether the agent was seen without an account and EveryAPI stands in for it.
func (p *profileProvider) borrowsEveryAPI() bool { return p.isSignedOut() && p.canBorrowEveryAPI() }

// launchNow is how the agent starts now.
func (p *profileProvider) launchNow() LaunchOverride {
	if p.borrowsEveryAPI() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.catalog != nil && p.catalogRouted {
			for _, m := range p.catalog.Models {
				if m.IsDefault {
					return p.borrowedLaunch(m.ID)
				}
			}
		}
		return p.borrowedLaunch("")
	}
	return p.launch
}

// everyAPIToolNow is the tool of EveryAPI that the agent starts as now, or "".
func (p *profileProvider) everyAPIToolNow() string {
	if p.everyAPIToolStr == "" && p.borrowsEveryAPI() {
		return "pi"
	}
	return p.everyAPIToolStr
}

// withAccount runs a turn with the account that Pi has now. A daemon that has not asked Pi about it yet asks first: the worker of a session takes a turn only once, so a refused one could not run again.
func (p *profileProvider) withAccount(ctx context.Context, run func(LaunchOverride) (TurnResult, error)) (TurnResult, error) {
	if !p.canBorrowEveryAPI() {
		return run(p.launch)
	}
	p.mu.Lock()
	asked := !p.catalogAt.IsZero()
	p.mu.Unlock()
	if !asked {
		// When only the catalog cannot be read, the turn says why.
		_ = p.Refresh(ctx)
	}
	launch := p.launchNow()
	res, err := run(launch)
	if err != nil && len(launch.Command) == 0 && strings.Contains(err.Error(), piNoKey) {
		// The account ended since Pi was asked, or Pi gave no answer. The next turn knows.
		p.mu.Lock()
		p.startRefreshLocked()
		p.mu.Unlock()
	}
	return res, err
}
