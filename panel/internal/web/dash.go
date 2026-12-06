package web

// DASH-02: the dashboard. A "fetch" card with the server's details, gauges for CPU, memory and disk, CPU and memory
// over time, load, network, containers, backup, the visits of every website (requests by hour, top websites,
// answers by class), failed panel sign-ins and the disk split (loaded after the page, the disk walk can be slow).
// Every chart is SVG drawn here (package chart); the page refreshes its live parts every 15 seconds (app.js).
// A value that could not be read, or a sample older than three sampling steps, is grey and "—", never green.

import (
	"bufio"
	"context"
	"html/template"
	"math"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/thuekx/nostek-panel/panel/ext"
	"github.com/thuekx/nostek-panel/panel/internal/agent"
	"github.com/thuekx/nostek-panel/panel/internal/chart"
	"github.com/thuekx/nostek-panel/panel/internal/sysinfo"
)

const (
	usageStep  = 5 * time.Minute // the agent samples every five minutes
	staleAfter = 3 * usageStep   // older than three steps: not current
	topSites   = 5
)

var dashRanges = []int{1, 7, 31}

type kpi struct {
	Value, Delta string
	Up, Down     bool
}

type dashData struct {
	S        sysinfo.Snapshot
	Backup   string
	TZ       string
	Version  string
	At       string // when the data was read (local time, with zone)
	CodesLow bool
	Range    int
	Ranges   []int

	// fetch card
	Uptime, MemText, Swap, DiskText string
	Virtual                         string // i18n key suffix: vm, metal, unknown

	// gauges, with a line under each: CPU over 24 hours, memory cache and swap, free disk
	CPUGauge, MemGauge, DiskGauge template.HTML
	CPUStale                      bool
	CPUSpark                      template.HTML
	MemCache, DiskFree            string

	// load
	LoadSpark template.HTML
	LoadPct   int

	// history
	UsageChart template.HTML
	HaveUsage  bool
	NetChart   template.HTML
	HaveNet    bool
	NetIn      string
	NetOut     string

	// containers
	Containers template.HTML

	// traffic
	TrafficOn    bool // the agent answered
	TrafficLive  bool // the edge writes the access log
	TrafficChart template.HTML
	TopSites     template.HTML
	Answers      template.HTML
	Requests     kpi
	Visitors     kpi
	Bandwidth    string
	Errors       kpi
	Countries    template.HTML // DASH-02 wave 2
	GeoOn        bool          // the agent has a country database
	GeoMonth     string

	// security
	Fails      int
	FailsSpark template.HTML
	FailsKnown bool
}

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request) {
	if u := userOf(r); u != nil && u.Role != ext.RoleAdmin { // EXT-01: the server view is for admins
		http.Redirect(w, r, "/sites", http.StatusSeeOther)
		return
	}
	lang := s.lang(r)
	tr := func(k string, a ...any) string { return s.tr.T(lang, k, a...) }
	loc := s.loc()
	snap := s.sys.Read(r.Context())
	now := s.now()
	d := dashData{S: snap, TZ: loc.String(), Version: s.cfg.Version, At: now.In(loc).Format("15:04:05 MST"), Ranges: dashRanges, Range: 1}
	if v, err := strconv.Atoi(r.URL.Query().Get("range")); err == nil && (v == 7 || v == 31) {
		d.Range = v
	}
	if !snap.BackupLast.IsZero() {
		d.Backup = snap.BackupLast.In(loc).Format("02 Jan 2006 15:04 MST")
	}
	if n, _ := s.st.RecoveryCodesLeft(userOf(r).ID); n < 3 {
		d.CodesLow = true
	}

	// fetch card
	d.Uptime = uptimeText(snap.UptimeHours, tr)
	d.Virtual = snap.Virtual
	if d.Virtual == "" {
		d.Virtual = "unknown"
	}
	if snap.MemTotalMB > 0 {
		d.MemText = size(snap.MemUsedMB<<20) + " / " + size(snap.MemTotalMB<<20)
	}
	if snap.SwapTotalMB > 0 {
		d.Swap = size(snap.SwapUsed<<20) + " / " + size(snap.SwapTotalMB<<20)
	}
	if snap.MemCacheMB > 0 {
		d.MemCache = size(snap.MemCacheMB << 20)
	}
	if snap.DiskTotalGB > 0 {
		d.DiskFree = strconv.FormatFloat(snap.DiskTotalGB-snap.DiskUsedGB, 'f', 1, 64) + " GB"
		d.DiskText = strconv.FormatFloat(snap.DiskUsedGB, 'f', 1, 64) + " / " + strconv.FormatFloat(snap.DiskTotalGB, 'f', 1, 64) + " GB"
	}

	// gauges: memory and disk from this read; CPU from the agent's newest sample
	memPct := 0.0
	if snap.MemTotalMB > 0 {
		memPct = float64(snap.MemUsedMB) * 100 / float64(snap.MemTotalMB)
	}
	d.MemGauge = chart.Gauge(memPct, string(snap.MemStatus), strconv.Itoa(int(math.Round(memPct)))+"%", d.MemText, tr("dash.memory"))
	diskPct := 0.0
	if snap.DiskTotalGB > 0 {
		diskPct = snap.DiskUsedGB * 100 / snap.DiskTotalGB
	}
	d.DiskGauge = chart.Gauge(diskPct, string(snap.DiskStatus), strconv.Itoa(int(math.Round(diskPct)))+"%", d.DiskText, tr("dash.disk"))
	if snap.CPUs > 0 && snap.LoadStatus != sysinfo.Unknown {
		d.LoadPct = int(math.Min(100, snap.Load1*100/float64(snap.CPUs)))
	}

	var usage agent.Usage
	haveUsage := false
	if s.ag != nil {
		ctx, cancel := s.agentCtx(r, 5*time.Second)
		if u, err := s.ag.ServerUsage(ctx); err == nil {
			usage, haveUsage = u, true
		}
		cancel()
	}
	cpus := float64(max(snap.CPUs, usage.CPUs, 1))
	cpuSt, cpuPct := "unknown", 0.0
	if n := len(usage.Recent); haveUsage && n > 0 {
		last := usage.Recent[n-1]
		if now.Sub(time.Unix(last.At, 0)) <= staleAfter {
			cpuPct = last.CPU / cpus
			cpuSt = string(levelOf(cpuPct/100, 0.80, 0.95))
		} else {
			d.CPUStale = true
		}
	}
	cpuSmall := tr("dash.cpus", int(cpus))
	if d.CPUStale {
		cpuSmall = tr("dash.stale")
	}
	d.CPUGauge = chart.Gauge(cpuPct, cpuSt, strconv.Itoa(int(math.Round(cpuPct)))+"%", cpuSmall, "CPU")

	// history
	if haveUsage {
		memMax := float64(usage.MemMax)
		if memMax <= 0 {
			memMax = float64(snap.MemTotalMB) * (1 << 20)
		}
		d.UsageChart, d.HaveUsage, d.NetChart, d.HaveNet, d.NetIn, d.NetOut = s.usageCharts(usage, d.Range, cpus, memMax, tr)
		var loads, cpu []float64
		for _, p := range lastDay(usage.Recent, now) {
			loads = append(loads, p.Load)
			cpu = append(cpu, math.Min(100, p.CPU/cpus))
		}
		d.CPUSpark = chart.Spark(cpu, "k1", tr("dash.cpu.spark"))
		d.LoadSpark = chart.Spark(loads, "k2", tr("dash.load.spark"))
	}

	// containers
	if snap.DockerStatus == sysinfo.OK {
		other := snap.ContainersTotal - snap.ContainersRunning - snap.ContainersStopped - snap.ContainersPaused
		sl := []chart.Slice{
			{Label: tr("dash.ct.running"), Value: float64(snap.ContainersRunning), Text: strconv.Itoa(snap.ContainersRunning), Class: "ok"},
			{Label: tr("dash.ct.stopped"), Value: float64(snap.ContainersStopped), Text: strconv.Itoa(snap.ContainersStopped), Class: "unknown"},
			{Label: tr("dash.ct.paused"), Value: float64(snap.ContainersPaused), Text: strconv.Itoa(snap.ContainersPaused), Class: "warn"},
		}
		if other > 0 {
			sl = append(sl, chart.Slice{Label: tr("dash.ct.other"), Value: float64(other), Text: strconv.Itoa(other), Class: "k6"})
		}
		d.Containers = chart.Donut(sl, strconv.Itoa(snap.ContainersTotal), tr("dash.ct.total"), tr("dash.docker"))
	}

	// traffic
	if s.ag != nil {
		ctx, cancel := s.agentCtx(r, 5*time.Second)
		tv, err := s.ag.Traffic(ctx)
		cancel()
		if err == nil {
			s.trafficCharts(&d, tv, r, tr)
		}
	}

	// security
	if n, hours, ok := failsByHour(s.cfg.AuthFailLog, now); ok {
		d.FailsKnown, d.Fails = true, n
		d.FailsSpark = chart.Spark(hours, "k4", tr("dash.sec.spark"))
	}
	if r.URL.Query().Get("part") == "live" { // the live refresh asks only for the parts that change
		s.renderPart(w, r, "dashlive", d)
		return
	}
	s.render(w, r, "dashboard", page{Title: tr("nav.dashboard"), Active: "dashboard", Data: d})
}

