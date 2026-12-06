// Package chart draws the panel's charts as SVG on the server (DASH-02): a half-circle gauge, a donut with its
// legend, a line or area chart with a hover column per point, a sparkline and a 24-hour heat strip.
//
// Charts need no script and pass the page's Content-Security-Policy: they use SVG attributes and CSS classes only,
// never a style attribute. Colours come from the stylesheet (.k1-.k6 for series, .st-ok/.st-warn/.st-bad/.st-unknown
// for status), so the theme and the accent follow. Every number is formatted here and every label is escaped, so a
// chart can never carry markup from a website's visitor. app.js only animates what is already drawn.
package chart

import (
	"fmt"
	"html"
	"html/template"
	"math"
	"strconv"
	"strings"
	"sync/atomic"
)

var ids atomic.Int64

func nextID() string { return "ch" + strconv.FormatInt(ids.Add(1), 36) }

func esc(s string) string { return html.EscapeString(s) }

func num(f float64) string {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		f = 0
	}
	return strconv.FormatFloat(math.Round(f*100)/100, 'f', -1, 64)
}

func clamp(v, lo, hi float64) float64 {
	if math.IsNaN(v) {
		return lo
	}
	return math.Max(lo, math.Min(hi, v))
}

// Status is the state colour of a gauge: ok, warn, bad or unknown. Anything else is unknown (never green).
func status(s string) string {
	switch s {
	case "ok", "warn", "bad":
		return s
	}
	return "unknown"
}

