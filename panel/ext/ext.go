// Package ext holds the extension points of the panel (EXT-01): an add-on built on the panel, as a Go program that
// imports github.com/thuekx/nostek-panel/panel/app, can let people other than the server's admin sign in and use
// only the websites it allows them, and can add its own pages. The panel works fully without any extension: every
// field is optional and a user that is not an admin can do nothing unless an extension allows it.
//
// What the panel always enforces, whatever an extension says:
//   - users whose role is not "admin" get 404 for every server-wide page (settings, server disk, audit log, trash,
//     updates, API keys …) and for any website page Access does not allow: deny by default, so a page added to the
//     panel later stays admin-only until it is listed for other users;
//   - some website actions stay admin-only because they reach outside the website (see AdminOnly);
//   - sign-in, two-factor login, CSRF checks and the audit log are the panel's own and cannot be skipped.
package ext

import (
	"context"
	"html/template"
	"io"
	"mime/multipart"
	"net/http"
	"time"
)

// RoleAdmin is the role of the server's admins; every other role is limited by Access.
const RoleAdmin = "admin"

// User is a signed-in panel user.
type User struct {
	ID    int64
	OrgID int64
	Email string
	Role  string
}

// Admin reports whether u is one of the server's admins.
func (u User) Admin() bool { return u.Role == RoleAdmin }

// Request is one use of a website by a user that is not an admin.
type Request struct {
	Site   string // the website's id
	Page   string // the route, e.g. "GET /files/{id}" or "POST /sites/{id}"
	Action string // for a form post, the form's "op" (or "action") value; "" otherwise
}

// Create is a website a user that is not an admin wants to make.
type Create struct {
	Domain string
	App    string // "" for WordPress, else the app kind (php, static, laravel, node …)
	Engine string // "docker" or "native"
}

// Event is something that happened to a website.
type Event string

const (
	SiteCreated Event = "created" // a create job started; the website's id is known
	SiteDeleted Event = "deleted" // the website went to the trash
)

// MenuItem is an extra entry of the panel's menu.
type MenuItem struct {
	Href  string // a path of the extension, "/x/<name>/…"
	Label string
}

// Site is a website as an extension sees it.
type Site struct {
	ID, Domain, App, Status string
}

// TrashedSite is a deleted website in the trash: Entry restores it until Purge, when it is removed for good.
type TrashedSite struct {
	Site
	Entry          string
	Deleted, Purge time.Time
}

// GroupLimits are the limits a website group shares: CPU (100 = one core), memory in MB, processes and the disk
// space of its websites in MB (0 = no disk limit; a disk limit needs project quota on the server). IOMBps and IOPS
// limit the disk speed of its websites together, read and write each, in MB and operations per second (0 = no
// limit; GRP-04). Inodes limits the number of files and folders of its websites together (0 = no limit; needs
// project quota like Disk; GRP-04).
type GroupLimits struct {
	CPU, Memory, Tasks, Disk int
	IOMBps, IOPS             int
	Inodes                   int
}

// Group is a website group: its limits, its websites and the memory and disk space it uses now in MB (-1 = unknown).
// CPUUsec is the CPU time its websites used so far in microseconds (-1 = unknown); two readings a while apart give
// the CPU share in between (100% = one core). IORead and IOWrite are the bytes its websites read and wrote so far
// (-1 = unknown; GRP-04), counted the same way. InodesUsed is the files and folders its websites have now (-1 =
// unknown; GRP-04).
type Group struct {
	Name string
	GroupLimits
	Sites             []string
	MemUsed, DiskUsed int
	CPUUsec           int64
	IORead, IOWrite   int64
	InodesUsed        int
	Hits              LimitHits // GRP-05
}

// LimitHits count how often a group's websites ran into a limit since its slice started (-1 = unknown; GRP-05):
// MemoryMax = memory reached its limit and had to be freed, OOMKills = a process was stopped for lack of memory,
// CPUThrottled = periods in which CPU was held back at the limit (CPUThrottledUsec = for how long), TasksMax = a new
// process or thread was refused. Two readings a while apart give the hits in between; a smaller second reading means
// the slice started again (count from 0).
type LimitHits struct {
	MemoryMax, OOMKills, CPUThrottled, CPUThrottledUsec, TasksMax int64
}

// NewSite is a website an extension makes with Host.CreateSite (EXT-07).
type NewSite struct {
	Domain     string
	App        string // "wordpress" (or ""), "php" or "static"
	PHP        string // a PHP version of the panel's list; "" = the panel's default (static: none)
	Server     string // "apache" or "nginx"; "" = apache (static: always nginx)
	Engine     string // "" = Docker, "native" (when the server has the native engine)
	Database   bool   // php: the website gets its own MariaDB database (to load a dump into)
	Title      string // WordPress: the site title
	AdminEmail string // WordPress: the first administrator's e-mail
}

