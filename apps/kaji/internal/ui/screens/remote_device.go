package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// remoteDevice is the menu of the phone, tablet or simulator shown: a picture of its screen and the buttons it has.
func remoteDevice(cx *core.Scope, rd *state.RemoteDesktopState) core.Node {
	button := func(name string, icon func() *core.SVG, text func(*core.Scope) string) core.Node {
		return core.Show{When: func() bool { return rd.HasDeviceButton(name) }, Then: func(*core.Scope) core.Node {
			return motion.MenuItem{TestID: "remote-device-" + name, Icon: icon, TextFunc: func() string { return text(cx) }, NoCloseOnSelect: true, OnSelect: func() { rd.PressDevice(name) }}
		}}
	}
	return core.Show{
		When: rd.HasDeviceButtons,
		Then: func(cx *core.Scope) core.Node {
			return motion.Menu{
				TestID:    "remote-desktop-device",
				LabelFunc: func() string { return locales.RemoteDeviceMenu(cx) },
				Align:     core.AlignEnd,
				Face:      remoteRoundFace(cx, lucide.EllipsisVertical),
				Children: []core.Node{
					motion.MenuItem{TestID: "remote-device-shot", Icon: lucide.Camera, TextFunc: func() string { return locales.RemoteDeviceShot(cx) }, OnSelect: rd.SaveDeviceShot},
					button(protocol.RemoteDeviceHome, lucide.House, locales.RemoteDeviceHome),
					button(protocol.RemoteDeviceBack, lucide.Undo2, locales.RemoteDeviceBack),
					button(protocol.RemoteDeviceRecents, lucide.SquareStack, locales.RemoteDeviceRecents),
					button(protocol.RemoteDevicePower, lucide.Power, locales.RemoteDevicePower),
					button(protocol.RemoteDeviceVolumeUp, lucide.Volume2, locales.RemoteDeviceVolumeUp),
					button(protocol.RemoteDeviceVolumeDown, lucide.Volume1, locales.RemoteDeviceVolumeDown),
					button(protocol.RemoteDeviceTurn, lucide.RotateCcwSquare, locales.RemoteDeviceTurn),
					button(protocol.RemoteDeviceShake, lucide.Vibrate, locales.RemoteDeviceShake),
				},
			}
		},
	}
}
