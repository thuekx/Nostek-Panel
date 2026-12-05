package web

// EXT-04: an extension's own JSON API (under /api/v1/x/<name>/), a user's new password and a one-time sign-in link
// made by an extension, and optional two-factor login for users that are not admins when the extension says so.
// The API answers only keys of the kind "Extension" made by an admin; everything else about the call (address list,
// expiry, rate limits, audit with the key's name) is the panel's API-01.

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/thuekx/nostek-panel/panel/ext"
	"github.com/thuekx/nostek-panel/panel/internal/auth"
	"github.com/thuekx/nostek-panel/panel/internal/store"
)

const loginLinkTTL = 60 * time.Second

// apiOf is the API call of r inside an extension's API handler (nil elsewhere).
func apiOf(r *http.Request) *apiCall { c, _ := r.Context().Value(keyAPI).(*apiCall); return c }

// setExtAPI registers the extension's API routes.
func (s *Server) setExtAPI(e ext.Extensions) error {
	s.extAPIMux = nil
	if len(e.API) == 0 {
		return nil
	}
	if e.Name == "" {
		return errors.New("extension API routes need a name")
	}
	s.extAPIMux = http.NewServeMux()
	for _, rt := range e.API {
		method, path, ok := strings.Cut(rt.Pattern, " ")
		if !ok || !slices.Contains(ext.APIMethods, method) || !strings.HasPrefix(path, "/") || rt.Handler == nil {
			return errors.New("extension API route " + rt.Pattern + `: want "GET|POST|PUT|DELETE /path"`)
		}
		s.extAPIMux.HandleFunc(method+" /api/v1/x/"+e.Name+path, rt.Handler)
	}
	return nil
}

// extAPIServe runs an extension's API route for a call signed in with an "Extension" key.
func (s *Server) extAPIServe(w http.ResponseWriter, r *http.Request, c apiCall) {
	if c.user.Role != ext.RoleAdmin || c.user.Disabled {
		apiErr(w, http.StatusForbidden, "only a key made by an admin may call an extension")
		return
	}
	if s.extAPIMux == nil {
		apiErr(w, http.StatusNotFound, "no such route")
		return
	}
	if _, pat := s.extAPIMux.Handler(r); pat == "" {
		apiErr(w, http.StatusNotFound, "no such route")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	ctx := context.WithValue(context.WithValue(r.Context(), keyUser, c.user), keyAPI, &c)
	s.extAPIMux.ServeHTTP(w, r.WithContext(ctx))
}

// mfaOptional says whether u may use the panel without two-factor login (never for an admin).
func (s *Server) mfaOptional(u *store.User) bool {
	return u != nil && u.Role != ext.RoleAdmin && s.ext.TwoFactorOptional != nil && s.ext.TwoFactorOptional(extUser(u))
}

func (h extHost) SetPassword(r *http.Request, id int64, password string) error {
	admin, u, err := h.target(r, id)
	if err != nil {
		return err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return errors.New("the password needs at least 12 characters")
	}
	if err := h.s.st.SetPassword(u.ID, hash); err != nil {
		return err
	}
	_ = h.s.st.DeleteUserSessions(u.ID)
	h.s.audit1(admin, r, "user.password_set", u.Email+"; signed out everywhere")
	return nil
}

func (h extHost) LoginLink(r *http.Request, id int64) (string, error) {
	admin, u, err := h.target(r, id)
	if err != nil {
		return "", err
	}
	if u.Disabled {
		return "", errors.New("this user is locked")
	}
	tok := auth.NewToken()
	if err := h.s.st.CreateToken(auth.TokenHash(tok), "login", u.ID, nil, h.s.now().Add(loginLinkTTL)); err != nil {
		return "", err
	}
	h.s.audit1(admin, r, "user.login_link", u.Email)
	return "/login/link/" + tok, nil
}

// loginLink signs a user in with a one-time link made by LoginLink, as a password would.
func (s *Server) loginLink(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	hash := auth.TokenHash(r.PathValue("token"))
	uid, _, err := s.st.PeekToken(hash, "login", s.now())
	if err != nil || s.st.UseToken(hash, "login", s.now()) != nil {
		s.message(w, r, http.StatusGone, "linkgone")
		return
	}
	u, err := s.st.UserByID(uid)
	if err != nil || u.Role == ext.RoleAdmin {
		s.message(w, r, http.StatusGone, "linkgone")
		return
	}
	if u.Disabled || u.LockedUntil.After(s.now()) {
		s.audit1(u, r, "login.locked", "one-time link")
		s.recordLogin(u, r, "locked")
		s.message(w, r, http.StatusGone, "linkgone")
		return
	}
	if old, _ := s.currentSession(r); old != nil {
		_ = s.st.DeleteSession(old.ID)
	}
	full := !u.TOTPEnabled && s.mfaOptional(u)
	if _, err := s.startSession(w, u, full); err != nil {
		http.Error(w, "internal error", 500)
		return
	}
	switch {
	case full:
		s.audit1(u, r, "login.ok", "one-time link")
		s.recordLogin(u, r, "link")
		http.Redirect(w, r, "/", http.StatusSeeOther)
	case u.TOTPEnabled:
		s.audit1(u, r, "login.link", "two-factor code asked")
		http.Redirect(w, r, "/login/2fa", http.StatusSeeOther)
	default:
		s.audit1(u, r, "login.link", "two-factor login to set up")
		http.Redirect(w, r, "/2fa/enrol", http.StatusSeeOther)
	}
}
