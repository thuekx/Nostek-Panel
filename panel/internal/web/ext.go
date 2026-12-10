package web

// EXT-01: extension points (package panel/ext). Users that are not admins may use only what an extension allows;
// with no extension they can do nothing. The checks here run in needWith, after sign-in and two-factor login.

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"io"
	"mime/multipart"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/thuekx/nostek-panel/panel/ext"
	"github.com/thuekx/nostek-panel/panel/internal/agent"
	"github.com/thuekx/nostek-panel/panel/internal/auth"
	"github.com/thuekx/nostek-panel/panel/internal/store"
)

var (
	extNameRe = regexp.MustCompile(`^[a-z0-9]{2,16}$`)
	emailRe   = regexp.MustCompile(`^[a-z0-9._%+-]{1,64}@[a-z0-9.-]{1,189}\.[a-z]{2,24}$`)
)

// accountPages are the pages every signed-in user may open (their own profile, help, signing out).
var accountPages = []string{
	"GET /{$}", "GET /login/2fa", "POST /login/2fa", "GET /2fa/enrol", "POST /2fa/enrol", "POST /logout",
	"GET /profile", "POST /profile/appearance", "POST /profile/password", "POST /profile/passkeys/begin",
	"POST /profile/passkeys/finish", "POST /profile/passkeys/delete",
	"GET /help", "GET /help/changelog", "GET /help/{slug}", "GET /sites",
	"POST /act/return", // ACT-01: an acting admin goes back to its own account
}

// jobPages are a job's pages: a user that is not an admin sees only the jobs it started.
var jobPages = []string{"GET /sites/job/{job}", "GET /sites/job/{job}/status", "POST /sites/job/{job}/secret",
	"POST /sites/job/{job}/setup-lock"}

// SetExtensions installs the extension points; call it once, before Handler.
func (s *Server) SetExtensions(e ext.Extensions) error {
	if e.Name != "" && !extNameRe.MatchString(e.Name) {
		return fmt.Errorf("extension name %q: want 2-16 of a-z0-9", e.Name)
	}
	if e.Name == "" && len(e.Routes) > 0 {
		return errors.New("extension routes need a name")
	}
	s.ext = e
	if e.Start != nil {
		if err := e.Start(extHost{s}); err != nil {
			return fmt.Errorf("extension %s: %w", e.Name, err)
		}
	}
	s.extMux = http.NewServeMux()
	s.extUploads = map[string]bool{}
	for _, rt := range s.ext.Routes {
		method, path, ok := strings.Cut(rt.Pattern, " ")
		if !ok || (method != http.MethodGet && method != http.MethodPost) || !strings.HasPrefix(path, "/") {
			return fmt.Errorf("extension route %q: want \"GET /path\" or \"POST /path\"", rt.Pattern)
		}
		if rt.Upload && method != http.MethodPost {
			return fmt.Errorf("extension route %q: an upload route is a POST route", rt.Pattern)
		}
		s.extMux.HandleFunc(method+" /x/"+e.Name+path, rt.Handler)
		if rt.Upload {
			s.extUploads[method+" /x/"+e.Name+path] = true
		}
	}
	return nil
}

// extEntry sends a streamed upload to an upload route (EXT-07) and everything else through the usual checks.
func (s *Server) extEntry(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost && strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		s.needMultipart(s.extUpload)(w, r)
		return
	}
	s.need(true, s.extServe)(w, r)
}

type extUploadKey struct{}

// extUpload checks the upload's csrf field and serves the upload route with the rest of the form.
func (s *Server) extUpload(w http.ResponseWriter, r *http.Request) {
	if s.extMux == nil {
		s.notFound(w, r)
		return
	}
	h, pat := s.extMux.Handler(r)
	if pat == "" || !s.extUploads[pat] {
		http.Error(w, "bad request", http.StatusForbidden)
		return
	}
	long(w, 12*time.Hour)
	r.Body = http.MaxBytesReader(w, r.Body, maxMigrateBody)
	mr, ok := s.multipartCSRF(r)
	if !ok {
		http.Error(w, "bad request", http.StatusForbidden)
		return
	}
	h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), extUploadKey{}, mr)))
}

