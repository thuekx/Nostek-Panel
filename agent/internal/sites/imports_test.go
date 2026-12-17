package sites

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/thuekx/nostek-panel/agent/internal/spec"
)

const cpTop = "backup-12.10.2026_10-00-00_cpuser/"

// cpanelAccount is a cPanel full backup with three domains: WordPress in public_html, a plain PHP addon domain
// inside public_html, a static subdomain beside it, two databases and the account's contact e-mail.
func cpanelAccount(t *testing.T) []byte {
	ents := wpTree("public_html", "cpuser_wp", "np_")
	ents = append(ents,
		ent{name: "public_html/shop.example.net/index.php", body: "<?php echo 'shop';"},
		ent{name: "public_html/shop.example.net/lib/db.php", body: "<?php // db"},
		ent{name: "docs_site/index.html", body: "<h1>docs</h1>"},
		ent{name: "docs_site/css/a.css", body: "h1{}"},
	)
	home := tarOf(t, ents)
	ud := func(domain, root string) string {
		return "---\ncustomlog: []\ndocumentroot: " + root + "\ngroup: cpuser\nserveralias: www." + domain + "\nservername: " + domain + "\n"
	}
	return gz(tarOf(t, []ent{
		{name: cpTop, dir: true},
		{name: cpTop + "homedir.tar", body: string(home)},
		{name: cpTop + "userdata/main", body: "main_domain: cpuser.example.com\n"},
		{name: cpTop + "userdata/cpuser.example.com", body: ud("cpuser.example.com", "/home/cpuser/public_html")},
		{name: cpTop + "userdata/cpuser.example.com_SSL", body: ud("cpuser.example.com", "/home/cpuser/public_html")},
		{name: cpTop + "userdata/shop.example.net", body: ud("shop.example.net", "/home2/cpuser/public_html/shop.example.net")},
		{name: cpTop + "userdata/docs.cpuser.example.com", body: ud("docs.cpuser.example.com", "/home/cpuser/docs_site")},
		{name: cpTop + "userdata/gone.example.org", body: ud("gone.example.org", "/home/cpuser/gone")},
		{name: cpTop + "userdata/cache.json", body: "{}"},
		{name: cpTop + "cp/cpuser", body: "DNS=cpuser.example.com\nCONTACTEMAIL=contact.mail@example.com\nPLAN=default\n"},
		{name: cpTop + "mysql/cpuser_wp.sql", body: oldDump},
		{name: cpTop + "mysql/cpuser_shop.sql", body: "CREATE DATABASE `cpuser_shop`;\nUSE `cpuser_shop`;\nCREATE TABLE `orders` (id int);\n"},
	}))
}

func TestScanCPanelAccount(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a")
	_ = os.WriteFile(p, cpanelAccount(t), 0o600)
	sc, err := scanArchive(p)
	if err != nil {
		t.Fatal(err)
	}
	h := cpTop + "homedir/"
	want := []ImportFound{
		{Domain: "cpuser.example.com", Root: h + "public_html", Kind: "wordpress", Version: "6.8.3", Dump: cpTop + "mysql/cpuser_wp.sql"},
		{Domain: "docs.cpuser.example.com", Root: h + "docs_site", Kind: "static"},
		{Domain: "gone.example.org", Root: h + "gone", Kind: "empty"},
		{Domain: "shop.example.net", Root: h + "public_html/shop.example.net", Kind: "php"},
	}
	if len(sc.Sites) != len(want) {
		t.Fatalf("sites %+v", sc.Sites)
	}
	for i, w := range want {
		if sc.Sites[i] != w {
			t.Errorf("site %d = %+v, want %+v", i, sc.Sites[i], w)
		}
	}
	if sc.Email != "contact.mail@example.com" || len(sc.Dumps) != 2 {
		t.Errorf("email %q dumps %v", sc.Email, sc.Dumps)
	}
}