// Job is a panel job: State is running, done or failed; Steps are the steps so far, Error why it failed.
type Job struct {
	ID, Kind, Site, State string
	Steps                 []string
	Error, Progress       string
}

// Import is an archive staged with Host.NewImport (EXT-07): a cPanel full backup, a home folder backup, or any zip,
// tar or tar.gz of website folders with SQL dumps, at most 20 GB, kept one day. State is scanning, ready (Scan is
// set) or failed (Error says why).
type Import struct {
	ID      string
	Size    int64
	Created time.Time
	State   string
	Error   string
	Scan    *ImportScan
}

// ImportScan is what a staged archive holds: its website folders, every SQL dump (.sql, .sql.gz) and, for a cPanel
// backup, the account's contact e-mail.
type ImportScan struct {
	Sites []ImportFound
	Dumps []string
	Email string
}

// ImportFound is one website folder of a staged archive. Domain is set for a cPanel backup's domains (main, addon
// and sub domains, from its userdata). Kind is wordpress, php, static or empty (a document root without files).
// Dump is the dump a WordPress folder's wp-config.php names, when the archive has it.
type ImportFound struct {
	Domain, Root, Kind, Version, Dump string
}

// ImportFill fills a website from a staged archive: Root is one of its scan's folders, Dump one of its dumps ("" =
// none; WordPress takes the one its wp-config.php names), Skip folders inside Root to leave out (other websites'
// folders, at most 16).
type ImportFill struct {
	Import, Root, Dump string
	Skip               []string
}

// Host is what an extension may ask of the panel.
type Host interface {
	// User is the signed-in user of r (only inside the extension's own pages).
	User(r *http.Request) (User, bool)
	// CSRF is the token every form of the extension must send as the field "csrf".
	CSRF(r *http.Request) string
	// Lang is the user's language ("id" or "en").
	Lang(r *http.Request) string
	// Page draws body inside the panel's layout with the given title. body must be made with html/template.
	Page(w http.ResponseWriter, r *http.Request, title string, body template.HTML)
	// Audit writes the audit log as the signed-in user of r.
	Audit(r *http.Request, action, detail string)
	// NewUser makes a user of the admin's organisation with a random password and returns its id and a one-time
	// link path ("/reveal/…", 15 minutes) that shows the password once. The user sets up two-factor login at the first sign-in.
	NewUser(r *http.Request, email, role string) (int64, string, error)
	// SetLocked locks or unlocks a user that is not an admin. Locking signs the user out everywhere.
	SetLocked(r *http.Request, id int64, locked bool) error
	// DeleteUser removes a user that is not an admin and signs it out.
	DeleteUser(r *http.Request, id int64) error
	// ActAs lets the admin of r act as user id (not an admin, not locked) for up to one hour: the browser gets a
	// session of that user, the admin's own session is kept for "Return". Only an admin signed in as itself with
	// two-factor login may; every page shows who acts, every audit entry names the admin, and the user's password,
	// passkeys and two-factor login cannot be changed meanwhile. The caller redirects to "/" when it returns nil.
	ActAs(w http.ResponseWriter, r *http.Request, id int64) error
	// Sites lists every website of the server.
	Sites(ctx context.Context) ([]Site, error)
	// SiteAction starts or stops a website ("start", "stop").
	SiteAction(ctx context.Context, id, action string) error
	// DeleteSite moves a website to the trash; it returns the trash entry.
	DeleteSite(ctx context.Context, id string) (string, error)
	// Trash lists the deleted websites that can still be restored.
	Trash(ctx context.Context) ([]TrashedSite, error)
	// RestoreSite brings a trash entry back (files, database, settings) and returns the website's id. It fails when
	// a website with that id exists again.
	RestoreSite(ctx context.Context, entry string) (string, error)
	// Groups lists the website groups. A group's websites share its CPU, memory and process limits (each
	// website's own limits still apply inside them).
	Groups(ctx context.Context) ([]Group, error)
	// SetGroup makes a group or changes its limits; they apply at once. A name is 1-24 of a-z0-9.
	SetGroup(ctx context.Context, name string, l GroupLimits) error
	// DeleteGroup removes a group that has no website.
	DeleteGroup(ctx context.Context, name string) error
	// SetSiteGroup moves a website into a group ("" = none); the website restarts in it.
	SetSiteGroup(ctx context.Context, site, group string) error

	// CreateSite makes a website for by (EXT-07) and returns its id and the create job. The panel's own checks
	// apply (domain, PHP version, a free name); CheckCreate and OnSite are not called, the extension decides. by
	// may follow the job's page, and the audit log names by. A new WordPress website's first administrator password
	// is not shown: fill the website with FillSite, which brings the old site's users.
	CreateSite(ctx context.Context, by User, c NewSite) (site, job string, err error)
	// Job reads a job (a create or fill job).
	Job(ctx context.Context, id string) (Job, error)
	// NewImport stages an archive and starts its scan; read the scan with Import. At most 4 archives wait at once.
	NewImport(ctx context.Context, body io.Reader) (Import, error)
	// Import reads a staged archive and, once scanned, what it holds.
	Import(ctx context.Context, id string) (Import, error)
	// DropImport removes a staged archive (else it goes after a day).
	DropImport(ctx context.Context, id string) error
	// Upload is the rest of a streamed upload's form, after the "csrf" field the panel checked (only inside a route
	// marked Upload).
	Upload(r *http.Request) (*multipart.Reader, bool)
	// FillSite fills a ready website from a staged archive and returns the job: a WordPress website through the
	// WordPress migration (files, database, table prefix, the addresses rewritten to the website's), a plain PHP or
	// static website by swapping its files for the folder's and loading the dump into its own MariaDB database. A
	// before-migrate backup is made first, so the website can be put back. The staged archive stays for the next
	// website. by may follow the job's page, and the audit log names by.
	FillSite(ctx context.Context, by User, site string, f ImportFill) (string, error)
}

