package screens

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// hostBrowserSettings is the switch for the browser that the host runs by itself.
func hostBrowserSettings(cx *core.Scope, app *state.AppState) core.Node {
	status := core.NewResource(cx, func() (*client.Client, bool) {
		app.ConnGen.Get()
		app.DaemonConfig.Get()
		cl := app.Client()
		return cl, cl != nil && app.ConnStatus.Get() == "connected"
	}, func(ctx context.Context, cl *client.Client, _ core.ResourceInfo) (protocol.HostBrowserStatus, error) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return cl.HostBrowserStatus(ctx)
	})
	return settingItem(cx, app, "general.browser-on-host", motion.FormRow{
		TitleFunc: func() string { return locales.SettingsBrowserOnHost(cx) },
		DetailFunc: func() string {
			if s, ok := status.Get(); ok && s.Problem != "" && app.DaemonConfig.Get().BrowserOnHost {
				return locales.SettingsBrowserOnHostMissing(cx)
			}
			return locales.SettingsBrowserOnHostDetail(cx)
		},
		Control: motion.Switch{
			TestID:   "settings-browser-on-host-switch",
			Checked:  func() bool { return app.DaemonConfig.Get().BrowserOnHost },
			Disabled: func() bool { return !app.DaemonConfig.Get().BrowserTools },
			OnChange: func(v bool) {
				if app.Client() != nil {
					app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { cfg.BrowserOnHost = v }, nil)
				}
			},
		},
	})
}
