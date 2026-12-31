package pictures

import (
	"context"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// turnButton is the size of the buttons that change the picture.
const turnButton core.Points = 40

// touchTarget is the size of a button under a finger.
const touchTarget core.Points = 44

// Viewer covers the app with the pictures of app.PictureShow.
func Viewer(cx *core.Scope, app *state.AppState) core.Node {
	return core.Show{When: func() bool { return app.PictureShow.Get() != nil }, Then: func(cx *core.Scope) core.Node {
		show := app.PictureShow.GetUntracked()
		v := &viewer{app: app, pictures: show.Pictures, at: core.NewSignal(cx, show.At), read: map[int]*core.Signal[content]{}, scope: cx, touch: ui.Touch(cx)}
		if v.touch {
			cx.DismissKeyboard()
		}
		return core.Modal{
			TestID: "picture-viewer", Presentation: core.ModalFullScreen, Animation: core.ModalFade,
			LabelFunc:      func() string { return Name(cx, v.current()) },
			OnRequestClose: func(string) { v.close() },
			Style:          core.Style{FlexGrow: 1}, StyleFunc: theme.Filled(ui.ColorsOf(cx).Inset),
			Children: []core.Node{core.Func(v.render)},
		}
	}}
}

type viewer struct {
	app      *state.AppState
	pictures []state.Picture
	at       *core.Signal[int]
	// read holds the pictures asked for so far, by their place, each with its bytes only while it is near. They last as long as scope, the viewer's.
	read  map[int]*core.Signal[content]
	scope *core.Scope
	touch bool
}

func (v *viewer) close() { v.app.PictureShow.Set(nil) }

func (v *viewer) current() state.Picture { return v.pictures[v.at.Get()] }

// near reports whether picture i is on screen or next to it (tracked).
func (v *viewer) near(i int) bool {
	d := v.at.Get() - i
	return d >= -1 && d <= 1
}

// content is picture i, which is read while it is near.
func (v *viewer) content(i int) *core.Signal[content] {
	got, ok := v.read[i]
	if !ok {
		got = read(v.scope, v.app, v.pictures[i], func() bool { return v.near(i) })
		v.read[i] = got
	}
	return got
}

func (v *viewer) turn(by int) {
	if v.canTurn(v.at.GetUntracked(), by) {
		v.at.Set(v.at.GetUntracked() + by)
	}
}

func (v *viewer) canTurn(from, by int) bool { return from+by >= 0 && from+by < len(v.pictures) }

func (v *viewer) render(cx *core.Scope) core.Node {
	insets := core.InsetsFunc(cx)
	// room is what the bar keeps free at its edges (tracked). The window's own buttons lie over its ends, also in a window on an iPad, which changes its size while a picture shows.
	room := func() core.Edges {
		bar := desktop.TitleBar(cx)
		if v.touch {
			safe := insets()
			return core.Edges{Top: safe.Top, Left: safe.Left + bar.Left + 4, Right: safe.Right + bar.Right + 4}
		}
		return core.Edges{Left: bar.Left + 12, Right: bar.Right + 8}
	}
	body := v.pager
	if !v.touch {
		body = v.desk
		keys := core.KeyOptions{When: core.KeyNotEditing}
		cx.OnKeyWith("left", keys, func() { v.turn(-1) })
		cx.OnKeyWith("right", keys, func() { v.turn(1) })
		cx.OnKeyWith("mod+c", keys, func() { v.copy(cx, func() {}) })
		cx.OnKeyWith("mod+s", keys, func() { v.save(cx, func() {}) })
	}
	return core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.NoShrink}, StyleFunc: func() core.Style {
			free := room()
			return core.Style{Padding: free, MinHeight: core.Pt(44 + free.Top)}
		}, Children: v.header(cx)},
		core.Func(body),
	}}
}

