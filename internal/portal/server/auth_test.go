package server_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/lopezec007/burrow/internal/portal/server"
	"github.com/lopezec007/burrow/internal/portal/store"
)

func TestAuthFirstUserLoginLogout(t *testing.T) {
	e := newEnv(t)
	alice := e.browser()

	// Not logged in: only the version, the session and logging in itself answer.
	alice.must(http.StatusOK, "GET", "/api/version", nil)
	for _, p := range []string{"/api/users", "/api/tokens", "/api/updates", "/api/updates/burrow/log"} {
		alice.must(http.StatusUnauthorized, "GET", p, nil)
	}
	alice.must(http.StatusUnauthorized, "POST", "/api/users", jmap{"name": "Mallory"})
	alice.must(http.StatusUnauthorized, "POST", "/api/auth/password", jmap{"current_password": "", "new_password": "x"})
	alice.must(http.StatusNotFound, "GET", "/api/nothing", nil)

	// A new installation: nobody to log in as, so the first user is made.
	s := alice.must(http.StatusOK, "GET", "/api/session", nil)
	if s["user"] != nil || len(s["users"].([]any)) != 0 || s["first_user"] != true || s["apps"] != nil {
		t.Fatalf("new installation: %v", s)
	}
	if b := s["burrow"].(jmap); b["version"] != "0.1.0" {
		t.Fatalf("session's burrow: %v", b)
	}
	alice.must(http.StatusBadRequest, "POST", "/api/auth/first-user", jmap{"name": "Alice", "password": ""})
	alice.must(http.StatusBadRequest, "POST", "/api/auth/first-user", jmap{"name": "  ", "password": "x"})
	me := alice.must(http.StatusCreated, "POST", "/api/auth/first-user", jmap{"name": "Alice", "password": "correct horse"})["user"].(jmap)
	if me["name"] != "Alice" || me["is_admin"] != true || alice.cookie == "" {
		t.Fatalf("first user: %v, cookie %q", me, alice.cookie)
	}
	aliceID := jsonID(me["id"])
	alice.must(http.StatusOK, "GET", "/api/tokens", nil)
	if s := alice.must(http.StatusOK, "GET", "/api/session", nil); s["user"].(jmap)["name"] != "Alice" || s["first_user"] != false || s["apps"] == nil {
		t.Fatalf("session after first user: %v", s)
	}
	// Only once.
	e.browser().must(http.StatusConflict, "POST", "/api/auth/first-user", jmap{"name": "Eve", "password": "x"})

	// Users added by the admin: a person without a password yet, and a virtual one.
	jordan := alice.must(http.StatusCreated, "POST", "/api/users", jmap{"name": "Jordan"})
	joint := alice.must(http.StatusCreated, "POST", "/api/users", jmap{"name": "Joint", "is_virtual": true})
	if jordan["is_virtual"] != false || jordan["has_password"] != false || jordan["is_admin"] != false || joint["is_virtual"] != true {
		t.Fatalf("users: %v %v", jordan, joint)
	}
	jordanID, jointID := jordan["id"], joint["id"]

	// The login page lists the people, not the virtual user.
	bob := e.browser()
	users := loginUsers(bob.must(http.StatusOK, "GET", "/api/session", nil))
	if len(users) != 2 || users["Alice"]["has_password"] != true || users["Jordan"]["has_password"] != false || users["Joint"] != nil {
		t.Fatalf("login users: %v", users)
	}

	// Jordan has no password: logging in fails until one is chosen, which logs them in.
	bob.must(http.StatusUnauthorized, "POST", "/api/auth/login", jmap{"user_id": jordanID, "password": "anything"})
	bob.must(http.StatusBadRequest, "POST", "/api/auth/first-password", jmap{"user_id": jordanID, "password": ""})
	bob.must(http.StatusNotFound, "POST", "/api/auth/first-password", jmap{"user_id": jointID, "password": "x"})
	bob.must(http.StatusNotFound, "POST", "/api/auth/first-password", jmap{"user_id": 99999, "password": "x"})
	if got := bob.must(http.StatusOK, "POST", "/api/auth/first-password", jmap{"user_id": jordanID, "password": "j"}); got["user"].(jmap)["name"] != "Jordan" || got["user"].(jmap)["is_admin"] != false {
		t.Fatalf("first password: %v", got)
	}
	bob.must(http.StatusOK, "GET", "/api/users", nil)
	// Not a second time: that would let anyone replace a password.
	e.browser().must(http.StatusConflict, "POST", "/api/auth/first-password", jmap{"user_id": jordanID, "password": "mine now"})

	// Logging in: wrong passwords, unknown and virtual users all fail alike.
	carol := e.browser()
	for _, body := range []jmap{
		{"user_id": jordanID, "password": "J"},
		{"user_id": jordanID, "password": ""},
		{"user_id": jointID, "password": ""},
		{"user_id": 4242, "password": "j"},
	} {
		if code, obj, _ := carol.do("POST", "/api/auth/login", body); code != http.StatusUnauthorized || obj["error"] != "wrong password" {
			t.Errorf("login %v: %d %v", body, code, obj)
		}
	}
	carol.must(http.StatusOK, "POST", "/api/auth/login", jmap{"user_id": jordanID, "password": "j"})
	carol.must(http.StatusOK, "GET", "/api/users", nil)

	// Logging out ends that session only, and the old token is worthless.
	token := carol.cookie
	carol.must(http.StatusNoContent, "POST", "/api/auth/logout", nil)
	if carol.cookie != "" {
		t.Fatal("logout did not clear the cookie")
	}
	carol.cookie = token
	carol.must(http.StatusUnauthorized, "GET", "/api/users", nil)
	if carol.cookie != "" {
		t.Fatal("a dead session's cookie should be cleared")
	}
	bob.must(http.StatusOK, "GET", "/api/users", nil)
	// Logging out when not logged in is not an error.
	e.browser().must(http.StatusNoContent, "POST", "/api/auth/logout", nil)

	// You cannot lock yourself out...
	alice.must(http.StatusConflict, "PATCH", "/api/users/"+aliceID, jmap{"is_virtual": true})
	alice.must(http.StatusConflict, "DELETE", "/api/users/"+aliceID, nil)
	alice.must(http.StatusConflict, "POST", "/api/users/"+aliceID+"/reset-password", nil)
	alice.must(http.StatusOK, "PATCH", "/api/users/"+aliceID, jmap{"name": "Alice B"})
	// ...but making someone else virtual logs them out and takes their password.
	alice.must(http.StatusOK, "PATCH", "/api/users/"+jsonID(jordanID), jmap{"is_virtual": true})
	bob.must(http.StatusUnauthorized, "GET", "/api/users", nil)
	e.browser().must(http.StatusUnauthorized, "POST", "/api/auth/login", jmap{"user_id": jordanID, "password": "j"})
	back := alice.must(http.StatusOK, "PATCH", "/api/users/"+jsonID(jordanID), jmap{"is_virtual": false})
	if back["has_password"] != false {
		t.Fatalf("a user made virtual keeps no password: %v", back)
	}
}

