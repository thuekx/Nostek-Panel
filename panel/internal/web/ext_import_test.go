package web

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/thuekx/nostek-panel/panel/ext"
	"github.com/thuekx/nostek-panel/panel/internal/agent"
)

const impID = "0123456789abcdef"

// imports answers the import routes of the fake agent (EXT-07).
func (f *fakeAgent) imports(r *http.Request, write func(int, any)) {
	b, _ := io.ReadAll(r.Body)
	body := string(b)
	if len(body) > 120 {
		body = body[:120]
	}
	f.impCalls = append(f.impCalls, strings.TrimSpace(r.Method+" "+r.URL.Path+" "+body))
	scan := &agent.ImportScan{Sites: []agent.ImportFound{
		{Domain: "cpuser.example.com", Root: "b/homedir/public_html", Kind: "wordpress", Version: "6.8.3", Dump: "b/mysql/cpuser_wp.sql"},
		{Domain: "shop.example.net", Root: "b/homedir/public_html/shop", Kind: "php"}}, Dumps: []string{"b/mysql/cpuser_wp.sql"}, Email: "old@example.com"}
	switch {
	case r.URL.Path == "/v1/imports" && r.Method == "POST":
		if r.Header.Get("Content-Type") != "application/octet-stream" {
			write(400, map[string]string{"error": "content type"})
			return
		}
		write(200, agent.Import{ID: impID, Size: int64(len(b)), Created: 1765400000, State: "scanning"})
	case r.URL.Path == "/v1/imports/"+impID:
		write(200, agent.Import{ID: impID, Size: 300 << 20, Created: 1765400000, State: "ready", Scan: scan})
	case r.URL.Path == "/v1/imports/"+impID+"/drop":
		write(200, map[string]bool{"ok": true})
	case r.URL.Path == "/v1/sites/voltix-id/fill":
		write(202, map[string]string{"job": "jf11000000000001"})
	default:
		write(404, map[string]string{"error": "not found"})
	}
}

func TestExtensionImport(t *testing.T) {
	e := newEnv(t)
	f := e.withAgent()
	x := &testExt{}
	if err := e.srv.SetExtensions(x.extensions()); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	by := ext.User{ID: 7, OrgID: 1, Email: "seller@example.test", Role: "reseller"}

	v, err := x.host.NewImport(ctx, strings.NewReader("archive bytes"))
	if err != nil || v.ID != impID || v.State != "scanning" || v.Size != 13 {
		t.Fatalf("new import %+v %v", v, err)
	}
	v, err = x.host.Import(ctx, impID)
	if err != nil || v.State != "ready" || v.Scan == nil || len(v.Scan.Sites) != 2 || v.Scan.Email != "old@example.com" ||
		v.Scan.Sites[0] != (ext.ImportFound{Domain: "cpuser.example.com", Root: "b/homedir/public_html", Kind: "wordpress", Version: "6.8.3", Dump: "b/mysql/cpuser_wp.sql"}) ||
		v.Created.Unix() != 1765400000 {
		t.Fatalf("import %+v %v", v, err)
	}

	site, job, err := x.host.CreateSite(ctx, by, ext.NewSite{Domain: " Voltix.ID ", App: "php", Database: true})
	if err != nil || site != "voltix-id" || job != "j0123456789abcdef" {
		t.Fatalf("create %q %q %v", site, job, err)
	}
	if uid, ok := e.srv.owners.owner(job); !ok || uid != 7 {
		t.Errorf("job user %d %v", uid, ok)
	}
	f.mu.Lock()
	c := f.created[len(f.created)-1]
	f.mu.Unlock()
	if c.Domain != "voltix.id" || c.App != "php" || !c.Database || c.DBEngine != "mariadb" || c.PHP == "" || c.Server != "apache" || c.Primary != "domain" {
		t.Errorf("create sent %+v", c)
	}
	if _, _, err := x.host.CreateSite(ctx, by, ext.NewSite{Domain: "x.test", App: "laravel"}); err == nil {
		t.Error("laravel made by an extension")
	}
	if _, _, err := x.host.CreateSite(ctx, ext.User{}, ext.NewSite{Domain: "x.test"}); err == nil {
		t.Error("website made for no user")
	}
	j, err := x.host.Job(ctx, job)
	if err != nil || j.State != "done" || j.Site != "voltix-id" {
		t.Fatalf("job %+v %v", j, err)
	}

	fill, err := x.host.FillSite(ctx, by, "voltix-id", ext.ImportFill{Import: impID, Root: "b/homedir/public_html/shop", Skip: []string{"b/homedir/public_html/shop/old"}})
	if err != nil || fill != "jf11000000000001" {
		t.Fatalf("fill %q %v", fill, err)
	}
	if uid, _ := e.srv.owners.owner(fill); uid != 7 {
		t.Error("fill job user")
	}
	if err := x.host.DropImport(ctx, impID); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]error{
		"import id": func() error { _, err := x.host.Import(ctx, "../etc"); return err }(),
		"drop id":   x.host.DropImport(ctx, "abc"),
		"job id":    func() error { _, err := x.host.Job(ctx, "../x"); return err }(),
		"fill site": func() error { _, err := x.host.FillSite(ctx, by, "../x", ext.ImportFill{Import: impID}); return err }(),
		"fill imp": func() error {
			_, err := x.host.FillSite(ctx, by, "voltix-id", ext.ImportFill{Import: "x/y"})
			return err
		}(),
		"fill nobody": func() error {
			_, err := x.host.FillSite(ctx, ext.User{}, "voltix-id", ext.ImportFill{Import: impID})
			return err
		}(),
	} {
		if bad == nil {
			t.Errorf("%s: bad value passed to the agent", name)
		}
	}
	f.mu.Lock()
	got := strings.Join(f.impCalls, "\n")
	f.mu.Unlock()
	want := `POST /v1/imports archive bytes
GET /v1/imports/` + impID + `
POST /v1/sites/voltix-id/fill {"import":"` + impID + `","root":"b/homedir/public_html/shop","skip":["b/homedir/public_html/shop/old"]}
POST /v1/imports/` + impID + `/drop`
	if got != want {
		t.Errorf("agent calls:\n%s\nwant\n%s", got, want)
	}
	var n int
	_ = e.srv.st.DB.QueryRow(`SELECT count(*) FROM audit WHERE email = 'seller@example.test' AND action IN ('site.create', 'site.import')`).Scan(&n)
	if n != 2 {
		t.Errorf("audit entries for the user: %d", n)
	}
}