func levelOf(ratio, warn, bad float64) sysinfo.Status {
	switch {
	case ratio >= bad:
		return sysinfo.Bad
	case ratio >= warn:
		return sysinfo.Warn
	}
	return sysinfo.OK
}

func uptimeText(h int64, tr func(string, ...any) string) string {
	if h >= 48 {
		return tr("dash.uptime.days", h/24, h%24)
	}
	return tr("dash.uptime", h)
}

// lastDay keeps the points of the last 24 hours.
func lastDay(p []agent.UsagePoint, now time.Time) []agent.UsagePoint {
	cut := now.Add(-24 * time.Hour).Unix()
	i := sort.Search(len(p), func(i int) bool { return p[i].At >= cut })
	return p[i:]
}

// axisBytes is a short axis number for bytes: whole steps without ".0" (0, 256 KB, 1.5 MB). DASH-03.
func axisBytes(v float64) string {
	if v <= 0 || math.IsNaN(v) {
		return "0"
	}
	units := []string{"B", "KB", "MB", "GB", "TB"}
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	return strconv.FormatFloat(math.Round(v*10)/10, 'f', -1, 64) + " " + units[i]
}

// axisCount is a short axis number for counts (1.5k, 20k, 1.2M).
func axisCount(v float64) string {
	switch {
	case v >= 1e6:
		return strconv.FormatFloat(math.Round(v/1e5)/10, 'f', -1, 64) + "M"
	case v >= 1e4:
		return strconv.FormatFloat(math.Round(v/1e2)/10, 'f', -1, 64) + "k"
	}
	return strconv.FormatFloat(math.Round(v), 'f', -1, 64)
}

