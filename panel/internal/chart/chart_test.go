package chart

import (
	"math"
	"strconv"
	"strings"
	"testing"
)

func TestGauge(t *testing.T) {
	g := string(Gauge(73.4, "warn", "73%", "1.2 / 2 GB", "Memory"))
	for _, want := range []string{`st-warn`, `stroke-dasharray="73.4 100"`, `>73%<`, `aria-label="Memory"`} {
		if !strings.Contains(g, want) {
			t.Errorf("gauge lacks %q: %s", want, g)
		}
	}
	if strings.Contains(g, "style=") {
		t.Error("style attribute breaks the CSP")
	}
	// unknown / stale is never green and draws no value
	for _, st := range []string{"unknown", "stale", "", "ok\"><script>"} {
		g = string(Gauge(50, st, "50%", "", "x"))
		if st != "" && strings.Contains(g, "<script>") {
			t.Fatal("status not escaped")
		}
		if !strings.Contains(g, "st-unknown") || strings.Contains(g, "ch-val") || !strings.Contains(g, "—") {
			t.Errorf("status %q: %s", st, g)
		}
	}
	if g = string(Gauge(250, "bad", "x", "", "x")); !strings.Contains(g, `stroke-dasharray="100 100"`) {
		t.Error("gauge not clamped")
	}
}

func TestDonut(t *testing.T) {
	d := string(Donut([]Slice{{"a.test", 75, "75", "k1"}, {"<b>evil</b>", 25, "25", "k2"}, {"none", 0, "0", "k3"}}, "100", "requests", "Top"))
	for _, want := range []string{`stroke-dasharray="74.2 100"`, `stroke-dashoffset="-75"`, "&lt;b&gt;evil&lt;/b&gt;", `<span class="lg-p">75%</span>`, `<span class="lg-p">0%</span>`} {
		if !strings.Contains(d, want) {
			t.Errorf("donut lacks %q", want)
		}
	}
	if strings.Contains(d, "<b>evil") {
		t.Fatal("label not escaped")
	}
	if strings.Count(d, "ch-seg") != 2 {
		t.Error("zero slice drawn")
	}
	e := string(Donut(nil, "0", "", "empty"))
	if strings.Contains(e, "ch-seg") || !strings.Contains(e, "ch-track") {
		t.Error("empty donut")
	}
	one := string(Donut([]Slice{{"only", 3, "3", "zz"}}, "3", "", "x"))
	if !strings.Contains(one, `stroke-dasharray="100 100"`) || !strings.Contains(one, "k6") {
		t.Errorf("single slice: %s", one)
	}
}

func TestLine(t *testing.T) {
	nan := math.NaN()
	l := Line{Labels: []string{"10:00", "11:00", "12:00", "13:00"}, Max: 100, Unit: "%", Area: true, Aria: "CPU",
		Series: []Series{{Name: "CPU", Class: "k1", Values: []float64{10, nan, 50, 80}}, {Name: "Mem", Class: "k2", Values: []float64{20, 30, 40, 50}, Format: func(v float64) string { return "M" }}}}
	s := string(l.Draw())
	for _, want := range []string{`>100%<`, `>0%<`, "ch-area", "url(#ch", "10:00&#10;CPU: 10.0&#10;Mem: M", "11:00&#10;CPU: —", `class="ch-dot k1"`} {
		if !strings.Contains(s, want) {
			t.Errorf("line lacks %q", want)
		}
	}
	if strings.Count(s, `class="ch-hit"`) != 4 {
		t.Error("hover columns")
	}
	if strings.Count(s, `class="ch-ln k1"`) != 2 {
		t.Error("gap must split the CPU line")
	}
	if strings.Contains(s, "style=") || strings.Contains(s, "NaN") {
		t.Error("bad output")
	}
	if e := string(Line{Aria: "x"}.Draw()); strings.Contains(e, "ch-ln") {
		t.Error("empty line")
	}
	auto := string(Line{Labels: []string{"a", "b"}, Series: []Series{{Name: "r", Class: "k1", Values: []float64{3, 7}}}}.Draw())
	if !strings.Contains(auto, `>8<`) || !strings.Contains(auto, `>2<`) {
		t.Errorf("auto scale: %s", auto)
	}
	// DASH-03: the y numbers sit inside the plot (no left margin to cut them off), bytes step in round KB / MB
	if !strings.Contains(auto, `class="ch-axis ch-y" x="4" y="14">8<`) {
		t.Error("y numbers not inside the plot")
	}
	kb := func(v float64) string { return strconv.FormatFloat(v/1024, 'f', -1, 64) + "K" }
	bin := string(Line{Labels: []string{"a", "b"}, Binary: true, AxisFn: kb, Series: []Series{{Name: "n", Class: "k1", Values: []float64{0, 450 * 1024}}}}.Draw())
	for _, want := range []string{`>600K<`, `>450K<`, `>300K<`, `>150K<`} {
		if !strings.Contains(bin, want) {
			t.Errorf("binary scale lacks %q: %s", want, bin)
		}
	}
}

func TestSparkHours(t *testing.T) {
	if Spark([]float64{1}, "k1", "x") != "" {
		t.Error("one point is no line")
	}
	if s := string(Spark([]float64{0, 2, 1}, "k1", "load")); !strings.Contains(s, "ch-spark") || !strings.Contains(s, `cy="16"`) {
		t.Errorf("spark: %s", s)
	}
	h := string(Hours([]int{0, 1, 4, 2}, []string{"00", "01", "02", "03"}, "requests", "hours"))
	for _, want := range []string{`class="q0"`, `class="q4"`, `02: 4 requests`} {
		if !strings.Contains(h, want) {
			t.Errorf("hours lacks %q", want)
		}
	}
}

func TestNice(t *testing.T) {
	for in, want := range map[float64]float64{0: 1, 7.7: 10, 0.33: 0.5, 120: 200, 2400: 2500} {
		if got := nice(in); math.Abs(got-want) > 1e-9 {
			t.Errorf("nice(%v) = %v, want %v", in, got, want)
		}
	}
}
