package web

// Schedule picker for cron jobs (CRON-02): the Cron page asks "how often" with plain choices (every N minutes,
// every N hours at a minute, daily, weekly on chosen days, monthly on a date, all at an hour and minute in WIB) and turns the
// choice into the five cron fields the agent keeps. A schedule the picker cannot show (ranges, several hours, a
// month) stays a custom schedule with its five fields, so nothing written before is lost. Without JavaScript all
// choices are shown and the server reads only the ones of the chosen kind.

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
)

var (
	cronMinuteSteps = []int{1, 2, 3, 5, 10, 15, 20, 30}
	cronHourSteps   = []int{1, 2, 3, 4, 6, 8, 12}
	cronWeekdays    = []int{1, 2, 3, 4, 5, 6, 0} // Monday first, as people in Indonesia read a week
	cronPickAliases = map[string]string{"@hourly": "0 * * * *", "@daily": "0 0 * * *", "@midnight": "0 0 * * *",
		"@weekly": "0 0 * * 0", "@monthly": "0 0 1 * *"}
)

// cronPick is one schedule as the picker shows it.
type cronPick struct {
	Every  string // minutes, hours, daily, weekly, monthly, custom
	N      int    // minutes or hours between runs
	Minute int    // minute of the hour
	Hour   int    // hour of the day in WIB (daily, weekly, monthly)
	Time   string // Hour:Minute as HH:MM, for the plain words
	Days   []int  // weekly: 0 = Sunday … 6 = Saturday
	Date   int    // monthly: 1..31
	Expr   string // the five fields (custom, and the original of any other kind)
}

// cronPickDefault is what the form for a new job starts with.
func cronPickDefault() cronPick {
	return cronPick{Every: "minutes", N: 5, Hour: 3, Time: "03:00", Days: []int{1}, Date: 1, Expr: "*/5 * * * *"}
}

