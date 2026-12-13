package ui

import (
	"math"

	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"
	"github.com/diamondburned/gotk4/pkg/pangocairo"

	"skarbonkozaur/internal/budget"
	"skarbonkozaur/internal/logic"
)

// niceStep is a round step for about n lines of a grid up to top.
func niceStep(top float64, n int) float64 {
	if top <= 0 {
		return 1
	}
	raw := top / float64(n)
	p := math.Pow(10, math.Floor(math.Log10(raw)))
	for _, m := range []float64{1, 2, 2.5, 5, 10} {
		if m*p >= raw {
			return m * p
		}
	}
	return 10 * p
}

// short is an amount in złoty for an axis: "1,5 tys."
func short(v float64) string {
	switch {
	case v >= 1e6:
		return trim(v/1e6) + " mln"
	case v >= 1000:
		return trim(v/1000) + " tys."
	}
	return trim(v)
}

func trim(v float64) string {
	if v == math.Trunc(v) {
		return itoa(int(v))
	}
	s := itoa(int(math.Round(v * 10)))
	if len(s) == 1 {
		s = "0" + s
	}
	return s[:len(s)-1] + "," + s[len(s)-1:]
}

type drawing struct {
	a       *gtk.DrawingArea
	cr      *cairo.Context
	r, g, b float64 // the ink of the text
}

func newDrawing(a *gtk.DrawingArea, cr *cairo.Context) *drawing {
	ink := a.Color()
	return &drawing{a, cr, float64(ink.Red()), float64(ink.Green()), float64(ink.Blue())}
}

// text writes small text, anchored at its left end (0), middle (0.5) or right end (1).
func (d *drawing) text(s string, x, y, anchor, alpha float64, bold bool) {
	l := d.a.CreatePangoLayout(s)
	attrs := pango.NewAttrList()
	attrs.Insert(pango.NewAttrScale(0.8))
	if bold {
		attrs.Insert(pango.NewAttrWeight(pango.WeightBold))
	}
	l.SetAttributes(attrs)
	pw, _ := l.PixelSize()
	d.cr.SetSourceRGBA(d.r, d.g, d.b, alpha)
	d.cr.MoveTo(x-float64(pw)*anchor, y)
	pangocairo.ShowLayout(d.cr, l)
}

func (d *drawing) size(s string) float64 {
	w, _ := d.a.CreatePangoLayout(s).PixelSize()
	return float64(w) * 0.8
}

// monthsChart draws the spending of each month as a bar; the chosen month is full pink. A click on a bar chooses its month.
func monthsChart(bars []budget.YearBar, chosen string, pick func(month string)) gtk.Widgetter {
	var cb []chartBar
	at := -1
	for i, b := range bars {
		m, _ := logic.ParseMonth(b.Month)
		label := monthShort[m.Num()-1]
		if m.Num() == 1 || i == 0 {
			label += " " + itoa(m.Year()%100)
		}
		hint := monthTitle(m) + ": wydano " + round(b.Spent)
		if b.Income > 0 {
			hint += ", wpływy " + round(b.Income)
		}
		cb = append(cb, chartBar{label, hint, b.Spent})
		if b.Month == chosen {
			at = i
		}
	}
	return barChart(cb, at, func(i int) { pick(bars[i].Month) })
}

// chartBar is one bar: its label under it ("" for none), what is said about it on hover, and its value in grosze.
type chartBar struct {
	label, hint string
	value       int64
}

// barChart draws bars; the chosen one (-1: none) is full pink. A click on a bar picks it.
func barChart(bars []chartBar, chosen int, pick func(i int)) gtk.Widgetter {
	box := vbox(6)
	box.AddCSSClass("card")
	box.AddCSSClass("chart")
	hint := text(" ", "dim-label", "caption")
	area := gtk.NewDrawingArea()
	area.SetHExpand(true)
	area.SetContentHeight(170)
	box.Append(hint)
	box.Append(area)
	hover := -1
	var slot, left float64
	at := func(x float64) int {
		i := int((x - left) / slot)
		if slot <= 0 || x < left || i < 0 || i >= len(bars) {
			return -1
		}
		return i
	}
	say := func() {
		i := hover
		if i < 0 {
			i = chosen
		}
		if i < 0 || i >= len(bars) {
			hint.SetText(" ")
			return
		}
		hint.SetText(bars[i].hint)
	}
	say()
	area.SetDrawFunc(func(a *gtk.DrawingArea, cr *cairo.Context, width, height int) {
		d := newDrawing(a, cr)
		top := 0.0
		for _, b := range bars {
			top = math.Max(top, float64(b.value)/100)
		}
		step := niceStep(top, 3)
		top = math.Max(step, math.Ceil(top/step)*step)
		widest := 0.0
		for v := 0.0; v <= top+step/2; v += step {
			widest = math.Max(widest, d.size(short(v)))
		}
		left = widest + 10
		bottom := float64(height) - 20
		y := func(v float64) float64 { return bottom - math.Max(0, v)/top*(bottom-8) }
		cr.SetLineWidth(1)
		for v := 0.0; v <= top+step/2; v += step {
			yy := math.Round(y(v)) + 0.5
			cr.SetSourceRGBA(d.r, d.g, d.b, map[bool]float64{true: 0.3, false: 0.1}[v == 0])
			cr.MoveTo(left, yy)
			cr.LineTo(float64(width), yy)
			cr.Stroke()
			d.text(short(v), left-8, yy-8, 1, 0.6, false)
		}
		slot = (float64(width) - left) / float64(len(bars))
		bw := math.Max(2, math.Min(slot*0.62, 44))
		for i, b := range bars {
			cx := left + slot*(float64(i)+0.5)
			v := float64(b.value) / 100
			alpha := 0.35
			if i == chosen {
				alpha = 1
			} else if i == hover {
				alpha = 0.6
			}
			if v > 0 {
				h := bottom - y(v)
				rad := math.Min(4, math.Min(bw/2, h))
				x0, x1, y0 := cx-bw/2, cx+bw/2, y(v)
				cr.NewPath()
				cr.MoveTo(x0, bottom)
				cr.LineTo(x0, y0+rad)
				cr.Arc(x0+rad, y0+rad, rad, math.Pi, 1.5*math.Pi)
				cr.Arc(x1-rad, y0+rad, rad, 1.5*math.Pi, 2*math.Pi)
				cr.LineTo(x1, bottom)
				cr.ClosePath()
				cr.SetSourceRGBA(pink[0], pink[1], pink[2], alpha)
				cr.Fill()
			}
			if b.label != "" {
				d.text(b.label, cx, bottom+4, 0.5, map[bool]float64{true: 0.9, false: 0.6}[i == chosen], i == chosen)
			}
		}
	})
	motion := gtk.NewEventControllerMotion()
	motion.ConnectMotion(func(x, _ float64) {
		if i := at(x); i != hover {
			hover = i
			area.QueueDraw()
			say()
		}
	})
	motion.ConnectLeave(func() { hover = -1; area.QueueDraw(); say() })
	area.AddController(motion)
	click := gtk.NewGestureClick()
	click.ConnectReleased(func(_ int, x, _ float64) {
		if i := at(x); i >= 0 {
			pick(i)
		}
	})
	area.AddController(click)
	area.SetCursorFromName("pointer")
	return box
}