func TestScanPlainArchives(t *testing.T) {
	for name, c := range map[string]struct {
		ents []ent
		root string
		kind string
	}{
		"one folder": {[]ent{{name: "site/index.html", body: "x"}, {name: "site/a/b.css", body: "x"}}, "site", "static"},
		"top":        {[]ent{{name: "index.php", body: "<?php"}, {name: "other/x.html", body: "x"}}, ".", "php"},
		"wordpress":  {append(wpTree("blog", "db1", "wp_"), ent{name: "db1.sql", body: "--"}), "blog", "wordpress"},
	} {
		p := filepath.Join(t.TempDir(), "a")
		_ = os.WriteFile(p, tarOf(t, c.ents), 0o600)
		sc, err := scanArchive(p)
		if err != nil || len(sc.Sites) != 1 || sc.Sites[0].Root != c.root || sc.Sites[0].Kind != c.kind || sc.Sites[0].Domain != "" {
			t.Errorf("%s: %+v %v", name, sc, err)
		}
	}
}

func staged(t *testing.T, m *Manager, arc []byte) ImportView {
	t.Helper()
	v, err := m.NewImport(bytes.NewReader(arc))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 300 && v.State == "scanning"; i++ {
		time.Sleep(10 * time.Millisecond)
		if v, err = m.ImportStatus(v.ID); err != nil {
			t.Fatal(err)
		}
	}
	return v
}

