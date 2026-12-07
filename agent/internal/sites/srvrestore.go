package sites

// BAK-04: restore a server backup from the panel, as a second way next to the installer's --restore (which stays as
// it is). The flow on a freshly installed server:
//
//  1. the file comes in: uploaded through the panel (RestoreUpload) or fetched from a backup destination
//     (StartRestoreFetch, S3 or SFTP); it waits in <data>/server-restore-in/incoming.npbk (root only);
//  2. the check (StartRestoreCheck) reads the whole file with the passphrase, as the installer does, and changes
//     nothing. The passphrase then stays in the agent's memory only, for RestoreHold, so the restore can start
//     without typing it again; it is never written anywhere;
//  3. the restore (StartServerRestore) needs a server without websites and a panel at least as new as the one that
//     made the backup. In one job: the websites (as server-restore sites), then the panel: the panel container is
//     stopped, its database and alert key are moved aside (".before-restore-<time>", never deleted) and replaced by
//     the backup's, and the panel starts again; when it does not come back healthy its own files are put back.
//
// The result is kept in <data>/server-backup/restore-last.json, so the admins of the restored panel (who sign in
// with their old accounts) see it, and the panel notes it once in its audit log.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/thuekx/nostek-panel/agent/internal/npbk"
)

const (
	// RestoreHold is how long a checked passphrase is kept in memory for the restore to start.
	RestoreHold = 30 * time.Minute
	// MaxRestoreFile is the largest server backup the panel takes for a restore.
	MaxRestoreFile = 1 << 40
	restoreIn      = "server-restore-in"
	restoreFile    = "incoming.npbk"
	restoreSource  = "source.json"
	restoreLast    = "restore-last.json"
	// PanelService is the compose service of the panel in the core project.
	PanelService = "panel"
)

// panelHealthWait is how long the restored panel may take to answer as healthy (tests shorten it).
var panelHealthWait = 2 * time.Minute

type restoreState struct {
	mu    sync.Mutex
	busy  bool // a fetch, check or restore runs
	job   string
	pass  string // the checked passphrase, in memory only, until `until`
	until time.Time
	man   *ServerManifest
	size  int64     // the file the check read
	mod   time.Time //
}

// RestoreFile is the server backup waiting for a restore.
type RestoreFile struct {
	Source string `json:"source"` // "upload <name>" or "<destination name>: <file>"
	Size   int64  `json:"size"`
	Added  int64  `json:"added"`
}

// RestorePlanSite says what the restore does with one website of the backup.
type RestorePlanSite struct {
	ID     string `json:"id"`
	Domain string `json:"domain"`
	App    string `json:"app"`
	Engine string `json:"engine"`
	Action string `json:"action"` // restore | skip-native
}

// RestoreResult is the last restore started from the panel.
type RestoreResult struct {
	At       int64        `json:"at"`
	Source   string       `json:"source"`
	Host     string       `json:"host"`     // the server the backup was made on
	Made     int64        `json:"made"`     // when the backup was made
	Panel    string       `json:"panel"`    // the panel release that made it
	PanelOK  bool         `json:"panel_ok"` // the panel's database and key were restored
	PanelMsg string       `json:"panel_msg,omitempty"`
	Aside    string       `json:"aside,omitempty"` // suffix of the panel files moved aside
	Sites    []SiteResult `json:"sites"`
	Noted    bool         `json:"noted"` // the panel wrote it into its audit log
}

// RestoreView is the restore part of the server backup page.
type RestoreView struct {
	File     *RestoreFile      `json:"file,omitempty"`
	Checked  bool              `json:"checked"`         // the passphrase opened the file and is held
	Until    int64             `json:"until,omitempty"` // until when it is held
	Manifest *ServerManifest   `json:"manifest,omitempty"`
	Plan     []RestorePlanSite `json:"plan,omitempty"`
	Sites    int               `json:"sites"`              // websites on this server now
	Blockers []string          `json:"blockers,omitempty"` // websites | newer | disk
	Free     int64             `json:"free"`
	Job      *JobView          `json:"job,omitempty"` // the running or last fetch, check or restore
	Last     *RestoreResult    `json:"last,omitempty"`
}