// extServe serves the extension's pages; sign-in, two-factor login and CSRF were checked by need.
func (s *Server) extServe(w http.ResponseWriter, r *http.Request) {
	if s.extMux == nil {
		s.notFound(w, r)
		return
	}
	h, pat := s.extMux.Handler(r)
	if pat == "" {
		s.notFound(w, r)
		return
	}
	h.ServeHTTP(w, r)
}

func extUser(u *store.User) ext.User {
	return ext.User{ID: u.ID, OrgID: u.OrgID, Email: u.Email, Role: u.Role}
}

// mayUse decides whether u, who is not an admin, may make request r. Everything not listed is refused.
func (s *Server) mayUse(r *http.Request, u *store.User) bool {
	pat := r.Pattern
	switch {
	case slices.Contains(accountPages, pat):
		return true
	case pat == "/x/":
		return s.ext.Name != "" // the extension's handlers decide who may use them
	case slices.Contains(jobPages, pat):
		owner, ok := s.owners.owner(r.PathValue("job"))
		return ok && owner == u.ID
	case pat == "GET /sites/new" || pat == "POST /sites/new":
		return s.ext.CheckCreate != nil
	}
	id := r.PathValue("id")
	if !strings.Contains(pat, "{id}") || strings.HasPrefix(pat, "GET /audit/") || !siteRe.MatchString(id) {
		return false
	}
	action := ""
	if r.Method == http.MethodPost && r.PostForm != nil {
		if action = r.PostForm.Get("op"); action == "" {
			action = r.PostForm.Get("action")
		}
	}
	if acts, listed := ext.AdminOnly[pat]; listed && (acts == nil || slices.Contains(acts, action)) {
		return false
	}
	return s.siteAllowed(u, ext.Request{Site: id, Page: pat, Action: action})
}

func (s *Server) siteAllowed(u *store.User, req ext.Request) bool {
	if u.Role == ext.RoleAdmin {
		return true
	}
	return s.ext.Access != nil && s.ext.Access(extUser(u), req)
}

// visibleSites keeps the websites u may open.
func visibleSites[T any](s *Server, u *store.User, list []T, id func(T) string) []T {
	if u == nil || u.Role == ext.RoleAdmin {
		return list
	}
	var out []T
	for _, x := range list {
		if s.siteAllowed(u, ext.Request{Site: id(x), Page: "GET /sites/{id}"}) {
			out = append(out, x)
		}
	}
	return out
}

func (s *Server) onSite(ev ext.Event, u *store.User, site string) {
	if s.ext.OnSite != nil && u != nil {
		s.ext.OnSite(ev, extUser(u), site)
	}
}

// checkCreate asks the extension whether u may make the website (admins always may).
func (s *Server) checkCreate(u *store.User, domain, app, engine string) error {
	if u == nil || u.Role == ext.RoleAdmin {
		return nil
	}
	if s.ext.CheckCreate == nil {
		return errors.New("not allowed")
	}
	if engine == "" {
		engine = "docker"
	}
	return s.ext.CheckCreate(extUser(u), ext.Create{Domain: domain, App: app, Engine: engine})
}

// menu is the extension's menu for u.
func (s *Server) menu(u *store.User) []ext.MenuItem {
	if s.ext.Menu == nil || u == nil {
		return nil
	}
	var out []ext.MenuItem
	for _, m := range s.ext.Menu(extUser(u)) {
		if strings.HasPrefix(m.Href, "/x/"+s.ext.Name+"/") && m.Label != "" {
			out = append(out, m)
		}
	}
	return out
}

// extHost is the panel as an extension sees it.
type extHost struct{ s *Server }

func (h extHost) User(r *http.Request) (ext.User, bool) {
	u := userOf(r)
	if u == nil {
		return ext.User{}, false
	}
	return extUser(u), true
}

func (h extHost) CSRF(r *http.Request) string {
	if sess := sessOf(r); sess != nil {
		return sess.CSRF
	}
	return ""
}

