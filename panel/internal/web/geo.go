package web

import (
	"html/template"
	"strconv"
	"strings"

	"golang.org/x/text/language"
	"golang.org/x/text/language/display"

	"github.com/thuekx/docker-panel-VPS/panel/internal/agent"
	"github.com/thuekx/docker-panel-VPS/panel/internal/chart"
)

// Visitors by country (DASH-02 wave 2, GEO-1 = A): the agent looks up the country of each new visitor in the DB-IP
// Country Lite database on the server itself; the panel shows the top countries as a ring with flags.

const topCountries = 5

// flag turns an ISO country code into its flag emoji ("" when the code is not two letters).
func flag(cc string) string {
	if len(cc) != 2 || cc[0] < 'A' || cc[0] > 'Z' || cc[1] < 'A' || cc[1] > 'Z' {
		return ""
	}
	return string([]rune{rune(cc[0]-'A') + 0x1F1E6, rune(cc[1]-'A') + 0x1F1E6})
}

// countryName is the name of a country in the page language; the code itself when unknown.
func countryName(lang, cc string) string {
	r, err := language.ParseRegion(cc)
	if err != nil || !r.IsCountry() {
		return cc
	}
	if n := display.Regions(language.Make(lang)).Name(r); n != "" {
		return n
	}
	return cc
}

// countryChart draws the top countries (and "Other" and "Unknown") as a ring; empty when nothing was counted.
func countryChart(list []agent.StatCount, lang string, tr func(string, ...any) string) template.HTML {
	var sl []chart.Slice
	total, rest, unknown := 0, 0, 0
	for _, c := range list {
		if c.N <= 0 {
			continue
		}
		total += c.N
		cc := strings.ToUpper(c.Key)
		if flag(cc) == "" {
			unknown += c.N
			continue
		}
		if len(sl) >= topCountries {
			rest += c.N
			continue
		}
		sl = append(sl, chart.Slice{Label: flag(cc) + " " + countryName(lang, cc), Value: float64(c.N), Text: strconv.Itoa(c.N), Class: "k" + strconv.Itoa(len(sl)+1)})
	}
	if total == 0 {
		return ""
	}
	if rest > 0 {
		sl = append(sl, chart.Slice{Label: tr("dash.geo.other"), Value: float64(rest), Text: strconv.Itoa(rest), Class: "k6"})
	}
	if unknown > 0 {
		sl = append(sl, chart.Slice{Label: tr("dash.geo.unknown"), Value: float64(unknown), Text: strconv.Itoa(unknown), Class: "unknown"})
	}
	return chart.Donut(sl, strconv.Itoa(total), tr("met.visitors"), tr("dash.geo.title"))
}