// DestFile is one server backup at a destination.
type DestFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"` // -1 when the destination does not say
}

func (m *Manager) restoreDir() string  { return filepath.Join(m.cfg.Data, restoreIn) }
func (m *Manager) restorePath() string { return filepath.Join(m.restoreDir(), restoreFile) }

// forget drops the held passphrase; the caller holds rst.mu.
func (r *restoreState) forget() {
	r.pass, r.until, r.man, r.size, r.mod = "", time.Time{}, nil, 0, time.Time{}
}

// held is the checked passphrase and manifest when they are still valid for the file on disk; the caller holds rst.mu.
func (m *Manager) held() (string, *ServerManifest, bool) {
	r := &m.rst
	if r.pass == "" || r.man == nil {
		return "", nil, false
	}
	fi, err := os.Stat(m.restorePath())
	if m.now().After(r.until) || err != nil || fi.Size() != r.size || !fi.ModTime().Equal(r.mod) {
		r.forget()
		return "", nil, false
	}
	return r.pass, r.man, true
}

// begin marks a restore step as running.
func (m *Manager) begin() error {
	m.rst.mu.Lock()
	defer m.rst.mu.Unlock()
	if m.rst.busy {
		return ErrBusy
	}
	m.rst.busy = true
	return nil
}

func (m *Manager) end() {
	m.rst.mu.Lock()
	defer m.rst.mu.Unlock()
	m.rst.busy = false
}

func normVer(v string) string {
	if v != "" && !strings.HasPrefix(v, "v") {
		return "v" + v
	}
	return v
}

// restorePlan says what happens with each website of a backup.
func restorePlan(man *ServerManifest) []RestorePlanSite {
	out := make([]RestorePlanSite, 0, len(man.Sites))
	for _, s := range man.Sites {
		a := "restore"
		if s.Engine == "native" {
			a = "skip-native"
		}
		out = append(out, RestorePlanSite{ID: s.ID, Domain: s.Domain, App: s.App, Engine: s.Engine, Action: a})
	}
	return out
}

// RestoreStatus is the restore part of the server backup page; panelVersion is the running panel's release.
func (m *Manager) RestoreStatus(panelVersion string) RestoreView {
	v := RestoreView{Free: freeBytes(m.cfg.Data)}
	list, _ := m.List()
	v.Sites = len(list)
	var src RestoreFile
	if fi, err := os.Stat(m.restorePath()); err == nil && fi.Mode().IsRegular() {
		_ = m.readJSONAt(filepath.Join(m.restoreDir(), restoreSource), &src)
		src.Size = fi.Size()
		if src.Added == 0 {
			src.Added = fi.ModTime().Unix()
		}
		v.File = &src
	}
	m.rst.mu.Lock()
	if _, man, ok := m.held(); ok {
		v.Checked, v.Until, v.Manifest, v.Plan = true, m.rst.until.Unix(), man, restorePlan(man)
	}
	if m.rst.job != "" {
		if j := m.jobs.Get(m.rst.job); j != nil {
			jv := j.View()
			v.Job = &jv
		}
	}
	m.rst.mu.Unlock()
	if v.Sites > 0 {
		v.Blockers = append(v.Blockers, "websites")
	}
	if v.Manifest != nil && verNewer(normVer(v.Manifest.Panel), normVer(panelVersion)) {
		v.Blockers = append(v.Blockers, "newer")
	}
	if v.File != nil && v.Free >= 0 && v.Free < 2*v.File.Size {
		v.Blockers = append(v.Blockers, "disk")
	}
	var last RestoreResult
	if m.readJSONAt(filepath.Join(m.planDir(), restoreLast), &last) == nil && last.At > 0 {
		v.Last = &last
	}
	return v
}

func (m *Manager) readJSONAt(p string, v any) error {
	b, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	if len(b) > 1<<20 {
		return errors.New("file too large")
	}
	return json.Unmarshal(b, v)
}

