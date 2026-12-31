package canvas

import (
	"cmp"
	"context"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/focus"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type point struct{ X, Y float32 }
type edge struct{ From, To string }
type graph struct {
	Nodes  map[string]point
	Links  []edge
	Offset point
	Zoom   float32
}

// Panning and zooming change the view, not the placement of a card or a link.
func sameLayout(a, b graph) bool {
	return maps.Equal(a.Nodes, b.Nodes) && slices.Equal(a.Links, b.Links)
}

func (g graph) readable() graph {
	if g.Zoom < .7 || g.Zoom > 1.6 {
		g.Zoom = 1
	}
	return g
}
func (g graph) place(id string, p point) graph {
	g.Nodes = maps.Clone(g.Nodes)
	if g.Nodes == nil {
		g.Nodes = map[string]point{}
	}
	g.Nodes[id] = p
	return g
}
func (g graph) remove(id string) graph {
	g.Nodes = maps.Clone(g.Nodes)
	delete(g.Nodes, id)
	g.Links = slices.DeleteFunc(slices.Clone(g.Links), func(l edge) bool { return l.From == id || l.To == id })
	return g
}
func (g graph) connect(e edge) graph {
	_, from := g.Nodes[e.From]
	_, to := g.Nodes[e.To]
	if !from || !to || e.From == e.To || slices.Contains(g.Links, e) {
		return g
	}
	g.Links = append(slices.Clone(g.Links), e)
	return g
}
func (g graph) visibleLinks(sessions map[string]protocol.SessionSnapshot) []edge {
	var out []edge
	for _, l := range g.Links {
		if sessions[l.From].ID != "" && sessions[l.To].ID != "" {
			out = append(out, l)
		}
	}
	return out
}

func (g graph) location(id string) point {
	p := g.Nodes[id]
	return point{g.Offset.X + p.X*g.Zoom, g.Offset.Y + p.Y*g.Zoom}
}

func Page(cx *core.Scope, a *state.AppState) core.Node {
	host := core.NewMemo(cx, func() string { return a.ServerInfo.Get().ServerID })
	return core.Dynamic(func(cx *core.Scope) core.Node {
		id := host.Get()
		if id == "" {
			return focus.Empty(cx, func() string { return locales.FocusNoSessions(cx) })
		}
		return board(cx, a, id)
	})
}

func latestReply(ctx context.Context, cl *client.Client, id string) (string, error) {
	req := protocol.FetchTimelineRequest{SessionID: id, Direction: protocol.TimelineDirectionTail, Limit: protocol.DefaultTimelinePageSize, WholeTurns: true}
	for {
		page, err := cl.FetchTimeline(ctx, req)
		if err != nil {
			return "", err
		}
		if answer := state.SideChatAnswer(page.Rows); answer != "" {
			return answer, nil
		}
		if !page.HasOlder || page.StartCursor == nil || req.Cursor != nil && *page.StartCursor == *req.Cursor {
			return "", nil
		}
		req.Direction, req.Cursor = protocol.TimelineDirectionBefore, page.StartCursor
	}
}

func board(cx *core.Scope, a *state.AppState, host string) core.Node {
	c := ui.ColorsOf(cx)
	persisted := core.NewPersisted(cx, "kaji.graph."+host, graph{Zoom: 1}, core.PersistOptions{})
	initial := persisted.GetUntracked().readable()
	g := core.NewSignalFunc(cx, initial, nil)
	history := core.NewHistoryFunc(cx, initial, sameLayout, core.HistoryOptions{Limit: 32})
	q := core.NewSignal(cx, "")
	source := core.NewSignal(cx, "")
	// An edit from another window replaces the whole layout. Undoing a local snapshot would overwrite that edit.
	cx.Effect(func() {
		next := persisted.Get().readable()
		if !sameLayout(next, history.GetUntracked()) {
			history.Set(next)
			history.Clear()
			source.Set("")
		}
		g.Set(next)
	})
	save := func(next graph) {
		cx.Batch(func() {
			if err := persisted.Set(next); err != nil {
				g.Set(persisted.GetUntracked().readable())
				a.NotifyError(err.Error())
				return
			}
			history.Set(next)
			g.Set(next)
		})
	}
	step := func(move, reverse func() bool) func() {
		return func() {
			cx.Batch(func() {
				if !move() {
					return
				}
				next := history.GetUntracked()
				view := g.GetUntracked()
				next.Offset, next.Zoom = view.Offset, view.Zoom
				if err := persisted.Set(next); err != nil {
					reverse()
					a.NotifyError(err.Error())
					return
				}
				source.Set("")
				g.Set(next)
			})
		}
	}
	undo, redo := step(history.Undo, history.Redo), step(history.Redo, history.Undo)
	cx.OnKeyWith("mod+z", core.KeyOptions{When: core.KeyNotEditing}, undo)
	cx.OnKeyWith("mod+shift+z", core.KeyOptions{When: core.KeyNotEditing}, redo)
	sessions := core.NewMemoFunc(cx, func() map[string]protocol.SessionSnapshot {
		out := map[string]protocol.SessionSnapshot{}
		for _, s := range a.Sessions.Get() {
			if !s.Archived {
				out[s.ID] = s
			}
		}
		return out
	}, nil)
	cx.Effect(func() {
		if id := source.Get(); id != "" && sessions.Get()[id].ID == "" {
			source.Set("")
		}
	})
	links := core.NewMemoFunc(cx, func() []edge {
		return g.Get().visibleLinks(sessions.Get())
	}, slices.Equal[[]edge])
	ids := func(placed bool) []string {
		var out []string
		for _, s := range a.Sessions.Get() {
			if s.Archived {
				continue
			}
			_, ok := g.Get().Nodes[s.ID]
			if placed && ok || !placed && focus.Matches(s.Title+" "+s.Model, q.Get()) {
				out = append(out, s.ID)
			}
		}
		slices.Sort(out)
		return out
	}
	open := func(id string, words string, files []string) {
		if a.ServerInfo.GetUntracked().ServerID != host || !a.OpenSession(id) {
			return
		}
		a.Scope.Post(func() {
			if a.ServerInfo.GetUntracked().ServerID != host || a.SelectedSessionID.GetUntracked() != id {
				return
			}
			if words != "" {
				key := a.Chat.SessionDraftKey(id)
				if !strings.Contains(a.Chat.Draft(key).Text, words) {
					a.Chat.RestoreDraft(key, words, nil)
				}
				a.Shell.FocusComposer.Set(true)
			}
			if len(files) > 0 {
				a.AttachFiles(state.CardFilesAt(files))
			}
		})
	}
	choose := func(id string) {
		m := g.GetUntracked()
		if _, ok := m.Nodes[id]; !ok {
			for i := 0; ; i++ {
				p := point{(32-m.Offset.X)/m.Zoom + float32(i%2)*320, (28-m.Offset.Y)/m.Zoom + float32(i/2)*188}
				occupied := false
				for _, other := range m.Nodes {
					if math.Abs(float64(other.X-p.X)) < 256 && math.Abs(float64(other.Y-p.Y)) < 150 {
						occupied = true
						break
					}
				}
				if !occupied {
					m = m.place(id, p)
					break
				}
			}
		} else if source.GetUntracked() == "" {
			p := m.Nodes[id]
			m.Offset = point{44 - p.X*m.Zoom, 48 - p.Y*m.Zoom}
		}
		if from := source.GetUntracked(); from != "" {
			m = m.connect(edge{from, id})
			source.Set("")
		}
		save(m)
	}
	passing := core.NewSignal(cx, false)
	pass := func(link *core.Scope, l edge) {
		cl := a.Client()
		if cl == nil {
			a.NotifyError(locales.DaemonNotConnected(cx))
			return
		}
		if passing.GetUntracked() {
			return
		}
		passing.Set(true)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		link.Cleanup(cancel)
		go func() {
			defer cancel()
			answer, err := latestReply(ctx, cl, l.From)
			a.Scope.Post(func() {
				if cx.Disposed() {
					return
				}
				passing.Set(false)
				if link.Disposed() || a.ServerInfo.GetUntracked().ServerID != host || !slices.Contains(g.GetUntracked().Links, l) {
					return
				}
				active := core.Untracked(cx, sessions.Get)
				if active[l.From].ID == "" || active[l.To].ID == "" {
					return
				}
				if err != nil {
					a.NotifyError(err.Error())
					return
				}
				if answer == "" {
					a.NotifyError(locales.FocusNoReply(cx))
					return
				}
				open(l.To, active[l.From].Title+"\n"+answer, nil)
			})
		}()
	}
	rail := core.View{Style: ui.FillRest, Children: []core.Node{
		focus.Bar(focus.Search(cx, q), motion.IconButton{TestID: "canvas-new", Icon: lucide.Plus, Size: 28, LabelFunc: func() string { return locales.FocusNewSession(cx) }, OnPress: func() { a.NewWorkspaceOpen.Set(true) }}),
		core.Scroll{Style: ui.FillRest, Children: []core.Node{core.Each(func() []string { return ids(false) }, func(id string) string { return id }, func(cx *core.Scope, item func() string, _ func() int) core.Node {
			id := item()
			return focus.Entry(cx, "canvas-add-"+id, lucide.MessageSquare, func() string { return sessions.Get()[id].Title }, func() string { return sessions.Get()[id].Model }, func() bool { _, ok := g.Get().Nodes[id]; return ok }, func() { choose(id) })
		})}},
		core.Scroll{Style: core.Style{MaxHeight: core.Pct(40)}, Children: []core.Node{
			core.Each(links.Get, func(e edge) string { return e.From + "/" + e.To }, func(cx *core.Scope, item func() edge, _ func() int) core.Node {
				l := item()
				return core.View{Style: core.Style{Padding: core.All(10), Gap: 6}, Children: []core.Node{
					core.Text{ContentFunc: func() string { return sessions.Get()[l.From].Title + " → " + sessions.Get()[l.To].Title }, MaxLines: 2, Style: core.Style{FontSize: 13}, StyleFunc: theme.Colored(c.Text)},
					core.View{Style: core.Style{Direction: core.Row, Gap: 6}, Children: []core.Node{
						motion.Action{TestID: "canvas-pass-" + l.From + "-" + l.To, Size: ui.SizeSmall, Icon: lucide.ArrowRight, TextFunc: func() string { return locales.FocusPass(cx) }, Disabled: func() bool {
							return passing.Get() || sessions.Get()[l.From].Status == protocol.SessionStatusRunning || strings.TrimSpace(sessions.Get()[l.From].LastAssistantText) == "" || sessions.Get()[l.To].ID == ""
						}, OnPress: func() { pass(cx, l) }},
						motion.IconButton{TestID: "canvas-unlink-" + l.From + "-" + l.To, Icon: lucide.Unlink, Size: 22, LabelFunc: func() string { return locales.FocusUnlink(cx) }, OnPress: func() {
							m := g.GetUntracked()
							m.Links = slices.DeleteFunc(slices.Clone(m.Links), func(e edge) bool { return e == l })
							save(m)
						}},
					}},
				}}
			}),
		}},
	}}
	var pan point
	zoom := func(delta float32) { m := g.GetUntracked(); m.Zoom = min(1.6, max(.7, m.Zoom+delta)); save(m) }
	viewport := core.View{TestID: "canvas-viewport", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Overflow: core.Hidden}, Children: []core.Node{
		core.View{TestID: "canvas-pan", Style: core.Style{Position: core.Absolute, Width: core.Pct(100), Height: core.Pct(100)}, OnPan: func(e core.PanEvent) {
			m := g.GetUntracked()
			if e.Phase == core.GestureBegan {
				pan = m.Offset
			}
			m.Offset = point{pan.X + float32(e.Translation.X), pan.Y + float32(e.Translation.Y)}
			if e.Phase == core.GestureEnded {
				save(m)
			} else {
				g.Set(m)
			}
		}, Children: []core.Node{core.Canvas{Style: ui.FillRest, Draw: func(d *core.Drawing, size core.Size) {
			m := g.Get()
			step := 24 * m.Zoom
			d.SetFillColor(c.Line()).BeginPath()
			for x := float32(math.Mod(float64(m.Offset.X), float64(step))); x < float32(size.Width); x += step {
				for y := float32(math.Mod(float64(m.Offset.Y), float64(step))); y < float32(size.Height); y += step {
					d.MoveTo(x+1, y).Arc(x, y, 1, 0, 2*math.Pi, false)
				}
			}
			d.Fill()
			for _, link := range links.Get() {
				p, t := m.location(link.From), m.location(link.To)
				w, h := 256*m.Zoom, 75*m.Zoom
				p.X += w
				p.Y += h
				t.Y += h
				mid := (p.X + t.X) / 2
				d.SetStrokeColor(c.Accent()).SetLineWidth(2).BeginPath().MoveTo(p.X, p.Y).LineTo(mid, p.Y).LineTo(mid, t.Y).LineTo(t.X, t.Y).MoveTo(t.X-7, t.Y-5).LineTo(t.X, t.Y).LineTo(t.X-7, t.Y+5).Stroke()
			}
		}}}},
		core.Show{When: func() bool { return len(ids(true)) == 0 }, Then: func(cx *core.Scope) core.Node {
			return focus.Empty(cx, func() string { return locales.FocusPlace(cx) })
		}},
		core.Each(func() []string { return ids(true) }, func(id string) string { return id }, func(cx *core.Scope, item func() string, _ func() int) core.Node {
			id := item()
			s := func() protocol.SessionSnapshot { return sessions.Get()[id] }
			var start point
			return core.View{TestID: "canvas-node-" + id, Style: core.Style{Position: core.Absolute, BorderWidth: 1, CornerRadius: 12, Padding: core.All(10), Gap: 6, Overflow: core.Hidden}, StyleFunc: func() core.Style {
				m := g.Get()
				p := m.location(id)
				rim := c.Border()
				if source.Get() == id {
					rim = c.Accent()
				}
				return core.Style{Left: core.Pt(core.Points(p.X)), Top: core.Pt(core.Points(p.Y)), Width: core.Pt(core.Points(256 * m.Zoom)), Height: core.Pt(core.Points(150 * m.Zoom)), Background: c.Surface(), BorderColor: rim}
			}, OnPan: func(e core.PanEvent) {
				m := g.GetUntracked()
				if e.Phase == core.GestureCancelled {
					g.Set(persisted.GetUntracked().readable())
					return
				}
				if e.Phase == core.GestureBegan {
					start = m.Nodes[id]
				}
				next := m.place(id, point{start.X + float32(e.Translation.X)/m.Zoom, start.Y + float32(e.Translation.Y)/m.Zoom})
				if e.Phase == core.GestureEnded {
					save(next)
				} else {
					g.Set(next)
				}
			}, OnFileDrop: func(uris []string) { open(id, "", uris) }, Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
					theme.Icon(lucide.GripVertical, 15, c.Muted),
					core.Text{ContentFunc: func() string { return s().Title }, MaxLines: 1, Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: 14, FontWeight: ui.Semibold}, StyleFunc: theme.Colored(c.Text)},
					motion.IconButton{TestID: "canvas-remove-" + id, Size: 22, Icon: lucide.X, LabelFunc: func() string { return locales.FocusRemove(cx) }, OnPress: func() { source.Set(""); save(g.GetUntracked().remove(id)) }},
				}},
				core.Text{ContentFunc: func() string { return cmp.Or(s().LastAssistantText, s().LastUserText, locales.FocusNoReply(cx)) }, MaxLines: 3, Style: core.Style{FontSize: 12, LineHeight: 16, FlexGrow: 1, MinHeight: core.Pt(0)}, StyleFunc: theme.Colored(c.Muted)},
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
					core.Text{ContentFunc: func() string { return cmp.Or(s().Model, s().Provider) }, MaxLines: 1, Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: 12}, StyleFunc: theme.Colored(c.Accent)},
					motion.IconButton{TestID: "canvas-link-" + id, Size: 26, Icon: lucide.Link, LabelFunc: func() string { return locales.FocusLink(cx) }, OnPress: func() {
						if source.GetUntracked() != "" {
							choose(id)
						} else {
							source.Set(id)
						}
					}},
					motion.IconButton{TestID: "canvas-open-" + id, Size: 26, Icon: lucide.ArrowUpRight, LabelFunc: func() string { return locales.FocusOpen(cx) }, OnPress: func() {
						if source.GetUntracked() != "" {
							choose(id)
						} else {
							open(id, "", nil)
						}
					}},
				}},
			}}
		}),
	}}
	return focus.Split(cx, rail, core.View{Style: ui.FillRest, Children: []core.Node{
		focus.Bar(
			motion.IconButton{TestID: "canvas-undo", Icon: lucide.Undo2, LabelFunc: func() string { return locales.MarkupUndo(cx) }, Shortcut: "mod+z", Size: 26, Disabled: func() bool { return !history.CanUndo() }, OnPress: undo},
			motion.IconButton{TestID: "canvas-redo", Icon: lucide.Redo2, LabelFunc: func() string { return locales.MarkupRedo(cx) }, Shortcut: "mod+shift+z", Size: 26, Disabled: func() bool { return !history.CanRedo() }, OnPress: redo},
			core.Show{When: func() bool { return source.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				return motion.Action{Icon: lucide.X, TextFunc: func() string { return locales.FocusTarget(cx) }, OnPress: func() { source.Set("") }}
			}}, core.View{Style: ui.FillRest},
			motion.IconButton{TestID: "zoom-out", Icon: lucide.Minus, LabelFunc: func() string { return locales.FocusZoomOut(cx) }, Size: 26, OnPress: func() { zoom(-.1) }},
			theme.Textf(func() string { return strconv.Itoa(int(math.Round(float64(g.Get().Zoom)*100))) + "%" }, 13, ui.Medium, c.Muted),
			motion.IconButton{TestID: "zoom-in", Icon: lucide.Plus, LabelFunc: func() string { return locales.FocusZoomIn(cx) }, Size: 26, OnPress: func() { zoom(.1) }},
			motion.IconButton{TestID: "canvas-reset", Icon: lucide.Maximize, Size: 26, LabelFunc: func() string { return locales.FocusReset(cx) }, OnPress: func() { m := g.GetUntracked(); m.Offset = point{}; m.Zoom = 1; save(m) }}),
		viewport,
	}})
}