func (h extHost) Lang(r *http.Request) string { return h.s.lang(r) }

type extPage struct{ Body template.HTML }

func (h extHost) Page(w http.ResponseWriter, r *http.Request, title string, body template.HTML) {
	h.s.render(w, r, "ext", page{Title: title, Active: "ext", Data: extPage{Body: body}})
}

func (h extHost) Audit(r *http.Request, action, detail string) {
	if u := userOf(r); u != nil {
		h.s.audit1(u, r, h.s.ext.Name+"."+action, detail)
	}
}

func (h extHost) NewUser(r *http.Request, email, role string) (int64, string, error) {
	admin := userOf(r) // the admin, or a user the extension lets make users (EXT-05)
	if admin == nil || (admin.Role != ext.RoleAdmin && (h.s.ext.MayMakeUser == nil || !h.s.ext.MayMakeUser(extUser(admin), role))) {
		return 0, "", errors.New("only an admin makes users")
	}
	email = strings.ToLower(strings.TrimSpace(email))
	if !emailRe.MatchString(email) || role == "" || role == ext.RoleAdmin {
		return 0, "", errors.New("bad e-mail or role")
	}
	if _, err := h.s.st.UserByEmail(email); err == nil {
		return 0, "", errors.New("this e-mail has a login already")
	}
	pw := auth.RandomPassword(20)
	hash, err := auth.HashPassword(pw)
	if err != nil {
		return 0, "", err
	}
	u, err := h.s.st.CreateUser(admin.OrgID, email, hash, role)
	if err != nil {
		return 0, "", err
	}
	tok := auth.NewToken()
	sealed, err := auth.Seal(tok, []byte(pw))
	if err != nil {
		return 0, "", err
	}
	if err := h.s.st.CreateToken(auth.TokenHash(tok), "reveal", u.ID, sealed, h.s.now().Add(15*time.Minute)); err != nil {
		return 0, "", err
	}
	h.s.audit1(admin, r, "user.create", email+" role "+role)
	return u.ID, "/reveal/" + tok, nil
}

// target is the user id that the signed-in user of r may change: an admin may change any user of its organisation
// but another admin; a user that is not an admin only the users the extension says it manages (EXT-05).
func (h extHost) target(r *http.Request, id int64) (*store.User, *store.User, error) {
	admin := userOf(r)
	if admin == nil || (admin.Role != ext.RoleAdmin && h.s.ext.Manages == nil) {
		return nil, nil, errors.New("only an admin changes users")
	}
	u, err := h.s.st.UserByID(id)
	if err != nil || u.OrgID != admin.OrgID {
		return nil, nil, store.ErrNotFound
	}
	if u.Role == ext.RoleAdmin {
		return nil, nil, store.ErrAdmin
	}
	if u.ID == admin.ID {
		return nil, nil, store.ErrNotFound
	}
	if admin.Role != ext.RoleAdmin && !h.s.ext.Manages(extUser(admin), extUser(u)) {
		return nil, nil, store.ErrNotFound
	}
	return admin, u, nil
}

func (h extHost) SetLocked(r *http.Request, id int64, locked bool) error {
	admin, u, err := h.target(r, id)
	if err != nil {
		return err
	}
	if err := h.s.st.SetUserLocked(u.ID, locked, h.s.now()); err != nil {
		return err
	}
	h.s.audit1(admin, r, map[bool]string{true: "user.lock", false: "user.unlock"}[locked], u.Email)
	return nil
}

func (h extHost) DeleteUser(r *http.Request, id int64) error {
	admin, u, err := h.target(r, id)
	if err != nil {
		return err
	}
	if err := h.s.st.DeleteUser(u.ID); err != nil {
		return err
	}
	h.s.audit1(admin, r, "user.delete", u.Email)
	return nil
}

func (h extHost) Sites(ctx context.Context) ([]ext.Site, error) {
	list, err := h.s.ag.Sites(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ext.Site, 0, len(list))
	for _, x := range list {
		out = append(out, ext.Site{ID: x.ID, Domain: x.Domain, App: x.AppName(), Status: x.Status})
	}
	return out, nil
}

