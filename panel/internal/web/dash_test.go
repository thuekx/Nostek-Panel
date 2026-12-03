package web

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/thuekx/docker-panel-VPS/panel/internal/agent"
)

// DASH-02: the dashboard's gauges, history, traffic and security, the live part and the disk part.
func TestDashboard(t *testing.T) {
	e := newEnv(t)
	f := e.withAgent()
	e.setupAdmin(e.c, "admin@example.test")
	now := e.clock
	var recent []agent.UsagePoint
	for i := 12; i >= 0; i-- {
		recent = append(recent, agent.UsagePoint{At: now.Add(-time.Duration(i) * 5 * time.Minute).Unix(), CPU: 150, Mem: 2 << 30, Disk: 41, Load: 1.25, Rx: 2048, Tx: 1024, Net: i < 6})
	}
	f.usage = agent.Usage{CPUs: 2, MemMax: 4 << 30, Recent: recent, Hours: []agent.UsagePoint{
		{At: now.Add(-2 * time.Hour).Truncate(time.Hour).Unix(), CPU: 50, Mem: 1 << 30, Load: 0.5},
		{At: now.Add(-26 * time.Hour).Truncate(time.Hour).Unix(), CPU: 20, Mem: 1 << 30, Load: 0.5, Rx: 100, Net: true},
	}}
	hours := make([]agent.TrafficHour, 24)
	for i := range hours {
		hours[i] = agent.TrafficHour{At: now.Truncate(time.Hour).Add(time.Duration(i-23) * time.Hour).Unix(), Requests: i}
	}
	f.traffic = &agent.Traffic{Active: true, Hours: hours,
		Today:     agent.StatDay{Requests: 120, Visitors: 30, Bytes: 5 << 20, S2: 100, S3: 10, S4: 8, S5: 2},
		Yesterday: agent.StatDay{Requests: 100, Visitors: 40, S4: 20},
		Sites: []agent.TrafficSite{
			{ID: "voltix-id", Today: agent.StatDay{Requests: 90}}, {ID: "b<i>", Today: agent.StatDay{Requests: 10}}, {ID: "c", Today: agent.StatDay{Requests: 8}},
			{ID: "d", Today: agent.StatDay{Requests: 6}}, {ID: "e", Today: agent.StatDay{Requests: 4}}, {ID: "f<script>", Today: agent.StatDay{Requests: 2}}, {ID: "g", Today: agent.StatDay{}},
		},
		Geo:       agent.GeoStatus{On: true, Month: "2026-12"},
		Countries: []agent.StatCount{{Key: "ID", N: 20}, {Key: "SG", N: 3}, {Key: "-", N: 2}, {Key: "US", N: 1}, {Key: "DE", N: 1}, {Key: "JP", N: 1}, {Key: "FR", N: 1}, {Key: "<b>", N: 1}}}
	fails := filepath.Join(t.TempDir(), "auth-fail.log")
	e.srv.cfg.AuthFailLog = fails
	var lines strings.Builder
	for _, ago := range []time.Duration{time.Minute, 2 * time.Hour, 3 * time.Hour, 30 * time.Hour} {
		fmt.Fprintf(&lines, "%s nostek-auth fail ip=203.0.113.9 service=panel\n", now.Add(-ago).UTC().Format(time.RFC3339))
	}
	lines.WriteString("garbage line\n")
	if err := os.WriteFile(fails, []byte(lines.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	code, body, h := e.get(e.c, "/")
	if code != 200 || strings.Contains(h.Get("Content-Security-Policy"), "unsafe-inline") {
		t.Fatalf("dashboard %d", code)
	}
	for _, want := range []string{
		"test-host", "Up 2 h", "Asia/Jakarta", `data-live="/?part=live&amp;range=1"`, `data-load="/dash/disk"`,
		`class="ch ch-gauge st-ok" viewBox="0 0 120 74" role="img" aria-label="CPU"`, `>75%<`, // 150% of one CPU on 2 CPUs
		`aria-label="Memory"`, `>2.9 GB / 3.8 GB<`, // meminfo of the test env
		`CPU and memory`, `CPU: 75.0%`, `Memory: 50.0%`, // hover text of a point
		`Network`, `In <b>2.0 KB/s</b>`, `Out <b>1.0 KB/s</b>`,
		`>0.50<`, `>0.40<`, `>0.30<`, "1 of 100 processes running",
		"Visits to all websites, today", `>120<`, "&#43;20% vs yesterday", "-25% vs yesterday", "5.0 MB",
		`voltix.id`, `Other websites`, `>90<`, "b&lt;i&gt;", "2xx OK", "5xx server error",
		"Failed panel sign-ins, 24 hours", `>3<`, "Requests per hour, last 24 hours",
		"Visitors by country", "\U0001F1EE\U0001F1E9 Indonesia", "\U0001F1F8\U0001F1EC Singapore", "Other countries", `>30<`, "DB-IP.com", "CC BY 4.0", "2026-12",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard lacks %q", want)
		}
	}
	if strings.Contains(body, "b<i>") {
		t.Fatal("website id not escaped")
	}
	if strings.Contains(body, `style="`) {
		t.Error("style attribute on the dashboard breaks the CSP")
	}
	// errors fell from 20 to 10: the good direction is marked up
	if !strings.Contains(body, `<em class="up">-50% vs yesterday</em>`) {
		t.Error("fewer errors not marked as good")
	}

	// the live part: only the parts that change, no layout
	code, part, _ := e.get(e.c, "/?part=live&range=7")
	if code != 200 || strings.Contains(part, "<html") || !strings.Contains(part, `CPU and memory`) || !strings.Contains(part, `aria-current="page" href="/?range=7"`) {
		t.Errorf("live part %d", code)
	}
	if !strings.Contains(part, "Data from ") {
		t.Error("live part without its time")
	}

	// the countries in Indonesian, unknown codes counted as unknown (never shown as a code)
	e.c.PostForm(e.ts.URL+"/lang", url.Values{"lang": {"id"}})
	_, body, _ = e.get(e.c, "/")
	for _, want := range []string{"Pengunjung per negara", "Singapura", "Negara lain", "Tidak diketahui"} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard (id) lacks %q", want)
		}
	}
	e.c.PostForm(e.ts.URL+"/lang", url.Values{"lang": {"en"}})
	// no country database yet: a plain note, no ring
	f.traffic.Geo = agent.GeoStatus{}
	_, body, _ = e.get(e.c, "/")
	if !strings.Contains(body, "The country list is not on the server yet") || strings.Contains(body, "DB-IP.com") {
		t.Error("missing country database not explained")
	}

	// a stale CPU sample is grey, never green
	f.usage.Recent = f.usage.Recent[:1]
	_, body, _ = e.get(e.c, "/")
	if !strings.Contains(body, `class="ch ch-gauge st-unknown" viewBox="0 0 120 74" role="img" aria-label="CPU"`) || !strings.Contains(body, "Old sample") {
		t.Error("stale CPU sample not marked")
	}
	// the agent down: no traffic numbers, a plain note; no samples: a plain note
	f.traffic = nil
	f.usage = agent.Usage{}
	_, body, _ = e.get(e.c, "/")
	for _, want := range []string{"The visits could not be read", "No samples yet", `st-unknown" viewBox="0 0 120 74" role="img" aria-label="CPU"`} {
		if !strings.Contains(body, want) {
			t.Errorf("degraded dashboard lacks %q", want)
		}
	}
	// 31 days: one point per day
	f.usage.Hours = []agent.UsagePoint{{At: now.Add(-50 * time.Hour).Unix(), CPU: 40, Net: true, Rx: 10}, {At: now.Add(-49 * time.Hour).Unix(), CPU: 20}}
	_, body, _ = e.get(e.c, "/?range=31")
	if !strings.Contains(body, `aria-current="page" href="/?range=31"`) || strings.Count(body, `class="ch-hit"`) < 1 {
		t.Error("31-day range")
	}
}

