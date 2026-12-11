package web

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/thuekx/nostek-panel/panel/ext"
	"github.com/thuekx/nostek-panel/panel/internal/agent"
	"github.com/thuekx/nostek-panel/panel/internal/auth"
)

// testExt is a small extension: role "customer" may use voltix-id only, makes websites unless the domain is
// full.test, and has three pages (hello, make a user, lock a user).
type testExt struct {
	mu     sync.Mutex
	host   ext.Host
	events []string
	asked  []ext.Request
	// EXT-05: with delegate, role "reseller" makes "customer" users and manages the ones it made
	delegate bool
	made     map[int64]int64 // user id -> the user that made it
	uploads  []string        // EXT-07: the parts each upload got
}

func (x *testExt) extensions() ext.Extensions {
	return ext.Extensions{
		Name: "hm",
		Start: func(h ext.Host) error {
			x.host = h
			return nil
		},
		Access: func(u ext.User, req ext.Request) bool {
			x.mu.Lock()
			defer x.mu.Unlock()
			x.asked = append(x.asked, req)
			return u.Role == "customer" && req.Site == "voltix-id"
		},
		CheckCreate: func(u ext.User, c ext.Create) error {
			if c.Domain == "full.test" {
				return errors.New("package full")
			}
			return nil
		},
		OnSite: func(ev ext.Event, u ext.User, site string) {
			x.mu.Lock()
			defer x.mu.Unlock()
			x.events = append(x.events, string(ev)+" "+u.Email+" "+site)
		},
		MayMakeUser: func(m ext.User, role string) bool { return x.delegate && m.Role == "reseller" && role == "customer" },
		Manages: func(m, t ext.User) bool {
			x.mu.Lock()
			defer x.mu.Unlock()
			return x.delegate && x.made[t.ID] == m.ID
		},
		Menu: func(u ext.User) []ext.MenuItem {
			if u.Admin() {
				return []ext.MenuItem{{Href: "/x/hm/hello", Label: "Accounts"}, {Href: "/elsewhere", Label: "Bad"}}
			}
			return nil
		},
		Routes: []ext.Route{
			{Pattern: "POST /up", Upload: true, Handler: func(w http.ResponseWriter, r *http.Request) { // EXT-07
				mr, ok := x.host.Upload(r)
				if !ok {
					http.Error(w, "no upload", 400)
					return
				}
				var got []string
				for {
					p, err := mr.NextPart()
					if err != nil {
						break
					}
					b, _ := io.ReadAll(p)
					got = append(got, fmt.Sprintf("%s=%d", p.FormName(), len(b)))
				}
				x.mu.Lock()
				x.uploads = append(x.uploads, strings.Join(got, " "))
				x.mu.Unlock()
				w.WriteHeader(201)
			}},
			{Pattern: "GET /hello", Handler: func(w http.ResponseWriter, r *http.Request) {
				u, _ := x.host.User(r)
				body := template.HTML(template.HTMLEscapeString("hello "+u.Email) + `<form method="post" action="/x/hm/make"><input type="hidden" name="csrf" value="` + template.HTMLEscapeString(x.host.CSRF(r)) + `"></form>`)
				x.host.Page(w, r, "Accounts", body)
			}},
			{Pattern: "POST /make", Handler: func(w http.ResponseWriter, r *http.Request) {
				id, link, err := x.host.NewUser(r, r.PostForm.Get("email"), r.PostForm.Get("role"))
				if err != nil {
					http.Error(w, err.Error(), 422)
					return
				}
				if u, ok := x.host.User(r); ok {
					x.mu.Lock()
					if x.made == nil {
						x.made = map[int64]int64{}
					}
					x.made[id] = u.ID
					x.mu.Unlock()
				}
				fmt.Fprintf(w, "id=%d link=%s", id, link)
			}},
			{Pattern: "POST /act", Handler: func(w http.ResponseWriter, r *http.Request) {
				id, _ := strconv.ParseInt(r.PostForm.Get("id"), 10, 64)
				if err := x.host.ActAs(w, r, id); err != nil {
					http.Error(w, err.Error(), 422)
					return
				}
				http.Redirect(w, r, "/", http.StatusSeeOther)
			}},
			{Pattern: "POST /note", Handler: func(w http.ResponseWriter, r *http.Request) {
				x.host.Audit(r, "note", "hello")
				w.Write([]byte("ok"))
			}},
			{Pattern: "POST /lock", Handler: func(w http.ResponseWriter, r *http.Request) {
				id, _ := strconv.ParseInt(r.PostForm.Get("id"), 10, 64)
				if err := x.host.SetLocked(r, id, r.PostForm.Get("on") == "1"); err != nil {
					http.Error(w, err.Error(), 422)
					return
				}
				w.Write([]byte("ok"))
			}},
		},
	}
}

