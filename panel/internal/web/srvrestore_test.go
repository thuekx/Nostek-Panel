package web

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/thuekx/nostek-panel/panel/internal/agent"
)

func (f *fakeAgent) restore(r *http.Request, write func(int, any)) {
	b, _ := io.ReadAll(r.Body)
	p := r.URL.Path
	if r.Method != "GET" {
		f.rstCalls = append(f.rstCalls, strings.TrimSpace(r.Method+" "+p+" "+string(b)))
	}
	switch {
	case strings.HasPrefix(p, "/v1/jobs/"):
		write(200, f.rstJob)
	case p == "/v1/server-restore" && r.Method == "GET":
		write(200, f.rst)
	case p == "/v1/server-restore/file":
		f.rstUpload = b
		write(200, map[string]int64{"bytes": int64(len(b))})
	case strings.HasSuffix(p, "/backups"):
		write(200, map[string]any{"backups": []agent.DestFile{{Name: sbkName, Size: 900 << 20}}})
	case p == "/v1/server-restore/check", p == "/v1/server-restore/fetch", p == "/v1/server-restore/start":
		write(202, map[string]string{"job": "j5bd0000000000001"})
	case p == "/v1/server-restore/clear", p == "/v1/server-restore/noted":
		write(200, map[string]bool{"ok": true})
	default:
		write(404, map[string]string{"error": "not found"})
	}
}

func checkedRestore() agent.RestoreView {
	return agent.RestoreView{
		File:     &agent.RestoreFile{Source: "upload " + sbkName, Size: 900 << 20, Added: 1764151200},
		Checked:  true,
		Until:    1764153000,
		Manifest: &agent.ServerManifest{Created: 1764151200, Host: "old-vps", Panel: "v1.71.0", Ext: []string{"addon.db"}, Sites: []agent.ServerSite{{ID: "voltix-id", Domain: "voltix.id", App: "wordpress", Engine: "docker"}, {ID: "kb-nostek", Domain: "kb.nostek.dev", App: "php", Engine: "native"}}},
		Plan:     []agent.RestorePlanSite{{ID: "voltix-id", Domain: "voltix.id", App: "wordpress", Engine: "docker", Action: "restore"}, {ID: "kb-nostek", Domain: "kb.nostek.dev", App: "php", Engine: "native", Action: "skip-native"}},
		Free:     40 << 30,
	}
}

