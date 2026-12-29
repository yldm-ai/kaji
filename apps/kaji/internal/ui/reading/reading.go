// Package reading gives the views of Markdown what every one of them needs: colored code with a button to copy it, formulas, diagrams in the colors of the app, and tables that can be copied.
package reading

import (
	"bytes"
	"image"
	"image/png"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/firede/limu"
	limudiagram "github.com/firede/limu/diagram"
	"github.com/nsgo-dev/nsgo-rich/diagram"
	"github.com/nsgo-dev/nsgo-rich/formula"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/base/textview/highlight"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/daemon/frontmatter"
)

const (
	codeGroup    = "reading-code"
	tableGroup   = "reading-table"
	diagramGroup = "reading-diagram"
	buttonSize   = core.Points(24)
	// touchSize is the size of a button for fingers in a line of its own.
	touchSize = core.Points(36)
	// tableWidth is the widest a table grows alone in the viewer.
	tableWidth = core.Points(1600)
	// copiedFor is how long a copy button shows its check.
	copiedFor = 1600 * time.Millisecond
)

var (
	overlayShown   = &core.Style{Opacity: core.Alpha(1)}
	overlayTouch   = core.Style{Position: core.Absolute, Top: core.Pt(4), Right: core.Pt(4), Padding: core.All(core.Zero), Direction: core.Row, Gap: 4, ZIndex: 1}
	overlayCode    = core.Style{Position: core.Absolute, Top: core.Pt(4), Right: core.Pt(4), Padding: core.All(core.Zero), Direction: core.Row, Gap: 4, ZIndex: 1, Opacity: core.Alpha(0), GroupStyle: &core.GroupStyle{Name: codeGroup, Hover: overlayShown, FocusWithin: overlayShown}}
	overlayTable   = core.Style{Position: core.Absolute, Top: core.Pt(4), Right: core.Pt(4), Padding: core.All(core.Zero), Direction: core.Row, Gap: 4, ZIndex: 1, Opacity: core.Alpha(0), GroupStyle: &core.GroupStyle{Name: tableGroup, Hover: overlayShown, FocusWithin: overlayShown}}
	overlayDiagram = core.Style{Position: core.Absolute, Top: core.Pt(4), Right: core.Pt(4), Padding: core.All(core.Zero), Direction: core.Row, Gap: 4, ZIndex: 1, Opacity: core.Alpha(0), GroupStyle: &core.GroupStyle{Name: diagramGroup, Hover: overlayShown, FocusWithin: overlayShown}}

	formulaPlugin = sync.OnceValue(formula.Plugin)
)

// mermaidValidCache caches limu.Parse validity for Mermaid blocks so repeated renders, streaming updates, and tab switches skip redundant parsing.
var mermaidValidCache = struct {
	sync.Mutex
	m map[string]bool
}{m: map[string]bool{}}

const maxMermaidValidCache = 256

func mermaidValid(source string) bool {
	mermaidValidCache.Lock()
	ok, hit := mermaidValidCache.m[source]
	mermaidValidCache.Unlock()
	if hit {
		return ok
	}
	_, err := limu.Parse(source, limudiagram.Options{})
	valid := err == nil
	mermaidValidCache.Lock()
	if len(mermaidValidCache.m) >= maxMermaidValidCache {
		clear(mermaidValidCache.m)
	}
	mermaidValidCache.m[source] = valid
	mermaidValidCache.Unlock()
	return valid
}

// overlayStyle positions an action bar over a block and reveals it on hover or focus on pointer devices.
func overlayStyle(touch bool, group string) core.Style {
	if touch {
		return overlayTouch
	}
	switch group {
	case codeGroup:
		return overlayCode
	case tableGroup:
		return overlayTable
	case diagramGroup:
		return overlayDiagram
	}
	s := overlayTouch
	s.Opacity = core.Alpha(0)
	s.GroupStyle = &core.GroupStyle{Name: group, Hover: overlayShown, FocusWithin: overlayShown}
	return s
}

// ReplyText keeps incremental parsing while a reply grows. When it ends, parse the complete Markdown even if the final event changed only the streaming flag. A last line of digits held as a possible list marker then becomes visible.
func ReplyText(cx *core.Scope, app *state.AppState, streaming func() bool, v ui.TextView) core.Node {
	view := Text(cx, app, v)
	if streaming == nil {
		return view
	}
	writing := core.NewMemo(cx, streaming)
	return core.Dynamic(func(*core.Scope) core.Node {
		reply := view
		reply.Options.Streaming = writing.Get()
		return reply
	})
}