// signInNew signs in a user made from a reveal link and enrols two-factor login.
func (e *env) signInNew(c *http.Client, email, link string) {
	e.t.Helper()
	code, body, _ := e.post(c, link, url.Values{}, link)
	m := regexp.MustCompile(`<code id="pw">([^<]+)</code>`).FindStringSubmatch(body)
	if code != 200 || m == nil {
		e.t.Fatalf("reveal: %d", code)
	}
	e.ipLimitReset()
	if code, _, h := e.post(c, "/login", url.Values{"email": {email}, "password": {m[1]}}, "/login"); code != 303 || h.Get("Location") != "/2fa/enrol" {
		e.t.Fatalf("login: %d %s", code, h.Get("Location"))
	}
	_, body, _ = e.get(c, "/2fa/enrol")
	sec := regexp.MustCompile(`class="secret">([A-Z2-7]+)<`).FindStringSubmatch(body)
	if sec == nil {
		e.t.Fatal("no enrol secret")
	}
	totp, _ := auth.TOTPCode(sec[1], e.clock)
	if code, _, _ := e.postWith(c, "/2fa/enrol", url.Values{"code": {totp}}, body); code != 200 {
		e.t.Fatalf("enrol: %d", code)
	}
}

func TestExtensionAccounts(t *testing.T) {
	e := newEnv(t)
	f := e.withAgent()
	f.stgCopy = true // a second website the customer may not see
	x := &testExt{}
	if err := e.srv.SetExtensions(x.extensions()); err != nil {
		t.Fatal(err)
	}
	e.setupAdmin(e.c, "admin@example.test")

	// the admin sees the extension's menu (only its own paths) and page
	code, body, _ := e.get(e.c, "/x/hm/hello")
	if code != 200 || !strings.Contains(body, "hello admin@example.test") || !strings.Contains(body, `href="/x/hm/hello"`) || strings.Contains(body, "/elsewhere") {
		t.Fatalf("extension page: %d", code)
	}
	if code, _, _ := e.get(e.c, "/x/hm/nothing"); code != 404 {
		t.Fatalf("unknown extension page: %d", code)
	}
	// POST needs the CSRF field
	if resp, _ := e.c.PostForm(e.ts.URL+"/x/hm/make", url.Values{"email": {"c@example.test"}, "role": {"customer"}}); resp.StatusCode != 403 {
		t.Fatalf("extension POST without CSRF: %d", resp.StatusCode)
	}
	// no admin through an extension
	if code, _, _ := e.post(e.c, "/x/hm/make", url.Values{"email": {"boss@example.test"}, "role": {"admin"}}, "/x/hm/hello"); code != 422 {
		t.Fatalf("admin made by extension: %d", code)
	}
	code, out, _ := e.post(e.c, "/x/hm/make", url.Values{"email": {"Cust@Example.test"}, "role": {"customer"}}, "/x/hm/hello")
	m := regexp.MustCompile(`id=(\d+) link=(/reveal/\S+)`).FindStringSubmatch(out)
	if code != 200 || m == nil {
		t.Fatalf("make user: %d %s", code, out)
	}
	if code, _, _ := e.post(e.c, "/x/hm/make", url.Values{"email": {"cust@example.test"}, "role": {"customer"}}, "/x/hm/hello"); code != 422 {
		t.Fatal("same e-mail twice")
	}

	cust := e.client()
	e.signInNew(cust, "cust@example.test", m[2])

	// the server view is for admins
	if code, _, h := e.get(cust, "/"); code != 303 || h.Get("Location") != "/sites" {
		t.Fatalf("dashboard for a customer: %d %s", code, h.Get("Location"))
	}
	code, body, _ = e.get(cust, "/sites")
	if code != 200 || !strings.Contains(body, "voltix.id") || strings.Contains(body, "staging.voltix.id") {
		t.Fatalf("customer list: %d", code)
	}
	if strings.Contains(body, `href="/settings"`) || strings.Contains(body, `href="/audit"`) || strings.Contains(body, `href="/disk"`) || !strings.Contains(body, `href="/profile"`) {
		t.Fatal("customer menu shows server pages")
	}
	if !strings.Contains(body, `href="/sites/new"`) {
		t.Fatal("CheckCreate set: the customer may make websites")
	}
	// deny by default: every server-wide page, other websites, admin-only website pages
	for _, p := range []string{"/settings", "/audit", "/disk", "/settings/api", "/settings/update", "/settings/backup",
		"/settings/server", "/settings/system", "/settings/certs", "/settings/quarantine", "/sites/staging-voltix-id",
		"/files/staging-voltix-id", "/terminal/voltix-id", "/stack/voltix-id", "/migrate-plugin/nostek-migrate.zip"} {
		if code, _, _ := e.get(cust, p); code != 404 {
			t.Errorf("%s for a customer: %d", p, code)
		}
	}
	for _, p := range []string{"/sites/voltix-id", "/files/voltix-id", "/domains/voltix-id", "/backup/voltix-id", "/profile", "/help"} {
		if code, _, _ := e.get(cust, p); code != 200 {
			t.Errorf("%s for its customer: %d", p, code)
		}
	}
	// website actions: allowed ones work, admin-only ones answer 404
	if code, _, _ := e.post(cust, "/sites/voltix-id", url.Values{"action": {"limits"}, "web": {"512"}}, "/sites/voltix-id"); code != 404 {
		t.Fatalf("limits by a customer: %d", code)
	}
	if code, _, _ := e.post(cust, "/wp/voltix-id", url.Values{"op": {"staging"}}, "/sites/voltix-id"); code != 404 {
		t.Fatalf("staging by a customer: %d", code)
	}
	if code, _, _ := e.post(cust, "/sites/staging-voltix-id", url.Values{"action": {"restart"}}, "/sites/voltix-id"); code != 404 {
		t.Fatalf("restart of another website: %d", code)
	}
	if code, _, _ := e.post(cust, "/sites/voltix-id", url.Values{"action": {"restart"}}, "/sites/voltix-id"); code != 303 || f.actions[len(f.actions)-1] != "restart" {
		t.Fatalf("restart by its customer: %d %v", code, f.actions)
	}
	x.mu.Lock()
	sawAction := false
	for _, a := range x.asked {
		sawAction = sawAction || (a.Page == "POST /sites/{id}" && a.Action == "restart" && a.Site == "voltix-id")
	}
	x.mu.Unlock()
	if !sawAction {
		t.Fatal("Access was not told the action")
	}
	// extension pages: the handler decides; the panel only checks sign-in
	if code, _, _ := e.post(cust, "/x/hm/make", url.Values{"email": {"x@example.test"}, "role": {"customer"}}, "/sites"); code != 422 {
		t.Fatalf("customer made a user: %d", code)
	}
	// CheckCreate refuses with its own words
	form := url.Values{"step": {"plan"}, "domain": {"full.test"}, "primary": {"domain"}, "server": {"nginx"}, "php": {"8.4"},
		"admin_email": {"cust@example.test"}, "title": {"Full"}}
	if code, body, _ := e.post(cust, "/sites/new", form, "/sites/new"); code != 422 || !strings.Contains(body, "package full") {
		t.Fatalf("package limit: %d", code)
	}
	form.Set("domain", "ok.test")
	form.Set("step", "create")
	code, _, h := e.post(cust, "/sites/new", form, "/sites/new")
	if code != 303 {
		t.Fatalf("customer create: %d", code)
	}
	x.mu.Lock()
	if len(x.events) != 1 || !strings.HasPrefix(x.events[0], "created cust@example.test ") {
		t.Fatalf("OnSite: %v", x.events)
	}
	x.mu.Unlock()
	// its own job is visible, another user's job is not
	if code, _, _ := e.get(cust, h.Get("Location")); code != 200 {
		t.Fatalf("own job: %d", code)
	}
	e.srv.owners.set("j00000000000000aa", 1)
	if code, _, _ := e.get(cust, "/sites/job/j00000000000000aa"); code != 404 {
		t.Fatalf("another user's job: %d", code)
	}

	// locking signs the customer out and refuses sign-in; an admin cannot be locked
	id := m[1]
	if code, out, _ := e.post(e.c, "/x/hm/lock", url.Values{"id": {"1"}, "on": {"1"}}, "/x/hm/hello"); code != 422 || !strings.Contains(out, "admin") {
		t.Fatalf("admin locked: %d %s", code, out)
	}
	if code, _, _ := e.post(e.c, "/x/hm/lock", url.Values{"id": {id}, "on": {"1"}}, "/x/hm/hello"); code != 200 {
		t.Fatal("lock")
	}
	if code, _, h := e.get(cust, "/sites"); code != 303 || h.Get("Location") != "/login" {
		t.Fatalf("locked customer still in: %d", code)
	}
	u, _ := e.st.UserByEmail("cust@example.test")
	if !u.Disabled {
		t.Fatal("not disabled")
	}
	// a new password does not lift the lock
	_ = e.st.SetPassword(u.ID, u.PwHash)
	if u, _ = e.st.UserByEmail("cust@example.test"); !u.Disabled {
		t.Fatal("password change lifted the lock")
	}
	if code, _, _ := e.post(e.c, "/x/hm/lock", url.Values{"id": {id}, "on": {"0"}}, "/x/hm/hello"); code != 200 {
		t.Fatal("unlock")
	}
	_, audit, _ := e.get(e.c, "/audit")
	for _, a := range []string{"user.create", "user.lock", "user.unlock"} {
		if !strings.Contains(audit, a) {
			t.Errorf("audit lacks %s", a)
		}
	}
}

