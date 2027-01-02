package screens

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/hostview"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// nodeTile is one part of a computer: its number now, a chart of the last minute, and the figures behind it.
type nodeTile struct {
	ID    string
	Icon  func() *core.SVG
	Label func() string
	// Value is the number, "" before the first one. Note stands beside it.
	Value, Note func() string
	Level       func() hostview.Level
	// Caption stands over a chart that does not need its whole height, nil for none.
	Caption func() string
	// Draw paints the chart with the color of the main series and that of a second one.
	Draw  func(d *core.Drawing, size core.Size, main, second core.Color)
	Facts []nodeFact
}

// nodeFact is a figure under the chart, left out while it is unknown. Key is the color of its series in the chart.
type nodeFact struct {
	ID    string
	Key   nodeKey
	Label func() string
	Value func() string
	// Level is how much the figure stands out, nil for one that never does.
	Level func() hostview.Level
}

type nodeKey uint8

const (
	noKey nodeKey = iota
	mainKey
	secondKey
)

func levelColor(cx *core.Scope, l hostview.Level, fine func() core.Color) core.Color {
	switch l {
	case hostview.Critical:
		return theme.StatusDanger(cx.Dark())
	case hostview.High:
		return theme.StatusWarning(cx.Dark())
	}
	return fine()
}

func (t nodeTile) render(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	tone := func() core.Color { return levelColor(cx, t.Level(), colors.Accent) }
	const chart, caption = 34, 16
	height := core.Points(chart)
	var over core.Node
	if t.Caption != nil {
		height -= caption
		over = core.View{TestID: t.ID + "-caption", Style: core.Style{Height: core.Pt(caption)}, Children: []core.Node{nodeText(t.Caption, colors.Muted, 1, caption)}}
	}
	rows := []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
			theme.Icon(t.Icon, 14, tone),
			core.Text{ContentFunc: t.Label, MaxLines: 1, Style: core.Style{FontSize: 12, LineHeight: 16, FontWeight: ui.Medium, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Text)},
			// The colour alone would not tell a high reading.
			core.Show{When: func() bool { return t.Level() != hostview.Fine }, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.TriangleAlert, 12, tone) }},
		}},
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, JustifyContent: core.JustifySpaceBetween, Gap: 6}, Children: []core.Node{
			core.Text{TestID: t.ID + "-value", ContentFunc: func() string { return cmp.Or(t.Value(), "–") }, MaxLines: 1, Style: core.Style{FontSize: 20, LineHeight: 26, FontWeight: ui.Semibold, FontVariant: core.FontTabularNums, FlexShrink: core.NoShrink}, StyleFunc: theme.Colored(func() core.Color { return levelColor(cx, t.Level(), colors.Text) })},
			core.View{Style: core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{nodeText(t.Note, colors.Muted, 1, 16)}},
		}},
		core.View{Style: core.Style{Margin: core.Edges{Top: 2, Bottom: 4}}, Children: []core.Node{over, core.Canvas{ElementsHidden: true, Style: core.Style{Height: core.Pt(height)}, Draw: func(d *core.Drawing, size core.Size) {
			t.Draw(d, size, tone(), colors.Muted())
		}}}},
	}
	for _, f := range t.Facts {
		rows = append(rows, f.render(cx, tone))
	}
	return core.View{TestID: t.ID, Style: core.Style{Gap: 2, Padding: core.Symmetric(10, 12), CornerRadius: 10, MinWidth: core.Pt(0)}, StyleFunc: theme.Filled(func() core.Color { return ui.Alpha(colors.Text(), .04) }), Children: rows}
}

func (f nodeFact) render(cx *core.Scope, main func() core.Color) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{When: func() bool { return f.Value() != "" }, Then: func(cx *core.Scope) core.Node {
		level := func() hostview.Level {
			if f.Level == nil {
				return hostview.Fine
			}
			return f.Level()
		}
		tone := func() core.Color { return levelColor(cx, level(), colors.Text) }
		row := []core.Node{}
		if f.Key != noKey {
			key := main
			if f.Key == secondKey {
				key = colors.Muted
			}
			row = append(row, core.View{Style: core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3, FlexShrink: core.NoShrink}, StyleFunc: theme.Filled(key)})
		}
		row = append(row,
			core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{nodeText(f.Label, colors.Muted, 1, 17)}},
			core.Show{When: func() bool { return level() != hostview.Fine }, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.TriangleAlert, 12, tone) }},
			core.Text{TestID: f.ID + "-value", ContentFunc: f.Value, MaxLines: 1, Style: core.Style{FontSize: 12, LineHeight: 17, FontWeight: ui.Medium, FontVariant: core.FontTabularNums, FlexShrink: core.NoShrink}, StyleFunc: theme.Colored(tone)},
		)
		return core.View{TestID: f.ID, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5}, Children: row}
	}}
}