func (h extHost) SiteAction(ctx context.Context, id, action string) error {
	if !siteRe.MatchString(id) || (action != "start" && action != "stop") {
		return errors.New("bad website or action")
	}
	return h.s.ag.Action(ctx, id, action)
}

func (h extHost) DeleteSite(ctx context.Context, id string) (string, error) {
	if !siteRe.MatchString(id) {
		return "", errors.New("bad website")
	}
	return h.s.ag.Delete(ctx, id)
}

func (h extHost) Trash(ctx context.Context) ([]ext.TrashedSite, error) {
	list, err := h.s.ag.Trash(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ext.TrashedSite, 0, len(list))
	for _, x := range list {
		out = append(out, ext.TrashedSite{Site: ext.Site{ID: x.ID, Domain: x.Domain, App: x.AppName(), Status: x.Status},
			Entry: x.Entry, Deleted: time.Unix(x.Deleted, 0), Purge: time.Unix(x.Purge, 0)})
	}
	return out, nil
}

func (h extHost) RestoreSite(ctx context.Context, entry string) (string, error) {
	if !entryRe.MatchString(entry) {
		return "", errors.New("bad trash entry")
	}
	return h.s.ag.Restore(ctx, entry)
}

var groupRe = regexp.MustCompile(`^[a-z0-9]{1,24}$`)

func (h extHost) Groups(ctx context.Context) ([]ext.Group, error) {
	list, err := h.s.ag.Groups(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ext.Group, 0, len(list))
	for _, g := range list {
		out = append(out, ext.Group{Name: g.Name, GroupLimits: ext.GroupLimits{CPU: g.CPU, Memory: g.Memory, Tasks: g.Tasks, Disk: g.Disk,
			IOMBps: g.IOMBps, IOPS: g.IOPS, Inodes: g.Inodes}, Sites: g.Sites, MemUsed: g.MemUsed, DiskUsed: g.DiskUsed, CPUUsec: g.CPUUsec,
			IORead: g.IORead, IOWrite: g.IOWrite, InodesUsed: g.InodesUsed,
			Hits: ext.LimitHits{MemoryMax: g.MemoryMaxEvents, OOMKills: g.OOMKills, CPUThrottled: g.CPUThrottled,
				CPUThrottledUsec: g.CPUThrottledUsec, TasksMax: g.TasksMaxEvents}})
	}
	return out, nil
}

func (h extHost) SetGroup(ctx context.Context, name string, l ext.GroupLimits) error {
	if !groupRe.MatchString(name) {
		return errors.New("bad group name")
	}
	return h.s.ag.SetGroup(ctx, name, agent.GroupLimits{CPU: l.CPU, Memory: l.Memory, Tasks: l.Tasks, Disk: l.Disk,
		IOMBps: l.IOMBps, IOPS: l.IOPS, Inodes: l.Inodes})
}

func (h extHost) DeleteGroup(ctx context.Context, name string) error {
	if !groupRe.MatchString(name) {
		return errors.New("bad group name")
	}
	return h.s.ag.DeleteGroup(ctx, name)
}

func (h extHost) SetSiteGroup(ctx context.Context, site, group string) error {
	if !siteRe.MatchString(site) || (group != "" && !groupRe.MatchString(group)) {
		return errors.New("bad website or group")
	}
	return h.s.ag.SetSiteGroup(ctx, site, group)
}

// ---------- EXT-07: websites and imports for extensions

var importRe = regexp.MustCompile(`^[0-9a-f]{16}$`)

// auditBy writes the audit log as by, outside a request (no client address).
func (h extHost) auditBy(by ext.User, action, detail string) {
	_ = h.s.st.Audit(by.OrgID, by.ID, by.Email, action, detail, "")
}