// Gauge is a half circle filled to pct (0-100). An unknown or stale value draws only the empty track with "—" and
// the grey unknown colour. big is the text in the middle, small the line under it.
func Gauge(pct float64, st, big, small, aria string) template.HTML {
	st = status(st)
	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="ch ch-gauge st-%s" viewBox="0 0 120 74" role="img" aria-label="%s">`, st, esc(aria))
	const arc = `M12 64 A48 48 0 0 1 108 64`
	fmt.Fprintf(&b, `<path class="ch-track" d="%s" pathLength="100"/>`, arc)
	if st != "unknown" {
		v := clamp(pct, 0, 100)
		fmt.Fprintf(&b, `<path class="ch-val" d="%s" pathLength="100" stroke-dasharray="%s 100" data-gauge="%s"/>`, arc, num(v), num(v))
	} else {
		big = "—"
	}
	fmt.Fprintf(&b, `<text class="ch-big" x="60" y="56" text-anchor="middle">%s</text>`, esc(big))
	if small != "" {
		fmt.Fprintf(&b, `<text class="ch-small" x="60" y="72" text-anchor="middle">%s</text>`, esc(small))
	}
	b.WriteString(`</svg>`)
	return template.HTML(b.String())
}

// Slice is one part of a donut. Class is k1..k6 (series) or ok/warn/bad/unknown; Text is the value as shown.
type Slice struct {
	Label string
	Value float64
	Text  string
	Class string
}

func sliceClass(c string) string {
	switch c {
	case "k1", "k2", "k3", "k4", "k5", "k6":
		return c
	case "ok", "warn", "bad", "unknown":
		return "st-" + c
	}
	return "k6"
}

// Donut draws the slices as a ring with big and small text in the middle, and a legend (label, value, share)
// next to it, so the parts are never told apart by colour alone. No data draws the empty ring and empty text.
func Donut(slices []Slice, big, small, aria string) template.HTML {
	total := 0.0
	for _, s := range slices {
		if s.Value > 0 {
			total += s.Value
		}
	}
	var b strings.Builder
	b.WriteString(`<div class="ch-donut">`)
	fmt.Fprintf(&b, `<svg class="ch" viewBox="0 0 100 100" role="img" aria-label="%s">`, esc(aria))
	b.WriteString(`<circle class="ch-track" cx="50" cy="50" r="40" pathLength="100"/>`)
	if total > 0 {
		off := 0.0
		gap := 0.8
		n := 0
		for _, s := range slices {
			if s.Value > 0 {
				n++
			}
		}
		if n < 2 {
			gap = 0
		}
		for _, s := range slices {
			if s.Value <= 0 {
				continue
			}
			l := s.Value / total * 100
			d := math.Max(l-gap, 0.3)
			fmt.Fprintf(&b, `<circle class="ch-seg %s" cx="50" cy="50" r="40" pathLength="100" stroke-dasharray="%s 100" stroke-dashoffset="%s" transform="rotate(-90 50 50)" data-seg="%s"><title>%s: %s (%s%%)</title></circle>`,
				sliceClass(s.Class), num(d), num(-off), num(d), esc(s.Label), esc(s.Text), num(math.Round(l)))
			off += l
		}
	}
	fmt.Fprintf(&b, `<text class="ch-big" x="50" y="52" text-anchor="middle">%s</text>`, esc(big))
	if small != "" {
		fmt.Fprintf(&b, `<text class="ch-small" x="50" y="64" text-anchor="middle">%s</text>`, esc(small))
	}
	b.WriteString(`</svg><ul class="ch-legend">`)
	for _, s := range slices {
		share := 0.0
		if total > 0 && s.Value > 0 {
			share = s.Value / total * 100
		}
		fmt.Fprintf(&b, `<li><i class="sw %s" aria-hidden="true"></i><span class="lg-l">%s</span><b>%s</b><span class="lg-p">%s%%</span></li>`,
			sliceClass(s.Class), esc(s.Label), esc(s.Text), num(math.Round(share)))
	}
	b.WriteString(`</ul></div>`)
	return template.HTML(b.String())
}

// Series is one line of a line chart. Values line up with the chart's labels; NaN is a gap (no sample).
type Series struct {
	Name   string
	Class  string // k1..k6
	Values []float64
	Format func(float64) string // the value in the hover text; nil = one decimal
}

// Line options: Max fixes the top of the scale (0 = from the data), Unit is put after the axis numbers, Area fills
// under the first series.
type Line struct {
	Labels []string
	Series []Series
	Max    float64
	Unit   string
	Area   bool
	Ticks  int      // x labels shown (0 = 6)
	Short  []string // shorter time labels for the axis (same length as Labels; nil = Labels)
	Width  float64  // drawing width in SVG units (0 = 640); a narrow card draws narrower so its text stays legible
	Aria   string
	AxisFn func(float64) string // the axis numbers; nil = number + Unit
	Binary bool                 // the values are bytes: the scale steps are round in KB / MB / GB (1024)
}

// nice rounds a top value up to 1, 2, 2.5 or 5 times a power of ten.
func nice(v float64) float64 {
	if v <= 0 {
		return 1
	}
	p := math.Pow(10, math.Floor(math.Log10(v)))
	for _, m := range []float64{1, 2, 2.5, 5, 10} {
		if v <= m*p {
			return m * p
		}
	}
	return 10 * p
}

// niceTop is the top of the scale: gridLines equal round steps (1, 1.5, 2, 2.5, 3, 4, 5, 6 or 8 times a power of ten, of 1024^k
// for bytes) that hold v, so every axis number is short and round (DASH-03).
func niceTop(v float64, binary bool) float64 {
	unit := 1.0
	if binary {
		for v/unit >= 1024 {
			unit *= 1024
		}
	}
	step := v / unit / gridLines
	if step <= 0 {
		return gridLines * unit
	}
	p := math.Pow(10, math.Floor(math.Log10(step)))
	for _, m := range []float64{1, 1.5, 2, 2.5, 3, 4, 5, 6, 8, 10} {
		if step <= m*p+1e-9 {
			return m * p * gridLines * unit
		}
	}
	return 10 * p * gridLines * unit
}

// The y axis numbers sit inside the plot, above their grid line at the left edge, so a long number ("500 KB/s")
// never needs a margin and is never cut off; the page keeps every chart text at one size on screen (CSS --k).
const (
	lw, lh           = 640.0, 200.0
	padL, padR, padT = 2.0, 4.0, 18.0
	padB             = 26.0
	plotW, plotH     = lw - padL - padR, lh - padT - padB
	gridLines        = 4
	defaultTicks     = 6
)

// Draw renders the line chart: a recessive grid with one axis, a 2px line per series (the first one filled when
// Area), and one invisible column per point whose hover shows the time and every series' value (a native tooltip,
// so it works without script) and a crosshair.
func (o Line) Draw() template.HTML {
	n := len(o.Labels)
	lw := o.Width
	if lw <= 0 {
		lw = 640
	}
	plotW := lw - padL - padR
	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="ch ch-line" viewBox="0 0 %s %s" role="img" aria-label="%s" preserveAspectRatio="xMidYMid meet">`, num(lw), num(lh), esc(o.Aria))
	top := o.Max
	if top <= 0 {
		for _, s := range o.Series {
			for _, v := range s.Values {
				if !math.IsNaN(v) && v > top {
					top = v
				}
			}
		}
		top = niceTop(top*1.05, o.Binary)
	}
	var yl strings.Builder // the y numbers, drawn over the lines (with a halo) so a line never hides them
	axis := o.AxisFn
	if axis == nil {
		axis = func(v float64) string { return num(v) + o.Unit }
	}
	for i := 0; i <= gridLines; i++ {
		y := padT + plotH*float64(i)/gridLines
		fmt.Fprintf(&b, `<line class="ch-grid" x1="%s" x2="%s" y1="%s" y2="%s"/>`, num(padL), num(lw-padR), num(y), num(y))
		ycls := "ch-axis ch-y"
		if i%2 == 1 {
			ycls += " ch-y2" // every second number, left out on a phone
		}
		fmt.Fprintf(&yl, `<text class="%s" x="%s" y="%s">%s</text>`, ycls, num(padL+2), num(y-4), esc(axis(top*float64(gridLines-i)/gridLines)))
	}
	if n == 0 {
		b.WriteString(yl.String() + `</svg>`)
		return template.HTML(b.String())
	}
	x := func(i int) float64 {
		if n == 1 {
			return padL + plotW/2
		}
		return padL + plotW*float64(i)/float64(n-1)
	}
	y := func(v float64) float64 { return padT + plotH*(1-clamp(v/top, 0, 1)) }
	ticks := o.Ticks
	if ticks <= 0 {
		ticks = defaultTicks
	}
	step := int(math.Ceil(float64(n) / float64(ticks)))
	if step < 1 {
		step = 1
	}
	for k, i := 0, 0; i < n; k, i = k+1, i+step {
		anchor, cls := "middle", "ch-axis ch-x"
		if i == 0 {
			anchor = "start"
		} else if i == n-1 {
			anchor = "end"
		}
		if k%2 == 1 {
			cls += " ch-x2" // every second time label, left out on a phone
		}
		lb := o.Labels[i]
		if i < len(o.Short) {
			lb = o.Short[i]
		}
		fmt.Fprintf(&b, `<text class="%s" x="%s" y="%s" text-anchor="%s">%s</text>`, cls, num(x(i)), num(lh-6), anchor, esc(lb))
	}
	for si, s := range o.Series {
		cls := sliceClass(s.Class)
		var segs [][2]float64
		var paths []string
		flush := func() {
			if len(segs) == 0 {
				return
			}
			var p strings.Builder
			for j, pt := range segs {
				if j == 0 {
					p.WriteString("M")
				} else {
					p.WriteString(" L")
				}
				p.WriteString(num(pt[0]) + " " + num(pt[1]))
			}
			if si == 0 && o.Area && len(segs) > 1 {
				id := nextID()
				fmt.Fprintf(&b, `<defs><linearGradient id="%s" x1="0" y1="0" x2="0" y2="1" class="%s"><stop offset="0" class="g0"/><stop offset="1" class="g1"/></linearGradient></defs>`, id, cls)
				fmt.Fprintf(&b, `<path class="ch-area" fill="url(#%s)" d="%s L%s %s L%s %s Z"/>`, id, p.String(), num(segs[len(segs)-1][0]), num(padT+plotH), num(segs[0][0]), num(padT+plotH))
			}
			paths = append(paths, p.String())
			if len(segs) == 1 {
				fmt.Fprintf(&b, `<circle class="ch-dot %s" cx="%s" cy="%s" r="3"/>`, cls, num(segs[0][0]), num(segs[0][1]))
			}
			segs = nil
		}
		for i := 0; i < n; i++ {
			if i >= len(s.Values) || math.IsNaN(s.Values[i]) {
				flush()
				continue
			}
			segs = append(segs, [2]float64{x(i), y(s.Values[i])})
		}
		flush()
		for _, p := range paths {
			fmt.Fprintf(&b, `<path class="ch-ln %s" d="%s" pathLength="100" data-line="1"/>`, cls, p)
		}
	}
	b.WriteString(yl.String())
	// hover columns: crosshair + native tooltip with every value at that time
	cw := plotW
	if n > 1 {
		cw = plotW / float64(n-1)
	}
	for i := 0; i < n; i++ {
		var t strings.Builder
		t.WriteString(esc(o.Labels[i]))
		for _, s := range o.Series {
			v := "—"
			if i < len(s.Values) && !math.IsNaN(s.Values[i]) {
				if s.Format != nil {
					v = s.Format(s.Values[i])
				} else {
					v = strconv.FormatFloat(s.Values[i], 'f', 1, 64)
				}
			}
			t.WriteString("&#10;" + esc(s.Name) + ": " + esc(v))
		}
		cx := x(i)
		fmt.Fprintf(&b, `<g class="ch-hit"><rect x="%s" y="%s" width="%s" height="%s"/><line x1="%s" x2="%s" y1="%s" y2="%s"/><title>%s</title></g>`,
			num(math.Max(cx-cw/2, padL)), num(padT), num(cw), num(plotH), num(cx), num(cx), num(padT), num(padT+plotH), t.String())
	}
	b.WriteString(`</svg>`)
	return template.HTML(b.String())
}

