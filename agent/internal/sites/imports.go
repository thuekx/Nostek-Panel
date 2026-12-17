package sites

// EXT-07: imports for programs built on the panel. One archive (a cPanel full backup, a home folder backup, or any
// zip/tar of website folders with SQL dumps) is uploaded once into a staging area and scanned; the program then
// fills websites it made from the folders and dumps the scan found: WordPress through the MIG-01 import core, plain
// PHP and static websites by swapping their files in (after a before-migrate backup) and loading the dump into the
// website's own MariaDB database. The plain panel shows nothing of this.

import (
	"archive/tar"
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	// maxImports is how many archives may wait in the staging area at once.
	maxImports = 4
	// importKeep is how long a staged archive is kept.
	importKeep = 24 * time.Hour
)

var importIDRe = regexp.MustCompile(`^[0-9a-f]{16}$`)

// ImportView is one staged archive: its size, and the scan once it is done.
type ImportView struct {
	ID      string      `json:"id"`
	Size    int64       `json:"size"`
	Created int64       `json:"created"`
	State   string      `json:"state"` // scanning | ready | failed
	Error   string      `json:"error,omitempty"`
	Scan    *ImportScan `json:"scan,omitempty"`
}

// ImportScan is what the archive holds.
type ImportScan struct {
	Sites []ImportFound `json:"sites"`
	Dumps []string      `json:"dumps"`
	Email string        `json:"email,omitempty"` // a cPanel or DirectAdmin backup's contact e-mail
}

// ImportFound is one website folder of the archive.
type ImportFound struct {
	Domain  string `json:"domain,omitempty"` // a cPanel or DirectAdmin backup's domain whose document root this is
	Root    string `json:"root"`             // the folder inside the archive ("." = the top)
	Kind    string `json:"kind"`             // wordpress | php | static | empty
	Version string `json:"version,omitempty"`
	Dump    string `json:"dump,omitempty"` // the dump a WordPress folder's wp-config.php names
}

// ImportFill fills a website from a staged archive: Root is one of the scan's folders, Dump one of its dumps (""
// = none; WordPress picks the one its wp-config.php names), Skip folders inside Root left out.
type ImportFill struct {
	Import string   `json:"import"`
	Root   string   `json:"root"`
	Dump   string   `json:"dump,omitempty"`
	Skip   []string `json:"skip,omitempty"`
}

func (m *Manager) importsDir() string { return filepath.Join(m.cfg.Data, "imports") }

func (m *Manager) importDir(id string) (string, error) {
	if !importIDRe.MatchString(id) {
		return "", ErrNotFound
	}
	d := filepath.Join(m.importsDir(), id)
	if _, err := os.Stat(filepath.Join(d, "archive")); err != nil {
		return "", ErrNotFound
	}
	return d, nil
}

// pruneImports removes staged archives older than importKeep.
func (m *Manager) pruneImports() {
	list, _ := os.ReadDir(m.importsDir())
	for _, e := range list {
		if fi, err := e.Info(); err == nil && m.now().Sub(fi.ModTime()) > importKeep {
			_ = os.RemoveAll(filepath.Join(m.importsDir(), e.Name()))
		}
	}
}

// NewImport stores an uploaded archive and starts its scan.
func (m *Manager) NewImport(body io.Reader) (ImportView, error) {
	m.pruneImports()
	if err := os.MkdirAll(m.importsDir(), 0o700); err != nil {
		return ImportView{}, err
	}
	if list, _ := os.ReadDir(m.importsDir()); len(list) >= maxImports {
		return ImportView{}, fmt.Errorf("%w: %d archives already wait; remove one first", ErrBusy, len(list))
	}
	id := randHex(8)
	dir := filepath.Join(m.importsDir(), id)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return ImportView{}, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "archive.part"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		_ = os.RemoveAll(dir)
		return ImportView{}, err
	}
	n, err := io.Copy(f, &diskGuard{r: io.LimitReader(body, MaxMigrate+1), dir: dir})
	err = errors.Join(err, f.Close())
	switch {
	case err != nil:
	case n > MaxMigrate:
		err = ErrTooBig
	case n == 0:
		err = fmt.Errorf("%w: the file is empty", ErrBadInput)
	default:
		err = os.Rename(filepath.Join(dir, "archive.part"), filepath.Join(dir, "archive"))
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return ImportView{}, err
	}
	go m.scanImport(dir)
	return m.ImportStatus(id)
}