func (v *viewer) header(cx *core.Scope) []core.Node {
	colors := ui.ColorsOf(cx)
	words := core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
		core.Text{TestID: "picture-name", ContentFunc: func() string { return Name(cx, v.current()) }, MaxLines: 1, Style: core.Style{FontSize: 13.5, FontWeight: ui.Semibold, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Text)},
		core.Show{When: func() bool { return len(v.pictures) > 1 }, Then: func(cx *core.Scope) core.Node {
			return core.Text{TestID: "picture-count", ContentFunc: func() string { return strconv.Itoa(v.at.Get()+1) + " / " + strconv.Itoa(len(v.pictures)) }, MaxLines: 1,
				Style: core.Style{FontSize: 12, FlexShrink: core.NoShrink, FontVariant: core.FontTabularNums}, StyleFunc: theme.Colored(colors.Muted)}
		}},
	}}
	ready := func() bool { return v.content(v.at.Get()).Get().ready() }
	// What draws itself is a file to save or share once it was made one.
	file := func(id string, icon func() *core.SVG, label func(*core.Scope) string, read func(done func()), take func(*core.Scope, core.SharedFile)) core.Node {
		return core.Group{
			core.Show{When: func() bool { return v.current().Draw == nil }, Then: func(cx *core.Scope) core.Node { return v.tool(cx, id, icon, label, ready, read) }},
			core.Show{When: func() bool { return v.current().Export != nil }, Then: func(cx *core.Scope) core.Node { return v.formats(cx, id, icon, label, take) }},
		}
	}
	closing := v.tool(cx, "picture-close", lucide.X, locales.ActionClose, func() bool { return true }, func(func()) { v.close() })
	copying := v.tool(cx, "picture-copy", lucide.Copy, locales.ActionCopy, ready, func(done func()) { v.copy(cx, done) })
	saving := file("picture-save", lucide.Download, locales.ActionSave, func(done func()) { v.save(cx, done) }, func(cx *core.Scope, f core.SharedFile) { v.keep(cx, f, func() {}) })
	marking := core.Show{
		When: func() bool { return cx.Env().CanRenderDrawings() && (v.current().Attachment != nil || v.markable()) },
		Then: func(cx *core.Scope) core.Node {
			return v.tool(cx, "lightbox-markup", lucide.Pencil, locales.MarkupTitle, func() bool { return true }, func(func()) {
				att, f := core.Untracked(cx, v.current).Attachment, v.shown()
				v.close()
				if att != nil {
					v.app.MarkUpComposerPicture(*att)
				} else {
					v.app.MarkUpFoundPicture(f.Name, f.MIME, f.Data)
				}
			})
		},
	}
	if v.touch {
		sharing := file("picture-share", lucide.Share2, locales.PictureShare, func(func()) { v.share(cx, v.shown()) }, v.share)
		return []core.Node{closing, words, marking, copying, saving, sharing}
	}
	return []core.Node{words, marking, copying, saving, closing}
}

// markable reports whether a picture that no message carries can be drawn on: one of a reply, a tool or a file, once it is read, where a composer can take the marked copy (tracked).
func (v *viewer) markable() bool {
	data := v.content(v.at.Get()).Get().data
	return len(data) > 0 && strings.HasPrefix(http.DetectContentType(data), "image/") && v.app.SelectedWorkspace() != nil
}

// tool is a button of the bar. It shows a check for a moment once run says it is done.
func (v *viewer) tool(cx *core.Scope, id string, icon func() *core.SVG, label func(*core.Scope) string, ready func() bool, run func(done func())) core.Node {
	done := core.NewSignal(cx, false)
	var stop func() bool
	shown := func() *core.SVG {
		if done.Get() {
			return lucide.Check()
		}
		return icon()
	}
	press := func() {
		run(func() {
			if stop != nil {
				stop()
			}
			done.Set(true)
			stop = cx.AfterFunc(doneFor, func() { done.Set(false) })
		})
	}
	name, disabled := func() string { return label(cx) }, func() bool { return !ready() }
	if v.touch {
		return touchButton(cx, motion.IconButton{TestID: id, Icon: shown, LabelFunc: name, Disabled: disabled, OnPress: press})
	}
	return motion.IconButton{TestID: id, Icon: shown, LabelFunc: name, Disabled: disabled, OnPress: press}
}