// takeIn moves a fully written file into place as the waiting backup, after checking that it looks like one.
func (m *Manager) takeIn(part, source string) error {
	f, err := os.Open(part)
	if err != nil {
		return err
	}
	head := make([]byte, 8)
	n, _ := io.ReadFull(f, head)
	f.Close()
	if !npbk.Looks(head[:n]) {
		_ = os.Remove(part)
		return fmt.Errorf("%w: %s", ErrBadInput, npbk.ErrFormat.Error())
	}
	m.rst.mu.Lock()
	m.rst.forget()
	m.rst.mu.Unlock()
	if err := os.Rename(part, m.restorePath()); err != nil {
		return err
	}
	return m.writeJSONAt(filepath.Join(m.restoreDir(), restoreSource), RestoreFile{Source: source, Added: m.now().Unix()})
}

func (m *Manager) writeJSONAt(p string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(p, b, 0o600)
}

func (m *Manager) restoreInbox() error {
	if err := os.MkdirAll(m.restoreDir(), 0o700); err != nil {
		return err
	}
	return os.Chmod(m.restoreDir(), 0o700)
}

// RestoreUpload takes a server backup sent through the panel (size is its length when known, else -1).
func (m *Manager) RestoreUpload(name string, size int64, r io.Reader) (int64, error) {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	if !strings.HasSuffix(strings.ToLower(name), ".npbk") || len(name) > 200 {
		return 0, fmt.Errorf("%w: choose a server backup file (.npbk)", ErrBadInput)
	}
	if size > MaxRestoreFile {
		return 0, ErrTooBig
	}
	if free := freeBytes(m.cfg.Data); free >= 0 && size > 0 && free < size+size/10 {
		return 0, fmt.Errorf("%w: not enough free disk space for this file (%d MB free, %d MB needed)", ErrBadInput, free>>20, (size+size/10)>>20)
	}
	if err := m.begin(); err != nil {
		return 0, err
	}
	defer m.end()
	if err := m.restoreInbox(); err != nil {
		return 0, err
	}
	part := m.restorePath() + ".part"
	w, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(w, io.LimitReader(r, MaxRestoreFile+1))
	if err = errors.Join(err, w.Sync(), w.Close()); err == nil && n > MaxRestoreFile {
		err = ErrTooBig
	}
	if err == nil && size >= 0 && n != size {
		err = fmt.Errorf("%w: the upload stopped before the end", ErrBadInput)
	}
	if err != nil {
		_ = os.Remove(part)
		return 0, err
	}
	return n, m.takeIn(part, "upload "+name)
}

// ClearRestore removes the waiting file and forgets the passphrase.
func (m *Manager) ClearRestore() error {
	if err := m.begin(); err != nil {
		return err
	}
	defer m.end()
	m.rst.mu.Lock()
	m.rst.forget()
	m.rst.mu.Unlock()
	for _, x := range []string{restoreFile, restoreFile + ".part", restoreSource} {
		_ = os.Remove(filepath.Join(m.restoreDir(), x))
	}
	return nil
}

// DestBackups lists the server backups at a destination, newest first.
func (m *Manager) DestBackups(ctx context.Context, id string) ([]DestFile, error) {
	x, err := m.dest(id)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	out := []DestFile{}
	switch x.Kind {
	case "s3":
		pfx := ""
		if x.Prefix != "" {
			pfx = x.Prefix + "/"
		}
		objs, err := m.s3Client(x).List(ctx, pfx+"nostek-server-")
		if err != nil {
			return nil, err
		}
		for _, o := range objs {
			if n := strings.TrimPrefix(o.Key, pfx); isBackupName(n) {
				out = append(out, DestFile{Name: n, Size: o.Size})
			}
		}
	case "sftp":
		if m.fw == nil {
			return nil, errors.New("the host tools are not available")
		}
		if err := m.ensureSSHKey(ctx); err != nil {
			return nil, err
		}
		if _, err := m.pinHost(ctx, x); err != nil {
			return nil, err
		}
		names, err := m.sftpList(ctx, x)
		if err != nil {
			return nil, err
		}
		for _, n := range names {
			if isBackupName(n) {
				out = append(out, DestFile{Name: n, Size: -1})
			}
		}
	}
	slices.SortFunc(out, func(a, b DestFile) int { return strings.Compare(b.Name, a.Name) })
	return out, nil
}

