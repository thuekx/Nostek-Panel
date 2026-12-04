package web

// HELP-03: the guide as one document in the shared format "nostek-help/1", so a help center that collects the
// guides of several apps can show the panel's articles next to the others. GET /api/v1/help/export answers
// only to an API key of the kind "guide only" (right "help"): such a key reads the guide and nothing else, and a
// key without that right gets 403. Every article in docs/guides is exported in both languages; the panel has no
// internal articles (TestHelpCheck allows only the tiers user and admin), so nothing is left out.

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const (
	helpSchema  = "nostek-help/1"
	helpProduct = "NP"
)

// helpTierOut maps the panel's tiers to the shared ones; untuk_text is who sees the article in the panel.
var helpTierOut = map[string]struct {
	tier string
	who  map[string]string
}{
	"user":  {"pengguna", map[string]string{"id": "Semua pengguna panel", "en": "All panel users"}},
	"admin": {"admin", map[string]string{"id": "Admin server", "en": "Server admins"}},
}

// guideMenu are the panel pages an article belongs to ({id} is a website).
var guideMenu = map[string][]string{
	"update":              {"/settings/update"},
	"server-backup":       {"/settings/backup"},
	"certificates":        {"/settings/certs", "/domains/{id}"},
	"api":                 {"/settings/api"},
	"server-security":     {"/settings/server"},
	"malware-scan":        {"/settings/quarantine"},
	"system":              {"/settings/system"},
	"terminal":            {"/terminal/{id}"},
	"database-access":     {"/db/{id}"},
	"passkeys":            {"/profile"},
	"sign-in-problems":    {"/login"},
	"file-problems":       {"/files/{id}"},
	"domain-not-pointing": {"/domains/{id}"},
}

// changeKind maps a CHANGELOG section to the shared kinds.
var changeKind = map[string]string{"added": "baru", "changed": "ubah", "fixed": "perbaikan", "security": "keamanan"}

var (
	guideLinkRe = regexp.MustCompile(`\]\(([a-z0-9-]+)(?:\.[a-z]{2})?\.md(?:#[^)]*)?\)`)
	changeRelRe = regexp.MustCompile(`^## \[([0-9]+\.[0-9]+\.[0-9]+)\]\s*[—-]*\s*([0-9]{4}-[0-9]{2}-[0-9]{2})`)
	helpDayRe   = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
)

type helpPair map[string]string

type helpWords map[string][]string

type helpArticleOut struct {
	ID         string    `json:"id"`
	Tingkat    string    `json:"tingkat"`
	Judul      helpPair  `json:"judul"`
	UntukText  helpPair  `json:"untuk_text"`
	Menu       []string  `json:"menu"`
	Galat      []string  `json:"galat"`
	KataKunci  helpWords `json:"kata_kunci"`
	Terkait    []string  `json:"terkait"`
	Diperbarui string    `json:"diperbarui"`
	BodyMD     helpPair  `json:"body_md"`
}

type helpChangeItem struct {
	Kind string   `json:"kind"`
	Text helpPair `json:"text"`
}

type helpChange struct {
	Date  string           `json:"date"`
	Items []helpChangeItem `json:"items"`
}

type helpExportDoc struct {
	Schema      string           `json:"schema"`
	Product     string           `json:"product"`
	AppVersion  string           `json:"app_version"`
	GeneratedAt string           `json:"generated_at"`
	Tiers       []string         `json:"tiers"`
	Articles    []helpArticleOut `json:"articles"`
	Changelog   []helpChange     `json:"changelog"`
}

// releaseDay is the date of the release that ships these articles: the running version, else the newest one.
func (h *helpDocs) releaseDay(version string) string {
	v := strings.TrimPrefix(version, "v")
	day := ""
	for i, r := range h.releases {
		d := strings.TrimSpace(r.Date)
		if len(d) >= 10 {
			d = d[:10]
		}
		if !helpDayRe.MatchString(d) {
			continue
		}
		if r.Version == v {
			return d
		}
		if i == 0 || day == "" {
			day = d
		}
	}
	return day
}

// exportDoc builds the document for the running version.
func (h *helpDocs) exportDoc(version string, now time.Time) helpExportDoc {
	d := helpExportDoc{Schema: helpSchema, Product: helpProduct, AppVersion: version,
		GeneratedAt: now.UTC().Format(time.RFC3339), Tiers: []string{"pengguna", "admin"}}
	day := h.releaseDay(version)
	for _, g := range h.guides {
		t, ok := helpTierOut[g.Tier]
		if g.ID == "" || !ok {
			continue
		}
		a := helpArticleOut{ID: g.ID, Tingkat: t.tier, UntukText: t.who, Diperbarui: day,
			Judul: helpPair{}, BodyMD: helpPair{}, KataKunci: helpWords{},
			Menu: append([]string{}, guideMenu[g.Slug]...), Galat: append([]string{}, g.Errors...), Terkait: []string{}}
		seen := map[string]bool{g.ID: true}
		for _, l := range helpLangs {
			gt := g.in(l)
			a.Judul[l], a.BodyMD[l] = gt.Title, gt.md
			a.KataKunci[l] = append([]string{}, g.Keywords...)
			for _, m := range guideLinkRe.FindAllStringSubmatch(gt.md, -1) {
				if i, ok := h.bySlug[m[1]]; ok && h.guides[i].ID != "" && !seen[h.guides[i].ID] {
					if _, out := helpTierOut[h.guides[i].Tier]; out {
						seen[h.guides[i].ID] = true
						a.Terkait = append(a.Terkait, h.guides[i].ID)
					}
				}
			}
		}
		d.Articles = append(d.Articles, a)
	}
	d.Changelog = changelogOut(h.changeMD)
	return d
}

// changelogOut turns CHANGELOG.md into the shared list: one entry per release, one item per top-level point.
// The CHANGELOG is written in English, so both languages carry the English text.
func changelogOut(src string) []helpChange {
	out := []helpChange{}
	var cur *helpChange
	kind, item := "", ""
	flush := func() {
		if cur != nil && item != "" {
			text := summary(item)
			cur.Items = append(cur.Items, helpChangeItem{Kind: kind, Text: helpPair{"id": text, "en": text}})
		}
		item = ""
	}
	for _, line := range strings.Split(src, "\n") {
		switch {
		case strings.HasPrefix(line, "## "):
			flush()
			if m := changeRelRe.FindStringSubmatch(line); m != nil {
				out = append(out, helpChange{Date: m[2], Items: []helpChangeItem{}})
				cur = &out[len(out)-1]
			} else {
				cur = nil
			}
		case strings.HasPrefix(line, "### "):
			flush()
			kind = changeKind[strings.ToLower(strings.TrimSpace(strings.TrimPrefix(line, "### ")))]
			if kind == "" {
				kind = "lain"
			}
		case strings.HasPrefix(line, "- "):
			flush()
			item = strings.TrimPrefix(line, "- ")
		case item != "" && strings.HasPrefix(line, "  ") && !strings.HasPrefix(strings.TrimSpace(line), "- "):
			item += " " + strings.TrimSpace(line)
		case strings.TrimSpace(line) == "" || strings.HasPrefix(line, "  "):
			// a blank line or a sub-point: the top-level point says enough for a list of changes
		default:
			flush()
		}
	}
	flush()
	return out
}

func (s *Server) apiHelpExport(w http.ResponseWriter, r *http.Request, c apiCall) {
	if s.help == nil {
		apiErr(w, http.StatusServiceUnavailable, "the guide is not loaded")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-store")
	_ = json.NewEncoder(w).Encode(s.help.exportDoc(s.cfg.Version, s.now()))
}