func TestDashboardDisk(t *testing.T) {
	e := newEnv(t)
	e.withAgent()
	e.setupAdmin(e.c, "admin@example.test")
	code, body, _ := e.get(e.c, "/dash/disk")
	if code != 200 || strings.Contains(body, "<html") {
		t.Fatalf("disk part %d", code)
	}
	if !strings.Contains(body, "ch-donut") && !strings.Contains(body, "could not be measured") {
		t.Errorf("disk part: %s", body)
	}
	c := e.client()
	if code, _, _ := e.get(c, "/dash/disk"); code == 200 {
		t.Error("disk part without sign-in")
	}
}

func TestFailsByHour(t *testing.T) {
	if _, _, ok := failsByHour("", time.Now()); ok {
		t.Error("no log configured is unknown")
	}
	n, h, ok := failsByHour(filepath.Join(t.TempDir(), "none"), time.Now())
	if !ok || n != 0 || len(h) != 24 {
		t.Error("a missing log file is no failures")
	}
}

// DASH-02: a website's statistics show charts, with each chart's numbers also as a table.
func TestSiteCharts(t *testing.T) {
	e := newEnv(t)
	f := e.withAgent()
	e.setupAdmin(e.c, "admin@example.test")
	f.usage = agent.Usage{CPUs: 2, MemMax: 1 << 30, Recent: []agent.UsagePoint{
		{At: e.clock.Add(-10 * time.Minute).Unix(), CPU: 50, Mem: 256 << 20}, {At: e.clock.Add(-5 * time.Minute).Unix(), CPU: 100, Mem: 512 << 20}},
		Hours: []agent.UsagePoint{{At: e.clock.Add(-2 * time.Hour).Unix(), CPU: 50, Mem: 512 << 20}}}
	f.metrics.Geo = agent.GeoStatus{On: true}
	f.metrics.Countries = []agent.StatCount{{Key: "ID", N: 4}, {Key: "NL", N: 1}}
	for _, days := range []string{"1", "7"} {
		code, body, _ := e.get(e.c, "/metrics/voltix-id?days="+days)
		if code != 200 {
			t.Fatalf("statistics %d", code)
		}
		for _, want := range []string{`class="ch ch-line"`, `class="ch ch-hours"`, "Answers in this period", "People and bots", "Show as a table", `aria-label="CPU"`, "CPU: 50.0%", "Memory: 512.0 MB", "in percent of the whole server", "Visitors by country", "Netherlands", "DB-IP.com"} {
			if days == "7" && strings.HasPrefix(want, "CPU: ") {
				continue // the 7-day view uses hourly points
			}
			if !strings.Contains(body, want) {
				t.Errorf("days=%s: statistics lack %q", days, want)
			}
		}
		if strings.Contains(body, `style="`) {
			t.Error("style attribute breaks the CSP")
		}
	}
}

func TestFlag(t *testing.T) {
	for cc, want := range map[string]string{"ID": "\U0001F1EE\U0001F1E9", "id": "", "-": "", "IDN": "", "A1": ""} {
		if got := flag(cc); got != want {
			t.Errorf("flag(%q) = %q", cc, got)
		}
	}
	if countryName("id", "DE") != "Jerman" || countryName("en", "DE") != "Germany" || countryName("en", "QQ") != "QQ" {
		t.Error("country names")
	}
	if countryChart(nil, "en", func(k string, a ...any) string { return k }) != "" {
		t.Error("no visitors draws no ring")
	}
}
