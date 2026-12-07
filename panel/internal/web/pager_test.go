package web

import (
	"fmt"
	"io/fs"
	"strings"
	"testing"

	webassets "github.com/thuekx/nostek-panel/panel/web"
)

// PAGE-01: every list that can grow long carries data-pager, so app.js gives it a search box and pages. Without
// JavaScript the server still sends every row.
func TestPagerLists(t *testing.T) {
	want := map[string]int{
		"site.html": 4, "audit.html": 1, "security.html": 10, "domains.html": 2, "serversec.html": 2, "sftp.html": 1,
		"settings.html": 1, "profile.html": 1, "metrics.html": 5, "dashboard.html": 0, // DASH-02: the dashboard has charts, no long table "disk.html": 2,
		"diskserver.html": 1, "wp.html": 1, "perf.html": 1, "apikeys.html": 1, "backup.html": 1,
		"serverbackup.html": 2 /* BAK-04: backups at a destination */, "quarantine.html": 1, "sites.html": 2, "db.html": 4, "system.html": 1,
		"files.html": 2, "update.html": 1,
	}
	for f, n := range want {
		b, err := fs.ReadFile(webassets.FS, "templates/"+f)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Count(string(b), " data-pager"); got-strings.Count(string(b), " data-pager-") != n {
			t.Errorf("%s: %d lists with data-pager, want %d", f, got, n)
		}
	}
	js, err := fs.ReadFile(webassets.FS, "static/js/app.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{`all("[data-pager]")`, `"data-pager-fixed"`, "[data-pager-item]", "sessionStorage", "pagers();"} {
		if !strings.Contains(string(js), s) {
			t.Errorf("app.js lacks %q", s)
		}
	}

	e := newEnv(t)
	e.setupAdmin(e.c, "admin@example.test")
	for i := 0; i < 60; i++ {
		e.st.Audit(1, 1, "admin@example.test", "test.row", fmt.Sprintf("row-%02d", i), "192.0.2.1")
	}
	for _, c := range []struct{ lang, search, of string }{{"en", "Search this list", "{a}–{b} of {n}"}, {"id", "Cari di daftar ini", "{a}–{b} dari {n}"}} {
		e.c.PostForm(e.ts.URL+"/lang", map[string][]string{"lang": {c.lang}})
		_, body, _ := e.get(e.c, "/audit")
		if !strings.Contains(body, `data-pgsearch="`+c.search+`"`) || !strings.Contains(body, `data-pgof="`+c.of+`"`) {
			t.Errorf("%s: layout lacks the pager labels", c.lang)
		}
		if !strings.Contains(body, `<table data-pager="25">`) {
			t.Errorf("%s: audit table is not paged", c.lang)
		}
		for _, r := range []string{"row-00", "row-59"} {
			if !strings.Contains(body, r) {
				t.Errorf("%s: audit page lacks %s (all rows must reach the browser)", c.lang, r)
			}
		}
	}
}
