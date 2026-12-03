package server

// Logging in (store/auth.go has the rules). Moved here from Squirrel 0.7.
//
//	GET  /api/session             {"user": {id, name, color, is_admin} | null,
//	                               "users": [{id, name, color, has_password}], "first_user": bool,
//	                               "apps": [...] (when logged in), "burrow": {version, date, build}}
//	POST /api/auth/login          {"user_id", "password"} -> {"user"}; sets the session cookie
//	POST /api/auth/first-password {"user_id", "password"}: a user without a password chooses one, and is logged in
//	POST /api/auth/first-user     {"name", "password"}: the first user of a new installation, logged in (an admin)
//	POST /api/auth/logout         ends this browser's session (204)
//	POST /api/auth/password       {"current_password", "new_password"}: change your own (204); other sessions end
//
// Cross-site requests: the cookie is SameSite=Strict, and on top of that a
// request that changes something is refused (403) when the browser says it
// comes from another site (Sec-Fetch-Site, or an Origin that is not this
// very origin: scheme and host). Programs other than browsers send neither
// header and are not affected. (A phone signs in with POST /api/auth/device
// and gets a token instead of the cookie: devices.go.)
//
// Guessing passwords is limited per address and user, and per address
// (below, "guessing passwords"); every place that checks a password goes
// through the same limiter (passwordOK).

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lopezec007/burrow/internal/portal/store"
)

// SessionCookie is the name of the session cookie. The __Host- prefix makes
// the browser insist on Secure, Path=/ and no Domain: it is this host's
// alone, and every app under it is reached with it.
const SessionCookie = "__Host-burrow-session"

func init() {
	register(func(s *Server, mux *http.ServeMux) {
		mux.HandleFunc("GET /api/session", s.getSession)
		mux.HandleFunc("POST /api/auth/login", s.login)
		mux.HandleFunc("POST /api/auth/first-password", s.firstPassword)
		mux.HandleFunc("POST /api/auth/first-user", s.firstUser)
		mux.HandleFunc("POST /api/auth/logout", s.logout)
		mux.HandleFunc("POST /api/auth/password", s.user(s.changePassword))
	})
}

type ctxKey int

const (
	ctxUser ctxKey = iota
	ctxToken
	ctxIdentity
	ctxDevice
)

// currentUser is the logged-in user of the request, or nil.
func currentUser(r *http.Request) *store.SessionUser {
	u, _ := r.Context().Value(ctxUser).(*store.SessionUser)
	return u
}

func sessionToken(r *http.Request) string {
	t, _ := r.Context().Value(ctxToken).(string)
	return t
}

func (s *Server) setCookie(w http.ResponseWriter, token string, maxAge time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookie,
		Value:    token,
		Path:     "/",
		MaxAge:   int(maxAge.Seconds()),
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *Server) clearCookie(w http.ResponseWriter) { s.setCookie(w, "", -time.Second) }

// withSession resolves the request's session cookie, if any, into the
// request's context. A cookie that names no live session is cleared.
func (s *Server) withSession(w http.ResponseWriter, r *http.Request) (*http.Request, error) {
	c, err := r.Cookie(SessionCookie)
	if err != nil || c.Value == "" {
		return r, nil
	}
	u, touched, err := s.St.Session(r.Context(), c.Value)
	if errors.Is(err, store.ErrNotFound) {
		s.clearCookie(w)
		return r, nil
	}
	if err != nil {
		return r, err
	}
	if touched {
		s.setCookie(w, c.Value, store.SessionIdle) // the browser keeps it as long as the server does
	}
	ctx := context.WithValue(r.Context(), ctxUser, &u)
	ctx = context.WithValue(ctx, ctxToken, c.Value)
	return r.WithContext(ctx), nil
}