// StartRestoreFetch copies one server backup from a destination to this server for a restore (job server-fetch).
func (m *Manager) StartRestoreFetch(id, name string) (string, error) {
	if !isBackupName(name) {
		return "", ErrNotFound
	}
	x, err := m.dest(id)
	if err != nil {
		return "", err
	}
	if x.Kind == "sftp" && m.fw == nil {
		return "", errors.New("the host tools are not available")
	}
	if err := m.begin(); err != nil {
		return "", err
	}
	if err := m.restoreInbox(); err != nil {
		m.end()
		return "", err
	}
	j := m.jobs.New("server-fetch", "")
	m.rst.mu.Lock()
	m.rst.job = j.ID
	m.rst.mu.Unlock()
	go func() {
		defer m.end()
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Hour)
		defer cancel()
		j.Step("download")
		part := m.restorePath() + ".part"
		err := m.fetch(ctx, j, x, name, part)
		if err == nil {
			err = m.takeIn(part, x.Name+": "+name)
		}
		if err != nil {
			_ = os.Remove(part)
			j.Fail(trimMsg(err.Error()))
			return
		}
		j.Step("done " + name)
		j.Done("")
	}()
	return j.ID, nil
}

func (m *Manager) fetch(ctx context.Context, j *Job, x BackupDest, name, part string) error {
	switch x.Kind {
	case "s3":
		body, size, err := m.s3Client(x).Get(ctx, s3Key(x, name))
		if err != nil {
			return err
		}
		defer body.Close()
		if free := freeBytes(m.cfg.Data); free >= 0 && size > 0 && free < size+size/10 {
			return fmt.Errorf("not enough free disk space for this file (%d MB free, %d MB needed)", free>>20, (size+size/10)>>20)
		}
		w, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		pw := &progressWriter{w: w, total: size, j: j}
		n, err := io.Copy(pw, io.LimitReader(body, MaxRestoreFile+1))
		if err = errors.Join(err, w.Sync(), w.Close()); err != nil {
			return err
		}
		if n > MaxRestoreFile {
			return ErrTooBig
		}
		if size >= 0 && n != size {
			return errors.New("the download stopped before the end")
		}
		return nil
	case "sftp":
		if err := m.ensureSSHKey(ctx); err != nil {
			return err
		}
		if _, err := m.pinHost(ctx, x); err != nil {
			return err
		}
		_ = os.Remove(part)
		j.Progress(x.Name)
		_, err := m.sftp(ctx, x, "get "+sftpQuote(path.Join(x.Path, name))+" "+sftpQuote(part)+"\n")
		if err == nil {
			err = os.Chmod(part, 0o600)
		}
		return err
	}
	return ErrNotFound
}

type progressWriter struct {
	w     io.Writer
	done  int64
	total int64
	last  int64
	j     *Job
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	p.done += int64(n)
	if p.done-p.last >= 8<<20 || (p.total > 0 && p.done == p.total) {
		p.last = p.done
		if p.total > 0 {
			p.j.Progress(fmt.Sprintf("%d/%d MB", p.done>>20, p.total>>20))
		} else {
			p.j.Progress(fmt.Sprintf("%d MB", p.done>>20))
		}
	}
	return n, err
}