// scanImport reads the archive once and writes scan.json (or error.txt).
func (m *Manager) scanImport(dir string) {
	sc, err := scanArchive(filepath.Join(dir, "archive"))
	if err != nil {
		_ = os.WriteFile(filepath.Join(dir, "error.txt"), []byte(err.Error()), 0o600)
		return
	}
	b, _ := json.Marshal(sc)
	_ = os.WriteFile(filepath.Join(dir, "scan.json.part"), b, 0o600)
	_ = os.Rename(filepath.Join(dir, "scan.json.part"), filepath.Join(dir, "scan.json"))
}

// ImportStatus reports one staged archive.
func (m *Manager) ImportStatus(id string) (ImportView, error) {
	dir, err := m.importDir(id)
	if err != nil {
		return ImportView{}, err
	}
	fi, err := os.Stat(filepath.Join(dir, "archive"))
	if err != nil {
		return ImportView{}, ErrNotFound
	}
	v := ImportView{ID: id, Size: fi.Size(), Created: fi.ModTime().Unix(), State: "scanning"}
	if b, err := os.ReadFile(filepath.Join(dir, "error.txt")); err == nil {
		v.State, v.Error = "failed", strings.TrimPrefix(string(b), ErrBadInput.Error()+": ")
	} else if b, err := os.ReadFile(filepath.Join(dir, "scan.json")); err == nil {
		var sc ImportScan
		if json.Unmarshal(b, &sc) == nil {
			v.State, v.Scan = "ready", &sc
		}
	}
	return v, nil
}

// DropImport removes a staged archive.
func (m *Manager) DropImport(id string) error {
	dir, err := m.importDir(id)
	if err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

var (
	userdataRe = regexp.MustCompile(`(^|/)userdata/([^/]+)$`)
	homeRootRe = regexp.MustCompile(`^/home[^/]*/[^/]+(/.*)?$`)
	contactRe  = regexp.MustCompile(`(?m)^CONTACTEMAIL=([^\s,;]{3,254})\s*$`)
	udLineRe   = regexp.MustCompile(`(?m)^(documentroot|servername):\s*['"]?([^'"\s]+)['"]?\s*$`)
	// DirectAdmin: backup/<domain>/domain.conf and subdomain.list, backup/user.conf (email=), files in
	// domains/<domain>/public_html, dumps backup/<db>.sql
	daConfRe  = regexp.MustCompile(`^(?:(.*)/)?backup/([^/]+)/(domain\.conf|subdomain\.list)$`)
	daEmailRe = regexp.MustCompile(`(?m)^email=([^\s,;]{3,254})\s*$`)
	daDomRe   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
	daSubRe   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)
)

