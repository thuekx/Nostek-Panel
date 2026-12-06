package api

// Restore of a server backup from the panel (BAK-04). The passphrase goes to the check job and stays in the agent's
// memory only; it is never in the audit log or an answer.

import (
	"net/http"
	"strconv"
	"time"
)

func (s *Server) restoreStatus(w http.ResponseWriter, r *http.Request) {
	if !onlyKeys(w, r, "panel_version") {
		return
	}
	pv := r.URL.Query().Get("panel_version")
	if len(pv) > 40 {
		writeErr(w, 400, "panel_version is too long")
		return
	}
	writeJSON(w, 200, s.M.RestoreStatus(pv))
}

func (s *Server) restoreUpload(w http.ResponseWriter, r *http.Request) {
	if !onlyKeys(w, r, "name") {
		return
	}
	if r.Header.Get("Content-Type") != "application/octet-stream" {
		writeErr(w, 400, "content type must be application/octet-stream")
		return
	}
	long(w, 12*time.Hour)
	name := r.URL.Query().Get("name")
	n, err := s.M.RestoreUpload(name, r.ContentLength, r.Body)
	if err != nil {
		s.fail(w, r, "server-restore-upload", "", err)
		return
	}
	s.note(r, "server-restore-upload", "", "ok", strconv.FormatInt(n>>20, 10)+" MB")
	writeJSON(w, 200, map[string]int64{"bytes": n})
}

func (s *Server) restoreClear(w http.ResponseWriter, r *http.Request) {
	if err := s.M.ClearRestore(); err != nil {
		s.fail(w, r, "server-restore-clear", "", err)
		return
	}
	s.note(r, "server-restore-clear", "", "ok", "")
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) destBackups(w http.ResponseWriter, r *http.Request) {
	list, err := s.M.DestBackups(r.Context(), r.PathValue("did"))
	if err != nil {
		s.fail(w, r, "", "", err)
		return
	}
	writeJSON(w, 200, map[string]any{"backups": list})
}

func (s *Server) restoreFetch(w http.ResponseWriter, r *http.Request) {
	var a struct {
		Dest string `json:"dest"`
		Name string `json:"name"`
	}
	if err := decode(r, &a); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	job, err := s.M.StartRestoreFetch(a.Dest, a.Name)
	if err != nil {
		s.fail(w, r, "server-restore-fetch", "", err)
		return
	}
	s.note(r, "server-restore-fetch", "", "ok", a.Dest+" "+a.Name+" job "+job)
	writeJSON(w, 202, map[string]string{"job": job})
}

func (s *Server) restoreCheck(w http.ResponseWriter, r *http.Request) {
	var a struct {
		Passphrase string `json:"passphrase"`
	}
	if err := decode(r, &a); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	job, err := s.M.StartRestoreCheck(a.Passphrase)
	if err != nil {
		s.fail(w, r, "server-restore-check", "", err)
		return
	}
	s.note(r, "server-restore-check", "", "ok", "job "+job)
	writeJSON(w, 202, map[string]string{"job": job})
}

func (s *Server) restoreStart(w http.ResponseWriter, r *http.Request) {
	var a struct {
		Panel string `json:"panel_version"`
	}
	if err := decode(r, &a); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if len(a.Panel) > 40 {
		writeErr(w, 400, "panel_version is too long")
		return
	}
	job, err := s.M.StartServerRestore(a.Panel)
	if err != nil {
		s.fail(w, r, "server-restore", "", err)
		return
	}
	s.note(r, "server-restore", "", "ok", "job "+job)
	writeJSON(w, 202, map[string]string{"job": job})
}

func (s *Server) restoreNoted(w http.ResponseWriter, r *http.Request) {
	if err := s.M.MarkRestoreNoted(); err != nil {
		s.fail(w, r, "", "", err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}
