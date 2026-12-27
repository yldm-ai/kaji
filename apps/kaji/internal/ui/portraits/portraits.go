package portraits

import (
	"embed"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// faces are the portraits a look's last digit in base six picks from, in the order of protocol.DefaultStudioLeadLook.
var faces = [...]string{"mira", "ken", "luna", "scout", "pilot", "maker"}

// Owner is the user's own portrait.
const Owner = "ceo"

// Face is the portrait of an employee.
func Face(e protocol.StudioEmployee) string { return faceOf(e.Look) }

// LeadFace is the portrait of a department's lead without a saved profile.
func LeadFace(room, name string) string { return faceOf(protocol.DefaultStudioLeadLook(room, name)) }

//go:embed *.png
var portraits embed.FS

var portraitData = sync.OnceValue(func() map[string][]byte {
	images := map[string][]byte{}
	for _, name := range append(faces[:], Owner) {
		data, err := portraits.ReadFile(name + ".png")
		if err != nil {
			panic(err)
		}
		images[name] = data
	}
	return images
})

// Image is the image of a face, rendered from the person's model in the 3D office (render.sh).
func Image(face string) core.ImageSource { return core.ImageSource{Data: portraitData()[face]} }

func faceOf(look int) string { return faces[max(look, 0)%len(faces)] }

// Circle draws the same crop for the desktop call and the contact list.
func Circle(cx *core.Scope, size core.Points, face func() string) core.Node {
	return core.View{Style: core.Style{Width: core.Pt(size), Height: core.Pt(size), CornerRadius: size / 2, Overflow: core.Hidden}, StyleFunc: theme.Filled(ui.ColorsOf(cx).Raised), Children: []core.Node{
		core.Image{SourceFunc: func() core.ImageSource { return Image(face()) }, ResizeMode: core.Cover, Style: core.Style{Width: core.Pt(size), Height: core.Pt(size)}},
	}}
}

// BotFace is a bot's portrait: that of the employee it works as, else one picked by its name (tracked).
func BotFace(app *state.AppState, b protocol.Bot) string {
	if studio := app.Shell.Studio.Get(); studio != nil && b.ID != "" {
		staff := studio.Staff.Get()
		for i := range staff {
			if staff[i].ID == b.ID {
				return Face(staff[i])
			}
		}
	}
	return LeadFace("lounge", b.Name)
}
