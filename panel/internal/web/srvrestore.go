package web

// Restore of a server backup from the panel (BAK-04), on the Server backup page, next to the installer's --restore.
// On a freshly installed panel the first admin brings in the file (upload, or fetch from a backup destination), checks
// it with its passphrase, reads the plain summary of what changes and starts the restore with the account password.
// The passphrase goes to the agent once and is never stored, logged or shown. After the restore the panel restarts
// with the backup's accounts: the page sends the browser to the sign-in page, where the old server's admins sign in.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/thuekx/nostek-panel/panel/internal/agent"
	"github.com/thuekx/nostek-panel/panel/internal/auth"
)

// maxRestoreBody is the largest server backup upload (the agent has its own, higher, limit).
const maxRestoreBody = 200<<30 + 1<<20

type restoreData struct {
	V          agent.RestoreView
	Err        string
	FileSize   string
	FileWhen   string
	MadeWhen   string
	UntilWhen  string
	Restore    int // websites that come back
	Native     int // native websites kept as a backup to restore by hand
	Websites   bool
	Newer      bool
	Disk       bool
	Dests      []agent.BackupDest
	Pick       *agent.BackupDest // the destination whose backups are listed (?restore-dest=)
	PickList   []restorePick
	PickErr    string
	Summary    string // the plain summary for the confirmation window (APPROVAL-SUMMARY-1)
	LastWhen   string
	LastMade   string
	LastCounts map[string]int
}

type restorePick struct {
	agent.DestFile
	Human string
}

// restoreKinds are the agent jobs of a restore.
var restoreKinds = map[string]bool{"server-fetch": true, "server-check": true, "server-restore": true}

func (s *Server) restoreData(ctx context.Context, r *http.Request, dests []agent.BackupDest) restoreData {
	l := s.lang(r)
	d := restoreData{Dests: dests}
	v, err := s.ag.RestoreStatus(ctx, s.cfg.Version)
	if err != nil {
		d.Err = err.Error()
		return d
	}
	d.V = v
	when := func(u int64) string {
		if u == 0 {
			return ""
		}
		return time.Unix(u, 0).In(s.loc()).Format("02 Jan 2006 15:04")
	}
	if v.File != nil {
		d.FileSize, d.FileWhen = size(v.File.Size), when(v.File.Added)
	}
	for _, b := range v.Blockers {
		switch b {
		case "websites":
			d.Websites = true
		case "newer":
			d.Newer = true
		case "disk":
			d.Disk = true
		}
	}
	if v.Checked && v.Manifest != nil {
		d.MadeWhen, d.UntilWhen = when(v.Manifest.Created), time.Unix(v.Until, 0).In(s.loc()).Format("15:04")
		for _, p := range v.Plan {
			if p.Action == "restore" {
				d.Restore++
			} else {
				d.Native++
			}
		}
		host := v.Manifest.Host
		if host == "" {
			host = "-"
		}
		d.Summary = s.tr.T(l, "rst.ask", d.MadeWhen, host, d.Restore, d.Native)
	}
	if id := r.URL.Query().Get("restore-dest"); destIDRe.MatchString(id) {
		for i := range dests {
			if dests[i].ID == id {
				d.Pick = &dests[i]
			}
		}
		if d.Pick != nil {
			list, err := s.ag.DestBackups(ctx, id)
			if err != nil {
				d.PickErr = err.Error()
			}
			for _, x := range list {
				h := "-"
				if x.Size >= 0 {
					h = size(x.Size)
				}
				d.PickList = append(d.PickList, restorePick{x, h})
			}
		}
	}
	if v.Last != nil {
		d.LastWhen, d.LastMade = when(v.Last.At), when(v.Last.Made)
		d.LastCounts = map[string]int{}
		for _, x := range v.Last.Sites {
			d.LastCounts[x.Result]++
		}
	}
	return d
}

// noteRestore writes the last restore into this panel's audit log once: the restore replaced the database, so the
// rows written before it are gone; the first admin who opens the page afterwards records it.
func (s *Server) noteRestore(ctx context.Context, r *http.Request, d restoreData) {
	if d.V.Last == nil || d.V.Last.Noted || !d.V.Last.PanelOK {
		return
	}
	c := d.LastCounts
	s.audit1(userOf(r), r, "server.restore", "from "+d.V.Last.Source+" (made "+d.LastMade+" on "+d.V.Last.Host+", panel "+d.V.Last.Panel+
		"): restored="+strconv.Itoa(c["restored"])+" skipped="+strconv.Itoa(c["skipped"])+" failed="+strconv.Itoa(c["failed"])+" at "+d.LastWhen)
	_ = s.ag.RestoreNoted(ctx)
}