func (h extHost) CreateSite(ctx context.Context, by ext.User, n ext.NewSite) (string, string, error) {
	if by.ID == 0 {
		return "", "", errors.New("no user")
	}
	c := agent.Create{Domain: strings.ToLower(strings.TrimSpace(n.Domain)), Primary: "domain", Server: n.Server, PHP: n.PHP, Aliases: []string{}}
	if c.Server == "" {
		c.Server = "apache"
	}
	switch n.App {
	case "", "wordpress":
		c.Title, c.AdminEmail = n.Title, n.AdminEmail
	case "php":
		c.App, c.Database = "php", n.Database
		if n.Database {
			c.DBEngine = "mariadb"
		}
	case "static":
		c.App, c.Server, c.PHP = "static", "nginx", ""
	default:
		return "", "", errors.New("an extension makes WordPress, plain PHP or static websites")
	}
	if c.App != "static" && c.PHP == "" {
		cat, err := h.s.ag.Catalog(ctx)
		if err != nil {
			return "", "", err
		}
		for _, p := range cat.PHP {
			if p.Default {
				c.PHP = p.Version
			}
		}
	}
	if n.Engine == "native" {
		c.Engine, c.Server = "native", "nginx"
	}
	job, site, err := h.s.ag.CreateSite(ctx, c)
	if err != nil {
		return "", "", err
	}
	h.s.owners.set(job, by.ID)
	h.auditBy(by, "site.create", site.ID+" "+c.Domain+" "+site.AppName()+" "+c.Server+" php "+c.PHP)
	return site.ID, job, nil
}

func (h extHost) Job(ctx context.Context, id string) (ext.Job, error) {
	if !jobRe.MatchString(id) {
		return ext.Job{}, errors.New("bad job")
	}
	j, err := h.s.ag.Job(ctx, id)
	if err != nil {
		return ext.Job{}, err
	}
	return ext.Job{ID: j.ID, Kind: j.Kind, Site: j.Site, State: j.State, Steps: j.Steps, Error: j.Error, Progress: j.Progress}, nil
}

func extImport(v agent.Import) ext.Import {
	out := ext.Import{ID: v.ID, Size: v.Size, Created: time.Unix(v.Created, 0), State: v.State, Error: v.Error}
	if v.Scan != nil {
		sc := &ext.ImportScan{Dumps: v.Scan.Dumps, Email: v.Scan.Email}
		for _, f := range v.Scan.Sites {
			sc.Sites = append(sc.Sites, ext.ImportFound{Domain: f.Domain, Root: f.Root, Kind: f.Kind, Version: f.Version, Dump: f.Dump})
		}
		out.Scan = sc
	}
	return out
}

func (h extHost) NewImport(ctx context.Context, body io.Reader) (ext.Import, error) {
	v, err := h.s.ag.NewImport(ctx, body)
	if err != nil {
		return ext.Import{}, err
	}
	return extImport(v), nil
}

func (h extHost) Import(ctx context.Context, id string) (ext.Import, error) {
	if !importRe.MatchString(id) {
		return ext.Import{}, errors.New("bad import")
	}
	v, err := h.s.ag.ImportStatus(ctx, id)
	if err != nil {
		return ext.Import{}, err
	}
	return extImport(v), nil
}

func (h extHost) DropImport(ctx context.Context, id string) error {
	if !importRe.MatchString(id) {
		return errors.New("bad import")
	}
	return h.s.ag.DropImport(ctx, id)
}

func (h extHost) Upload(r *http.Request) (*multipart.Reader, bool) {
	mr, ok := r.Context().Value(extUploadKey{}).(*multipart.Reader)
	return mr, ok
}

func (h extHost) FillSite(ctx context.Context, by ext.User, site string, f ext.ImportFill) (string, error) {
	if by.ID == 0 || !siteRe.MatchString(site) || !importRe.MatchString(f.Import) {
		return "", errors.New("bad user, website or import")
	}
	job, err := h.s.ag.FillSite(ctx, site, agent.ImportFill{Import: f.Import, Root: f.Root, Dump: f.Dump, Skip: f.Skip})
	if err != nil {
		return "", err
	}
	h.s.owners.set(job, by.ID)
	h.auditBy(by, "site.import", site+" from "+f.Root)
	return job, nil
}