// Spark is a small line without axes for a card (the last value is marked). Empty values draw nothing.
func Spark(values []float64, class, aria string) template.HTML {
	var pts []float64
	for _, v := range values {
		if !math.IsNaN(v) {
			pts = append(pts, v)
		}
	}
	if len(pts) < 2 {
		return ""
	}
	top := 0.0
	for _, v := range pts {
		top = math.Max(top, v)
	}
	if top <= 0 {
		top = 1
	}
	const w, h = 120.0, 32.0
	var p strings.Builder
	for i, v := range pts {
		if i == 0 {
			p.WriteString("M")
		} else {
			p.WriteString(" L")
		}
		p.WriteString(num(w*float64(i)/float64(len(pts)-1)) + " " + num(2+(h-4)*(1-v/top)))
	}
	last := pts[len(pts)-1]
	cls := sliceClass(class)
	return template.HTML(fmt.Sprintf(`<svg class="ch ch-spark" viewBox="0 0 %s %s" role="img" aria-label="%s" preserveAspectRatio="none"><path class="ch-ln %s" d="%s" pathLength="100" data-line="1"/><circle class="ch-dot %s" cx="%s" cy="%s" r="2.5"/></svg>`,
		num(w), num(h), esc(aria), cls, p.String(), cls, num(w), num(2+(h-4)*(1-last/top))))
}

// Hours is a strip of 24 cells (one per hour, oldest first) shaded by how busy the hour was, with the hour and
// the count on hover. labels has the 24 hour names.
func Hours(counts []int, labels []string, unit, aria string) template.HTML {
	top := 0
	for _, c := range counts {
		if c > top {
			top = c
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="ch ch-hours" viewBox="0 0 %d 40" role="img" aria-label="%s" preserveAspectRatio="none">`, len(counts)*20, esc(aria))
	for i, c := range counts {
		q := 0
		if top > 0 && c > 0 {
			q = 1 + int(math.Min(3, math.Floor(float64(c)/float64(top)*4-0.0001)))
		}
		l := ""
		if i < len(labels) {
			l = labels[i]
		}
		fmt.Fprintf(&b, `<rect class="q%d" x="%d" y="2" width="18" height="36" rx="4"><title>%s: %d %s</title></rect>`, q, i*20+1, esc(l), c, esc(unit))
	}
	b.WriteString(`</svg>`)
	return template.HTML(b.String())
}
