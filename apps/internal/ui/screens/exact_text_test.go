//go:build !js

package screens

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
)

// TestCommandsAndAddressesAreTakenAsTyped looks at the fields of the settings that a program reads: a phone would make "one --acp" of the first into "One —acp".
func TestCommandsAndAddressesAreTakenAsTyped(t *testing.T) {
	for name, page := range map[string]struct {
		show   func(*core.Scope, *state.AppState) core.Node
		fields []string
	}{
		"providers": {settingsProviders, []string{"role:textbox Provider ID", "role:textbox Command"}},
		"profiles":  {settingsProfilesAndSkills, []string{"id:profile-mcp-input"}},
		"tunnels":   {settingsTunnelsAndHub, []string{"id:hub-host-url-input"}},
		"worktrees": {worktreeDefaults, []string{"id:settings-worktree-folder"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := fakehost.Start(t, nil, page.show)
			for _, f := range page.fields {
				r.WaitFor(f, 5*time.Second)
				if in := r.Find(f).Input; !in.NoAutoCorrect || in.AutoCapitalize != core.AutoCapitalizeNone {
					t.Errorf("%s corrects or capitalizes what is typed", f)
				}
			}
		})
	}
}