func TestAuthChangePassword(t *testing.T) {
	e := newEnv(t)
	a, _ := e.firstUser("Alice", "old")
	other := e.browser()
	id := loginUsers(other.must(http.StatusOK, "GET", "/api/session", nil))["Alice"]["id"]
	other.must(http.StatusOK, "POST", "/api/auth/login", jmap{"user_id": id, "password": "old"})

	a.must(http.StatusBadRequest, "POST", "/api/auth/password", jmap{"current_password": "wrong", "new_password": "new"})
	a.must(http.StatusBadRequest, "POST", "/api/auth/password", jmap{"current_password": "old", "new_password": ""})
	a.must(http.StatusNoContent, "POST", "/api/auth/password", jmap{"current_password": "old", "new_password": "new"})
	// This session goes on; the other one is over.
	a.must(http.StatusOK, "GET", "/api/users", nil)
	other.must(http.StatusUnauthorized, "GET", "/api/users", nil)
	e.browser().must(http.StatusUnauthorized, "POST", "/api/auth/login", jmap{"user_id": id, "password": "old"})
	e.browser().must(http.StatusOK, "POST", "/api/auth/login", jmap{"user_id": id, "password": "new"})
}

func TestAuthSessionExpires(t *testing.T) {
	e := newEnv(t)
	a, _ := e.firstUser("Alice", "pw")
	ctx := context.Background()
	// Used two hours ago: still good, and the use is recorded (the cookie renewed).
	e.exec(`UPDATE User_Sessions SET Last_Seen_UTC = UTC_Now() - interval '2 hours'`)
	_, _, rec := a.do("GET", "/api/users", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Set-Cookie"), server.SessionCookie) {
		t.Fatalf("a session in use should be renewed: %d, Set-Cookie %q", rec.Code, rec.Header().Get("Set-Cookie"))
	}
	var fresh bool
	if err := e.pool.QueryRow(ctx, `SELECT Last_Seen_UTC > UTC_Now() - interval '1 minute' FROM User_Sessions`).Scan(&fresh); err != nil || !fresh {
		t.Fatalf("last use not recorded: %v %v", fresh, err)
	}
	// Unused for longer than the limit: over.
	e.exec(`UPDATE User_Sessions SET Last_Seen_UTC = UTC_Now() - interval '61 days'`)
	a.must(http.StatusUnauthorized, "GET", "/api/users", nil)
}