func TestServerRestorePage(t *testing.T) {
	e := newEnv(t)
	f := e.withAgent()
	e.setupAdmin(e.c, "admin@example.test")
	f.plan = agent.BackupPlan{Dests: []agent.BackupDest{{ID: "d0123abcd", Kind: "s3", Name: "IDC", On: true, Keep: 7}}}
	views := map[string]agent.RestoreView{
		"empty":   {Free: 40 << 30},
		"file":    {File: &agent.RestoreFile{Source: "IDC: " + sbkName, Size: 900 << 20, Added: 1764151200}, Free: 40 << 30},
		"checked": checkedRestore(),
		"blocked": func() agent.RestoreView {
			v := checkedRestore()
			v.Sites, v.Blockers = 2, []string{"websites", "newer", "disk"}
			return v
		}(),
		"last": {Last: &agent.RestoreResult{At: 1764151200, Source: "upload " + sbkName, Host: "old-vps", Panel: "v1.71.0", PanelOK: true, Noted: true, Aside: ".before-restore-20261206-220000",
			Sites: []agent.SiteResult{{ID: "voltix-id", Domain: "voltix.id", Result: "restored"}, {ID: "kb-nostek", Domain: "kb.nostek.dev", Result: "skipped", Note: "native website"}}}},
	}
	for _, lang := range []string{"en", "id"} {
		e.c.PostForm(e.ts.URL+"/lang", url.Values{"lang": {lang}})
		for name, v := range views {
			f.rst = v
			for _, q := range []string{"", "?restore-dest=d0123abcd", "?done=restoreupload", "?done=restoreclear"} {
				code, body, _ := e.get(e.c, "/settings/backup"+q)
				if code != 200 || missingKey.MatchString(body) {
					t.Errorf("%s %s (%s): %d or missing key %v", name, q, lang, code, missingKey.FindString(body))
				}
			}
		}
	}
	e.c.PostForm(e.ts.URL+"/lang", url.Values{"lang": {"en"}})
	f.rst = views["empty"]
	_, body, _ := e.get(e.c, "/settings/backup?restore-dest=d0123abcd")
	for _, want := range []string{`id="restore"`, `action="/settings/backup/restore"`, `enctype="multipart/form-data"`, `href="/settings/backup?restore-dest=d0123abcd#restore"`,
		`name="op" value="restore-fetch"`, `name="name" value="` + sbkName + `"`, "900.0 MB"} {
		if !strings.Contains(body, want) {
			t.Errorf("empty page lacks %q", want)
		}
	}
	f.rst = views["checked"]
	_, body, _ = e.get(e.c, "/settings/backup")
	for _, want := range []string{"<code>addon.db</code>", "NEW", "REPLACED", "SKIPPED", "DELETED", "admin@example.test", "1 websites with their files", "1 native websites",
		`value="restore-start"`, `name="understand"`, `class="danger" type="submit" data-confirm="Restore the server backup of`, "old-vps"} {
		if !strings.Contains(body, want) {
			t.Errorf("checked page lacks %q", want)
		}
	}
	if strings.Contains(body, " disabled>Restore the server</button>") {
		t.Error("restore button disabled without a blocker")
	}
	f.rst = views["blocked"]
	_, body, _ = e.get(e.c, "/settings/backup")
	if !strings.Contains(body, "already has 2 websites") || !strings.Contains(body, "newer panel (v1.71.0)") || !strings.Contains(body, " disabled>Restore the server</button>") {
		t.Error("blocked page: no reasons or the button is not disabled")
	}

	// the actions
	f.rst = views["checked"]
	post := func(form url.Values) string {
		_, _, h := e.post(e.c, "/settings/backup", form, "/settings/backup")
		return h.Get("Location")
	}
	f.rstCalls = nil
	if loc := post(url.Values{"op": {"restore-start"}, "password": {"nope"}, "understand": {"1"}}); !strings.Contains(loc, "err=") {
		t.Errorf("wrong password: %s", loc)
	}
	if loc := post(url.Values{"op": {"restore-start"}, "password": {pw}}); !strings.Contains(loc, "err=") {
		t.Errorf("not ticked: %s", loc)
	}
	if loc := post(url.Values{"op": {"restore-check"}, "passphrase": {"elevenchars"}}); !strings.Contains(loc, "err=") {
		t.Errorf("short passphrase: %s", loc)
	}
	if len(f.rstCalls) != 0 {
		t.Fatalf("refused actions reached the agent: %v", f.rstCalls)
	}
	const pass = "correct horse battery staple"
	if loc := post(url.Values{"op": {"restore-check"}, "passphrase": {pass}}); loc != "/settings/backup?job=j5bd0000000000001#job" {
		t.Errorf("check: %s", loc)
	}
	if loc := post(url.Values{"op": {"restore-fetch"}, "dest": {"d0123abcd"}, "name": {sbkName}}); loc != "/settings/backup?job=j5bd0000000000001#job" {
		t.Errorf("fetch: %s", loc)
	}
	if code, _, _ := e.post(e.c, "/settings/backup", url.Values{"op": {"restore-fetch"}, "dest": {"d0123abcd"}, "name": {"../x"}}, "/settings/backup"); code != 400 {
		t.Errorf("bad name: %d", code)
	}
	if loc := post(url.Values{"op": {"restore-start"}, "password": {pw}, "understand": {"1"}}); loc != "/settings/backup?job=j5bd0000000000001#job" {
		t.Errorf("start: %s", loc)
	}
	if loc := post(url.Values{"op": {"restore-clear"}}); loc != "/settings/backup?done=restoreclear#restore" {
		t.Errorf("clear: %s", loc)
	}
	want := []string{`POST /v1/server-restore/check {"passphrase":"` + pass + `"}`, `POST /v1/server-restore/fetch {"dest":"d0123abcd","name":"` + sbkName + `"}`,
		`POST /v1/server-restore/start {"panel_version":"` + e.srv.cfg.Version + `"}`, "POST /v1/server-restore/clear"}
	if strings.Join(f.rstCalls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("agent calls:\n%s\nwant\n%s", strings.Join(f.rstCalls, "\n"), strings.Join(want, "\n"))
	}

	// the job card of a running restore sends to the sign-in page when the panel comes back
	f.rstJob = agent.Job{ID: "j5bd0000000000001", Kind: "server-restore", State: "running", Steps: []string{"websites"}, Progress: "website voltix-id: files and database"}
	_, body, _ = e.get(e.c, "/settings/backup?job=j5bd0000000000001")
	for _, want := range []string{`data-restore="/login?restored=1"`, "Restoring the websites…", "website voltix-id: files and database", "sign in with an admin account of the old server"} {
		if !strings.Contains(body, want) {
			t.Errorf("job card lacks %q", want)
		}
	}

	// upload
	_, page, _ := e.get(e.c, "/settings/backup")
	tok := csrfRe.FindStringSubmatch(page)[1]
	if code, h := e.multipartPost(e.c, "/settings/backup/restore", [][2]string{{"csrf", tok}, {"@file", "notes.txt=hello"}}); code != 303 || !strings.Contains(h.Get("Location"), "err=") {
		t.Errorf("not .npbk: %d %s", code, h.Get("Location"))
	}
	if code, h := e.multipartPost(e.c, "/settings/backup/restore", [][2]string{{"csrf", "wrong"}, {"@file", sbkName + "=NPBK1\nSEALED"}}); code != 403 {
		t.Errorf("bad csrf: %d %s", code, h.Get("Location"))
	}
	if code, h := e.multipartPost(e.c, "/settings/backup/restore", [][2]string{{"csrf", tok}, {"@file", sbkName + "=NPBK1\nSEALED"}}); code != 303 || h.Get("Location") != "/settings/backup?done=restoreupload#restore" || string(f.rstUpload) != "NPBK1\nSEALED" {
		t.Errorf("upload: %d %s %q", code, h.Get("Location"), f.rstUpload)
	}

	// after a restore, the first admin who opens the page writes it into the audit log once
	v := views["last"]
	v.Last.Noted = false
	f.rst, f.rstCalls = v, nil
	e.get(e.c, "/settings/backup")
	if len(f.rstCalls) != 1 || f.rstCalls[0] != "POST /v1/server-restore/noted" {
		t.Fatalf("noted calls %v", f.rstCalls)
	}
	admin, _ := e.st.UserByEmail("admin@example.test")
	list, _ := e.st.AuditList(admin.OrgID, 50)
	found := false
	for _, a := range list {
		if strings.Contains(a.Detail, pass) {
			t.Fatalf("passphrase in the audit log: %+v", a)
		}
		if a.Action == "server.restore" && strings.Contains(a.Detail, "restored=1 skipped=1 failed=0") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no audit row for the restore: %+v", list)
	}
}

func TestLoginAfterRestore(t *testing.T) {
	e := newEnv(t)
	_, body, _ := e.get(e.c, "/login?restored=1")
	if !strings.Contains(body, "admin account of the old server") && !strings.Contains(body, "akun admin server lama") {
		t.Fatalf("no note on the sign-in page")
	}
	if _, body, _ := e.get(e.c, "/login"); strings.Contains(body, "admin account of the old server") || strings.Contains(body, "akun admin server lama") {
		t.Fatal("note without a restore")
	}
}