// Text is v with what every view of Markdown has. What v sets itself stays.
func Text(cx *core.Scope, app *state.AppState, v ui.TextView) ui.TextView {
	colors := ui.ColorsOf(cx)
	// Only a view that takes the presses knows which computer an address like localhost:5173 is of. In a file, code is an example as often as an address.
	if v.OnLinkPress != nil && !v.Options.Frontmatter {
		if text := v.MarkdownFunc; text != nil {
			v.MarkdownFunc = func() string { return chatview.LinkCode(text()) }
		}
		v.Markdown = chatview.LinkCode(v.Markdown)
	}
	if v.Highlighter == nil {
		v.Highlighter = highlight.New(cx)
	}
	v.Plugins = append(plugins(cx, app, v.Selectable), v.Plugins...)
	// A view with buttons of its own on code places them itself.
	placed := v.CodeBlockActions != nil
	if !placed {
		v.CodeBlockActions = []textview.CodeAction{{ID: textview.CopyAction, Label: locales.ActionCopy(cx)}}
		v.RenderCodeBlockAction = func(_ *core.Scope, a textview.CodeBlockAction) core.Node {
			return theme.IconOf(copyIcon(a.Done), 14, colors.Muted)
		}
	}
	// Where no pointer can rest, a table has one button, over it rather than on its first row; the viewer has the others.
	touch := ui.Touch(cx)
	if v.RenderTableActions == nil {
		v.RenderTableActions = func(cx *core.Scope, table textview.Table) core.Node {
			open := button(cx, "table-expand", lucide.Maximize2, locales.PictureExpand, func() { openTable(cx, app, v, table) })
			if touch {
				return open
			}
			return core.Group{open, copyButton(cx, "table-copy", func() { CopyTable(cx, table) })}
		}
	}
	own := v.StyleOf
	v.StyleOf = func(p textview.Part) core.Style {
		var s core.Style
		switch p {
		case textview.PartCode, textview.PartCodeBlockCode:
			s = core.Style{FontFamily: app.CodeFamily()}
		case textview.PartCodeBlock:
			s = core.Style{Group: codeGroup}
		case textview.PartCodeBlockHeader:
			if !placed {
				s = overlayStyle(touch, codeGroup)
			}
		case textview.PartCodeBlockAction:
			if placed {
				break
			}
			s = core.Style{Width: core.Pt(buttonSize), Height: core.Pt(buttonSize), Padding: core.All(core.Zero), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}
		case textview.PartTable:
			s = core.Style{Group: tableGroup}
		case textview.PartTableActions:
			s = core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Padding: core.All(core.Zero)}
			if !touch {
				s = overlayStyle(touch, tableGroup)
			}
		}
		if own != nil {
			s = s.Merge(own(p))
		}
		return s
	}
	return v
}

// Plugins draw formulas and, in the colors of the app, Mermaid diagrams, which open large. One that cannot be drawn shows its source.
func Plugins(cx *core.Scope, app *state.AppState) []textview.Plugin {
	return plugins(cx, app, false)
}

func plugins(cx *core.Scope, app *state.AppState, selectable bool) []textview.Plugin {
	colors := ui.ColorsOf(cx)
	touch := ui.Touch(cx)
	return []textview.Plugin{formulaPlugin(), {
		CodeLanguage:      "mermaid",
		SelectableDrawing: selectable,
		RenderCode: func(cx *core.Scope, code textview.CodeBlock) core.Node {
			if !mermaidValid(code.Code) {
				return source(cx, app, code.Code, selectable)
			}
			draw := func(cx *core.Scope) core.Node {
				d := Diagram(ui.ColorsOf(cx), code.Code)
				d.Selectable = true
				return d
			}
			open := func() {
				app.OpenPictures([]state.Picture{{Name: locales.PictureDiagram(cx), Draw: draw, Copy: func(cx *core.Scope) { cx.SetClipboard(code.Code) }, Export: exporter(code.Code)}}, 0)
			}
			inline := Diagram(colors, code.Code)
			if selectable {
				inline.Selectable = true
				return core.View{
					Style: core.Style{Position: core.Relative, Group: diagramGroup},
					Children: []core.Node{
						inline,
						core.View{
							Style:    overlayStyle(touch, diagramGroup),
							Children: []core.Node{button(cx, "diagram-expand", lucide.Maximize2, locales.PictureExpand, open)},
						},
					},
				}
			}
			// The canvas of a diagram takes every press for the links in it, which work in the viewer.
			inline.Style.PointerEvents = core.PointerEventsNone
			return base.Button{
				TestID:    "diagram-expand",
				LabelFunc: func() string { return locales.PictureExpand(cx) },
				Style:     core.Style{CornerRadius: ui.RadiusControl},
				OnPress:   func(core.PressEvent) { open() },
				Children:  []core.Node{inline},
			}
		},
	}}
}