func TestAuthCrossSite(t *testing.T) {
	e := newEnv(t)
	a, _ := e.firstUser("Alice", "pw")
	for _, h := range []string{"Origin: https://evil.example", "Sec-Fetch-Site: cross-site", "Sec-Fetch-Site: same-site", "Origin: null"} {
		a.must(http.StatusForbidden, "POST", "/api/users", jmap{"name": "Evil"}, h)
		a.must(http.StatusForbidden, "POST", "/api/auth/logout", nil, h)
	}
	// Reading is not refused (the SameSite cookie keeps other sites out of that).
	a.must(http.StatusOK, "GET", "/api/users", nil, "Sec-Fetch-Site: cross-site")
	// The portal's own pages, and programs that send neither header, may write.
	a.must(http.StatusCreated, "POST", "/api/users", jmap{"name": "Jordan"}, "Origin: https://burrow.lan", "Sec-Fetch-Site: same-origin")
	a.must(http.StatusCreated, "POST", "/api/users", jmap{"name": "Sam"})
}

func TestAuthGuessingIsLimited(t *testing.T) {
	e := newEnv(t)
	a, _ := e.firstUser("Alice", "pw")
	id := loginUsers(a.must(http.StatusOK, "GET", "/api/session", nil))["Alice"]["id"]
	g := e.browser()
	for i := 0; i < 10; i++ {
		g.must(http.StatusUnauthorized, "POST", "/api/auth/login", jmap{"user_id": id, "password": "guess"})
	}
	// Even the right password is refused for a while now.
	if obj := g.must(http.StatusTooManyRequests, "POST", "/api/auth/login", jmap{"user_id": id, "password": "pw"}); !strings.Contains(obj["error"].(string), "try again in") {
		t.Fatalf("lockout: %v", obj)
	}
}

func TestSecurityHeaders(t *testing.T) {
	e := newEnv(t)
	b := e.browser()
	_, _, rec := b.do("GET", "/", nil)
	if rec.Header().Get("X-Frame-Options") != "DENY" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("headers: %v", rec.Header())
	}
	if rec.Header().Get("Strict-Transport-Security") != "" {
		t.Error("no HSTS unless asked for (a self-signed certificate)")
	}
	e.srv.HSTS = true
	if _, _, rec := b.do("GET", "/", nil); rec.Header().Get("Strict-Transport-Security") == "" {
		t.Error("HSTS expected with a trusted certificate")
	}
}

func TestPasswordHash(t *testing.T) {
	h, err := store.HashPassword("pässwörd")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$") || !store.VerifyPassword(h, "pässwörd") || store.VerifyPassword(h, "passwort") || store.VerifyPassword(h, "") {
		t.Fatalf("hash %q does not verify as it should", h)
	}
	if h2, _ := store.HashPassword("pässwörd"); h2 == h {
		t.Fatal("two hashes of one password should differ (salt)")
	}
	for _, bad := range []string{"", "plain", "$argon2id$v=19$m=1,t=0,p=1$AA$AA", "$bcrypt$x"} {
		if store.VerifyPassword(bad, "plain") {
			t.Errorf("%q verified", bad)
		}
	}
}

// Guesses sent all at once are held to the limit like guesses sent one
// after another: each is counted before its password is looked at.
func TestAuthGuessingAllAtOnce(t *testing.T) {
	e := newEnv(t)
	_, id := e.firstUser("Alice", "right")
	var wrong, refused, other atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			switch code, _, _ := e.browser().do("POST", "/api/auth/login", fmt.Sprintf(`{"user_id":%s,"password":"guess%d"}`, id, i)); code {
			case http.StatusUnauthorized:
				wrong.Add(1)
			case http.StatusTooManyRequests:
				refused.Add(1)
			default:
				other.Add(1)
			}
		}()
	}
	wg.Wait()
	if wrong.Load() != 10 || refused.Load() != 30 || other.Load() != 0 {
		t.Fatalf("40 guesses at once: %d looked at, %d refused, %d other; want 10, 30, 0", wrong.Load(), refused.Load(), other.Load())
	}
}