// restoreAction handles the restore operations of the Server backup page; it reports whether op was one of them.
func (s *Server) restoreAction(w http.ResponseWriter, r *http.Request, op string) bool {
	u, l, f := userOf(r), s.lang(r), r.PostForm
	base := "/settings/backup"
	back := func(msg string) {
		http.Redirect(w, r, base+"?err="+url.QueryEscape(msg)+"#restore", http.StatusSeeOther)
	}
	ctx, cancel := s.agentCtx(r, 2*time.Minute)
	defer cancel()
	switch op {
	case "restore-fetch":
		dest, name := f.Get("dest"), f.Get("name")
		if !destIDRe.MatchString(dest) || !serverBackupRe.MatchString(name) {
			http.Error(w, "bad request", 400)
			return true
		}
		job, err := s.ag.StartRestoreFetch(ctx, dest, name)
		if err != nil {
			s.audit1(u, r, "server.restore.fetch", dest+" "+name+" failed: "+err.Error())
			back(err.Error())
			return true
		}
		s.audit1(u, r, "server.restore.fetch", dest+" "+name+" job "+job)
		http.Redirect(w, r, base+"?job="+job+"#job", http.StatusSeeOther)
	case "restore-check":
		pass := f.Get("passphrase")
		if utf8.RuneCountInString(pass) < minPassphrase || len(pass) > 1024 {
			back(s.tr.T(l, "sbk.err.short", minPassphrase))
			return true
		}
		job, err := s.ag.StartRestoreCheck(ctx, pass)
		if err != nil {
			s.audit1(u, r, "server.restore.check", "failed: "+err.Error())
			back(err.Error())
			return true
		}
		s.audit1(u, r, "server.restore.check", "job "+job)
		http.Redirect(w, r, base+"?job="+job+"#job", http.StatusSeeOther)
	case "restore-clear":
		if err := s.ag.ClearRestore(ctx); err != nil {
			back(err.Error())
			return true
		}
		s.audit1(u, r, "server.restore.clear", "")
		http.Redirect(w, r, base+"?done=restoreclear#restore", http.StatusSeeOther)
	case "restore-start":
		if !s.ipLimit.Allow("pw:" + s.clientIP(r)) {
			back(s.tr.T(l, "err.toomany"))
			return true
		}
		if !auth.CheckPassword(u.PwHash, f.Get("password")) {
			s.audit1(u, r, "server.restore", "refused: wrong password")
			back(s.tr.T(l, "sbk.err.password"))
			return true
		}
		if f.Get("understand") != "1" {
			back(s.tr.T(l, "rst.err.understand"))
			return true
		}
		job, err := s.ag.StartServerRestore(ctx, s.cfg.Version)
		if err != nil {
			s.audit1(u, r, "server.restore", "failed: "+err.Error())
			back(err.Error())
			return true
		}
		// this row lives in the database the restore replaces; the restored panel notes the result again
		s.audit1(u, r, "server.restore", "started job "+job)
		http.Redirect(w, r, base+"?job="+job+"#job", http.StatusSeeOther)
	default:
		return false
	}
	return true
}

// restoreUpload streams a server backup to the agent for a restore.
func (s *Server) restoreUpload(w http.ResponseWriter, r *http.Request) {
	long(w, 12*time.Hour)
	r.Body = http.MaxBytesReader(w, r.Body, maxRestoreBody)
	mr, ok := s.multipartCSRF(r)
	if !ok {
		http.Error(w, "bad request", http.StatusForbidden)
		return
	}
	l, u := s.lang(r), userOf(r)
	ctx, cancel := s.agentCtx(r, 12*time.Hour)
	defer cancel()
	base := "/settings/backup"
	var name string
	var ferr error
	for ferr == nil {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			ferr = err
			break
		}
		if p.FormName() == "file" && p.FileName() != "" && name == "" {
			name = path.Base(strings.ReplaceAll(p.FileName(), `\`, "/"))
			if !strings.HasSuffix(strings.ToLower(name), ".npbk") {
				ferr = errors.New(s.tr.T(l, "rst.err.type"))
			} else {
				ferr = s.ag.RestoreUpload(ctx, name, p)
			}
		}
		p.Close()
	}
	if ferr == nil && name == "" {
		ferr = errors.New(s.tr.T(l, "rst.err.type"))
	}
	if ferr != nil {
		msg := ferr.Error()
		var mbe *http.MaxBytesError
		if errors.As(ferr, &mbe) {
			msg = s.tr.T(l, "files.err.toobig")
		}
		s.audit1(u, r, "server.restore.upload", name+" failed: "+msg)
		http.Redirect(w, r, base+"?err="+url.QueryEscape(msg)+"#restore", http.StatusSeeOther)
		return
	}
	s.audit1(u, r, "server.restore.upload", name)
	http.Redirect(w, r, base+"?done=restoreupload#restore", http.StatusSeeOther)
}
