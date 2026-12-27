package screens

import (
	"slices"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const day = 24 * time.Hour

// archiveFinishedChoices are the times after which finished conversations can be archived; 0 is never.
var archiveFinishedChoices = []time.Duration{0, day, 3 * day, 7 * day, 30 * day}

// archiveFinished is when the daemon archives the conversations that are done.
func archiveFinished(cx *core.Scope, app *state.AppState) core.Node {
	delay := func() time.Duration {
		d, _ := app.DaemonConfig.Get().ArchiveFinishedDelay()
		return d
	}
	return settingItem(cx, app, "general.archive-finished", motion.FormRow{
		TitleFunc:  func() string { return locales.SettingsArchiveFinished(cx) },
		DetailFunc: func() string { return locales.SettingsArchiveFinishedDetail(cx) },
		Control: motion.Select[time.Duration]{
			TestID: "settings-archive-finished",
			Value:  delay,
			OptionsFunc: func() []ui.Option[time.Duration] {
				choices := archiveFinishedChoices
				// config.yaml takes any time.
				if set := delay(); !slices.Contains(choices, set) {
					choices = append(slices.Clone(choices), set)
					slices.Sort(choices)
				}
				out := make([]ui.Option[time.Duration], 0, len(choices))
				for _, d := range choices {
					label := d.String()
					switch {
					case d == 0:
						label = locales.SettingsCleanupInactiveOff(cx)
					case d%day == 0:
						label = locales.SettingsCleanupInactiveDays(cx, int(d/day))
					}
					out = append(out, ui.Option[time.Duration]{Value: d, Label: label})
				}
				return out
			},
			OnChange: func(d time.Duration) {
				if app.Client() == nil {
					return
				}
				after := "off"
				if d > 0 {
					after = strconv.Itoa(int(d/time.Hour)) + "h"
				}
				app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { cfg.ArchiveFinishedAfter = after }, nil)
			},
		},
	})
}