// scanArchive finds the website folders of an archive: a cPanel or DirectAdmin backup's domains with their document
// roots, every WordPress folder, and otherwise the one folder that holds everything.
func scanArchive(p string) (*ImportScan, error) {
	type udom struct{ domain, docroot, base string }
	var uds, das []udom
	email := ""
	fileDirs := map[string]bool{} // folders that hold a file
	phpDirs := map[string]bool{}
	found, dumps, err := inspectWith(p, func(name string, e arcEntry, r io.Reader) error {
		d := path.Dir(name)
		fileDirs[d] = true
		if strings.HasSuffix(name, ".php") {
			phpDirs[d] = true
		}
		inHome := strings.Contains("/"+name, "/homedir/")
		if mm := daConfRe.FindStringSubmatch(name); mm != nil && !inHome && e.size < 64<<10 &&
			!strings.Contains("/"+mm[1]+"/", "/domains/") {
			base, dom := mm[1], strings.ToLower(mm[2])
			if base == "" {
				base = "."
			}
			if !daDomRe.MatchString(dom) {
				return nil
			}
			docroot := "domains/" + dom + "/public_html"
			if mm[3] == "domain.conf" {
				das = append(das, udom{domain: dom, docroot: docroot, base: base})
				return nil
			}
			body, _ := io.ReadAll(io.LimitReader(r, 64<<10))
			for _, sub := range strings.Fields(strings.ToLower(string(body))) {
				if daSubRe.MatchString(sub) {
					das = append(das, udom{domain: sub + "." + dom, docroot: docroot + "/" + sub, base: base})
				}
			}
			return nil
		}
		if email == "" && !inHome && path.Base(name) == "user.conf" && path.Base(path.Dir(name)) == "backup" && e.size < 64<<10 {
			body, _ := io.ReadAll(io.LimitReader(r, 64<<10))
			if mm := daEmailRe.FindSubmatch(body); mm != nil {
				email = string(mm[1])
			}
			return nil
		}
		if mm := userdataRe.FindStringSubmatch(name); mm != nil && !inHome && e.size < 64<<10 {
			b := mm[2]
			if b == "main" || b == "cache" || strings.Contains(b, "_SSL") || strings.Contains(b, ".") && (strings.HasSuffix(b, ".cache") || strings.HasSuffix(b, ".json") || strings.HasSuffix(b, ".yaml")) {
				return nil
			}
			body, _ := io.ReadAll(io.LimitReader(r, 64<<10))
			u := udom{base: path.Dir(path.Dir(name))}
			for _, l := range udLineRe.FindAllStringSubmatch(string(body), -1) {
				if l[1] == "documentroot" {
					u.docroot = l[2]
				} else {
					u.domain = strings.ToLower(l[2])
				}
			}
			if u.domain != "" && u.docroot != "" {
				uds = append(uds, u)
			}
			return nil
		}
		if email == "" && !inHome && path.Base(path.Dir(name)) == "cp" && e.size < 64<<10 {
			body, _ := io.ReadAll(io.LimitReader(bufio.NewReader(r), 64<<10))
			if mm := contactRe.FindSubmatch(body); mm != nil {
				email = string(mm[1])
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	under := func(set map[string]bool, root string) bool {
		for d := range set {
			if root == "." || d == root || strings.HasPrefix(d, root+"/") {
				return true
			}
		}
		return false
	}
	kind := func(root string) ImportFound {
		f := ImportFound{Root: root, Kind: "static"}
		if c := found[root]; c != nil {
			f.Kind, f.Version = "wordpress", c.version
			if d, err := pickDump(dumps, c.config); err == nil {
				f.Dump = d
			}
		} else if under(phpDirs, root) {
			f.Kind = "php"
		} else if !under(fileDirs, root) {
			f.Kind = "empty"
		}
		return f
	}
	sc := &ImportScan{Sites: []ImportFound{}, Dumps: dumps, Email: email}
	if sc.Dumps == nil {
		sc.Dumps = []string{}
	}
	seen := map[string]bool{}
	for _, u := range uds {
		mm := homeRootRe.FindStringSubmatch(u.docroot)
		if mm == nil {
			continue
		}
		root := "homedir" + mm[1]
		if u.base != "." {
			root = u.base + "/" + root
		}
		root, ok := safeRel(root)
		if !ok {
			continue
		}
		f := kind(root)
		f.Domain = u.domain
		sc.Sites = append(sc.Sites, f)
		seen[root] = true
	}
	for _, u := range das {
		root := u.docroot
		if u.base != "." {
			root = u.base + "/" + root
		}
		root, ok := safeRel(root)
		if !ok || seen[root] {
			continue
		}
		f := kind(root)
		f.Domain = u.domain
		sc.Sites = append(sc.Sites, f)
		seen[root] = true
	}
	for dir := range found {
		if !seen[dir] {
			sc.Sites = append(sc.Sites, kind(dir))
			seen[dir] = true
		}
	}
	if len(sc.Sites) == 0 {
		sc.Sites = append(sc.Sites, kind(topFolder(fileDirs)))
	}
	sort.Slice(sc.Sites, func(i, j int) bool {
		a, b := sc.Sites[i], sc.Sites[j]
		if (a.Domain == "") != (b.Domain == "") {
			return a.Domain != ""
		}
		if a.Domain != b.Domain {
			return a.Domain < b.Domain
		}
		return a.Root < b.Root
	})
	return sc, nil
}

// topFolder is the one top folder every file is in, else "." (the archive's top).
func topFolder(dirs map[string]bool) string {
	top := ""
	for d := range dirs {
		first, _, _ := strings.Cut(d, "/")
		if d == "." || top != "" && first != top {
			return "."
		}
		top = first
	}
	if top == "" {
		return "."
	}
	return top
}

// FillSite fills a website from a staged archive and returns the job. WordPress websites go through the MIG-01 import
// core; plain PHP and static websites get the folder's files, and the dump when the website has a MariaDB database.
func (m *Manager) FillSite(id string, f ImportFill) (string, error) {
	v, err := m.ImportStatus(f.Import)
	if err != nil {
		return "", err
	}
	if v.State != "ready" {
		return "", fmt.Errorf("%w: the archive is not scanned yet or could not be read", ErrBadInput)
	}
	var hit *ImportFound
	for i := range v.Scan.Sites {
		if v.Scan.Sites[i].Root == f.Root {
			hit = &v.Scan.Sites[i]
		}
	}
	if hit == nil || hit.Kind == "empty" {
		return "", fmt.Errorf("%w: the archive has no website folder %q", ErrBadInput, f.Root)
	}
	if f.Dump != "" && !contains(v.Scan.Dumps, f.Dump) {
		return "", fmt.Errorf("%w: the archive has no dump %q", ErrBadInput, f.Dump)
	}
	if len(f.Skip) > 16 {
		return "", fmt.Errorf("%w: at most 16 folders can be left out", ErrBadInput)
	}
	for _, d := range f.Skip {
		if c, ok := safeRel(d); !ok || c != d || f.Root != "." && !strings.HasPrefix(d, f.Root+"/") {
			return "", fmt.Errorf("%w: %q is not a folder inside %q", ErrBadInput, d, f.Root)
		}
	}
	s, err := m.readySite(id)
	if err != nil {
		return "", err
	}
	from := &migrateFrom{dump: f.Dump, skip: f.Skip}
	archive := filepath.Join(m.importsDir(), f.Import, "archive")
	switch app := s.AppName(); {
	case s.IsWP():
		if err := m.linkInto(archive, m.migrateDir(id)); err != nil {
			return "", err
		}
		root := f.Root
		return m.startMigrate(id, MigrateRequest{Way: "backup", Root: root}, from)
	case app == "php" || app == "static":
		if f.Dump != "" && (!s.HasDB() || s.IsPostgres()) {
			return "", fmt.Errorf("%w: the website has no MariaDB database to load the dump into", ErrBadInput)
		}
		return m.startFill(s, archive, f.Root, from)
	default:
		return "", fmt.Errorf("%w: only WordPress, plain PHP and static websites can be filled from an archive", ErrBadInput)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// linkInto puts the staged archive where a backup migration reads it: a hard link, else a copy.
func (m *Manager) linkInto(archive, dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	dst := filepath.Join(dir, "archive")
	_ = os.Remove(dst)
	_ = os.Remove(filepath.Join(dir, "database"))
	if os.Link(archive, dst) == nil {
		return nil
	}
	in, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, &diskGuard{r: in, dir: dir})
	if err = errors.Join(err, out.Close()); err != nil {
		_ = os.Remove(dst)
	}
	return err
}

// startFill swaps a plain PHP or static website's files for the folder's (and loads the dump) in a job.
func (m *Manager) startFill(s Site, archive, root string, from *migrateFrom) (string, error) {
	fi, err := os.Stat(archive)
	if err != nil {
		return "", err
	}
	if free := freeBytes(m.cfg.Data); free >= 0 && free < fi.Size()*3/2+(1<<30) {
		return "", fmt.Errorf("%w: not enough free disk to unpack the archive (%d MB free)", ErrBadInput, free>>20)
	}
	if !m.mu.TryLock() {
		return "", ErrBusy
	}
	j := m.jobs.New("import", s.ID)
	go func() {
		defer m.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Hour)
		defer cancel()
		mg := &migration{m: m, j: j, s: s, from: *from}
		defer mg.cleanup()
		if err := mg.fill(ctx, archive, root); err != nil {
			if mg.safe != "" {
				err = fmt.Errorf("%w — the website can be put back with the backup %s", err, mg.safe)
			}
			j.Fail(err.Error())
			return
		}
		j.Step(fmt.Sprintf("done %d files from %s, backup %s", mg.files, root, mg.safe))
		j.Done("")
	}()
	return j.ID, nil
}

func (mg *migration) fill(ctx context.Context, archive, root string) error {
	m, s := mg.m, mg.s
	if err := mg.open(); err != nil {
		return err
	}
	mg.j.Step("backup")
	name, err := m.backup(ctx, mg.j, s, "before-migrate")
	if err != nil {
		return fmt.Errorf("the safety backup before the import failed, nothing was changed: %w", err)
	}
	mg.safe = name
	mg.j.Step("copy files")
	prefix := ""
	if root != "." {
		prefix = root + "/"
	}
	err = walkArchive(archive, func(e arcEntry, r io.Reader) error {
		name, ok := safeRel(e.name)
		if !ok {
			return nil // checked by the scan
		}
		if mg.from.dump != "" && name == mg.from.dump {
			return copyDump(r, name, mg.dump)
		}
		if prefix != "" && !strings.HasPrefix(name, prefix) || mg.from.skips(name) {
			return nil
		}
		rel := strings.TrimPrefix(name, prefix)
		if rel == "" || rel == "." {
			return nil
		}
		if err := mg.put(rel, e.typ, e.mode, e.mtime, e.link, e.size, r); err != nil {
			return fmt.Errorf("unpacking %s: %w", rel, err)
		}
		if mg.files%2000 == 0 && e.typ == tar.TypeReg {
			mg.j.Progress(fmt.Sprintf("%d files", mg.files))
		}
		return nil
	})
	if err != nil {
		return err
	}
	if mg.from.dump != "" {
		mg.j.Step("load database")
		f, err := os.Open(mg.dump)
		if err != nil {
			return err
		}
		in := &sqlFilter{br: bufio.NewReaderSize(f, 1<<20)}
		var out []byte
		if s.IsNative() {
			if out, err = m.nativeLoad(ctx, s, in); err != nil {
				err = dbErr(out)
			}
		} else {
			reset, rargs := m.resetArgs(s)
			if out, err = m.compose(ctx, s.ID, strings.NewReader(reset), rargs...); err == nil {
				out, err = m.compose(ctx, s.ID, in, m.loadArgs(s)...)
			}
			if err != nil {
				err = sqlErr(s, out)
			}
		}
		f.Close()
		if err != nil {
			return fmt.Errorf("loading the database failed: %w", err)
		}
	}
	mg.root.Close()
	mg.root = nil
	mg.j.Step("switch files")
	return m.switchFiles(ctx, s, mg.stage, func() { mg.stage = "" })
}
