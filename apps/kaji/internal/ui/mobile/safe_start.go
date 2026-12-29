package mobile

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/palette"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// safeStart asks how to start after the app kept ending while it started. The app's state does not exist yet, as making it may be what breaks, so the page reads the few settings it needs itself.
func safeStart(cx *core.Scope, start func(safe bool)) core.Node {
	setting := func(key, def string) string {
		return core.NewPersisted(cx, key, def, core.PersistOptions{}).GetUntracked()
	}
	cx.Untrack(func() {
		switch setting("kaji.appearance", "dark") {
		case "light":
			cx.SetAppearance(core.AppearanceLight)
		case "dark":
			cx.SetAppearance(core.AppearanceDark)
		default:
			cx.SetAppearance(core.AppearanceSystem)
		}
		cx.SetLocale(setting("kaji.language", ""))
		cx.SetTheme(palette.PhoneTheme(setting("kaji.themeVariant", "")))
	})
	colors := phone.ColorsOf(cx)
	return core.View{Style: phone.Fill, StyleFunc: theme.Filled(colors.Background), Children: []core.Node{phone.PushPage(cx, func(cx *core.Scope) core.Node {
		return phone.Empty(cx, "safe-start", lucide.LifeBuoy, func() string { return locales.PhoneStartBroken(cx) }, func() string { return locales.PhoneStartSafeWhat(cx) },
			phone.Button{TestID: "start-safely", Kind: phone.Primary, Text: func() string { return locales.PhoneStartSafely(cx) }, OnPress: func() { start(true) }},
			phone.Button{TestID: "start-normally", Kind: phone.Plain, Text: func() string { return locales.PhoneStartNormally(cx) }, OnPress: func() { start(false) }},
		)
	})}}
}