func cronNum(s string, lo, hi int) (int, bool) {
	if s == "" || len(s) > 2 {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	return n, err == nil && n >= lo && n <= hi
}

// cronParsePick reads a schedule into the picker; anything it cannot show is custom.
func cronParsePick(expr string) cronPick {
	p := cronPickDefault()
	p.Every, p.Expr = "custom", strings.TrimSpace(expr)
	s := p.Expr
	if a, ok := cronPickAliases[strings.ToLower(s)]; ok {
		s = a
	}
	f := strings.Fields(s)
	if len(f) != 5 || f[3] != "*" {
		return p
	}
	mi, ho, dom, dow := f[0], f[1], f[2], f[4]
	if dom == "*" && dow == "*" {
		if ho == "*" {
			if mi == "*" {
				p.Every, p.N = "minutes", 1
				return p
			}
			if n, ok := strings.CutPrefix(mi, "*/"); ok {
				if k, ok := cronNum(n, 1, 59); ok && slices.Contains(cronMinuteSteps, k) {
					p.Every, p.N = "minutes", k
				}
				return p
			}
		}
		m, ok := cronNum(mi, 0, 59)
		if !ok {
			return p
		}
		if ho == "*" {
			p.Every, p.N, p.Minute = "hours", 1, m
			return p
		}
		if n, ok := strings.CutPrefix(ho, "*/"); ok {
			if k, ok := cronNum(n, 1, 23); ok && slices.Contains(cronHourSteps, k) {
				p.Every, p.N, p.Minute = "hours", k, m
			}
			return p
		}
	}
	m, ok1 := cronNum(mi, 0, 59)
	h, ok2 := cronNum(ho, 0, 23)
	if !ok1 || !ok2 {
		return p
	}
	at := strconv.Itoa(100 + h)[1:] + ":" + strconv.Itoa(100 + m)[1:]
	p.Hour, p.Minute = h, m
	switch {
	case dom == "*" && dow == "*":
		p.Every, p.Time = "daily", at
	case dom == "*":
		var days []int
		for _, d := range strings.Split(dow, ",") {
			k, ok := cronNum(d, 0, 7)
			if !ok {
				return p
			}
			if k == 7 {
				k = 0
			}
			if !slices.Contains(days, k) {
				days = append(days, k)
			}
		}
		slices.Sort(days)
		p.Every, p.Time, p.Days = "weekly", at, days
	case dow == "*":
		d, ok := cronNum(dom, 1, 31)
		if !ok {
			return p
		}
		p.Every, p.Time, p.Date = "monthly", at, d
	}
	return p
}

// cronFromForm turns the picker's fields into five cron fields. A form without "every" (an older page or a
// program) sends the schedule as it is; the agent checks it either way.
func cronFromForm(f url.Values) (string, bool) {
	sched := strings.TrimSpace(f.Get("schedule"))
	every := f.Get("every")
	if every == "" || every == "custom" {
		return sched, every == "" || sched != ""
	}
	at := func() (int, int, bool) {
		h, ok1 := cronNum(f.Get("hour"), 0, 23)
		m, ok2 := cronNum(f.Get("minute"), 0, 59)
		return h, m, ok1 && ok2
	}
	switch every {
	case "minutes":
		n, ok := cronNum(f.Get("n_min"), 1, 59)
		if !ok || !slices.Contains(cronMinuteSteps, n) {
			return "", false
		}
		if n == 1 {
			return "* * * * *", true
		}
		return "*/" + strconv.Itoa(n) + " * * * *", true
	case "hours":
		n, ok1 := cronNum(f.Get("n_hour"), 1, 23)
		m, ok2 := cronNum(f.Get("minute"), 0, 59)
		if !ok1 || !ok2 || !slices.Contains(cronHourSteps, n) {
			return "", false
		}
		if n == 1 {
			return strconv.Itoa(m) + " * * * *", true
		}
		return strconv.Itoa(m) + " */" + strconv.Itoa(n) + " * * *", true
	case "daily", "weekly", "monthly":
		h, m, ok := at()
		if !ok {
			return "", false
		}
		base := strconv.Itoa(m) + " " + strconv.Itoa(h) + " "
		switch every {
		case "daily":
			return base + "* * *", true
		case "monthly":
			d, ok := cronNum(f.Get("date"), 1, 31)
			if !ok {
				return "", false
			}
			return base + strconv.Itoa(d) + " * *", true
		}
		var days []int
		for _, v := range f["day"] {
			k, ok := cronNum(v, 0, 6)
			if !ok {
				return "", false
			}
			if !slices.Contains(days, k) {
				days = append(days, k)
			}
		}
		if len(days) == 0 {
			return "", false
		}
		slices.Sort(days)
		parts := make([]string, len(days))
		for i, d := range days {
			parts[i] = strconv.Itoa(d)
		}
		return base + "* * " + strings.Join(parts, ","), true
	}
	return "", false
}

// cronSay is the schedule in plain words (a custom schedule names its five fields).
func (s *Server) cronSay(l string, p cronPick) string {
	T := func(k string, a ...any) string { return s.tr.T(l, k, a...) }
	switch p.Every {
	case "minutes":
		if p.N == 1 {
			return T("cron.say.minute")
		}
		return T("cron.say.minutes", p.N)
	case "hours":
		if p.N == 1 {
			return T("cron.say.hourly", p.Minute)
		}
		return T("cron.say.hours", p.N, p.Minute)
	case "daily":
		return T("cron.say.daily", p.Time)
	case "weekly":
		var names []string
		for _, d := range cronWeekdays {
			if slices.Contains(p.Days, d) {
				names = append(names, T("sch.day."+strconv.Itoa(d)))
			}
		}
		return T("cron.say.weekly", strings.Join(names, ", "), p.Time)
	case "monthly":
		out := T("cron.say.monthly", p.Date, p.Time)
		if p.Date > 28 {
			out += " " + T("cron.say.short")
		}
		return out
	}
	return T("cron.say.custom", p.Expr)
}

// cronPickView is what the picker template needs for one form.
type cronPickView struct {
	Lang        string
	P           cronPick
	Say         string
	NMin, NHour int // the steps the minutes and hours lists start on
	MinuteSteps []int
	HourSteps   []int
	Weekdays    []int
	Hours       []int
	Minutes     []int
	Dates       []int
}

func (s *Server) cronView(l string, p cronPick) cronPickView {
	v := cronPickView{Lang: l, P: p, Say: s.cronSay(l, p), MinuteSteps: cronMinuteSteps, HourSteps: cronHourSteps, Weekdays: cronWeekdays}
	v.NMin, v.NHour = 5, 1
	switch p.Every {
	case "minutes":
		v.NMin = p.N
	case "hours":
		v.NHour = p.N
	}
	for i := 0; i < 60; i++ {
		v.Minutes = append(v.Minutes, i)
		if i < 24 {
			v.Hours = append(v.Hours, i)
		}
	}
	for i := 1; i <= 31; i++ {
		v.Dates = append(v.Dates, i)
	}
	return v
}