// source is the text of a diagram as code: from the left edge of the room for the diagram, and beyond it sideways.
func source(cx *core.Scope, app *state.AppState, text string, selectable bool) core.Node {
	width := textview.BlockWidth(cx)
	t := core.Text{TestID: "diagram-source", Content: text, Style: ui.TypeCode.Merge(core.Style{TextAlign: core.TextAlignStart}), StyleFunc: func() core.Style {
		s := core.Style{FontFamily: app.CodeFamily()}
		if width != nil {
			s.MinWidth = core.Pt(width())
		}
		return s
	}}
	if selectable {
		t.Selectable = core.SelectableOn
	}
	return t
}

// Diagram is a Mermaid diagram in the colors of the app. One that cannot be laid out shows its source.
func Diagram(colors ui.Colors, source string) diagram.View {
	var (
		lastPalette ui.Palette
		lastTheme   *diagram.Theme
	)
	return diagram.View{Source: source, FontSize: 14, ErrorStyle: core.Style{FontFamily: core.FontMonospace}, ThemeFunc: func() *diagram.Theme {
		c := colors.Now()
		if lastTheme != nil && c == lastPalette {
			return lastTheme
		}
		lastPalette = c
		lastTheme = &diagram.Theme{
			Background: c.Inset, Text: c.Text, Muted: c.Muted, Line: c.Muted,
			Surface: c.Surface, SurfaceAlt: c.Raised, Border: c.Border,
			Accent: c.Accent, Critical: c.Danger,
			Series: [8]core.Color{c.Accent, c.Up, c.Warn, c.Danger, c.Info, c.Muted, c.AccentFill, c.Down},
			Radius: float32(ui.RadiusControl), StrokeWidth: 1,
		}
		return lastTheme
	}}
}

// exporter makes files of the diagram of source, in the colors the app has at that time.
func exporter(source string) func(cx *core.Scope, svg bool, done func([]byte, error)) {
	return func(cx *core.Scope, svg bool, done func([]byte, error)) {
		d := Diagram(ui.ColorsOf(cx), source)
		if svg {
			text, err := d.SVG(cx)
			done([]byte(text), err)
			return
		}
		drawing, size, err := d.Drawing(cx)
		if err != nil {
			done(nil, err)
			return
		}
		// Twice its size for sharp text, or as large as RenderDrawing makes a picture, which rounds both sides up: (w*scale+1)*(h*scale+1) is that many pixels.
		w, h := float64(size.Width), float64(size.Height)
		scale := min(2, (math.Sqrt((w+h)*(w+h)+4*w*h*(16<<20-1))-w-h)/(2*w*h))
		cx.RenderDrawing(drawing, size, scale, func(img image.Image, err error) {
			if err != nil {
				done(nil, err)
				return
			}
			go func() {
				var out bytes.Buffer
				err := png.Encode(&out, img)
				cx.Post(func() { done(out.Bytes(), err) })
			}()
		})
	}
}

// openTable shows table alone in the viewer, as wide as its cells want to be, in the look of the view v it is in.
func openTable(cx *core.Scope, app *state.AppState, v ui.TextView, table textview.Table) {
	doc := textview.Document{Blocks: []textview.Block{table}}
	app.OpenPictures([]state.Picture{{
		Name: locales.PictureTable(cx),
		Draw: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{MaxWidth: core.Pt(tableWidth)}, Children: []core.Node{ui.TextView{
				Document: doc, Plugins: []textview.Plugin{formulaPlugin()}, OnLinkPress: v.OnLinkPress,
				StyleOf: func(p textview.Part) core.Style {
					if p == textview.PartCode {
						return core.Style{FontFamily: app.CodeFamily()}
					}
					return core.Style{}
				},
			}}}
		},
		Copy: func(cx *core.Scope) { CopyTable(cx, table) },
	}}, 0)
}