// Logging in as yourself between guesses at someone else does not wipe the
// slate: the count is kept per user guessed at. And guessing one password
// at many users runs into the address's own ceiling.
func TestAuthGuessingAtAnother(t *testing.T) {
	e := newEnv(t)
	alice, aliceID := e.firstUser("Alice", "right")
	_, malloryID := e.person(alice, "Mallory", "mine")
	login := func(id, pw string) int {
		code, _, _ := e.browser().do("POST", "/api/auth/login", fmt.Sprintf(`{"user_id":%s,"password":%q}`, id, pw))
		return code
	}
	looked := 0
	for i := 0; i < 30; i++ {
		if login(aliceID, fmt.Sprintf("guess%d", i)) == http.StatusUnauthorized {
			looked++
		}
		if i%4 == 3 {
			if code := login(malloryID, "mine"); code != http.StatusOK {
				t.Fatalf("Mallory's own login after %d guesses: %d", i+1, code)
			}
		}
	}
	if looked != 10 {
		t.Fatalf("%d guesses at Alice were looked at, want 10", looked)
	}
	// Alice herself is locked out from that address for now, Mallory is not.
	if code := login(aliceID, "right"); code != http.StatusTooManyRequests {
		t.Fatalf("Alice after the guesses: %d", code)
	}
	if code := login(malloryID, "mine"); code != http.StatusOK {
		t.Fatalf("Mallory after the guesses: %d", code)
	}

	// One guess each at many users (most of whom do not exist): 10 are counted
	// already, 40 more are looked at, and then the address is refused whoever it asks for.
	looked = 0
	for i := 0; i < 60; i++ {
		if login(fmt.Sprint(1000+i), "password") == http.StatusUnauthorized {
			looked++
		}
	}
	if looked != 40 {
		t.Fatalf("%d guesses across users were looked at, want 40", looked)
	}
	if code := login(malloryID, "mine"); code != http.StatusTooManyRequests {
		t.Fatalf("the address after spraying: %d", code)
	}
}

// A right password takes back its own attempt and no more of the address's count.
func TestAuthRightPasswordsAreNotCounted(t *testing.T) {
	e := newEnv(t)
	alice, aliceID := e.firstUser("Alice", "right")
	for i := 0; i < 80; i++ {
		alice.must(http.StatusOK, "POST", "/api/auth/login", fmt.Sprintf(`{"user_id":%s,"password":"right"}`, aliceID))
	}
	// Changing a password: a wrong current one counts, a refused new one does not.
	for i := 0; i < 30; i++ {
		alice.must(http.StatusBadRequest, "POST", "/api/auth/password", jmap{"current_password": "right", "new_password": ""})
	}
	for i := 0; i < 10; i++ {
		alice.must(http.StatusBadRequest, "POST", "/api/auth/password", jmap{"current_password": "wrong", "new_password": "x"})
	}
	alice.must(http.StatusTooManyRequests, "POST", "/api/auth/password", jmap{"current_password": "right", "new_password": "x"})
}

// An Origin is this origin only with this scheme: a page on plain http
// under the portal's name is not the portal.
func TestAuthCrossSiteScheme(t *testing.T) {
	e := newEnv(t)
	a, _ := e.firstUser("Alice", "pw")
	e.addApp("fake", http.HandlerFunc(echo), "")
	a.must(http.StatusForbidden, "POST", "/api/users", jmap{"name": "Evil"}, "Origin: http://burrow.lan")
	a.must(http.StatusForbidden, "POST", "/fake/api/x", jmap{}, "Origin: http://burrow.lan")
	a.must(http.StatusForbidden, "POST", "/api/users", jmap{"name": "Evil"}, "Origin: http://burrow.lan", "Sec-Fetch-Site: same-origin")
	a.must(http.StatusCreated, "POST", "/api/users", jmap{"name": "Jordan"}, "Origin: https://burrow.lan")
	a.must(http.StatusOK, "POST", "/fake/api/x", jmap{}, "Origin: HTTPS://BURROW.LAN")

	// Without TLS (-tls off) the portal sees http: an https Origin passes
	// only when the browser itself calls the request same-origin (something
	// in front is doing the HTTPS).
	plain := func(want int, headers ...string) {
		t.Helper()
		req := httptest.NewRequest("POST", "http://burrow.lan/api/users", strings.NewReader(`{"name":"U`+fmt.Sprint(want, len(headers), headers)+`"}`))
		req.AddCookie(&http.Cookie{Name: server.SessionCookie, Value: a.cookie})
		for _, h := range headers {
			k, v, _ := strings.Cut(h, ": ")
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("plain http with %v: %d, want %d: %s", headers, rec.Code, want, rec.Body.String())
		}
	}
	plain(http.StatusCreated, "Origin: http://burrow.lan")
	plain(http.StatusForbidden, "Origin: https://burrow.lan")
	plain(http.StatusCreated, "Origin: https://burrow.lan", "Sec-Fetch-Site: same-origin")
	plain(http.StatusForbidden, "Origin: ftp://burrow.lan", "Sec-Fetch-Site: same-origin")
}