// crossSite reports whether a request that changes something comes from a
// page of another site, by the browser's own account of it.
//
// An Origin must be this origin: the same host, and the same scheme (a page
// served over plain http on this host's name is not this site: anyone on
// the network could have put it there). The scheme asked of it is https when
// the portal serves TLS. Without TLS (-tls off: development, or something
// in front doing the HTTPS) the portal cannot see which scheme the browser
// used, so it is http unless the browser itself says the request is
// same-origin (Sec-Fetch-Site), which covers the scheme.
func crossSite(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	site := r.Header.Get("Sec-Fetch-Site")
	if site != "" && site != "same-origin" && site != "none" {
		return true
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || !strings.EqualFold(u.Host, r.Host) {
			return true
		}
		want := "http"
		if r.TLS != nil {
			want = "https"
		}
		if !strings.EqualFold(u.Scheme, want) && !(r.TLS == nil && site == "same-origin" && strings.EqualFold(u.Scheme, "https")) {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- handlers

func (s *Server) getSession(w http.ResponseWriter, r *http.Request) {
	users, err := s.St.LoginUsers(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	if users == nil {
		users = []store.LoginUser{}
	}
	out := map[string]any{"user": currentUser(r), "users": users, "first_user": len(users) == 0, "burrow": s.Info}
	// What is installed is for those who are in.
	if currentUser(r) != nil {
		out["apps"] = s.appList(r.Context())
	}
	writeJSON(w, http.StatusOK, out)
}

// startSession logs the user in on this browser and answers with who that is.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, userID int64, status int) {
	token, err := s.St.NewSession(r.Context(), userID)
	if err != nil {
		writeErr(w, err)
		return
	}
	// The browser's cookie now names the new session. A session it had
	// before is left to expire rather than ended: a copy of that cookie
	// elsewhere (another tab's restored state, say) is not this request's to end.
	u, _, err := s.St.Session(r.Context(), token)
	if err != nil {
		writeErr(w, err)
		return
	}
	s.setCookie(w, token, store.SessionIdle)
	writeJSON(w, status, map[string]any{"user": u})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var body struct {
		UserID   int64  `json:"user_id"`
		Password string `json:"password"`
	}
	if err := decode(w, r, &body); err != nil {
		writeErr(w, err)
		return
	}
	if !s.passwordOK(w, r, body.UserID, body.Password, http.StatusUnauthorized) {
		return
	}
	s.startSession(w, r, body.UserID, http.StatusOK)
}

// passwordOK checks a user's password on behalf of a request, through the
// limiter: it answers the request itself when the password is not accepted
// (429 when there have been too many wrong ones, else `wrong` after a
// pause: 401 for logging in, 403 where someone logged in is asked for their
// password again). Every check of a password goes through here, so that no
// endpoint is a way round the limit.
func (s *Server) passwordOK(w http.ResponseWriter, r *http.Request, userID int64, password string, wrong int) bool {
	ip := clientIP(r)
	// Counted before it is looked at, so that guesses sent all at once are
	// held to the same limit as guesses sent one after another.
	if wait := s.limiter().begin(ip, userID); wait > 0 {
		tooMany(w, wait)
		return false
	}
	err := s.St.CheckPassword(r.Context(), userID, password)
	if errors.Is(err, store.ErrBadLogin) {
		time.Sleep(s.failDelay())
		writeJSON(w, wrong, map[string]string{"error": "wrong password"})
		return false
	}
	if err != nil {
		s.limiter().undo(ip, userID) // not a guess: it could not be judged
		writeErr(w, err)
		return false
	}
	s.limiter().succeed(ip, userID)
	return true
}

func tooMany(w http.ResponseWriter, wait time.Duration) {
	writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": fmt.Sprintf("too many wrong passwords: try again in %s", roundUp(wait))})
}

func (s *Server) firstPassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		UserID   int64  `json:"user_id"`
		Password string `json:"password"`
	}
	if err := decode(w, r, &body); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.St.SetFirstPassword(r.Context(), body.UserID, body.Password); err != nil {
		writeErr(w, err)
		return
	}
	s.startSession(w, r, body.UserID, http.StatusOK)
}

func (s *Server) firstUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name     string `json:"name"`
		Password string `json:"password"`
	}
	if err := decode(w, r, &body); err != nil {
		writeErr(w, err)
		return
	}
	id, err := s.St.CreateFirstUser(r.Context(), body.Name, body.Password)
	if err != nil {
		writeErr(w, err)
		return
	}
	s.startSession(w, r, id, http.StatusCreated)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if token := sessionToken(r); token != "" {
		if err := s.St.DeleteSession(r.Context(), token); err != nil {
			writeErr(w, err)
			return
		}
	}
	s.clearCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if err := decode(w, r, &body); err != nil {
		writeErr(w, err)
		return
	}
	u := currentUser(r)
	ip := clientIP(r)
	if wait := s.limiter().begin(ip, u.ID); wait > 0 {
		tooMany(w, wait)
		return
	}
	err := s.St.ChangePassword(r.Context(), u.ID, body.Current, body.New, sessionToken(r))
	var ve *store.ValidationError
	switch {
	case errors.As(err, &ve) && strings.Contains(ve.Msg, "current password"):
		time.Sleep(s.failDelay()) // a wrong guess: it stays counted
	case err != nil:
		s.limiter().undo(ip, u.ID)
	default:
		s.limiter().succeed(ip, u.ID)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------------------------------------------------------------- guessing passwords

// Each wrong password is answered after a pause, and wrong passwords are
// counted twice over: per address and user (loginMaxFails within
// loginWindow, then that address is refused for that user until the window
// has passed since its first), and per address whoever they were for
// (loginMaxFailsAddr, so that guessing one password at many users is
// bounded too). The count per user is what keeps someone from guessing at
// another's password with their own log-ins in between: a right password
// clears only the count of the user it was right for.
//
// An attempt is counted when it starts (begin) and uncounted when it turns
// out not to have been a wrong guess (succeed, undo), so that many attempts
// at once cannot all be let through before the first of them has failed.
// Kept in memory: a restart forgets.
const (
	loginMaxFails     = 10
	loginMaxFailsAddr = 50
	loginWindow       = 10 * time.Minute
	loginFailDelay    = 700 * time.Millisecond
)

type loginLimiter struct {
	mu    sync.Mutex
	fails map[string]*failCount
	now   func() time.Time
}

type failCount struct {
	n     int
	first time.Time
}

func (s *Server) limiter() *loginLimiter {
	s.limitOnce.Do(func() { s.limits = &loginLimiter{fails: map[string]*failCount{}, now: time.Now} })
	return s.limits
}

func (s *Server) failDelay() time.Duration {
	if s.FailDelay != 0 {
		return max(s.FailDelay, 0)
	}
	return loginFailDelay
}

// userKey is the count of one address's attempts at one user; the
// address's own count is under the address alone.
func userKey(ip string, userID int64) string { return ip + "|" + strconv.FormatInt(userID, 10) }

// wait is how long a count still blocks (0: it does not). Called with mu held.
func (l *loginLimiter) wait(key string, limit int) time.Duration {
	f := l.fails[key]
	if f == nil {
		return 0
	}
	left := loginWindow - l.now().Sub(f.first)
	if left <= 0 {
		delete(l.fails, key)
		return 0
	}
	if f.n < limit {
		return 0
	}
	return left
}

func (l *loginLimiter) count(key string) {
	if f := l.fails[key]; f != nil {
		f.n++
		return
	}
	l.fails[key] = &failCount{n: 1, first: l.now()}
}

func (l *loginLimiter) uncount(key string) {
	if f := l.fails[key]; f != nil {
		if f.n--; f.n <= 0 {
			delete(l.fails, key)
		}
	}
}

// begin counts an attempt at a user's password from an address, unless
// there have been too many already: then it returns how long the address
// must still wait, and the attempt is not to be made.
func (l *loginLimiter) begin(ip string, userID int64) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	for k, f := range l.fails { // forget old entries so the map stays small
		if now.Sub(f.first) >= loginWindow {
			delete(l.fails, k)
		}
	}
	if wait := l.wait(userKey(ip, userID), loginMaxFails); wait > 0 {
		return wait
	}
	if wait := l.wait(ip, loginMaxFailsAddr); wait > 0 {
		return wait
	}
	l.count(userKey(ip, userID))
	l.count(ip)
	return 0
}

// succeed takes back an attempt that was right, and with it the address's
// earlier wrong ones for that user (and for that user only).
func (l *loginLimiter) succeed(ip string, userID int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, userKey(ip, userID))
	l.uncount(ip)
}

// undo takes back an attempt that was neither right nor wrong (it could
// not be checked).
func (l *loginLimiter) undo(ip string, userID int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.uncount(userKey(ip, userID))
	l.uncount(ip)
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func roundUp(d time.Duration) string {
	if m := int((d + time.Minute - 1) / time.Minute); m > 1 {
		return fmt.Sprintf("%d minutes", m)
	}
	return "a minute"
}