// button is one of the small buttons that lie over a block.
func button(cx *core.Scope, id string, icon func() *core.SVG, label func(*core.Scope) string, press func()) core.Node {
	colors := ui.ColorsOf(cx)
	b := motion.IconButton{
		TestID: id, Icon: icon, Size: buttonSize, IconSize: 14, Tint: colors.Muted, LabelFunc: func() string { return label(cx) }, OnPress: press,
	}
	if ui.Touch(cx) {
		b.Size, b.IconSize = touchSize, 16
	} else {
		c := colors.Now()
		b.Style = core.Style{BorderWidth: 1, CornerRadius: ui.RadiusSmall, Background: c.Raised, BorderColor: c.Border}
	}
	return b
}

// copyButton is a button that shows a check for a moment after copy ran.
func copyButton(cx *core.Scope, id string, copy func()) core.Node {
	done := core.NewSignal(cx, false)
	var stop func() bool
	return button(cx, id, copyIcon(done.Get), locales.ActionCopy, func() {
		copy()
		if stop != nil {
			stop()
		}
		done.Set(true)
		stop = cx.AfterFunc(copiedFor, func() { done.Set(false) })
	})
}

func copyIcon(done func() bool) func() *core.SVG {
	return func() *core.SVG {
		if done() {
			return lucide.Check()
		}
		return lucide.Copy()
	}
}

// CopyTable puts table on the clipboard as HTML, which a spreadsheet and a document take as a table, and as text with tabs, or as the text alone where the platform takes only that.
func CopyTable(cx *core.Scope, table textview.Table) {
	doc := textview.Document{Blocks: []textview.Block{table}}
	text := doc.PlainText()
	cx.WriteClipboardItems([]core.ClipboardItem{{Representations: []core.ClipboardRepresentation{
		{Type: "text/html", Data: []byte(doc.HTML())}, {Type: "text/plain", Data: []byte(text)},
	}}}, func(err error) {
		if err != nil {
			cx.SetClipboard(text)
		}
	})
}

// Document is v as the view of a Markdown file: Text, with the front matter the file opens with as a short table.
func Document(cx *core.Scope, app *state.AppState, v ui.TextView) ui.TextView {
	v.Options.Frontmatter = true
	custom := v.RenderCustom
	v.RenderCustom = func(cx *core.Scope, node textview.Custom) core.Node {
		if node.Name == "frontmatter" {
			return properties(cx, app, node.Text)
		}
		if custom != nil {
			return custom(cx, node)
		}
		return nil
	}
	return Text(cx, app, v)
}

// properties shows front matter: a name and its value on each line, or the YAML as it is written when it cannot be read.
func properties(cx *core.Scope, app *state.AppState, yaml string) core.Node {
	colors := ui.ColorsOf(cx)
	fields, ok := frontmatter.Ordered([]byte(yaml))
	text := func(s string, style core.Style, color func() core.Color) core.Node {
		return core.Text{Content: s, Selectable: core.SelectableOn, Style: core.Style{FontSize: 12.5, LineHeight: 19}.Merge(style), StyleFunc: theme.Colored(color)}
	}
	var rows []core.Node
	if !ok {
		rows = []core.Node{text(strings.TrimSpace(yaml), core.Style{FontFamily: app.CodeFamily()}, colors.Text)}
	}
	for _, f := range fields {
		rows = append(rows, core.View{Style: core.Style{Direction: core.Row, Gap: 12}, Children: []core.Node{
			text(f.Name, core.Style{Width: core.Pct(28), MaxWidth: core.Pt(160), FlexShrink: core.NoShrink}, colors.Muted),
			text(f.Value, core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, colors.Text),
		}})
	}
	return core.View{
		TestID:    "document-properties",
		Style:     core.Style{Gap: 5, Padding: core.Symmetric(10, 12), BorderWidth: 1, CornerRadius: ui.RadiusControl},
		StyleFunc: func() core.Style { return core.Style{Background: colors.Inset(), BorderColor: colors.Line()} },
		Children:  rows,
	}
}