func TestImportStaging(t *testing.T) {
	m, _ := newTest(t, nil)
	v := staged(t, m, cpanelAccount(t))
	if v.State != "ready" || v.Size == 0 || len(v.Scan.Sites) != 4 {
		t.Fatalf("%+v", v)
	}
	bad := staged(t, m, []byte("this is not an archive at all, only text"))
	if bad.State != "failed" || bad.Error == "" {
		t.Fatalf("not an archive: %+v", bad)
	}
	if _, err := m.NewImport(bytes.NewReader(nil)); !errors.Is(err, ErrBadInput) {
		t.Fatalf("empty: %v", err)
	}
	for _, id := range []string{"../../etc", "0123", "ffffffffffffffff"} {
		if _, err := m.ImportStatus(id); !errors.Is(err, ErrNotFound) {
			t.Errorf("%q: %v", id, err)
		}
		if err := m.DropImport(id); !errors.Is(err, ErrNotFound) {
			t.Errorf("drop %q: %v", id, err)
		}
	}
	staged(t, m, cpanelAccount(t))
	staged(t, m, cpanelAccount(t))
	if _, err := m.NewImport(bytes.NewReader([]byte("x"))); !errors.Is(err, ErrBusy) {
		t.Fatalf("fifth archive: %v", err)
	}
	if err := m.DropImport(bad.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ImportStatus(bad.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("dropped archive still there")
	}
	// a day later the staged archives are gone
	old := time.Now().Add(-25 * time.Hour)
	list, _ := os.ReadDir(m.importsDir())
	for _, e := range list {
		_ = os.Chtimes(filepath.Join(m.importsDir(), e.Name()), old, old)
	}
	m.pruneImports()
	if list, _ := os.ReadDir(m.importsDir()); len(list) != 0 {
		t.Fatalf("kept %d old archives", len(list))
	}
}

func TestFillPHPSiteFromCPanel(t *testing.T) {
	m, f, s, cv := appSite(t, spec.Create{App: "php", Domain: "voltix.id", Primary: "domain", Server: "apache", PHP: "8.4", Database: true})
	if cv.State != "done" {
		t.Fatalf("create %+v", cv)
	}
	_ = os.WriteFile(filepath.Join(m.wpDir(s.ID), "index.php"), []byte("<?php // fresh"), 0o644)
	v := staged(t, m, cpanelAccount(t))
	h := cpTop + "homedir/"
	root := h + "public_html/shop.example.net"
	for name, fill := range map[string]ImportFill{
		"root":       {Import: v.ID, Root: h + "nothing"},
		"empty":      {Import: v.ID, Root: h + "gone"},
		"dump":       {Import: v.ID, Root: root, Dump: "x.sql"},
		"skip":       {Import: v.ID, Root: root, Skip: []string{h + "docs_site"}},
		"skip dots":  {Import: v.ID, Root: root, Skip: []string{root + "/../x"}},
		"no archive": {Import: "0123456789abcdef", Root: root},
	} {
		if _, err := m.FillSite(s.ID, fill); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	job, err := m.FillSite(s.ID, ImportFill{Import: v.ID, Root: root, Dump: cpTop + "mysql/cpuser_shop.sql", Skip: []string{root + "/lib"}})
	if err != nil {
		t.Fatal(err)
	}
	jv := waitJob(t, m, job)
	if jv.State != "done" || jv.Kind != "import" {
		t.Fatalf("fill %+v", jv)
	}
	wp := m.wpDir(s.ID)
	if b, _ := os.ReadFile(filepath.Join(wp, "index.php")); string(b) != "<?php echo 'shop';" {
		t.Errorf("index.php = %q", b)
	}
	if _, err := os.Stat(filepath.Join(wp, "lib")); err == nil {
		t.Error("left-out folder copied")
	}
	loaded := strings.Join(f.stdin, "\n")
	if !strings.Contains(loaded, "CREATE TABLE `orders`") || strings.Contains(loaded, "USE `cpuser_shop`") {
		t.Errorf("database load:\n%s", loaded)
	}
	b, _ := m.ListBackups(s.ID)
	if len(b.Backups) != 1 || b.Backups[0].Kind != "before-migrate" {
		t.Fatalf("safety backup: %+v", b.Backups)
	}
	if _, err := m.ImportStatus(v.ID); err != nil {
		t.Error("the staged archive must stay for the other websites")
	}
}

func TestFillStaticSiteRefusesDump(t *testing.T) {
	m, _, s, _ := appSite(t, spec.Create{App: "static", Domain: "voltix.id", Primary: "domain", Server: "nginx", Title: "Voltix"})
	v := staged(t, m, cpanelAccount(t))
	root := cpTop + "homedir/docs_site"
	if _, err := m.FillSite(s.ID, ImportFill{Import: v.ID, Root: root, Dump: cpTop + "mysql/cpuser_shop.sql"}); !errors.Is(err, ErrBadInput) {
		t.Fatalf("dump into a static website: %v", err)
	}
	job, err := m.FillSite(s.ID, ImportFill{Import: v.ID, Root: root})
	if err != nil {
		t.Fatal(err)
	}
	if jv := waitJob(t, m, job); jv.State != "done" {
		t.Fatalf("fill %+v", jv)
	}
	if b, _ := os.ReadFile(filepath.Join(m.wpDir(s.ID), "css/a.css")); string(b) != "h1{}" {
		t.Errorf("css = %q", b)
	}
}

func TestFillWordPressSiteFromCPanel(t *testing.T) {
	m, f, s := migrateSite(t)
	seen := fakeWPCLI(f, oldSiteWP("https://cpuser.example.com"))
	v := staged(t, m, cpanelAccount(t))
	root := cpTop + "homedir/public_html"
	job, err := m.FillSite(s.ID, ImportFill{Import: v.ID, Root: root, Skip: []string{root + "/shop.example.net"}})
	if err != nil {
		t.Fatal(err)
	}
	if jv := waitJob(t, m, job); jv.State != "done" {
		t.Fatalf("fill %+v", jv)
	}
	checkMoved(t, m, f, s, *seen, "https://cpuser.example.com", "public_html")
	if _, err := os.Stat(filepath.Join(m.wpDir(s.ID), "shop.example.net")); err == nil {
		t.Error("the addon domain's folder was copied into the WordPress website")
	}
	if _, err := os.Stat(filepath.Join(m.importsDir(), v.ID, "archive")); err != nil {
		t.Error("the staged archive went away with the migration")
	}
}

// daAccount is a DirectAdmin user backup: WordPress on the main domain, a static subdomain inside its public_html, a
// plain PHP second domain, two dumps and the user's e-mail.
func daAccount(t *testing.T) []byte {
	ents := []ent{
		{name: "backup/", dir: true},
		{name: "backup/user.conf", body: "bandwidth=unlimited\nemail=contact.mail@example.com\nusername=dauser\n"},
		{name: "backup/dauser.example.com/domain.conf", body: "domain=dauser.example.com\nphp=ON\n"},
		{name: "backup/dauser.example.com/subdomain.list", body: "docs\nBad_Name\n"},
		{name: "backup/shop.example.net/domain.conf", body: "domain=shop.example.net\n"},
		{name: "backup/dauser_wp.sql", body: oldDump},
		{name: "backup/dauser_shop.sql", body: "CREATE TABLE `orders` (id int);\n"},
		{name: "domains/shop.example.net/public_html/index.php", body: "<?php echo 'shop';"},
		{name: "domains/dauser.example.com/public_html/docs/index.html", body: "<h1>docs</h1>"},
		// a stray copy of a DirectAdmin layout inside a website is not read as a domain
		{name: "domains/shop.example.net/public_html/old/backup/evil.example.org/domain.conf", body: "x"},
	}
	for _, e := range wpTree("domains/dauser.example.com/public_html", "dauser_wp", "np_") {
		ents = append(ents, e)
	}
	return tarOf(t, ents)
}

func zst(t *testing.T, b []byte) []byte {
	var buf bytes.Buffer
	w, err := zstd.NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write(b)
	_ = w.Close()
	return buf.Bytes()
}

func TestScanDirectAdminAccount(t *testing.T) {
	for name, arc := range map[string][]byte{"tar.gz": gz(daAccount(t)), "tar.zst": zst(t, daAccount(t))} {
		p := filepath.Join(t.TempDir(), "a")
		_ = os.WriteFile(p, arc, 0o600)
		sc, err := scanArchive(p)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		d := "domains/"
		want := []ImportFound{
			{Domain: "dauser.example.com", Root: d + "dauser.example.com/public_html", Kind: "wordpress", Version: "6.8.3", Dump: "backup/dauser_wp.sql"},
			{Domain: "docs.dauser.example.com", Root: d + "dauser.example.com/public_html/docs", Kind: "static"},
			{Domain: "shop.example.net", Root: d + "shop.example.net/public_html", Kind: "php"},
		}
		if len(sc.Sites) != len(want) {
			t.Fatalf("%s: sites %+v", name, sc.Sites)
		}
		for i, w := range want {
			if sc.Sites[i] != w {
				t.Errorf("%s: site %d = %+v, want %+v", name, i, sc.Sites[i], w)
			}
		}
		if sc.Email != "contact.mail@example.com" || len(sc.Dumps) != 2 {
			t.Errorf("%s: email %q dumps %v", name, sc.Email, sc.Dumps)
		}
	}
}

func TestFillWordPressSiteFromDirectAdminZstd(t *testing.T) {
	m, f, s := migrateSite(t)
	seen := fakeWPCLI(f, oldSiteWP("https://dauser.example.com"))
	v := staged(t, m, zst(t, daAccount(t)))
	if v.State != "ready" {
		t.Fatalf("%+v", v)
	}
	root := "domains/dauser.example.com/public_html"
	job, err := m.FillSite(s.ID, ImportFill{Import: v.ID, Root: root, Skip: []string{root + "/docs"}})
	if err != nil {
		t.Fatal(err)
	}
	if jv := waitJob(t, m, job); jv.State != "done" {
		t.Fatalf("fill %+v", jv)
	}
	checkMoved(t, m, f, s, *seen, "https://dauser.example.com", root)
	if _, err := os.Stat(filepath.Join(m.wpDir(s.ID), "docs")); err == nil {
		t.Error("the subdomain's folder was copied into the WordPress website")
	}
}