// rate formats bytes per second.
func rate(v float64) string {
	if v < 0 || math.IsNaN(v) {
		return "—"
	}
	return size(int64(v)) + "/s"
}

// usagePoints picks the points of the range: 24 hours of 5-minute points, 7 days of hours, or 31 days (CPU and
// network averaged per day, memory at its highest), with the time format of their labels.
func (s *Server) usagePoints(u agent.Usage, days int) ([]agent.UsagePoint, string) {
	loc := s.loc()
	now := s.now()
	var pts []agent.UsagePoint
	switch days {
	case 1:
		return lastDay(u.Recent, now), "15:04"
	case 7:
		cut := now.Add(-7 * 24 * time.Hour).Unix()
		for _, p := range u.Hours {
			if p.At >= cut {
				pts = append(pts, p)
			}
		}
		return pts, "02 Jan 15:00"
	}
	cut := now.Add(-31 * 24 * time.Hour).Unix()
	type acc struct {
		p    agent.UsagePoint
		n, k int
	}
	var byDay []acc
	for _, p := range u.Hours {
		if p.At < cut {
			continue
		}
		day := time.Unix(p.At, 0).In(loc).Format("2006-01-02")
		if n := len(byDay); n == 0 || time.Unix(byDay[n-1].p.At, 0).In(loc).Format("2006-01-02") != day {
			byDay = append(byDay, acc{p: agent.UsagePoint{At: p.At}})
		}
		a := &byDay[len(byDay)-1]
		a.p.CPU += p.CPU
		a.p.Mem = max(a.p.Mem, p.Mem)
		a.n++
		if p.Net {
			a.p.Rx += p.Rx
			a.p.Tx += p.Tx
			a.p.Net = true
			a.k++
		}
	}
	for _, a := range byDay {
		a.p.CPU /= float64(a.n)
		if a.k > 0 {
			a.p.Rx /= float64(a.k)
			a.p.Tx /= float64(a.k)
		}
		pts = append(pts, a.p)
	}
	return pts, "02 Jan"
}

