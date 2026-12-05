package web

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/thuekx/nostek-panel/panel/ext"
	"github.com/thuekx/nostek-panel/panel/internal/auth"
)

// apiExt is a small extension with a JSON API: make a user, set its password, give a sign-in link, and a note.
// Role "customer" may skip two-factor login when optional is true.
type apiExt struct {
	host     ext.Host
	optional bool
}

func (x *apiExt) extensions() ext.Extensions {
	jsonOut := func(w http.ResponseWriter, code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	var in struct {
		Email, Password string
		ID              int64
	}
	read := func(r *http.Request) error {
		in.Email, in.Password, in.ID = "", "", 0
		return json.NewDecoder(r.Body).Decode(&in)
	}
	return ext.Extensions{
		Name:  "hm",
		Start: func(h ext.Host) error { x.host = h; return nil },
		Access: func(u ext.User, req ext.Request) bool {
			return u.Role == "customer" && req.Site == "voltix-id"
		},
		TwoFactorOptional: func(u ext.User) bool { return x.optional && u.Role == "customer" },
		API: []ext.Route{
			{Pattern: "GET /whoami", Handler: func(w http.ResponseWriter, r *http.Request) {
				u, _ := x.host.User(r)
				x.host.Audit(r, "billing.ping", "hello")
				jsonOut(w, 200, map[string]any{"email": u.Email, "csrf": x.host.CSRF(r)})
			}},
			{Pattern: "POST /users", Handler: func(w http.ResponseWriter, r *http.Request) {
				if read(r) != nil {
					jsonOut(w, 400, nil)
					return
				}
				id, _, err := x.host.NewUser(r, in.Email, "customer")
				if err == nil {
					err = x.host.SetPassword(r, id, in.Password)
				}
				if err != nil {
					jsonOut(w, 422, map[string]any{"error": err.Error()})
					return
				}
				jsonOut(w, 201, map[string]any{"id": id})
			}},
			{Pattern: "PUT /users/{id}/password", Handler: func(w http.ResponseWriter, r *http.Request) {
				id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
				if read(r) != nil {
					jsonOut(w, 400, nil)
					return
				}
				if err := x.host.SetPassword(r, id, in.Password); err != nil {
					jsonOut(w, 422, map[string]any{"error": err.Error()})
					return
				}
				jsonOut(w, 200, map[string]any{})
			}},
			{Pattern: "POST /users/{id}/login", Handler: func(w http.ResponseWriter, r *http.Request) {
				id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
				link, err := x.host.LoginLink(r, id)
				if err != nil {
					jsonOut(w, 422, map[string]any{"error": err.Error()})
					return
				}
				jsonOut(w, 200, map[string]any{"link": link})
			}},
			{Pattern: "DELETE /users/{id}", Handler: func(w http.ResponseWriter, r *http.Request) {
				id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
				if err := x.host.SetLocked(r, id, true); err != nil {
					jsonOut(w, 422, map[string]any{"error": err.Error()})
					return
				}
				jsonOut(w, 200, map[string]any{})
			}},
		},
	}
}

func (e *env) extCall(method, path, key, body string) (int, map[string]any) {
	e.t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	return e.apiCall(method, path, key, rd)
}

func TestExtensionAPIRoutesChecked(t *testing.T) {
	e := newEnv(t)
	for _, bad := range []ext.Extensions{
		{Name: "hm", API: []ext.Route{{Pattern: "PATCH /x", Handler: func(http.ResponseWriter, *http.Request) {}}}},
		{Name: "hm", API: []ext.Route{{Pattern: "GET x", Handler: func(http.ResponseWriter, *http.Request) {}}}},
		{Name: "hm", API: []ext.Route{{Pattern: "GET /x"}}},
		{API: []ext.Route{{Pattern: "GET /x", Handler: func(http.ResponseWriter, *http.Request) {}}}},
	} {
		if err := e.srv.SetExtensions(bad); err == nil {
			t.Errorf("accepted %+v", bad.API)
		}
	}
}

func TestExtensionAPIPlainPanel(t *testing.T) {
	e := newEnv(t)
	e.withAgent()
	e.setupAdmin(e.c, "admin@example.test")
	if _, body, _ := e.get(e.c, "/settings/api"); strings.Contains(body, `value="ext"`) {
		t.Fatal("the Extension kind is offered without an extension API")
	}
	form := url.Values{"op": {"create"}, "name": {"billing"}, "kind": {"ext"}, "password": {pw}, "expires": {"90"}}
	if code, _, _ := e.post(e.c, "/settings/api", form, "/settings/api"); code != 400 {
		t.Fatalf("Extension key without an extension API: %d", code)
	}
	key := e.newAPIKey(url.Values{"name": {"ops"}, "right_operate": {"on"}})
	if code, _ := e.extCall("GET", "/api/v1/x/hm/whoami", key, ""); code != 403 {
		t.Fatalf("panel key on an extension route: %d", code)
	}
	// password sign-in of the admin still asks for the code
	c := e.client()
	if code, _, h := e.post(c, "/login", url.Values{"email": {"admin@example.test"}, "password": {pw}}, "/login"); code != 303 || h.Get("Location") != "/login/2fa" {
		t.Fatalf("admin login: %d %s", code, h.Get("Location"))
	}
}

func TestExtensionAPIAndLoginLink(t *testing.T) {
	e := newEnv(t)
	e.withAgent()
	x := &apiExt{}
	if err := e.srv.SetExtensions(x.extensions()); err != nil {
		t.Fatal(err)
	}
	e.setupAdmin(e.c, "admin@example.test")
	if _, body, _ := e.get(e.c, "/settings/api"); !strings.Contains(body, `value="ext"`) {
		t.Fatal("the Extension kind is not offered")
	}
	key := e.newAPIKey(url.Values{"name": {"billing"}, "kind": {"ext"}, "right_operate": {"on"}, "site": {"voltix-id"}, "allow": {"127.0.0.1"}})
	guide := e.newAPIKey(url.Values{"name": {"helpdesk"}, "kind": {"guide"}})
	panelKey := e.newAPIKey(url.Values{"name": {"ops"}, "right_operate": {"on"}})
	var rights, site string
	e.st.DB.QueryRow(`SELECT rights, site FROM api_keys WHERE name='billing'`).Scan(&rights, &site)
	if rights != "ext" || site != "" {
		t.Fatalf("Extension key: rights %q site %q", rights, site)
	}

	// who may call
	if code, _ := e.extCall("GET", "/api/v1/x/hm/whoami", "", ""); code != 401 {
		t.Fatalf("no key: %d", code)
	}
	for name, k := range map[string]string{"guide": guide, "panel": panelKey} {
		if code, _ := e.extCall("GET", "/api/v1/x/hm/whoami", k, ""); code != 403 {
			t.Errorf("%s key on the extension: %d", name, code)
		}
	}
	if code, _ := e.extCall("GET", "/api/v1/sites", key, ""); code != 403 {
		t.Fatalf("Extension key on the panel API: %d", code)
	}
	code, out := e.extCall("GET", "/api/v1/x/hm/whoami", key, "")
	if code != 200 || out["email"] != "admin@example.test" || out["csrf"] != "" {
		t.Fatalf("whoami: %d %v", code, out)
	}
	for _, c := range []struct{ m, p string }{{"GET", "/api/v1/x/hm/nothing"}, {"PATCH", "/api/v1/x/hm/whoami"}, {"POST", "/api/v1/x/hm/whoami"}, {"GET", "/api/v1/x/other/whoami"}} {
		if code, _ := e.extCall(c.m, c.p, key, ""); code != 404 {
			t.Errorf("%s %s: %d", c.m, c.p, code)
		}
	}
	// the session cookie does not sign in to the extension API
	if resp, err := e.c.Get(e.ts.URL + "/api/v1/x/hm/whoami"); err != nil || resp.StatusCode != 401 {
		t.Fatal("cookie on the extension API")
	}

	// make a customer with a password from the caller; short passwords and admins are refused
	if code, out := e.extCall("POST", "/api/v1/x/hm/users", key, `{"email":"short@example.test","password":"short"}`); code != 422 || !strings.Contains(out["error"].(string), "12") {
		t.Fatalf("short password: %d %v", code, out)
	}
	cpw := "customer-Pass-2026"
	code, out = e.extCall("POST", "/api/v1/x/hm/users", key, `{"email":"cust@example.test","password":"`+cpw+`"}`)
	if code != 201 {
		t.Fatalf("make user: %d %v", code, out)
	}
	id := strconv.FormatInt(int64(out["id"].(float64)), 10)
	if code, _ := e.extCall("PUT", "/api/v1/x/hm/users/1/password", key, `{"password":"another-Pass-2026"}`); code != 422 {
		t.Fatalf("admin password over the API: %d", code)
	}
	if code, _ := e.extCall("POST", "/api/v1/x/hm/users/1/login", key, ""); code != 422 {
		t.Fatalf("sign-in link for an admin: %d", code)
	}

	// two-factor login required (optional=false): password and link both lead to the set-up
	c := e.client()
	e.ipLimitReset()
	if code, _, h := e.post(c, "/login", url.Values{"email": {"cust@example.test"}, "password": {cpw}}, "/login"); code != 303 || h.Get("Location") != "/2fa/enrol" {
		t.Fatalf("customer login, 2FA required: %d %s", code, h.Get("Location"))
	}
	_, out = e.extCall("POST", "/api/v1/x/hm/users/"+id+"/login", key, "")
	link, _ := out["link"].(string)
	if !regexp.MustCompile(`^/login/link/[A-Za-z0-9_-]{20,}$`).MatchString(link) {
		t.Fatalf("link: %q", link)
	}
	c = e.client()
	if code, _, h := e.get(c, link); code != 303 || h.Get("Location") != "/2fa/enrol" || h.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("link, 2FA required: %d %s", code, h.Get("Location"))
	}
	if code, _, h := e.get(c, "/sites"); code != 303 || h.Get("Location") != "/2fa/enrol" {
		t.Fatalf("half session reached a page: %d", code)
	}
	// once only
	if code, _, _ := e.get(e.client(), link); code != 410 {
		t.Fatalf("link used twice: %d", code)
	}

	// two-factor login optional: password and link sign straight in
	x.optional = true
	c = e.client()
	e.ipLimitReset()
	if code, _, h := e.post(c, "/login", url.Values{"email": {"cust@example.test"}, "password": {cpw}}, "/login"); code != 303 || h.Get("Location") != "/" {
		t.Fatalf("customer login, 2FA optional: %d %s", code, h.Get("Location"))
	}
	if code, _, _ := e.get(c, "/sites/voltix-id"); code != 200 {
		t.Fatalf("optional 2FA session: %d", code)
	}
	if _, body, _ := e.get(c, "/profile"); !strings.Contains(body, `href="/2fa/enrol"`) {
		t.Fatal("profile offers no way to turn two-factor login on")
	}
	if _, body, _ := e.get(c, "/2fa/enrol"); !strings.Contains(body, `href="/profile"`) {
		t.Fatal("optional set-up has no way back")
	}
	_, out = e.extCall("POST", "/api/v1/x/hm/users/"+id+"/login", key, "")
	c = e.client()
	if code, _, h := e.get(c, out["link"].(string)); code != 303 || h.Get("Location") != "/" {
		t.Fatalf("link, 2FA optional: %d %s", code, h.Get("Location"))
	}
	if code, _, _ := e.get(c, "/sites/voltix-id"); code != 200 {
		t.Fatalf("link session: %d", code)
	}
	if _, body, _ := e.get(c, "/profile"); !strings.Contains(body, "Signed in with a one-time link") {
		t.Fatal("login history misses the link")
	}
	// an expired link
	_, out = e.extCall("POST", "/api/v1/x/hm/users/"+id+"/login", key, "")
	e.clock = e.clock.Add(61 * time.Second)
	if code, _, _ := e.get(e.client(), out["link"].(string)); code != 410 {
		t.Fatalf("expired link: %d", code)
	}

	// a customer that turned two-factor login on is still asked for its code
	var secret string
	_, body, _ := e.get(c, "/2fa/enrol")
	if m := regexp.MustCompile(`class="secret">([A-Z2-7]+)<`).FindStringSubmatch(body); m != nil {
		secret = m[1]
	}
	totp, _ := auth.TOTPCode(secret, e.clock)
	if code, _, _ := e.postWith(c, "/2fa/enrol", url.Values{"code": {totp}}, body); code != 200 {
		t.Fatalf("enrol: %d", code)
	}
	_, out = e.extCall("POST", "/api/v1/x/hm/users/"+id+"/login", key, "")
	if code, _, h := e.get(e.client(), out["link"].(string)); code != 303 || h.Get("Location") != "/login/2fa" {
		t.Fatalf("link with 2FA on: %d %s", code, h.Get("Location"))
	}
	e.ipLimitReset()
	if code, _, h := e.post(e.client(), "/login", url.Values{"email": {"cust@example.test"}, "password": {cpw}}, "/login"); code != 303 || h.Get("Location") != "/login/2fa" {
		t.Fatalf("password with 2FA on: %d %s", code, h.Get("Location"))
	}

	// a new password signs the customer out everywhere
	if code, _ := e.extCall("PUT", "/api/v1/x/hm/users/"+id+"/password", key, `{"password":"another-Pass-2026"}`); code != 200 {
		t.Fatal("new password")
	}
	if code, _, h := e.get(c, "/sites"); code != 303 || h.Get("Location") != "/login" {
		t.Fatalf("still signed in after a new password: %d", code)
	}
	// a locked customer gets no link, and a link made before the lock no longer works
	_, out = e.extCall("POST", "/api/v1/x/hm/users/"+id+"/login", key, "")
	early := out["link"].(string)
	if code, _ := e.extCall("DELETE", "/api/v1/x/hm/users/"+id, key, ""); code != 200 {
		t.Fatal("lock")
	}
	if code, _ := e.extCall("POST", "/api/v1/x/hm/users/"+id+"/login", key, ""); code != 422 {
		t.Fatalf("link for a locked user: %d", code)
	}
	if code, _, _ := e.get(e.client(), early); code != 410 {
		t.Fatalf("link of a locked user: %d", code)
	}

	// the audit log names the key on every change, never the key or a password
	var audit string
	e.st.DB.QueryRow(`SELECT group_concat(action||' '||detail, '|') FROM audit`).Scan(&audit)
	for _, want := range []string{"hm.billing.ping hello (API key billing)", "user.create cust@example.test role customer (API key billing)",
		"user.password_set cust@example.test; signed out everywhere (API key billing)", "user.login_link cust@example.test (API key billing)",
		"user.lock cust@example.test (API key billing)", "login.ok one-time link"} {
		if !strings.Contains(audit, want) {
			t.Errorf("audit misses %q", want)
		}
	}
	for _, secret := range []string{key, cpw, "another-Pass-2026", strings.TrimPrefix(link, "/login/link/")} {
		if strings.Contains(audit, secret) {
			t.Error("the audit log holds a secret")
		}
	}
}