// Without an extension, a user that is not an admin can open nothing but its profile, help and an empty list.
func TestNoExtensionDeniesOthers(t *testing.T) {
	e := newEnv(t)
	e.withAgent()
	e.setupAdmin(e.c, "admin@example.test")
	if code, _, _ := e.get(e.c, "/x/hm/hello"); code != 404 {
		t.Fatalf("extension path without an extension: %d", code)
	}
	adm, _ := e.st.UserByEmail("admin@example.test")
	u, err := e.st.CreateUser(adm.OrgID, "dev@example.test", "x", "developer")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.CreateUser(adm.OrgID, "boss@example.test", "x", "admin"); err == nil {
		t.Fatal("CreateUser made an admin")
	}
	if err := e.st.SetUserLocked(adm.ID, true, e.clock); err == nil {
		t.Fatal("admin locked")
	}
	if err := e.st.DeleteUser(adm.ID); err == nil {
		t.Fatal("admin deleted")
	}
	link, err := AdminRotate(e.st, "dev@example.test", e.ts.URL, e.clock)
	if err != nil {
		t.Fatal(err)
	}
	c := e.client()
	e.signInNew(c, "dev@example.test", strings.TrimPrefix(link, e.ts.URL))
	code, body, _ := e.get(c, "/sites")
	if code != 200 || strings.Contains(body, "voltix.id") || strings.Contains(body, `href="/sites/new"`) {
		t.Fatalf("list without an extension: %d", code)
	}
	for _, p := range []string{"/sites/voltix-id", "/sites/new", "/files/voltix-id", "/settings", "/audit"} {
		if code, _, _ := e.get(c, p); code != 404 {
			t.Errorf("%s without an extension: %d", p, code)
		}
	}
	// a lock written without ending the sessions (by another process) still signs the user out
	e.st.DB.Exec(`INSERT INTO user_locks(user_id,at) VALUES(?,0)`, u.ID)
	if code, _, h := e.get(c, "/sites"); code != 303 || h.Get("Location") != "/login" {
		t.Fatalf("session of a locked user: %d", code)
	}
	if err := e.st.DeleteUser(u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.UserByEmail("dev@example.test"); err == nil {
		t.Fatal("user not deleted")
	}
}

func TestSetExtensionsRefusesBadRoutes(t *testing.T) {
	e := newEnv(t)
	for _, x := range []ext.Extensions{
		{Name: "Bad Name"},
		{Routes: []ext.Route{{Pattern: "GET /a", Handler: func(http.ResponseWriter, *http.Request) {}}}},
		{Name: "hm", Routes: []ext.Route{{Pattern: "DELETE /a", Handler: func(http.ResponseWriter, *http.Request) {}}}},
		{Name: "hm", Routes: []ext.Route{{Pattern: "GET a", Handler: func(http.ResponseWriter, *http.Request) {}}}},
		{Name: "hm", Start: func(ext.Host) error { return errors.New("no licence store") }},
	} {
		if err := e.srv.SetExtensions(x); err == nil {
			t.Errorf("accepted %+v", x)
		}
	}
}

func TestExtensionGroups(t *testing.T) {
	e := newEnv(t)
	f := e.withAgent()
	x := &testExt{}
	if err := e.srv.SetExtensions(x.extensions()); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	g, err := x.host.Groups(ctx)
	if err != nil || len(g) != 1 || g[0].Name != "a1" || g[0].Memory != 1024 || g[0].CPU != 100 || g[0].Tasks != 256 || g[0].MemUsed != 300 || g[0].Disk != 5120 || g[0].DiskUsed != 1200 || g[0].CPUUsec != 7250000 || len(g[0].Sites) != 1 ||
		g[0].IOMBps != 20 || g[0].IOPS != 400 || g[0].IORead != 1048576 || g[0].IOWrite != 2097152 ||
		g[0].Inodes != 50000 || g[0].InodesUsed != 3021 ||
		g[0].Hits != (ext.LimitHits{MemoryMax: 12, OOMKills: 1, CPUThrottled: 7, CPUThrottledUsec: 350000, TasksMax: -1}) {
		t.Fatalf("groups %+v %v", g, err)
	}
	if err := x.host.SetGroup(ctx, "a2", ext.GroupLimits{CPU: 150, Memory: 2048, Tasks: 512, Disk: 10240, IOMBps: 50, IOPS: 1000, Inodes: 200000}); err != nil {
		t.Fatal(err)
	}
	if err := x.host.SetSiteGroup(ctx, "voltix-id", "a2"); err != nil {
		t.Fatal(err)
	}
	if err := x.host.DeleteGroup(ctx, "a1"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []error{
		x.host.SetGroup(ctx, "../x", ext.GroupLimits{CPU: 100, Memory: 512, Tasks: 256}),
		x.host.SetSiteGroup(ctx, "voltix-id", "A-2"),
		x.host.SetSiteGroup(ctx, "../etc", ""),
		x.host.DeleteGroup(ctx, "a/1"),
	} {
		if bad == nil {
			t.Error("bad name passed to the agent")
		}
	}
	f.mu.Lock()
	got := strings.Join(f.grpCalls, "\n")
	f.mu.Unlock()
	want := `PUT /v1/groups/a2 {"cpu_percent":150,"memory_mb":2048,"tasks":512,"disk_mb":10240,"io_mbps":50,"iops":1000,"inodes":200000}
POST /v1/sites/voltix-id/group {"group":"a2"}
POST /v1/groups/a1/delete`
	if got != want {
		t.Errorf("agent calls:\n%s\nwant\n%s", got, want)
	}
}

func TestExtensionActAs(t *testing.T) {
	e := newEnv(t)
	e.withAgent()
	x := &testExt{}
	if err := e.srv.SetExtensions(x.extensions()); err != nil {
		t.Fatal(err)
	}
	e.setupAdmin(e.c, "admin@example.test")
	_, out, _ := e.post(e.c, "/x/hm/make", url.Values{"email": {"cust@example.test"}, "role": {"customer"}}, "/x/hm/hello")
	m := regexp.MustCompile(`id=(\d+) link=(/reveal/\S+)`).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("make user: %s", out)
	}
	cust := e.client()
	e.signInNew(cust, "cust@example.test", m[2])
	admin, _ := e.st.UserByEmail("admin@example.test")

	// refused: an admin, an unknown user
	for _, id := range []string{strconv.FormatInt(admin.ID, 10), "9999"} {
		if code, _, _ := e.post(e.c, "/x/hm/act", url.Values{"id": {id}}, "/x/hm/hello"); code != 422 {
			t.Errorf("act as %s: %d", id, code)
		}
	}
	// the user itself cannot act as anyone
	if code, _, _ := e.post(cust, "/x/hm/act", url.Values{"id": {m[1]}}, "/"); code == 303 {
		t.Errorf("a customer acts: %d", code)
	}

	// the admin acts as the customer: the customer's view with a banner, admin pages answer 404
	if code, _, h := e.post(e.c, "/x/hm/act", url.Values{"id": {m[1]}}, "/x/hm/hello"); code != 303 || h.Get("Location") != "/" {
		t.Fatalf("act: %d %s", code, h.Get("Location"))
	}
	code, body, _ := e.get(e.c, "/sites")
	if code != 200 || !strings.Contains(body, "You are acting as cust@example.test (signed in: admin@example.test)") || !strings.Contains(body, `action="/act/return"`) {
		t.Fatalf("acting page %d: %s", code, body)
	}
	if code, _, _ := e.get(e.c, "/settings"); code != 404 {
		t.Errorf("admin page while acting: %d", code)
	}
	// the user's sign-in secrets stay the user's
	for _, p := range []string{"/profile/password", "/profile/passkeys/begin"} {
		if code, body, _ := e.post(e.c, p, url.Values{"current": {"x"}, "password": {"NewPassw0rd!NewPassw0rd"}}, "/profile"); code != 403 || !strings.Contains(body, "Not while acting") {
			t.Errorf("%s while acting: %d", p, code)
		}
	}
	// what the admin does as the user names the admin in the audit log
	if code, _, _ := e.post(e.c, "/x/hm/note", url.Values{}, "/sites"); code != 200 {
		t.Fatalf("note: %d", code)
	}

	// return: the admin's own session again
	if code, _, h := e.post(e.c, "/act/return", url.Values{}, "/sites"); code != 303 || h.Get("Location") != "/" {
		t.Fatalf("return: %d %s", code, h.Get("Location"))
	}
	code, body, _ = e.get(e.c, "/settings")
	if code != 200 || strings.Contains(body, "You are acting as") {
		t.Fatalf("after return: %d", code)
	}
	list, _ := e.st.AuditList(admin.OrgID, 50)
	var got []string
	for _, a := range list {
		got = append(got, a.Email+" "+a.Action+" "+a.Detail)
	}
	all := strings.Join(got, "\n")
	for _, want := range []string{"admin@example.test user.act cust@example.test", "cust@example.test hm.note hello (acting: admin@example.test)",
		"admin@example.test user.act.end cust@example.test"} {
		if !strings.Contains(all, want) {
			t.Errorf("audit lacks %q:\n%s", want, all)
		}
	}

	// a locked user cannot be acted as
	if code, _, _ := e.post(e.c, "/x/hm/lock", url.Values{"id": {m[1]}, "on": {"1"}}, "/x/hm/hello"); code != 200 {
		t.Fatalf("lock: %d", code)
	}
	if code, _, _ := e.post(e.c, "/x/hm/act", url.Values{"id": {m[1]}}, "/x/hm/hello"); code != 422 {
		t.Errorf("act as a locked user: %d", code)
	}
	if code, _, _ := e.post(e.c, "/x/hm/lock", url.Values{"id": {m[1]}, "on": {"0"}}, "/x/hm/hello"); code != 200 {
		t.Fatalf("unlock: %d", code)
	}

	// an acting session ends after one hour; the browser then has to sign in again
	if code, _, _ := e.post(e.c, "/x/hm/act", url.Values{"id": {m[1]}}, "/x/hm/hello"); code != 303 {
		t.Fatalf("act again: %d", code)
	}
	e.clock = e.clock.Add(61 * time.Minute)
	if code, _, h := e.get(e.c, "/sites"); code != 303 || h.Get("Location") != "/login" {
		t.Errorf("acting after an hour: %d %s", code, h.Get("Location"))
	}

}

func TestExtensionTrash(t *testing.T) {
	e := newEnv(t)
	f := e.withAgent()
	f.mu.Lock()
	f.trash = []agent.Trashed{{Site: agent.Site{ID: "shop-id", Domain: "shop.id", Status: "deleted"}, Entry: "shop-id.1764600000",
		Deleted: 1764600000, Purge: 1767192000}}
	f.mu.Unlock()
	x := &testExt{}
	if err := e.srv.SetExtensions(x.extensions()); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	list, err := x.host.Trash(ctx)
	if err != nil || len(list) != 1 || list[0].Entry != "shop-id.1764600000" || list[0].ID != "shop-id" || list[0].Domain != "shop.id" ||
		list[0].Deleted.Unix() != 1764600000 || list[0].Purge.Unix() != 1767192000 {
		t.Fatalf("trash %+v %v", list, err)
	}
	id, err := x.host.RestoreSite(ctx, "shop-id.1764600000")
	if err != nil || id != "shop-id" {
		t.Fatalf("restore %q %v", id, err)
	}
	for _, bad := range []string{"../x.1764600000", "shop-id", "shop-id.1/restore", ""} {
		if _, err := x.host.RestoreSite(ctx, bad); err == nil {
			t.Errorf("bad entry %q passed", bad)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.restored) != 1 || f.restored[0] != "shop-id.1764600000" {
		t.Fatalf("agent restores %v", f.restored)
	}
}

// EXT-05: a user that is not an admin makes, locks and acts as users only where the extension says so.
func TestExtensionDelegatedUsers(t *testing.T) {
	e := newEnv(t)
	e.withAgent()
	x := &testExt{}
	if err := e.srv.SetExtensions(x.extensions()); err != nil {
		t.Fatal(err)
	}
	e.setupAdmin(e.c, "admin@example.test")
	mk := func(c *http.Client, email, role, from string) (string, string, int) {
		code, out, _ := e.post(c, "/x/hm/make", url.Values{"email": {email}, "role": {role}}, from)
		m := regexp.MustCompile(`id=(\d+) link=(/reveal/\S+)`).FindStringSubmatch(out)
		if m == nil {
			return "", "", code
		}
		return m[1], m[2], code
	}
	r1id, link, _ := mk(e.c, "r1@example.test", "reseller", "/x/hm/hello")
	r1 := e.client()
	e.signInNew(r1, "r1@example.test", link)
	r2id, link, _ := mk(e.c, "r2@example.test", "reseller", "/x/hm/hello")
	r2 := e.client()
	e.signInNew(r2, "r2@example.test", link)
	_ = r2id

	// without the hooks' consent nothing changes: a reseller makes no users
	if _, _, code := mk(r1, "c0@example.test", "customer", "/x/hm/hello"); code != 422 {
		t.Fatalf("reseller made a user without delegation: %d", code)
	}
	x.delegate = true
	c1, link, code := mk(r1, "c1@example.test", "customer", "/x/hm/hello")
	if code != 200 || c1 == "" {
		t.Fatalf("reseller makes a customer: %d", code)
	}
	cust := e.client()
	e.signInNew(cust, "c1@example.test", link)
	// only the roles the extension allows: never another reseller, never an admin
	for _, role := range []string{"reseller", "admin"} {
		if _, _, code := mk(r1, "x-"+role+"@example.test", role, "/x/hm/hello"); code != 422 {
			t.Errorf("reseller made role %s: %d", role, code)
		}
	}
	// a customer is made in the reseller's organisation
	u, _ := e.st.UserByEmail("c1@example.test")
	admin, _ := e.st.UserByEmail("admin@example.test")
	if u.OrgID != admin.OrgID || u.Role != "customer" {
		t.Fatalf("customer %+v", u)
	}

	// lock: only its own customer; never an admin, itself or another reseller's customer
	for _, c := range []struct {
		who  *http.Client
		id   string
		want int
	}{{r2, c1, 422}, {r1, "1", 422}, {r1, r1id, 422}, {r1, r2id, 422}, {r1, c1, 200}} {
		if code, _, _ := e.post(c.who, "/x/hm/lock", url.Values{"id": {c.id}, "on": {"1"}}, "/x/hm/hello"); code != c.want {
			t.Errorf("lock %s: %d, want %d", c.id, code, c.want)
		}
	}
	if code, _, h := e.get(cust, "/sites"); code != 303 || h.Get("Location") != "/login" {
		t.Errorf("locked customer still in: %d", code)
	}
	e.post(r1, "/x/hm/lock", url.Values{"id": {c1}, "on": {"0"}}, "/x/hm/hello")

	// act as: the other reseller cannot; its own reseller can, with a banner, and returns to itself
	if code, _, _ := e.post(r2, "/x/hm/act", url.Values{"id": {c1}}, "/x/hm/hello"); code != 422 {
		t.Errorf("another reseller acts: %d", code)
	}
	if code, _, h := e.post(r1, "/x/hm/act", url.Values{"id": {c1}}, "/x/hm/hello"); code != 303 || h.Get("Location") != "/" {
		t.Fatalf("act: %d", code)
	}
	if code, body, _ := e.get(r1, "/sites"); code != 200 || !strings.Contains(body, "c1@example.test") || !strings.Contains(body, "r1@example.test") {
		t.Fatalf("acting page %d", code)
	}
	if code, _, _ := e.post(r1, "/act/return", url.Values{}, "/sites"); code != 303 {
		t.Fatalf("return: %d", code)
	}
	if code, body, _ := e.get(r1, "/x/hm/hello"); code != 200 || !strings.Contains(body, "hello r1@example.test") {
		t.Fatalf("after return: %d %s", code, body)
	}
	// when the reseller no longer manages the customer, its acting session ends
	if code, _, _ := e.post(r1, "/x/hm/act", url.Values{"id": {c1}}, "/x/hm/hello"); code != 303 {
		t.Fatalf("act again: %d", code)
	}
	x.mu.Lock()
	x.made = nil
	x.mu.Unlock()
	if code, _, h := e.get(r1, "/sites"); code != 303 || h.Get("Location") != "/login" {
		t.Errorf("acting without managing: %d %s", code, h.Get("Location"))
	}
	list, _ := e.st.AuditList(admin.OrgID, 50)
	var got []string
	for _, a := range list {
		got = append(got, a.Email+" "+a.Action+" "+a.Detail)
	}
	for _, want := range []string{"r1@example.test user.create c1@example.test role customer", "r1@example.test user.lock c1@example.test",
		"r1@example.test user.act c1@example.test"} {
		if !strings.Contains(strings.Join(got, "\n"), want) {
			t.Errorf("audit lacks %q", want)
		}
	}
}
