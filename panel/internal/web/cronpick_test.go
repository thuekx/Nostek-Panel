package web

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/thuekx/nostek-panel/panel/internal/agent"
)

func TestCronFromForm(t *testing.T) {
	for _, c := range []struct {
		form url.Values
		want string
		ok   bool
	}{
		{url.Values{"schedule": {" 0 3-5 * * * "}}, "0 3-5 * * *", true}, // older form or program: as typed
		{url.Values{"every": {"minutes"}, "n_min": {"1"}}, "* * * * *", true},
		{url.Values{"every": {"minutes"}, "n_min": {"15"}}, "*/15 * * * *", true},
		{url.Values{"every": {"minutes"}, "n_min": {"7"}}, "", false},
		{url.Values{"every": {"hours"}, "n_hour": {"1"}, "minute": {"30"}}, "30 * * * *", true},
		{url.Values{"every": {"hours"}, "n_hour": {"6"}, "minute": {"0"}}, "0 */6 * * *", true},
		{url.Values{"every": {"hours"}, "n_hour": {"5"}, "minute": {"0"}}, "", false},
		{url.Values{"every": {"hours"}, "n_hour": {"2"}, "minute": {"60"}}, "", false},
		{url.Values{"every": {"daily"}, "hour": {"3"}, "minute": {"5"}}, "5 3 * * *", true},
		{url.Values{"every": {"daily"}, "hour": {"24"}, "minute": {"0"}}, "", false},
		{url.Values{"every": {"weekly"}, "hour": {"7"}, "minute": {"30"}, "day": {"3", "1", "3"}}, "30 7 * * 1,3", true},
		{url.Values{"every": {"weekly"}, "hour": {"7"}, "minute": {"30"}}, "", false},
		{url.Values{"every": {"weekly"}, "hour": {"7"}, "minute": {"30"}, "day": {"7"}}, "", false},
		{url.Values{"every": {"monthly"}, "hour": {"23"}, "minute": {"59"}, "date": {"31"}}, "59 23 31 * *", true},
		{url.Values{"every": {"monthly"}, "hour": {"23"}, "minute": {"59"}, "date": {"0"}}, "", false},
		{url.Values{"every": {"custom"}, "schedule": {" @daily "}}, "@daily", true},
		{url.Values{"every": {"custom"}, "schedule": {"  "}}, "", false},
		{url.Values{"every": {"yearly"}}, "", false},
	} {
		got, ok := cronFromForm(c.form)
		if got != c.want || ok != c.ok {
			t.Errorf("%v: %q %v, want %q %v", c.form, got, ok, c.want, c.ok)
		}
	}
}

func TestCronParsePick(t *testing.T) {
	for _, c := range []struct {
		expr, every string
		n           int
	}{
		{"* * * * *", "minutes", 1}, {"*/5 * * * *", "minutes", 5}, {"*/7 * * * *", "custom", 0},
		{"@hourly", "hours", 1}, {"15 */4 * * *", "hours", 4}, {"0 */5 * * *", "custom", 0},
		{"@daily", "daily", 0}, {"5 3 * * *", "daily", 0}, {"0 3 * * 7,1", "weekly", 0}, {"0 3 1 * *", "monthly", 0},
		{"0 3-5 * * *", "custom", 0}, {"0 3 * 2 *", "custom", 0}, {"0 3 1 * 1", "custom", 0}, {"bad", "custom", 0},
	} {
		p := cronParsePick(c.expr)
		if p.Every != c.every || (c.n > 0 && p.N != c.n) {
			t.Errorf("%q: %+v", c.expr, p)
		}
		if p.Every == "custom" {
			continue
		}
		// What the picker shows saves back to the same schedule.
		f := url.Values{"every": {p.Every}, "n_min": {strconv.Itoa(p.N)}, "n_hour": {strconv.Itoa(p.N)}, "minute": {strconv.Itoa(p.Minute)}, "hour": {strconv.Itoa(p.Hour)}, "date": {strconv.Itoa(p.Date)}}
		for _, d := range p.Days {
			f.Add("day", strconv.Itoa(d))
		}
		back, ok := cronFromForm(f)
		if !ok || cronParsePick(back).Expr == "" || !samePick(cronParsePick(back), p) {
			t.Errorf("%q -> %q %v", c.expr, back, ok)
		}
	}
	if p := cronParsePick("0 3 * * 7,1"); !slices.Equal(p.Days, []int{0, 1}) || p.Time != "03:00" {
		t.Errorf("weekly: %+v", p)
	}
}

func samePick(a, b cronPick) bool {
	return a.Every == b.Every && a.N == b.N && a.Minute == b.Minute && a.Time == b.Time && a.Date == b.Date && slices.Equal(a.Days, b.Days)
}

func TestCronPickPage(t *testing.T) {
	e := newEnv(t)
	f := e.withAgent()
	e.setupAdmin(e.c, "admin@example.test")
	f.cron = agent.Cron{Supported: true, Where: "php", Max: 20, Jobs: []agent.CronJob{
		{ID: "abc123", Schedule: "*/5 * * * *", Command: "php a.php"},
		{ID: "def456", Schedule: "0 3 * * 1,3", Command: "php b.php"},
		{ID: "ghi789", Schedule: "0 3-5 * * *", Command: "php c.php"}}}
	for _, lang := range []string{"id", "en"} {
		e.c.PostForm(e.ts.URL+"/lang", url.Values{"lang": {lang}})
		code, body, _ := e.get(e.c, "/cron/voltix-id")
		if code != 200 || missingKey.MatchString(body) || strings.Contains(body, "%!") {
			t.Errorf("%s: %d %v", lang, code, missingKey.FindString(body))
		}
	}
	_, body, _ := e.get(e.c, "/cron/voltix-id")
	for _, want := range []string{"<h2>Every 5 minutes</h2>", "<h2>Every Monday, Wednesday at 03:00</h2>", "<h2><code>0 3-5 * * *</code></h2>",
		`<option value="weekly" selected>`, `<option value="custom" selected>`, `name="schedule" value="0 3-5 * * *"`,
		`data-cronpick`, "WIB time (Asia/Jakarta)", `data-minutes="Every %d minutes"`} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	n := len(f.cronCalls)
	form := url.Values{"op": {"add"}, "every": {"weekly"}, "hour": {"7"}, "minute": {"30"}, "day": {"1", "5"}, "command": {"php d.php"}, "schedule": {"ignored"}}
	if code, _, h := e.post(e.c, "/cron/voltix-id", form, "/cron/voltix-id"); code != 303 || len(f.cronCalls) != n+1 || !strings.Contains(f.cronCalls[n], `"schedule":"30 7 * * 1,5"`) {
		t.Errorf("weekly add: %d %s %v", code, h.Get("Location"), f.cronCalls)
	}
	n = len(f.cronCalls)
	form = url.Values{"op": {"edit"}, "id": {"abc123"}, "every": {"weekly"}, "hour": {"7"}, "minute": {"30"}, "command": {"php d.php"}}
	if code, _, h := e.post(e.c, "/cron/voltix-id", form, "/cron/voltix-id"); code != 303 || !strings.Contains(h.Get("Location"), "err=") || len(f.cronCalls) != n {
		t.Errorf("weekly without a day: %d %s", code, h.Get("Location"))
	}
}
