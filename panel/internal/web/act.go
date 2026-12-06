package web

// ACT-01: an admin acts as another user of its organisation (for support: see what the user sees, fix a setting).
// It is an extension point only (ext.Host.ActAs): the panel itself never offers it. The acting session is a new
// session of the user, marked with the admin (session_actors); the admin's own session is kept in a second cookie
// and comes back with "Return". While acting: a banner names both, every audit entry names the admin too, the
// user's password, passkeys and two-factor login cannot be changed, and the session ends after one hour.

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/thuekx/nostek-panel/panel/ext"
	"github.com/thuekx/nostek-panel/panel/internal/auth"
	"github.com/thuekx/nostek-panel/panel/internal/store"
)

const (
	cookieBack = "np_back" // the admin's own session while it acts as another user
	actTTL     = time.Hour // an acting session ends this long after it began
)

// actorOf is the admin acting in sess, or nil when sess is the user's own. ok is false when sess acts for an
// admin that may no longer do so (removed, locked, no longer an admin, another organisation, or the hour is over).
func (s *Server) actorOf(sess *store.Session, u *store.User) (actor *store.User, ok bool) {
	if sess.Actor == 0 {
		return nil, true
	}
	a, err := s.st.UserByID(sess.Actor)
	if err != nil || a.Disabled || a.OrgID != u.OrgID || u.Role == ext.RoleAdmin || s.now().Sub(sess.CreatedAt) > actTTL {
		return nil, false
	}
	// an admin, or a user that still manages u (EXT-05)
	if a.Role != ext.RoleAdmin && (s.ext.Manages == nil || !s.ext.Manages(extUser(a), extUser(u))) {
		return nil, false
	}
	return a, true
}

// actBlocked are the requests an acting admin may not make: the user's own sign-in secrets.
func actBlocked(r *http.Request) bool {
	p := r.URL.Path
	return strings.HasPrefix(p, "/profile/password") || strings.HasPrefix(p, "/profile/passkeys") ||
		strings.HasPrefix(p, "/2fa") || strings.HasPrefix(p, "/login")
}

// actingFor is the e-mail of the admin acting in r's session ("" when none).
func (s *Server) actingFor(r *http.Request) string {
	sess, u := sessOf(r), userOf(r)
	if sess == nil || u == nil || sess.Actor == 0 {
		return ""
	}
	if a, ok := s.actorOf(sess, u); ok && a != nil {
		return a.Email
	}
	return ""
}

func (s *Server) setSessionCookie(w http.ResponseWriter, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: maxAge, HttpOnly: true,
		Secure: s.cfg.SecureCookies, SameSite: http.SameSiteStrictMode})
}

// ActAs starts a session as user id for the admin of r and keeps the admin's own session for "Return". The caller
// redirects to "/" afterwards.
func (h extHost) ActAs(w http.ResponseWriter, r *http.Request, id int64) error {
	admin, u, err := h.target(r, id)
	if err != nil {
		return err
	}
	sess := sessOf(r)
	if sess == nil || !sess.MFAOK || sess.Actor != 0 {
		return errors.New("only an admin signed in as itself, with two-factor login, can act as a user")
	}
	if u.Disabled {
		return errors.New("this user is locked")
	}
	own, err := r.Cookie(cookieSession)
	if err != nil || own.Value == "" {
		return errors.New("no session")
	}
	tok := auth.NewToken()
	as := &store.Session{ID: auth.TokenHash(tok), UserID: u.ID, CSRF: auth.NewToken(), MFAOK: true, CreatedAt: h.s.now(),
		LastSeen: h.s.now(), Actor: admin.ID}
	if err := h.s.st.CreateSession(as); err != nil {
		return err
	}
	h.s.audit1(admin, r, "user.act", u.Email)
	h.s.setSessionCookie(w, cookieBack, own.Value, int(actTTL/time.Second))
	h.s.setSessionCookie(w, cookieSession, tok, 0)
	return nil
}

// actReturn ends the acting session and brings back the admin's own session.
func (s *Server) actReturn(w http.ResponseWriter, r *http.Request) {
	sess, u := sessOf(r), userOf(r)
	if sess == nil || sess.Actor == 0 {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	_ = s.st.DeleteSession(sess.ID)
	s.setSessionCookie(w, cookieBack, "", -1)
	c, err := r.Cookie(cookieBack)
	if err == nil && c.Value != "" {
		if back, err := s.st.SessionByID(auth.TokenHash(c.Value)); err == nil && back.UserID == sess.Actor && back.Actor == 0 &&
			s.now().Sub(back.LastSeen) <= idleTimeout {
			if a, err := s.st.UserByID(back.UserID); err == nil {
				s.audit1(a, r, "user.act.end", u.Email)
			}
			s.setSessionCookie(w, cookieSession, c.Value, 0)
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
	}
	s.setSessionCookie(w, cookieSession, "", -1)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}
