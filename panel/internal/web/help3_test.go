package web

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// the checks of the Nostek Control Center's reader for one article (nostek-help/1)
var (
	exportCodeRe   = regexp.MustCompile(`^NP-(MN|AL|TS|FAQ|ADM|PJ|IN)-\d{3}$`)
	exportDayRe    = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	exportSecretRe = regexp.MustCompile(`(?i)\b(password|passwd|secret|token|api[_-]?key|private[_-]?key)\b\s*[:=]\s*\S`)
	exportPEMRe    = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`)
)

func (e *env) exportGet(key string) (int, http.Header, []byte) {
	e.t.Helper()
	req, _ := http.NewRequest("GET", e.ts.URL+"/api/v1/help/export", nil)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	var b strings.Builder
	buf := make([]byte, 32<<10)
	for {
		n, err := resp.Body.Read(buf)
		b.Write(buf[:n])
		if err != nil {
			break
		}
	}
	return resp.StatusCode, resp.Header, []byte(b.String())
}

func TestHelpExport(t *testing.T) {
	e := newEnv(t)
	e.withAgent()
	e.setupAdmin(e.c, "admin@example.test")
	e.srv.cfg.Version = "1.55.0"

	// without a key, a wrong key, a key of the panel kind: refused
	if code, _, _ := e.exportGet(""); code != 401 {
		t.Errorf("no key: %d", code)
	}
	if code, _, _ := e.exportGet("npk_" + strings.Repeat("A", 43)); code != 401 {
		t.Errorf("unknown key: %d", code)
	}
	panelKey := e.newAPIKey(url.Values{"name": {"ci"}, "right_operate": {"on"}, "right_deploy": {"on"}})
	if code, _, _ := e.exportGet(panelKey); code != 403 {
		t.Errorf("a panel key reads the guide: %d", code)
	}

	// a guide key reads the export and nothing else
	guideKey := e.newAPIKey(url.Values{"name": {"control-center"}, "kind": {"guide"}, "right_deploy": {"on"}})
	for _, p := range []string{"/api/v1/server", "/api/v1/sites"} {
		if code, _ := e.apiCall("GET", p, guideKey, nil); code != 403 {
			t.Errorf("a guide key reads %s: %d", p, code)
		}
	}
	if code, _ := e.apiCall("POST", "/api/v1/sites/s1/restart", guideKey, nil); code != 403 {
		t.Errorf("a guide key restarts a website: %d", code)
	}
	code, h, raw := e.exportGet(guideKey)
	if code != 200 || h.Get("Content-Type") != "application/json" || h.Get("Cache-Control") != "private, no-store" {
		t.Fatalf("export: %d %q %q", code, h.Get("Content-Type"), h.Get("Cache-Control"))
	}
	if len(raw) > 5<<20 {
		t.Errorf("export is %d bytes (at most 5 MB)", len(raw))
	}

	// the document holds only the fields of the contract
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatal(err)
	}
	for k := range top {
		if !strings.Contains(" schema product app_version generated_at tiers articles changelog ", " "+k+" ") {
			t.Errorf("field %q is not in nostek-help/1", k)
		}
	}
	var doc struct {
		Schema, Product, AppVersion, GeneratedAt string
		Tiers                                    []string
		Articles                                 []map[string]json.RawMessage
		Changelog                                []struct {
			Date  string
			Items []struct {
				Kind string
				Text map[string]string
			}
		}
	}
	_ = json.Unmarshal(raw, &doc)
	var meta struct {
		AppVersion  string `json:"app_version"`
		GeneratedAt string `json:"generated_at"`
	}
	_ = json.Unmarshal(raw, &meta)
	if doc.Schema != "nostek-help/1" || doc.Product != "NP" || meta.AppVersion != "1.55.0" || !strings.HasSuffix(meta.GeneratedAt, "Z") {
		t.Errorf("head: %q %q %q %q", doc.Schema, doc.Product, meta.AppVersion, meta.GeneratedAt)
	}
	if strings.Join(doc.Tiers, ",") != "pengguna,admin" {
		t.Errorf("tiers %v", doc.Tiers)
	}
	if len(doc.Articles) < 21 || len(doc.Articles) > 1000 {
		t.Fatalf("%d articles", len(doc.Articles))
	}
	fields := " id tingkat judul untuk_text menu galat kata_kunci terkait diperbarui body_md "
	seen := map[string]bool{}
	ids := map[string]bool{}
	for _, a := range doc.Articles {
		var id string
		_ = json.Unmarshal(a["id"], &id)
		ids[id] = true
	}
	for _, a := range doc.Articles {
		for k := range a {
			if !strings.Contains(fields, " "+k+" ") {
				t.Errorf("article field %q is not in nostek-help/1", k)
			}
		}
		var x struct {
			ID         string              `json:"id"`
			Tingkat    string              `json:"tingkat"`
			Judul      map[string]string   `json:"judul"`
			UntukText  map[string]string   `json:"untuk_text"`
			Menu       []string            `json:"menu"`
			Galat      []string            `json:"galat"`
			KataKunci  map[string][]string `json:"kata_kunci"`
			Terkait    []string            `json:"terkait"`
			Diperbarui string              `json:"diperbarui"`
			BodyMD     map[string]string   `json:"body_md"`
		}
		b, _ := json.Marshal(a)
		if err := json.Unmarshal(b, &x); err != nil {
			t.Fatal(err)
		}
		if !exportCodeRe.MatchString(x.ID) || seen[x.ID] {
			t.Errorf("id %q: not NP-… or twice", x.ID)
		}
		seen[x.ID] = true
		if x.Tingkat != "pengguna" && x.Tingkat != "admin" {
			t.Errorf("%s: tingkat %q", x.ID, x.Tingkat)
		}
		for _, l := range []string{"id", "en"} {
			if x.Judul[l] == "" || len(x.Judul[l]) > 200 || x.UntukText[l] == "" {
				t.Errorf("%s: title or untuk_text missing in %s", x.ID, l)
			}
			if body := x.BodyMD[l]; body == "" || len(body) > 40000 || strings.HasPrefix(body, "---") {
				t.Errorf("%s: body in %s is empty, too long or carries the header", x.ID, l)
			}
			if exportSecretRe.MatchString(x.BodyMD[l]) || exportPEMRe.MatchString(x.BodyMD[l]) {
				t.Errorf("%s (%s): the Control Center would refuse the text as holding a secret: %q", x.ID, l, exportSecretRe.FindString(x.BodyMD[l]))
			}
			if len(x.KataKunci[l]) == 0 || len(x.KataKunci[l]) > 40 {
				t.Errorf("%s: %d keywords in %s", x.ID, len(x.KataKunci[l]), l)
			}
		}
		if x.BodyMD["id"] == x.BodyMD["en"] {
			t.Errorf("%s: the Indonesian body is the English one", x.ID)
		}
		if !exportDayRe.MatchString(x.Diperbarui) || len(x.Menu) > 20 || len(x.Galat) > 60 || len(x.Terkait) > 40 {
			t.Errorf("%s: date %q or list sizes", x.ID, x.Diperbarui)
		}
		for _, r := range x.Terkait {
			if !ids[r] || r == x.ID {
				t.Errorf("%s: related %q is not another exported article", x.ID, r)
			}
		}
	}
	// articles the reader can rely on
	byID := map[string]map[string]json.RawMessage{}
	for _, a := range doc.Articles {
		var id string
		_ = json.Unmarshal(a["id"], &id)
		byID[id] = a
	}
	if a := byID["NP-TS-010"]; a == nil || !strings.Contains(string(a["galat"]), `"busy"`) || !strings.Contains(string(a["tingkat"]), "pengguna") {
		t.Error("NP-TS-010 (another change running) is missing, or without its error code")
	}
	if a := byID["NP-ADM-003"]; a == nil || !strings.Contains(string(a["tingkat"]), "admin") || !strings.Contains(string(a["menu"]), "/settings/update") {
		t.Error("NP-ADM-003 (update) is missing, not admin, or without its page")
	}
	if a := byID["NP-ADM-003"]; a != nil && !strings.Contains(string(a["judul"]), "Memperbarui") {
		t.Error("NP-ADM-003 has no Indonesian text")
	}
	// the changelog: one entry per release, newest first, known kinds
	if len(doc.Changelog) < 50 || !exportDayRe.MatchString(doc.Changelog[0].Date) || len(doc.Changelog[0].Items) == 0 {
		t.Fatalf("changelog: %d entries", len(doc.Changelog))
	}
	for _, c := range doc.Changelog {
		for _, it := range c.Items {
			if !strings.Contains(" baru ubah perbaikan keamanan lain ", " "+it.Kind+" ") || it.Text["id"] == "" || it.Text["en"] == "" {
				t.Errorf("%s: item %q %v", c.Date, it.Kind, it.Text)
			}
		}
	}

	// a revoked guide key is refused
	var audit, id string
	e.st.DB.QueryRow(`SELECT group_concat(detail, '|') FROM audit WHERE action='api.key.create'`).Scan(&audit)
	if !strings.Contains(audit, "control-center") || !strings.Contains(audit, "rights=help expires") || strings.Contains(audit, guideKey) {
		t.Errorf("audit: %q", audit)
	}
	e.st.DB.QueryRow(`SELECT id FROM api_keys WHERE name='control-center'`).Scan(&id)
	e.post(e.c, "/settings/api", url.Values{"op": {"revoke"}, "id": {id}}, "/settings/api")
	if code, _, _ := e.exportGet(guideKey); code != 401 {
		t.Errorf("revoked guide key: %d", code)
	}
}

func TestChangelogOut(t *testing.T) {
	src := "# Changelog\n\nIntro.\n\n## [1.2.0] — 2026-12-04\n\n### Added\n- **Thing** (X-01): does a\n  thing well.\n  - sub point\n- Other\n\n### Fixed\n- A fix.\n\n## [1.1.0] — 2026-12-01\n\n### For developers\nText only.\n- Dev point\n"
	got := changelogOut(src)
	if len(got) != 2 || got[0].Date != "2026-12-04" || len(got[0].Items) != 3 || got[1].Date != "2026-12-01" || len(got[1].Items) != 1 {
		t.Fatalf("%+v", got)
	}
	if it := got[0].Items[0]; it.Kind != "baru" || it.Text["en"] != "Thing (X-01): does a thing well." {
		t.Errorf("first item %+v", it)
	}
	if got[0].Items[2].Kind != "perbaikan" || got[1].Items[0].Kind != "lain" {
		t.Errorf("kinds %+v", got)
	}
}