// usageCharts draws CPU and memory (both in percent of the server, one axis) and the network over the range.
func (s *Server) usageCharts(u agent.Usage, days int, cpus, memMax float64, tr func(string, ...any) string) (usage template.HTML, haveUsage bool, net template.HTML, haveNet bool, in, out string) {
	loc := s.loc()
	pts, format := s.usagePoints(u, days)
	if len(pts) == 0 {
		return
	}
	labels := make([]string, len(pts))
	short := make([]string, len(pts))
	cpu := make([]float64, len(pts))
	mem := make([]float64, len(pts))
	rx := make([]float64, len(pts))
	tx := make([]float64, len(pts))
	for i, p := range pts {
		labels[i] = time.Unix(p.At, 0).In(loc).Format(format)
		short[i] = shortLabel(time.Unix(p.At, 0).In(loc), days)
		cpu[i] = math.Min(100, p.CPU/cpus)
		mem[i] = math.NaN()
		if memMax > 0 {
			mem[i] = math.Min(100, float64(p.Mem)*100/memMax)
		}
		rx[i], tx[i] = math.NaN(), math.NaN()
		if p.Net {
			rx[i], tx[i] = p.Rx, p.Tx
			haveNet = true
		}
	}
	pct := func(v float64) string { return strconv.FormatFloat(v, 'f', 1, 64) + "%" }
	usage = chart.Line{Labels: labels, Short: short, Max: 100, Unit: "%", Area: true, Aria: tr("dash.hist.title"),
		Series: []chart.Series{{Name: "CPU", Class: "k1", Values: cpu, Format: pct}, {Name: tr("dash.memory"), Class: "k3", Values: mem, Format: pct}}}.Draw()
	haveUsage = true
	if haveNet {
		net = chart.Line{Labels: labels, Short: short, Area: true, Aria: tr("dash.net.title"), Binary: true, AxisFn: func(v float64) string {
			if v <= 0 {
				return "0"
			}
			return axisBytes(v) + "/s"
		}, Ticks: 4, Width: 640,
			Series: []chart.Series{{Name: tr("dash.net.in"), Class: "k1", Values: rx, Format: rate}, {Name: tr("dash.net.out"), Class: "k2", Values: tx, Format: rate}}}.Draw()
		for i := len(pts) - 1; i >= 0; i-- {
			if pts[i].Net {
				in, out = rate(pts[i].Rx), rate(pts[i].Tx)
				break
			}
		}
	}
	return
}