// formats is a button of the bar that asks which kind of file to make of what is drawn, and hands that to take.
func (v *viewer) formats(cx *core.Scope, id string, icon func() *core.SVG, label func(*core.Scope) string, take func(*core.Scope, core.SharedFile)) core.Node {
	open := core.NewSignal(cx, false)
	name := func() string { return label(cx) }
	kind := func(text string, svg bool) core.Node {
		return motion.MenuItem{TestID: id + "-" + strings.ToLower(text), Text: text, OnSelect: func() {
			open.Set(false)
			v.export(cx, svg, func(f core.SharedFile) { take(cx, f) })
		}}
	}
	m := motion.Menu{TestID: id, Open: open.Get, OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) }, LabelFunc: name, Trigger: ui.Button{Icon: icon, LabelFunc: name, Variant: ui.ButtonGhost, Side: 28, IconSize: 16.8, Tint: ui.ColorsOf(cx).Text}, Children: []core.Node{
		core.Show{When: cx.Env().CanRenderDrawings, Then: func(*core.Scope) core.Node { return kind("PNG", false) }},
		kind("SVG", true),
	}}
	if v.touch {
		m.Trigger = ui.Button{LabelFunc: name, Style: core.Style{Width: core.Pt(touchTarget), Height: core.Pt(touchTarget)}}
		m.Face = motion.MenuFace{Style: core.Style{Width: core.Pt(touchTarget), Height: core.Pt(touchTarget), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{theme.Icon(icon, 22, ui.ColorsOf(cx).Muted)}}
	}
	return m
}

// export makes a file of what is drawn on screen and gives it to take.
func (v *viewer) export(cx *core.Scope, svg bool, take func(core.SharedFile)) {
	p := v.pictures[v.at.GetUntracked()]
	f := core.SharedFile{Name: p.Name + ".png", MIME: "image/png"}
	if svg {
		f = core.SharedFile{Name: p.Name + ".svg", MIME: "image/svg+xml"}
	}
	p.Export(cx, svg, func(data []byte, err error) {
		if err != nil {
			v.app.NotifyError(err.Error())
			return
		}
		f.Data = data
		take(f)
	})
}

// desk shows one picture, with the buttons to its neighbors at its sides.
func (v *viewer) desk(cx *core.Scope) core.Node {
	insets := core.Edges{Bottom: barRoom}
	var turns []core.Node
	if len(v.pictures) > 1 {
		insets.Left, insets.Right = turnButton+16, turnButton+16
		turns = []core.Node{
			v.turner(cx, "picture-previous", lucide.ChevronLeft, locales.PicturePrevious, -1, core.Style{Left: core.Pt(12)}),
			v.turner(cx, "picture-next", lucide.ChevronRight, locales.PictureNext, 1, core.Style{Right: core.Pt(12)}),
		}
	}
	return core.View{Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Position: core.Relative}, Children: append([]core.Node{
		core.Dynamic(func(cx *core.Scope) core.Node {
			i := v.at.Get()
			return core.Func(func(cx *core.Scope) core.Node {
				return stage(cx, v.content(i), func() string { return Name(cx, v.pictures[i]) }, insets)
			})
		}),
	}, turns...)}
}

func (v *viewer) turner(cx *core.Scope, id string, icon func() *core.SVG, label func(*core.Scope) string, by int, side core.Style) core.Node {
	return core.View{
		PointerEvents: core.PointerEventsBoxNone,
		Style:         core.Style{Position: core.Absolute, Top: core.Pt(0), Bottom: core.Pt(barRoom), JustifyContent: core.JustifyCenter}.Merge(side),
		Children: []core.Node{motion.IconButton{
			TestID: id, Icon: icon, Size: turnButton, IconSize: 20, LabelFunc: func() string { return label(cx) },
			Disabled: func() bool { return !v.canTurn(v.at.Get(), by) }, OnPress: func() { v.turn(by) },
		}},
	}
}