// EXT-07: a streamed upload reaches only a route marked Upload, after its csrf field was checked.
func TestExtensionUpload(t *testing.T) {
	e := newEnv(t)
	e.withAgent()
	x := &testExt{}
	if err := e.srv.SetExtensions(x.extensions()); err != nil {
		t.Fatal(err)
	}
	e.setupAdmin(e.c, "admin@example.test")
	_, body, _ := e.get(e.c, "/x/hm/hello")
	tok := csrfRe.FindStringSubmatch(body)[1]
	if code, _ := e.multipartPost(e.c, "/x/hm/up", [][2]string{{"csrf", tok}, {"@archive", "a.tar.gz=0123456789"}, {"note", "hi"}}); code != 201 {
		t.Fatalf("upload: %d", code)
	}
	for name, fields := range map[string][][2]string{
		"no csrf":     {{"@archive", "a.tar.gz=0123456789"}},
		"csrf second": {{"@archive", "a.tar.gz=0123456789"}, {"csrf", tok}},
		"wrong csrf":  {{"csrf", "nope"}, {"@archive", "a.tar.gz=0123456789"}},
	} {
		if code, _ := e.multipartPost(e.c, "/x/hm/up", fields); code != 403 {
			t.Errorf("%s: %d", name, code)
		}
	}
	if code, _ := e.multipartPost(e.c, "/x/hm/make", [][2]string{{"csrf", tok}, {"email", "c@example.test"}, {"role", "customer"}}); code != 403 {
		t.Errorf("multipart to a route without Upload: %d", code)
	}
	if code, _ := e.multipartPost(e.c, "/x/hm/nothing", [][2]string{{"csrf", tok}}); code != 403 {
		t.Errorf("multipart to an unknown route: %d", code)
	}
	if code, _ := e.multipartPost(e.client(), "/x/hm/up", [][2]string{{"csrf", tok}, {"@archive", "a=b"}}); code != 303 {
		t.Errorf("upload without sign-in: %d", code)
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if len(x.uploads) != 1 || x.uploads[0] != "archive=10 note=2" {
		t.Fatalf("uploads %v", x.uploads)
	}
	bad := ext.Extensions{Name: "zz", Routes: []ext.Route{{Pattern: "GET /up", Upload: true, Handler: func(http.ResponseWriter, *http.Request) {}}}}
	if err := newEnv(t).srv.SetExtensions(bad); err == nil {
		t.Error("GET upload route accepted")
	}
}