func delta(today, yday int, tr func(string, ...any) string) kpi {
	k := kpi{Value: strconv.Itoa(today)}
	switch {
	case yday == 0 && today == 0:
	case yday == 0:
		k.Delta, k.Up = tr("dash.tr.new"), true
	default:
		p := int(math.Round(float64(today-yday) * 100 / float64(yday)))
		k.Delta = tr("dash.tr.vs", strconv.Itoa(p)+"%")
		if p > 0 {
			k.Delta = tr("dash.tr.vs", "+"+strconv.Itoa(p)+"%")
		}
		k.Up, k.Down = p > 0, p < 0
	}
	return k
}

// trafficCharts fills the visits part: requests by hour (24 h), today against yesterday, top websites and answers.
func (s *Server) trafficCharts(d *dashData, tv agent.Traffic, r *http.Request, tr func(string, ...any) string) {
	d.TrafficOn, d.TrafficLive = true, tv.Active
	loc := s.loc()
	labels := make([]string, len(tv.Hours))
	vals := make([]float64, len(tv.Hours))
	for i, h := range tv.Hours {
		labels[i] = time.Unix(h.At, 0).In(loc).Format("15:00")
		vals[i] = float64(h.Requests)
	}
	count := func(v float64) string { return strconv.Itoa(int(v)) }
	d.TrafficChart = chart.Line{Labels: labels, Area: true, Aria: tr("dash.tr.chart"), AxisFn: axisCount, Ticks: 6, Width: 440,
		Series: []chart.Series{{Name: tr("met.requests"), Class: "k1", Values: vals, Format: count}}}.Draw()
	d.Requests = delta(tv.Today.Requests, tv.Yesterday.Requests, tr)
	d.Visitors = delta(tv.Today.Visitors, tv.Yesterday.Visitors, tr)
	e, ey := tv.Today.S4+tv.Today.S5, tv.Yesterday.S4+tv.Yesterday.S5
	d.Errors = delta(e, ey, tr)
	d.Errors.Up, d.Errors.Down = d.Errors.Down, d.Errors.Up // fewer errors is the good direction
	d.Bandwidth = size(tv.Today.Bytes)
	d.GeoOn, d.GeoMonth = tv.Geo.On, tv.Geo.Month
	d.Countries = countryChart(tv.Countries, s.lang(r), tr)

	names := map[string]string{}
	if s.ag != nil {
		ctx, cancel := s.agentCtx(r, 5*time.Second)
		if list, err := s.ag.Sites(ctx); err == nil {
			for _, x := range list {
				names[x.ID] = x.Domain
			}
		}
		cancel()
	}
	var sl []chart.Slice
	rest := 0
	for i, x := range tv.Sites {
		if x.Today.Requests <= 0 {
			continue
		}
		if i >= topSites {
			rest += x.Today.Requests
			continue
		}
		name := names[x.ID]
		if name == "" {
			name = x.ID
		}
		sl = append(sl, chart.Slice{Label: name, Value: float64(x.Today.Requests), Text: strconv.Itoa(x.Today.Requests), Class: "k" + strconv.Itoa(len(sl)+1)})
	}
	if rest > 0 {
		sl = append(sl, chart.Slice{Label: tr("dash.tr.other"), Value: float64(rest), Text: strconv.Itoa(rest), Class: "k6"})
	}
	d.TopSites = chart.Donut(sl, strconv.Itoa(len(tv.Sites)), tr("dash.tr.sites"), tr("dash.tr.top"))
	t := tv.Today
	d.Answers = chart.Donut([]chart.Slice{
		{Label: tr("dash.ans.2"), Value: float64(t.S2), Text: strconv.Itoa(t.S2), Class: "ok"},
		{Label: tr("dash.ans.3"), Value: float64(t.S3), Text: strconv.Itoa(t.S3), Class: "k3"},
		{Label: tr("dash.ans.4"), Value: float64(t.S4), Text: strconv.Itoa(t.S4), Class: "warn"},
		{Label: tr("dash.ans.5"), Value: float64(t.S5), Text: strconv.Itoa(t.S5), Class: "bad"},
	}, strconv.Itoa(t.S2+t.S3+t.S4+t.S5), tr("met.requests"), tr("dash.ans.title"))
}