// StartRestoreCheck reads the waiting file with the passphrase (job server-check); it changes nothing. When it opens,
// the passphrase is kept in memory for RestoreHold.
func (m *Manager) StartRestoreCheck(pass string) (string, error) {
	if len([]rune(pass)) < npbk.MinPassphrase {
		return "", fmt.Errorf("%w: %s", ErrBadInput, npbk.ErrShort.Error())
	}
	if len(pass) > 1024 {
		return "", fmt.Errorf("%w: the passphrase is too long", ErrBadInput)
	}
	fi, err := os.Stat(m.restorePath())
	if err != nil {
		return "", fmt.Errorf("%w: no server backup is waiting; upload one or fetch one first", ErrBadInput)
	}
	if err := m.begin(); err != nil {
		return "", err
	}
	j := m.jobs.New("server-check", "")
	m.rst.mu.Lock()
	m.rst.forget()
	m.rst.job = j.ID
	m.rst.mu.Unlock()
	go func() {
		defer m.end()
		j.Step("check")
		j.Progress(fmt.Sprintf("%d MB", fi.Size()>>20))
		man, err := CheckServerBackup(m.restorePath(), pass)
		if err != nil {
			j.Fail(checkMsg(err))
			return
		}
		fi2, err := os.Stat(m.restorePath())
		if err != nil || fi2.Size() != fi.Size() || !fi2.ModTime().Equal(fi.ModTime()) {
			j.Fail("the file changed during the check")
			return
		}
		m.rst.mu.Lock()
		m.rst.pass, m.rst.until, m.rst.man, m.rst.size, m.rst.mod = pass, m.now().Add(RestoreHold), &man, fi.Size(), fi.ModTime()
		m.rst.mu.Unlock()
		j.Done("")
	}()
	return j.ID, nil
}

// checkMsg says in plain words why a file did not open.
func checkMsg(err error) string {
	switch {
	case errors.Is(err, npbk.ErrPassphrase):
		return "The passphrase does not open this file (or the file was changed)."
	case errors.Is(err, npbk.ErrCut):
		return "The file is incomplete: copy or download it again."
	case errors.Is(err, npbk.ErrFormat):
		return "This is not a complete Nostek server backup: " + err.Error()
	}
	return err.Error()
}

// StartServerRestore restores the checked file (job server-restore): the websites, then the panel.
func (m *Manager) StartServerRestore(panelVersion string) (string, error) {
	v := m.RestoreStatus(panelVersion)
	if len(v.Blockers) > 0 {
		switch v.Blockers[0] {
		case "websites":
			return "", fmt.Errorf("%w: this server has websites already; a restore needs a freshly installed server", ErrBadInput)
		case "newer":
			return "", fmt.Errorf("%w: the backup was made by a newer panel (%s); update this panel first", ErrBadInput, v.Manifest.Panel)
		default:
			return "", fmt.Errorf("%w: not enough free disk space for the restore", ErrBadInput)
		}
	}
	if err := m.begin(); err != nil {
		return "", err
	}
	m.rst.mu.Lock()
	pass, man, ok := m.held()
	src := ""
	if v.File != nil {
		src = v.File.Source
	}
	if !ok {
		m.rst.mu.Unlock()
		m.end()
		return "", fmt.Errorf("%w: check the file with its passphrase first (a check is kept for 30 minutes)", ErrBadInput)
	}
	m.rst.forget()
	m.rst.mu.Unlock()
	if !m.mu.TryLock() {
		m.end()
		return "", ErrBusy
	}
	j := m.jobs.New("server-restore", "")
	m.rst.mu.Lock()
	m.rst.job = j.ID
	m.rst.mu.Unlock()
	go func() {
		defer m.end()
		defer m.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 24*time.Hour)
		defer cancel()
		res := RestoreResult{At: m.now().Unix(), Source: src, Host: man.Host, Made: man.Created, Panel: man.Panel, Sites: []SiteResult{}}
		save := func() { _ = m.writeJSONAt(filepath.Join(m.planDir(), restoreLast), res) }
		_ = os.MkdirAll(m.planDir(), 0o700)
		j.Step("websites")
		sites, err := m.restoreSites(ctx, *man, m.restorePath(), pass, func(f string, a ...any) { j.Progress(fmt.Sprintf(f, a...)) })
		if err != nil {
			res.PanelMsg = "not started: the websites failed"
			save()
			j.Fail(checkMsg(err))
			return
		}
		res.Sites = sites
		j.Step("panel")
		suffix, err := m.swapPanel(ctx, j, *man, pass)
		res.Aside = suffix
		if err != nil {
			res.PanelMsg = err.Error()
			save()
			j.Fail("The websites were restored, but the panel's accounts and settings were not: " + err.Error())
			return
		}
		res.PanelOK = true
		save()
		j.Step("finish")
		for _, x := range []string{restoreFile, restoreSource} {
			_ = os.Remove(filepath.Join(m.restoreDir(), x))
		}
		j.Done("")
	}()
	return j.ID, nil
}