// nodeTiles are the parts of a computer side by side: four in a row, or two where the page is narrow. The network is left out for a daemon that does not count it.
func nodeTiles(cx *core.Scope, id string, item func() state.Node) core.Node {
	machine := func() protocol.MachineStatus {
		if m := item().Machine; m != nil {
			return *m
		}
		return protocol.MachineStatus{}
	}
	level := func(read func(state.Node) hostview.Reading) func() hostview.Level {
		return func() hostview.Level { return read(item()).Level() }
	}
	disk := func(n state.Node) hostview.Reading {
		if n.Machine != nil {
			if d, ok := n.Machine.LowestDiskFree(); ok {
				return hostview.DiskUse(d)
			}
		}
		return hostview.Reading{}
	}
	chart := func(read func(state.Node) hostview.Reading, part func(state.Node) []float64) func(*core.Drawing, core.Size, core.Color, core.Color) {
		return func(d *core.Drawing, size core.Size, main, second core.Color) {
			n := item()
			r := read(n)
			drawNodeArea(d, size, r.Values, r.Top, main)
			if part != nil {
				drawNodeArea(d, size, part(n), r.Top, second)
			}
		}
	}
	rate := func(v float64) string { return locales.NodeRate(cx, state.FormatBytes(uint64(max(v, 0)))) }
	traffic := func(of func(protocol.MachineStatus) *protocol.Traffic, pick func(protocol.Traffic) float64) func() string {
		return func() string {
			if t := of(machine()); t != nil {
				return rate(pick(*t))
			}
			return ""
		}
	}
	in, out := func(t protocol.Traffic) float64 { return t.In }, func(t protocol.Traffic) float64 { return t.Out }
	disks := func(m protocol.MachineStatus) *protocol.Traffic { return m.DiskTraffic }
	network := func(m protocol.MachineStatus) *protocol.Traffic { return m.NetworkTraffic }
	cpu, memory := hostview.Metrics[0], hostview.Metrics[1]
	text := func(f func(*core.Scope) string) func() string { return func() string { return f(cx) } }

	tiles := []nodeTile{
		{
			ID: id + "-cpu", Icon: lucide.Cpu, Label: text(locales.NodeCPU), Level: level(hostview.CPU),
			Value: func() string { return cpu.Last(item()) },
			Note:  func() string { return cpu.Long(cx, item()) },
			Draw:  chart(hostview.CPU, func(n state.Node) []float64 { return n.CPUSystem }),
			Facts: []nodeFact{
				{ID: id + "-system", Key: secondKey, Label: text(locales.NodeCPUSystem), Value: func() string {
					if v := machine().CPUSystemPercent; v != nil {
						return hostview.Percent(*v)
					}
					return ""
				}},
				{ID: id + "-load", Label: text(locales.NodeLoad), Level: level(hostview.Load), Value: func() string { return loadWords(machine()) }},
			},
		},
		{
			ID: id + "-memory", Icon: lucide.MemoryStick, Label: text(locales.NodeMemory), Level: level(hostview.Memory),
			Value: func() string { return memory.Last(item()) },
			Note:  func() string { return memory.Short(cx, item()) },
			Draw:  chart(hostview.Memory, nil),
			Facts: []nodeFact{
				{ID: id + "-available", Label: text(locales.NodeMemoryFree), Value: func() string {
					if v := machine().MemoryAvailable; v != nil {
						return state.FormatBytes(*v)
					}
					return ""
				}},
				{ID: id + "-swap", Label: text(locales.NodeSwap), Value: func() string {
					if v := machine().SwapUsed; v != nil {
						return state.FormatBytes(*v)
					}
					return ""
				}},
			},
		},
		{
			ID: id + "-disk", Icon: lucide.HardDrive, Label: text(locales.PhHostStorage), Level: level(disk),
			Value: func() string {
				if share := disk(item()).Share(); share >= 0 {
					return hostview.Percent(100 * share)
				}
				return ""
			},
			Note: func() string {
				if d, ok := machine().LowestDiskFree(); ok {
					return state.FormatBytes(d.Total)
				}
				return ""
			},
			Caption: func() string {
				if d, ok := machine().LowestDiskFree(); ok {
					return locales.PhHostFree(cx, state.FormatBytes(d.Free))
				}
				return ""
			},
			Draw: func(d *core.Drawing, size core.Size, main, second core.Color) {
				drawNodeBar(d, size, disk(item()).Share(), main, ui.Alpha(second, .25))
			},
			Facts: []nodeFact{
				{ID: id + "-read", Label: text(locales.NodeDiskRead), Value: traffic(disks, in)},
				{ID: id + "-written", Label: text(locales.NodeDiskWritten), Value: traffic(disks, out)},
			},
		},
	}
	net := nodeTile{
		ID: id + "-network", Icon: lucide.ArrowDownUp, Label: text(locales.NodeNetwork), Level: func() hostview.Level { return hostview.Fine },
		Value: traffic(network, func(t protocol.Traffic) float64 { return t.In + t.Out }),
		Note:  func() string { return "" },
		Draw: func(d *core.Drawing, size core.Size, main, second core.Color) {
			n := item()
			// Both lines share a scale, which a quiet minute does not blow up.
			top := 64 << 10 * 1.0
			for _, v := range [][]float64{n.NetworkIn, n.NetworkOut} {
				if len(v) > 0 {
					top = max(top, slices.Max(v)*1.1)
				}
			}
			drawNodeLine(d, size, n.NetworkOut, top, second)
			drawNodeArea(d, size, n.NetworkIn, top, main)
		},
		Facts: []nodeFact{
			{ID: id + "-received", Key: mainKey, Label: text(locales.NodeReceived), Value: traffic(network, in)},
			{ID: id + "-sent", Key: secondKey, Label: text(locales.NodeSent), Value: traffic(network, out)},
		},
	}
	pair := func(children ...core.Node) core.Node {
		return core.View{Style: core.Style{Display: core.DisplayGrid, GridTemplateColumns: "repeat(auto-fit, minmax(110px, 1fr))", Gap: 8, RowGap: 8, MinWidth: core.Pt(0)}, Children: children}
	}
	return core.View{TestID: id + "-tiles", Style: core.Style{Display: core.DisplayGrid, GridTemplateColumns: "repeat(auto-fit, minmax(290px, 1fr))", Gap: 8, RowGap: 8}, Children: []core.Node{
		pair(tiles[0].render(cx), tiles[1].render(cx)),
		pair(tiles[2].render(cx), core.Show{When: func() bool { return countsNetwork(machine()) }, Then: net.render}),
	}}
}

