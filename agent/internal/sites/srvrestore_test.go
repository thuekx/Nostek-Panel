package sites

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// freshServer is a newly installed server: no websites, a panel with its first admin, a running panel container.
func freshServer(t *testing.T) (*Manager, *fakeRunner) {
	t.Helper()
	n, f := newTest(t, nil)
	n.cfg.PanelData, n.cfg.PanelUID, n.cfg.FileUID = t.TempDir(), os.Getuid(), os.Getuid()
	_ = os.WriteFile(filepath.Join(n.panelDir(), "panel.db"), []byte("fresh panel"), 0o600)
	_ = os.WriteFile(filepath.Join(n.panelDir(), "alerts.key"), []byte("fresh key"), 0o600)
	f.answer = map[string]string{
		"com.docker.compose.service=panel":   "nostek-core-panel-1\n",
		"inspect --format {{.State.Status}}": "running healthy\n",
	}
	return n, f
}

func uploadTo(t *testing.T, n *Manager, file string) {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := n.RestoreUpload("C:\\backups\\"+filepath.Base(file), int64(len(b)), bytes.NewReader(b)); err != nil {
		t.Fatal(err)
	}
}

func checkWith(t *testing.T, n *Manager, pass string) JobView {
	t.Helper()
	job, err := n.StartRestoreCheck(pass)
	if err != nil {
		t.Fatal(err)
	}
	return waitLong(t, n, job)
}

func dockerCalls(f *fakeRunner) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.calls {
		out = append(out, strings.Join(c, " "))
	}
	return out
}

func TestRestoreFromPanel(t *testing.T) {
	m, _, id := serverSite(t)
	file := makeServerBackup(t, m)
	n, f := freshServer(t)

	if v := n.RestoreStatus("v1.72.0"); v.File != nil || v.Checked || v.Sites != 0 || len(v.Blockers) != 0 {
		t.Fatalf("empty status %+v", v)
	}
	if _, err := n.StartRestoreCheck(serverPass); !errors.Is(err, ErrBadInput) {
		t.Fatalf("check without a file: %v", err)
	}
	if _, err := n.RestoreUpload("notes.txt", 3, strings.NewReader("abc")); !errors.Is(err, ErrBadInput) {
		t.Fatalf("not .npbk: %v", err)
	}
	if _, err := n.RestoreUpload("x.npbk", 20, strings.NewReader("this is not a backup")); !errors.Is(err, ErrBadInput) {
		t.Fatalf("not sealed: %v", err)
	}
	if _, err := os.Stat(n.restorePath()); err == nil {
		t.Fatal("a refused file was kept")
	}
	uploadTo(t, n, file)
	if fi, _ := os.Stat(n.restoreDir()); fi.Mode().Perm() != 0o700 {
		t.Fatalf("inbox mode %v", fi.Mode())
	}
	v := n.RestoreStatus("v1.72.0")
	if v.File == nil || !strings.HasPrefix(v.File.Source, "upload nostek-server-") || v.Checked {
		t.Fatalf("after upload %+v", v)
	}
	if _, err := n.StartServerRestore("v1.72.0"); !errors.Is(err, ErrBadInput) {
		t.Fatalf("restore before a check: %v", err)
	}
	if j := checkWith(t, n, "a wrong passphrase!!"); j.State != "failed" || !strings.Contains(j.Error, "passphrase does not open") {
		t.Fatalf("wrong passphrase %+v", j)
	}
	if j := checkWith(t, n, serverPass); j.State != "done" {
		t.Fatalf("check %+v", j)
	}
	v = n.RestoreStatus("v1.72.0")
	if !v.Checked || v.Manifest == nil || len(v.Plan) != 1 || v.Plan[0].ID != id || v.Plan[0].Action != "restore" {
		t.Fatalf("after check %+v", v)
	}
	if v2 := n.RestoreStatus("v1.20.0"); len(v2.Blockers) != 1 || v2.Blockers[0] != "newer" {
		t.Fatalf("older panel: %+v", v2.Blockers)
	}
	if _, err := n.StartServerRestore("v1.20.0"); !errors.Is(err, ErrBadInput) {
		t.Fatalf("restore on an older panel: %v", err)
	}

	job, err := n.StartServerRestore("v1.72.0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := n.StartServerRestore("v1.72.0"); err == nil {
		t.Fatal("a second restore started")
	}
	if j := waitLong(t, n, job); j.State != "done" || strings.Join(j.Steps, ",") != "websites,panel,finish" {
		t.Fatalf("restore job %+v", j)
	}
	// the panel: the backup's database and key, its own moved aside
	if b, _ := os.ReadFile(filepath.Join(n.panelDir(), "panel.db")); string(b) != "SQLite format 3\x00 panel" {
		t.Fatalf("panel.db %q", b)
	}
	aside, _ := filepath.Glob(filepath.Join(n.panelDir(), "panel.db.before-restore-*"))
	if len(aside) != 1 {
		t.Fatalf("own database not kept aside: %v", aside)
	}
	if b, _ := os.ReadFile(aside[0]); string(b) != "fresh panel" {
		t.Fatalf("aside %q", b)
	}
	calls := strings.Join(dockerCalls(f), "\n")
	stop, start := strings.Index(calls, "stop --time 30 nostek-core-panel-1"), strings.Index(calls, "start nostek-core-panel-1")
	if stop < 0 || start < stop {
		t.Fatalf("panel not stopped then started:\n%s", calls)
	}
	// the website
	if b, _ := os.ReadFile(filepath.Join(n.wpDir(id), "index.php")); string(b) != "<?php // live" {
		t.Fatalf("website files %q", b)
	}
	v = n.RestoreStatus("v1.72.0")
	if v.File != nil || v.Checked || v.Last == nil || !v.Last.PanelOK || len(v.Last.Sites) != 1 || v.Last.Sites[0].Result != "restored" || v.Last.Noted {
		t.Fatalf("after restore %+v last %+v", v, v.Last)
	}
	raw, _ := os.ReadFile(filepath.Join(n.planDir(), restoreLast))
	if bytes.Contains(raw, []byte(serverPass)) {
		t.Fatal("passphrase in the result file")
	}
	if err := n.MarkRestoreNoted(); err != nil || !n.RestoreStatus("").Last.Noted {
		t.Fatalf("noted: %v", err)
	}
	// now the server has a website: no second restore
	uploadTo(t, n, file)
	checkWith(t, n, serverPass)
	if _, err := n.StartServerRestore("v1.72.0"); !errors.Is(err, ErrBadInput) || !strings.Contains(err.Error(), "websites already") {
		t.Fatalf("restore over websites: %v", err)
	}
	if err := n.ClearRestore(); err != nil {
		t.Fatal(err)
	}
	if v := n.RestoreStatus(""); v.File != nil || v.Checked {
		t.Fatalf("after clear %+v", v)
	}
}