// panelContainers names the panel's container(s) of the core project.
func (m *Manager) panelContainers(ctx context.Context) ([]string, error) {
	raw, err := m.run.Docker(ctx, m.cfg.Data, nil, "ps", "--all", "--filter", "label=com.docker.compose.project="+CoreProject,
		"--filter", "label=com.docker.compose.service="+PanelService, "--format", "{{.Names}}")
	if err != nil {
		return nil, fmt.Errorf("docker ps failed: %s", tail(raw))
	}
	var out []string
	for _, n := range strings.Fields(string(raw)) {
		if containerName.MatchString(n) {
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("the panel container was not found")
	}
	return out, nil
}

// panelHealthy waits until every panel container runs and, when it has a health check, answers healthy.
func (m *Manager) panelHealthy(ctx context.Context, names []string) error {
	deadline := m.now().Add(panelHealthWait)
	for {
		ok := true
		for _, n := range names {
			raw, err := m.run.Docker(ctx, m.cfg.Data, nil, "inspect", "--format", "{{.State.Status}} {{if .State.Health}}{{.State.Health.Status}}{{end}}", n)
			f := strings.Fields(string(raw))
			switch {
			case err != nil || len(f) == 0:
				ok = false
			case f[0] != "running":
				ok = false
			case len(f) > 1 && f[1] == "unhealthy":
				return errors.New("the panel answered unhealthy with the restored database")
			case len(f) > 1 && f[1] != "healthy":
				ok = false
			}
		}
		if ok {
			return nil
		}
		if m.now().After(deadline) {
			return errors.New("the panel did not start with the restored database")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// swapPanel stops the panel, puts the backup's database and key in place (its own moved aside) and starts it again.
// When the panel does not come back healthy, its own files are put back and it is started again.
func (m *Manager) swapPanel(ctx context.Context, j *Job, man ServerManifest, pass string) (string, error) {
	names, err := m.panelContainers(ctx)
	if err != nil {
		return "", err
	}
	start := func() error {
		for _, n := range names {
			if o, err := m.run.Docker(ctx, m.cfg.Data, nil, "start", n); err != nil {
				return fmt.Errorf("start %s failed: %s", n, tail(o))
			}
		}
		return nil
	}
	j.Progress("stop")
	for _, n := range names {
		if o, err := m.run.Docker(ctx, m.cfg.Data, nil, "stop", "--time", "30", n); err != nil {
			_ = start()
			return "", fmt.Errorf("stop %s failed: %s", n, tail(o))
		}
	}
	j.Progress("database")
	suffix, err := m.restorePanel(man, m.restorePath(), pass)
	if err != nil {
		_ = start()
		return "", err
	}
	j.Progress("start")
	err = start()
	if err == nil {
		err = m.panelHealthy(ctx, names)
	}
	if err != nil {
		for _, n := range names {
			_, _ = m.run.Docker(ctx, m.cfg.Data, nil, "stop", "--time", "30", n)
		}
		m.putPanelBack(man, suffix)
		if serr := start(); serr != nil {
			return suffix, fmt.Errorf("%v; putting the panel's own database back also failed to start: %v", err, serr)
		}
		return suffix, fmt.Errorf("%v; the panel's own database was put back", err)
	}
	return suffix, nil
}

// MarkRestoreNoted records that the panel wrote the last restore into its audit log.
func (m *Manager) MarkRestoreNoted() error {
	p := filepath.Join(m.planDir(), restoreLast)
	var last RestoreResult
	if err := m.readJSONAt(p, &last); err != nil {
		return ErrNotFound
	}
	last.Noted = true
	return m.writeJSONAt(p, last)
}