// failsByHour counts the failed panel sign-ins of the last 24 hours, by hour (oldest first), from the fail2ban log
// (SRV-01). A missing file is "no failures" only when the log is configured; no log configured = unknown.
func failsByHour(path string, now time.Time) (int, []float64, bool) {
	if path == "" {
		return 0, nil, false
	}
	hours := make([]float64, 24)
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, hours, true
		}
		return 0, nil, false
	}
	defer f.Close()
	top := now.Truncate(time.Hour)
	n := 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		ts, _, _ := strings.Cut(sc.Text(), " ")
		t, err := time.Parse(time.RFC3339, ts)
		if err != nil || t.After(now) || now.Sub(t) >= 24*time.Hour {
			continue
		}
		i := 23 - int(top.Sub(t.Truncate(time.Hour))/time.Hour)
		if i >= 0 && i < 24 {
			hours[i]++
			n++
		}
	}
	return n, hours, true
}

// dashDisk is the disk donut, loaded after the page (the walk of the disk can take seconds).
func (s *Server) dashDisk(w http.ResponseWriter, r *http.Request) {
	lang := s.lang(r)
	tr := func(k string, a ...any) string { return s.tr.T(lang, k, a...) }
	var out struct {
		Donut template.HTML
		Err   bool
	}
	if s.ag == nil {
		out.Err = true
	} else {
		ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
		sd, err := s.ag.ServerDisk(ctx)
		cancel()
		if err != nil || sd.DiskBytes <= 0 {
			out.Err = true
		} else {
			var sites, docker int64
			for _, x := range sd.Sites {
				sites += x.Bytes
			}
			for _, x := range sd.Docker {
				docker += x.Bytes
			}
			other := sd.UsedBytes - sites - docker - sd.Trash
			sl := []chart.Slice{
				{Label: tr("dash.disk.sites"), Value: float64(sites), Text: size(sites), Class: "k1"},
				{Label: tr("dash.disk.docker"), Value: float64(docker), Text: size(docker), Class: "k3"},
				{Label: tr("dash.disk.trash"), Value: float64(sd.Trash), Text: size(sd.Trash), Class: "k2"},
				{Label: tr("dash.disk.system"), Value: float64(max(other, 0)), Text: size(max(other, 0)), Class: "k5"},
				{Label: tr("dash.disk.free"), Value: float64(sd.FreeBytes), Text: size(sd.FreeBytes), Class: "k6"},
			}
			out.Donut = chart.Donut(sl, strconv.Itoa(pctOf(sd.UsedBytes, sd.DiskBytes))+"%", tr("dash.disk.used"), tr("dash.disk"))
		}
	}
	s.renderPart(w, r, "dashdisk", out)
}

