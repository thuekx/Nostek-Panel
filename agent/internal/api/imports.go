package api

// Import routes for programs built on the panel (EXT-07). The audit log names the archive and the folder, never
// file contents.

import (
	"net/http"
	"strconv"
	"time"

	"github.com/thuekx/nostek-panel/agent/internal/sites"
)

func (s *Server) importNew(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Content-Type") != "application/octet-stream" {
		writeErr(w, 400, "content type must be application/octet-stream")
		return
	}
	if r.ContentLength > sites.MaxMigrate {
		s.fail(w, r, "import-upload", "", sites.ErrTooBig)
		return
	}
	long(w, 6*time.Hour)
	v, err := s.M.NewImport(r.Body)
	if err != nil {
		s.fail(w, r, "import-upload", "", err)
		return
	}
	s.note(r, "import-upload", "", "ok", v.ID+" "+strconv.FormatInt(v.Size>>20, 10)+" MB")
	writeJSON(w, 200, v)
}

func (s *Server) importGet(w http.ResponseWriter, r *http.Request) {
	v, err := s.M.ImportStatus(r.PathValue("imp"))
	if err != nil {
		s.fail(w, r, "", "", err)
		return
	}
	writeJSON(w, 200, v)
}

func (s *Server) importDrop(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("imp")
	if err := s.M.DropImport(id); err != nil {
		s.fail(w, r, "import-drop", "", err)
		return
	}
	s.note(r, "import-drop", "", "ok", id)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) siteFill(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var a sites.ImportFill
	if err := decode(r, &a); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	job, err := s.M.FillSite(id, a)
	if err != nil {
		s.fail(w, r, "import-fill", id, err)
		return
	}
	s.note(r, "import-fill", id, "ok", a.Import+" folder "+a.Root+" job "+job)
	writeJSON(w, 202, map[string]string{"job": job})
}
