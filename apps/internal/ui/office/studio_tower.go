package office

import (
	"math"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var towerRadialTicks = func() [80][2]float32 {
	var ticks [80][2]float32
	for i := range ticks {
		a := float64(i) * math.Pi / 40
		ticks[i] = [2]float32{float32(math.Cos(a)), float32(math.Sin(a)) * .29}
	}
	return ticks
}()

var towerFloorLabels = [protocol.StudioFloors]string{"01F", "02F", "03F", "04F", "05F"}

const (
	wallIce   = 0xe5f6ff
	wallCyan  = 0x4ce5ff
	wallMint  = 0x46f4c1
	wallBlue  = 0x469eff
	wallGold  = 0xffcc75
	wallMuted = 0x93b4d4
)

func wallLine(d *core.Drawing, c core.Color, width float32, xy ...float32) {
	d.SetStrokeColor(c).SetLineWidth(width).BeginPath().MoveTo(xy[0], xy[1])
	for i := 2; i < len(xy); i += 2 {
		d.LineTo(xy[i], xy[i+1])
	}
	d.Stroke()
}

func wallShape(d *core.Drawing, c core.Color, xy ...float32) {
	d.SetFillColor(c).BeginPath().MoveTo(xy[0], xy[1])
	for i := 2; i < len(xy); i += 2 {
		d.LineTo(xy[i], xy[i+1])
	}
	d.ClosePath().Fill()
}

func wallMasthead(d *core.Drawing, size core.Size, title string) {
	w, h := float32(size.Width), float32(size.Height)
	mid := w / 2
	font := core.Font{Size: 23, Weight: core.FontWeightSemibold}
	tw := d.TextMetrics(title, font).Width
	span := tw/2 + 42
	if w > 710 {
		for _, dir := range []float32{-1, 1} {
			d.Save().Translate(mid, 0).Scale(dir, 1)
			wallShape(d, core.RGBA(0x177cea, .22), 0, 5, span+46, 5, span-3, h-5, 0, h-5)
			wallLine(d, core.RGB(0x254e81), 1, 0, h-4, span, h-4, span+18, h-22, mid-18, h-22)
			wallLine(d, core.RGB(wallCyan), 2, 0, h-5, span-4, h-5, span+9, h-18)
			for j := range 6 {
				x := span + 8 + float32(j)*10
				wallShape(d, core.RGBA(wallCyan, 1-float32(j)*.15), x, h-5, x+6, h-5, x+16, h-16, x+10, h-16)
			}
			d.Restore()
		}
	}
	d.SetFillColor(core.RGB(wallIce)).FillText(title, mid-tw/2, h/2+6, font)
}

// floorPlans are the room bounds of every floor, as Scene.Footprints gives them.
type floorPlans [protocol.StudioFloors][][4]float32

type towerMotion struct {
	seconds float32
	lift    [protocol.StudioFloors]float32
	reduced bool
}

func easeTower(t float32) float32 {
	t = max(0, min(t, 1))
	return t * t * (3 - 2*t)
}

// Scope the display callback to the visible dashboard. A floor change retargets the current pose without replaying the entrance.
func animateTower(cx *core.Scope, mode, selection *core.Signal[int], level func() int, ready func() bool) func() towerMotion {
	pose := core.NewSignal(cx, towerMotion{})
	cx.Effect(func() {
		if tab := mode.Get(); tab != 0 && tab != 4 && tab != 5 {
			return
		}
		if !ready() {
			return
		}
		reduced := cx.Env().ReduceMotion()
		var previous time.Time
		var elapsed float32
		var frame func(time.Time)
		frame = func(at time.Time) {
			dt := float32(0)
			if !previous.IsZero() {
				dt = min(.08, float32(at.Sub(previous).Seconds()))
			}
			previous = at
			elapsed += dt
			target := selection.GetUntracked()
			if target < 0 {
				target = level()
			}
			m := pose.GetUntracked()
			m.seconds, m.reduced = elapsed, reduced
			if reduced {
				m.seconds = 2
			}
			for i := range m.lift {
				goal := float32(0)
				if i == target {
					goal = 1
				}
				if dt == 0 || reduced {
					m.lift[i] = goal
				} else {
					m.lift[i] += (goal - m.lift[i]) * (1 - float32(math.Exp(-11*float64(dt))))
				}
			}
			pose.Set(m)
			if !reduced {
				cx.RequestAnimationFrame(frame)
			}
		}
		if reduced {
			_ = selection.Get()
		}
		cx.RequestAnimationFrame(frame)
	})
	return pose.Get
}

// Project the room layouts of the company's floors onto separate glass slabs, from 1F up to the top active floor. The active storey has a larger gap and a turquoise edge.
func drawOfficeTower(d *core.Drawing, plans *floorPlans, x, y, width, height float32, current, floors int, m towerMotion) []wallHit {
	k := min(width/510, height/405)
	bands := make([]wallHit, floors)
	d.Save().BeginPath().Rect(x+6, y, width-12, height).Clip().Translate(x+width/2, y+height/2).Scale(k, k)
	defer d.Restore()
	for i := range 9 {
		d.SetFillColor(core.RGBA(0x0c8bfc, .035)).BeginPath().Arc(0, 0, float32(194-i*12), 0, math.Pi*2, false).Fill()
	}
	d.SetStrokeColor(core.RGBA(0x2665a3, .22)).SetLineWidth(.8).BeginPath()
	for i := -10; i <= 10; i++ {
		a := float32(i) * 23
		d.MoveTo(a+90, -148).LineTo(a-90, 168)
		d.MoveTo(a-90, -148).LineTo(a+90, 168)
	}
	d.Stroke()
	d.Save().Translate(0, 128).Scale(1, .29)
	d.SetStrokeColor(core.RGBA(0x3b9bff, .5)).SetLineWidth(1.6)
	for _, r := range [4]float32{148, 181, 208, 219} {
		d.BeginPath().Arc(0, 0, r, 0, 2*math.Pi, false).Stroke()
	}
	// Counter-rotating arcs use a short graded tail, with the brightest point at the leading edge.
	d.SetLineWidth(3)
	for ring := range 2 {
		r := float32(182 + ring*36)
		dir := float32(1 - ring*2)
		for side := range 2 {
			angle := float32(side)*math.Pi + dir*m.seconds*.52 + float32(ring)
			for n := range 14 {
				a := angle - dir*float32(n)*.059
				d.SetStrokeColor(core.RGBA(wallCyan, .96-float32(n)*.067)).BeginPath().Arc(0, 0, r, a-.031, a+.031, false).Stroke()
			}
		}
	}
	d.Restore()
	d.SetStrokeColor(core.RGB(0x358dc7)).SetLineWidth(1).BeginPath()
	for _, uv := range towerRadialTicks {
		u, v := uv[0], uv[1]
		d.MoveTo(211*u, 128+211*v).LineTo(217*u, 128+217*v)
	}
	d.Stroke()
	d.SetStrokeColor(core.RGBA(wallCyan, .23)).SetLineWidth(1).BeginPath()
	for _, u := range [5]float32{-156, -86, 0, 86, 156} {
		d.MoveTo(u, -152).LineTo(u, 138)
	}
	d.Stroke()
	for i, rooms := range plans[:floors] {
		t := easeTower((m.seconds - .095*float32(i)) / .72)
		if t == 0 {
			continue
		}
		d.Save().SetAlpha(easeTower(t * 2))
		cy := float32(107) - float32(i)*(18+37*t) + 24*(1-t)
		for j := 0; j < i; j++ {
			cy -= 12 * m.lift[j]
		}
		cy -= 7 * m.lift[i]

		bands[i] = wallHit{y: y + height/2 + (cy-20)*k, end: y + height/2 + (cy+35)*k, left: x + width/2 - 236*k, right: x + width/2 + 236*k, level: i}
		edge, base, glass := uint32(0x489cff), uint32(0x103982), uint32(0x2165bf)
		if i == current {
			edge, base, glass = wallMint, 0x096778, 0x0eb29e
		}
		// Local axes follow the long and short sides of the office.
		project := func(a, b float32) (float32, float32) { return -35 + 196*a - 126*b, cy - 43 + 48*a + 38*b }
		ax, ay := project(0, 0)
		bx, by := project(1, 0)
		cx, cy2 := project(1, 1)
		dx, dy := project(0, 1)
		d.SetFillColor(core.RGBA(base, .92)).BeginPath().MoveTo(dx, dy).LineTo(cx, cy2).LineTo(bx, by).LineTo(bx, by+19).LineTo(cx, cy2+19).LineTo(dx, dy+19).ClosePath().Fill()
		d.SetFillColor(core.RGBA(0x030f24, .56)).BeginPath().MoveTo(cx, cy2).LineTo(bx, by).LineTo(bx, by+19).LineTo(cx, cy2+19).ClosePath().Fill()
		d.SetStrokeColor(core.RGBA(edge, .6)).SetLineWidth(1).BeginPath()
		for n := range 22 {
			u, v := project(float32(n)/22, 1)
			d.MoveTo(u, v).LineTo(u, v+18)
		}
		d.Stroke()
		d.SetStrokeColor(core.RGBA(edge, .48)).SetLineWidth(1).BeginPath()
		for n := range 14 {
			u, v := project(1, float32(n)/14)
			d.MoveTo(u, v).LineTo(u, v+18)
		}
		d.Stroke()
		d.SetStrokeColor(core.RGB(edge)).SetLineWidth(1).BeginPath()
		for _, offset := range [3]float32{1, 16, 19} {
			d.MoveTo(dx, dy+offset).LineTo(cx, cy2+offset).LineTo(bx, by+offset)
		}
		d.Stroke()
		d.SetFillColor(core.RGBA(base, .85)).BeginPath().MoveTo(ax, ay).LineTo(bx, by).LineTo(cx, cy2).LineTo(dx, dy).ClosePath().Fill()
		if len(rooms) > 0 {
			d.SetFillColor(core.RGBA(0x041432, .76)).BeginPath()
			for _, r := range rooms {
				c, e := project(r[2], r[1])
				f, g := project(r[2], r[3])
				h, j := project(r[0], r[3])
				d.MoveTo(h, j).LineTo(f, g).LineTo(c, e).LineTo(c, e+4).LineTo(f, g+4).LineTo(h, j+4).ClosePath()
			}
			d.Fill()
			d.SetFillColor(core.RGBA(glass, .86)).BeginPath()
			for _, r := range rooms {
				a, b := project(r[0], r[1])
				c, e := project(r[2], r[1])
				f, g := project(r[2], r[3])
				h, j := project(r[0], r[3])
				d.MoveTo(a, b).LineTo(c, e).LineTo(f, g).LineTo(h, j).ClosePath()
			}
			d.Fill()
			d.SetStrokeColor(core.RGBA(edge, .84)).SetLineWidth(.9).BeginPath()
			for _, r := range rooms {
				a, b := project(r[0], r[1])
				c, e := project(r[2], r[1])
				f, g := project(r[2], r[3])
				h, j := project(r[0], r[3])
				d.MoveTo(a, b).LineTo(c, e).LineTo(f, g).LineTo(h, j).LineTo(a, b)
			}
			d.Stroke()
		}
		d.SetStrokeColor(core.RGB(edge)).SetLineWidth(1.5).BeginPath().MoveTo(ax, ay).LineTo(bx, by).LineTo(cx, cy2).LineTo(dx, dy).LineTo(ax, ay).Stroke()
		if i == current {
			pulse := float32(.5 + .5*math.Sin(float64(m.seconds)*2.6))
			d.SetStrokeColor(core.RGBA(edge, .13+.17*pulse)).SetLineWidth(7).BeginPath().MoveTo(dx, dy+1).LineTo(cx, cy2+1).LineTo(bx, by+1).Stroke()
			// Sweep a thin line across the floor plane without moving the room outlines.
			pass := float32(math.Mod(float64(m.seconds), 4.8)) / 2.6
			if pass < 1 && !m.reduced {
				d.SetLineWidth(1.3)
				for n := range 12 {
					z := pass - float32(n)*.012
					if z < 0 {
						break
					}
					u, v := project(0, z)
					u2, v2 := project(1, z)
					d.SetStrokeColor(core.RGBA(0xabfff6, .32-float32(n)*.027)).BeginPath().MoveTo(u, v).LineTo(u2, v2).Stroke()
				}
			}
		}
		side := float32(1)
		if i%2 == 1 {
			side = -1
		}
		d.Save().Translate(0, cy+9).Scale(side, 1)
		d.SetStrokeColor(core.RGB(edge)).SetLineWidth(1).BeginPath().MoveTo(161, 0).LineTo(182, 0).LineTo(196, -12).LineTo(229, -12).Stroke()
		d.SetFillColor(core.RGB(edge)).BeginPath().Rect(158, -3, 6, 6).Fill()
		d.Restore()
		label := towerFloorLabels[i]
		if label == "" {
			label = strconv.Itoa(i+1) + "F"
		}
		d.SetFillColor(core.RGB(edge)).FillText(label, side*214-16, cy-16, core.Font{Size: 16, Weight: core.FontWeightSemibold})
		d.Restore()
	}
	return bands
}
