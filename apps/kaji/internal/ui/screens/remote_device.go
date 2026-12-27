package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// remoteDevice is the menu of the phone, tablet or simulator shown: a picture of its screen and the buttons on its side.
func remoteDevice(cx *core.Scope, rd *state.RemoteDesktopState) core.Node {
	button := func(name, testID string, icon func() *core.SVG, text func(*core.Scope) string) motion.MenuItem {
		return motion.MenuItem{TestID: testID, Icon: icon, TextFunc: func() string { return text(cx) }, NoCloseOnSelect: true, OnSelect: func() { rd.PressDevice(name) }}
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
					core.Show{When: rd.CanTurn, Then: func(*core.Scope) core.Node {
						return button(protocol.RemoteDeviceTurn, "remote-device-turn", lucide.RotateCcwSquare, locales.RemoteDeviceTurn)
					}},
					button(protocol.RemoteDeviceVolumeUp, "remote-device-volume-up", lucide.Volume2, locales.RemoteDeviceVolumeUp),
					button(protocol.RemoteDeviceVolumeDown, "remote-device-volume-down", lucide.Volume1, locales.RemoteDeviceVolumeDown),
				},
			}
		},
	}
}