// siteCharts draws a website's statistics: visitors and requests per day (or hour for one day), the answers by
// class, and its CPU (percent of the server) and memory over the range.
func (s *Server) siteCharts(d *metricsData, v agent.Metrics, u *agent.Usage, tr func(string, ...any) string) {
	count := func(f float64) string { return strconv.Itoa(int(f)) }
	if v.Range == 1 {
		labels := make([]string, 24)
		req := make([]float64, 24)
		for h, n := range v.Hours {
			labels[h] = d.Hours[h].Label
			req[h] = float64(n)
		}
		d.TimeChart = chart.Line{Labels: labels, Area: true, AxisFn: axisCount, Aria: tr("met.hours"),
			Series: []chart.Series{{Name: tr("met.requests"), Class: "k1", Values: req, Format: count}}}.Draw()
	} else {
		labels := make([]string, len(v.Days))
		req := make([]float64, len(v.Days))
		vis := make([]float64, len(v.Days))
		for i, x := range v.Days {
			if t, err := time.Parse("2006-01-02", x.Day); err == nil {
				labels[i] = t.Format("02 Jan")
			} else {
				labels[i] = x.Day
			}
			req[i], vis[i] = float64(x.Requests), float64(x.Visitors)
		}
		d.TimeChart = chart.Line{Labels: labels, Area: true, AxisFn: axisCount, Aria: tr("met.days"),
			Series: []chart.Series{{Name: tr("met.requests"), Class: "k1", Values: req, Format: count}, {Name: tr("met.visitors"), Class: "k3", Values: vis, Format: count}}}.Draw()
		d.TwoSeries = true
	}
	hl := make([]string, 24)
	hc := make([]int, 24)
	for h, n := range v.Hours {
		hl[h], hc[h] = d.Hours[h].Label, n
	}
	d.HourStrip = chart.Hours(hc, hl, tr("met.requests"), tr("met.hours"))
	t := v.Total
	d.Answers = chart.Donut([]chart.Slice{
		{Label: tr("dash.ans.2"), Value: float64(t.S2), Text: strconv.Itoa(t.S2), Class: "ok"},
		{Label: tr("dash.ans.3"), Value: float64(t.S3), Text: strconv.Itoa(t.S3), Class: "k3"},
		{Label: tr("dash.ans.4"), Value: float64(t.S4), Text: strconv.Itoa(t.S4), Class: "warn"},
		{Label: tr("dash.ans.5"), Value: float64(t.S5), Text: strconv.Itoa(t.S5), Class: "bad"},
	}, strconv.Itoa(t.S2+t.S3+t.S4+t.S5), tr("met.requests"), tr("dash.ans.title"))
	people := t.Requests - t.Bots
	d.Bots = chart.Donut([]chart.Slice{
		{Label: tr("met.people"), Value: float64(max(people, 0)), Text: strconv.Itoa(max(people, 0)), Class: "k1"},
		{Label: tr("met.botsname"), Value: float64(t.Bots), Text: strconv.Itoa(t.Bots), Class: "k6"},
	}, strconv.Itoa(t.Requests), tr("met.requests"), tr("met.bots.title"))
	if u == nil {
		return
	}
	pts, format := s.usagePoints(*u, v.Range)
	if len(pts) == 0 {
		return
	}
	cpus := float64(max(u.CPUs, 1))
	labels := make([]string, len(pts))
	short := make([]string, len(pts))
	cpu := make([]float64, len(pts))
	mem := make([]float64, len(pts))
	for i, p := range pts {
		labels[i] = time.Unix(p.At, 0).In(s.loc()).Format(format)
		short[i] = shortLabel(time.Unix(p.At, 0).In(s.loc()), v.Range)
		cpu[i] = math.Min(100, p.CPU/cpus)
		mem[i] = float64(p.Mem)
	}
	pct := func(v float64) string { return strconv.FormatFloat(v, 'f', 1, 64) + "%" }
	d.CPUChart = chart.Line{Labels: labels, Max: 100, Unit: "%", Area: true, Ticks: 4, Width: 480, Short: short, Aria: "CPU",
		Series: []chart.Series{{Name: "CPU", Class: "k1", Values: cpu, Format: pct}}}.Draw()
	top := 0.0
	if u.MemMax > 0 {
		top = float64(u.MemMax)
	}
	d.MemChart = chart.Line{Labels: labels, Max: top, Area: true, Ticks: 4, Width: 480, Short: short, AxisFn: axisBytes, Binary: true, Aria: tr("use.mem"),
		Series: []chart.Series{{Name: tr("use.mem"), Class: "k3", Values: mem, Format: func(v float64) string { return size(int64(v)) }}}}.Draw()
}

// shortLabel is the axis label of a point: the time for one day, the date for longer ranges (the hover keeps both).
func shortLabel(t time.Time, days int) string {
	if days == 1 {
		return t.Format("15:04")
	}
	return t.Format("02 Jan")
}