// pager lays the pictures side by side. A swipe changes them, and a pinch or a double tap zooms the one on screen.
func (v *viewer) pager(cx *core.Scope) core.Node {
	return inRoom(cx, func(cx *core.Scope, room core.Size) core.Node {
		pages := make([]core.Node, len(v.pictures))
		for i := range v.pictures {
			near := core.NewMemo(cx, func() bool { return v.near(i) }).Get
			out, load := v.dragged(i)
			pages[i] = core.View{TestID: "picture-page", Desktop: out, IOS: load, Style: core.Style{Width: core.Pt(room.Width), Height: core.Pt(room.Height), FlexShrink: core.NoShrink}, Children: []core.Node{
				// Only the picture on screen and its neighbors are drawn, so many of them take little memory.
				core.Show{When: near, Then: func(cx *core.Scope) core.Node {
					return pinchable(cx, v.content(i), func() string { return Name(cx, v.pictures[i]) }, room)
				}},
			}}
		}
		return core.Scroll{
			TestID: "picture-pages", Horizontal: true, HideIndicator: true,
			Behavior:      core.ScrollBehavior{Paging: true},
			ContentOffset: core.Point{X: room.Width * core.Points(v.at.GetUntracked())},
			Style:         core.Style{Width: core.Pt(room.Width), Height: core.Pt(room.Height)},
			OnScroll: func(e core.ScrollEvent) {
				v.at.Set(min(max(int(math.Round(float64(e.Offset.X/room.Width))), 0), len(v.pictures)-1))
			},
			Children: []core.Node{core.View{Style: core.Style{Direction: core.Row}, Children: pages}},
		}
	})
}

// dragged lets picture i be dragged to another app once it is read.
func (v *viewer) dragged(i int) (core.DesktopViewProps, core.IOSViewProps) {
	var last atomic.Pointer[[]byte]
	return v.app.DragCopy(func() string {
		// Asking for one reads it, which waits until the user comes near.
		if v.pictures[i].Draw != nil || !v.near(i) {
			return ""
		}
		data := v.content(i).Get().data
		if len(data) == 0 {
			return ""
		}
		last.Store(&data)
		return fileName(v.pictures[i], http.DetectContentType(data))
	}, func(context.Context) ([]byte, error) { return *last.Load(), nil })
}

// shown is the picture on screen as a file to hand on, whose Data is empty until it is read.
func (v *viewer) shown() core.SharedFile {
	i := v.at.GetUntracked()
	data := v.content(i).GetUntracked().data
	kind := http.DetectContentType(data)
	return core.SharedFile{Name: fileName(v.pictures[i], kind), MIME: kind, Data: data}
}

func (v *viewer) copy(cx *core.Scope, done func()) {
	if p := v.pictures[v.at.GetUntracked()]; p.Copy != nil {
		p.Copy(cx)
		done()
		return
	}
	if f := v.shown(); len(f.Data) > 0 {
		cx.SetClipboardImage(f.Data)
		done()
	}
}

func (v *viewer) save(cx *core.Scope, done func()) {
	if v.pictures[v.at.GetUntracked()].Export != nil {
		v.export(cx, !core.Untracked(cx, cx.Env().CanRenderDrawings), func(f core.SharedFile) { v.keep(cx, f, done) })
		return
	}
	if f := v.shown(); len(f.Data) > 0 {
		v.keep(cx, f, done)
	}
}

// keep puts a picture among the photos of a phone, and elsewhere where the user chooses. No photo library takes an SVG.
func (v *viewer) keep(cx *core.Scope, f core.SharedFile, done func()) {
	if os := cx.Env().OS(); os != core.OSIOS && os != core.OSAndroid || f.MIME == "image/svg+xml" {
		v.app.SaveHere(f.Name, f.Data)
		return
	}
	cx.SavePhoto(core.PhotoSaveOptions{Name: f.Name, MIME: f.MIME, Data: f.Data}, func(saved bool, _ string, err error) {
		switch {
		case err != nil:
			// Without the photo library, as when the user keeps it from the app, the picture can still be saved as a file.
			v.app.SaveHere(f.Name, f.Data)
		case saved:
			done()
		}
	})
}

func (v *viewer) share(cx *core.Scope, f core.SharedFile) {
	if len(f.Data) == 0 {
		return
	}
	cx.Share(core.ShareOptions{Files: []core.SharedFile{f}}, func(_ bool, err error) {
		if err != nil {
			v.app.NotifyError(err.Error())
		}
	})
}

var TouchButton = core.NewKey[func(motion.IconButton) core.Node]("kaji.pictures.touchButton", nil)

func touchButton(cx *core.Scope, b motion.IconButton) core.Node {
	if draw := TouchButton.Use(cx); draw != nil {
		return draw(b)
	}
	return b
}