// Route is an extension page, served at "/x/<name><Path>" for the signed-in users the handler itself accepts.
// Pattern is a method and a path, e.g. "GET /accounts" or "POST /accounts/{id}". The panel checks sign-in,
// two-factor login and, for POST, the CSRF field before the handler runs.
//
// Upload marks a POST route that takes a streamed multipart/form-data upload (EXT-07), for example an archive of
// many gigabytes: the form's first field must be "csrf", the panel checks it without reading the rest, allows up to
// 40 GB and 12 hours, and the handler reads the remaining parts with Host.Upload. A multipart body sent to any other
// route is refused.
type Route struct {
	Pattern string
	Handler http.HandlerFunc
	Upload  bool
}

// Extensions are the extension points. The zero value is the plain panel.
type Extensions struct {
	// Name is the extension's short name ([a-z0-9]{2,16}); its pages are under /x/<name>/.
	Name string
	// Access decides whether u, who is not an admin, may make the request. nil allows nothing.
	Access func(u User, req Request) bool
	// CheckCreate decides whether u, who is not an admin, may make the website; the error text is shown on the
	// form. nil means only admins make websites.
	CheckCreate func(u User, c Create) error
	// OnSite is told about websites made or deleted by any user.
	OnSite func(ev Event, u User, site string)
	// Start runs once when the panel starts, with the panel's Host; Routes and Menu are read after it.
	Start func(h Host) error
	// Routes are the extension's pages.
	Routes []Route
	// Menu gives the extra menu entries for u.
	Menu func(u User) []MenuItem
	// MayMakeUser decides whether manager, who is not an admin, may make a user of role with Host.NewUser (EXT-05).
	// nil means only admins make users. An admin is never made this way.
	MayMakeUser func(manager User, role string) bool
	// Manages decides whether manager, who is not an admin, may lock, delete and act as target with Host.SetLocked,
	// Host.DeleteUser and Host.ActAs (EXT-05). nil means only admins do. An admin, or the manager itself, is never a
	// target. Acting keeps its rules: two-factor login, one hour, and the audit names the acting user.
	Manages func(manager, target User) bool
	// BackupFiles (EXT-06) is called just before every server backup (made by hand, on schedule, or before an update).
	// It writes consistent copies of the extension's own files into dir (a SQLite database: VACUUM INTO) and returns
	// their names: plain names of lower-case letters, digits, ".", "_" and "-", at most 16, none of the panel's own
	// files (panel.*, alerts.key, *-wal, *-shm, *-journal). A restore of that backup puts each file back into the
	// panel's data folder, next to the panel's database, under the same name, while the panel is stopped; the files
	// it replaces are moved aside like the panel's. An error stops the backup. nil: no extension files in backups.
	BackupFiles func(dir string) ([]string, error)
}

// AdminOnly are website actions only admins may use, whatever Access allows: they reach outside the website
// (resource limits, the server firewall, the server's DNS account, a second website).
var AdminOnly = map[string][]string{
	"POST /sites/{id}":          {"limits"},
	"POST /db/{id}":             {"remote"},
	"POST /domains/{id}/cert":   {"wildcard"},
	"POST /wp/{id}":             {"staging", "push"},
	"GET /terminal/{id}":        nil, // nil: the whole page
	"POST /terminal/{id}":       nil,
	"GET /terminal/{id}/socket": nil,
	"GET /stack/{id}":           nil,
}