func TestRestoreHoldExpires(t *testing.T) {
	m, _, _ := serverSite(t)
	file := makeServerBackup(t, m)
	n, _ := freshServer(t)
	now := time.Now()
	n.now = func() time.Time { return now }
	uploadTo(t, n, file)
	checkWith(t, n, serverPass)
	if !n.RestoreStatus("").Checked {
		t.Fatal("not held")
	}
	now = now.Add(RestoreHold + time.Minute)
	if n.RestoreStatus("").Checked {
		t.Fatal("held after 30 minutes")
	}
	if _, err := n.StartServerRestore(""); !errors.Is(err, ErrBadInput) {
		t.Fatalf("restore after expiry: %v", err)
	}
	// a changed file drops the hold too
	now = time.Now()
	checkWith(t, n, serverPass)
	_ = os.Chtimes(n.restorePath(), now.Add(time.Hour), now.Add(time.Hour))
	if n.RestoreStatus("").Checked {
		t.Fatal("held for a changed file")
	}
}

func TestRestorePanelUnhealthyPutsBack(t *testing.T) {
	m, _, _ := serverSite(t)
	file := makeServerBackup(t, m)
	n, f := freshServer(t)
	f.answer["inspect --format {{.State.Status}}"] = "running unhealthy\n"
	uploadTo(t, n, file)
	checkWith(t, n, serverPass)
	job, err := n.StartServerRestore("")
	if err != nil {
		t.Fatal(err)
	}
	j := waitLong(t, n, job)
	if j.State != "failed" || !strings.Contains(j.Error, "own database was put back") {
		t.Fatalf("job %+v", j)
	}
	if b, _ := os.ReadFile(filepath.Join(n.panelDir(), "panel.db")); string(b) != "fresh panel" {
		t.Fatalf("own database not back: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(n.panelDir(), "alerts.key")); string(b) != "fresh key" {
		t.Fatalf("own key not back: %q", b)
	}
	if failed, _ := filepath.Glob(filepath.Join(n.panelDir(), "panel.db.failed-restore")); len(failed) != 1 {
		t.Fatal("the restored database was not moved aside")
	}
	last := n.RestoreStatus("").Last
	if last == nil || last.PanelOK || last.PanelMsg == "" {
		t.Fatalf("last %+v", last)
	}
	if _, err := os.Stat(n.restorePath()); err != nil {
		t.Fatal("the file was removed after a failed restore")
	}
}

func TestRestoreFetchFromS3(t *testing.T) {
	m, _, _ := serverSite(t)
	file := makeServerBackup(t, m)
	n, _ := freshServer(t)
	fake, url := s3Env(t, n)
	id, err := n.SaveDest(DestInput{Kind: "s3", Name: "IDC", On: true, Keep: 7, Endpoint: url, Bucket: "bkt", Prefix: "srv", AccessKey: "AKTEST", Secret: "top-secret-key"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(file)
	name := filepath.Base(file)
	fake.objs["srv/"+name] = b
	fake.objs["srv/nostek-server-20200101-000000.npbk"] = []byte("old")
	fake.objs["srv/other.txt"] = []byte("x")
	list, err := n.DestBackups(context.Background(), id)
	if err != nil || len(list) != 2 || list[0].Name != name || list[0].Size != int64(len(b)) {
		t.Fatalf("list %+v %v", list, err)
	}
	if _, err := n.StartRestoreFetch(id, "../etc/passwd"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bad name: %v", err)
	}
	job, err := n.StartRestoreFetch(id, name)
	if err != nil {
		t.Fatal(err)
	}
	if j := waitLong(t, n, job); j.State != "done" {
		t.Fatalf("fetch %+v", j)
	}
	v := n.RestoreStatus("")
	if v.File == nil || v.File.Source != "IDC: "+name || v.File.Size != int64(len(b)) {
		t.Fatalf("after fetch %+v", v.File)
	}
	// a file that is not a backup is refused and not kept
	job, _ = n.StartRestoreFetch(id, "nostek-server-20200101-000000.npbk")
	if j := waitLong(t, n, job); j.State != "failed" {
		t.Fatalf("fetch of a non-backup %+v", j)
	}
	if v := n.RestoreStatus(""); v.File == nil || v.File.Source != "IDC: "+name {
		t.Fatalf("the good file was replaced: %+v", v.File)
	}
	if j := checkWith(t, n, serverPass); j.State != "done" {
		t.Fatalf("check after fetch %+v", j)
	}
}

func TestRestoreFetchFromSFTP(t *testing.T) {
	n, _ := freshServer(t)
	h := &sshHost{ls: "backups/nostek-server-20261201-020000.npbk\nbackups/notes.txt\n"}
	n.UseFirewall(h)
	id, err := n.SaveDest(DestInput{Kind: "sftp", Name: "NAS", On: true, Keep: 7, Host: "backup.example.net", Port: 2222, User: "nostek", Path: "backups"})
	if err != nil {
		t.Fatal(err)
	}
	list, err := n.DestBackups(context.Background(), id)
	if err != nil || len(list) != 1 || list[0].Name != "nostek-server-20261201-020000.npbk" || list[0].Size != -1 {
		t.Fatalf("list %+v %v", list, err)
	}
	job, _ := n.StartRestoreFetch(id, "nostek-server-20261201-020000.npbk")
	j := waitLong(t, n, job)
	// the fake sftp writes nothing, so the take-in refuses: what matters here is the get line
	got := ""
	for _, b := range h.batches {
		if strings.HasPrefix(b, "get ") {
			got = b
		}
	}
	if !strings.Contains(got, `get "backups/nostek-server-20261201-020000.npbk" "`+n.restorePath()+`.part"`) || j.State != "failed" {
		t.Fatalf("get batch %q job %+v", got, j)
	}
}

// waitLong waits up to a minute: a restore reads the file twice and runs slowly under the race detector.
func waitLong(t *testing.T, m *Manager, id string) JobView {
	t.Helper()
	for i := 0; i < 6000; i++ {
		v := m.Jobs().Get(id).View()
		if v.State != "running" {
			return v
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("job did not finish")
	return JobView{}
}