// countsNetwork reports whether the daemon that answered m is new enough to count the network. Its first answer has no rate yet, but other figures that came with the same version, so the tile has its place from the start.
func countsNetwork(m protocol.MachineStatus) bool {
	return m.NetworkTraffic != nil || m.SwapUsed != nil || m.Load5 != nil || m.CPUSystemPercent != nil
}

// loadWords are the load averages of one, five and fifteen minutes, as many as the daemon tells. A high one gives up its decimals, so all three fit a narrow tile.
func loadWords(m protocol.MachineStatus) string {
	var parts []string
	for _, v := range []*float64{m.Load1, m.Load5, m.Load15} {
		if v != nil {
			decimals := 2
			if *v >= 100 {
				decimals = 0
			} else if *v >= 10 {
				decimals = 1
			}
			parts = append(parts, strconv.FormatFloat(*v, 'f', decimals, 64))
		}
	}
	return strings.Join(parts, " / ")
}

// nodePoints are the readings in a chart as wide as NodeHistory of them, so a line that just began grows from the right.
func nodePoints(size core.Size, values []float64, top float64) []core.Point {
	const pad = 1.5
	w, h := float64(size.Width)-2*pad, float64(size.Height)-2*pad
	if w <= 0 || top <= 0 {
		return nil
	}
	out := make([]core.Point, len(values))
	for i, v := range values {
		out[i] = core.Point{
			X: core.Points(pad + w*float64(state.NodeHistory-len(values)+i)/float64(state.NodeHistory-1)),
			Y: core.Points(pad + h*(1-math.Min(math.Max(v/top, 0), 1))),
		}
	}
	return out
}

func tracePoints(d *core.Drawing, points []core.Point) {
	for i, p := range points {
		if i == 0 {
			d.MoveTo(float32(p.X), float32(p.Y))
		} else {
			d.LineTo(float32(p.X), float32(p.Y))
		}
	}
}

func drawNodeLine(d *core.Drawing, size core.Size, values []float64, top float64, color core.Color) {
	points := nodePoints(size, values, top)
	if len(points) < 2 {
		return
	}
	d.SetStrokeColor(color).SetLineWidth(1.5).BeginPath()
	tracePoints(d, points)
	d.Stroke()
}

// drawNodeArea is drawNodeLine over a light fill.
func drawNodeArea(d *core.Drawing, size core.Size, values []float64, top float64, color core.Color) {
	points := nodePoints(size, values, top)
	if len(points) < 2 {
		return
	}
	bottom := float32(size.Height)
	d.SetFillColor(ui.Alpha(color, .16)).BeginPath()
	tracePoints(d, points)
	d.LineTo(float32(points[len(points)-1].X), bottom).LineTo(float32(points[0].X), bottom).Fill()
	drawNodeLine(d, size, values, top, color)
}

// drawNodeBar shows a share, such as of a disk, as a bar at the foot of the chart's place.
func drawNodeBar(d *core.Drawing, size core.Size, share float64, color, track core.Color) {
	const height = 6
	w, y := float32(size.Width), float32(size.Height)-height-2
	d.SetFillColor(track).BeginPath().RoundRect(0, y, w, height, height/2).Fill()
	if share > 0 {
		d.SetFillColor(color).BeginPath().RoundRect(0, y, max(w*float32(min(share, 1)), height), height, height/2).Fill()
	}
}
