package server_test

import (
	"net/http"
	"strings"
	"testing"
)

// signIn signs a phone in and returns the answer and the header that
// carries the device's token.
func signIn(t *testing.T, b *browser, userID any, pw, name string) (jmap, string) {
	t.Helper()
	got := b.must(http.StatusCreated, "POST", "/api/auth/device", jmap{"user_id": userID, "password": pw, "name": name})
	tok, _ := got["token"].(string)
	if !strings.HasPrefix(tok, "bd_") || len(tok) != 46 {
		t.Fatalf("device token %q", tok)
	}
	return got, "Authorization: Bearer " + tok
}

func names(list []any) string {
	out := make([]string, len(list))
	for i, v := range list {
		out[i], _ = v.(string)
	}
	return strings.Join(out, ",")
}

func TestDeviceSignIn(t *testing.T) {
	e := newEnv(t)
	alice, aliceID := e.firstUser("Alice", "pw")
	bob, bobID := e.person(alice, "Bob", "b")
	joint := alice.must(http.StatusCreated, "POST", "/api/users", jmap{"name": "Joint", "is_virtual": true})
	e.addApp("planner", http.HandlerFunc(echo), "TITLE=Planner")
	e.addApp("tracker", nil, "")

	// Signing in takes the password, like logging in; it sets no cookie.
	phone := e.browser()
	for _, body := range []jmap{
		{"user_id": 1, "password": "wrong", "name": "Pixel 9"},
		{"user_id": 4242, "password": "pw", "name": "Pixel 9"},
		{"user_id": joint["id"], "password": "", "name": "Pixel 9"},
	} {
		if code, obj, _ := phone.do("POST", "/api/auth/device", body); code != http.StatusUnauthorized || obj["error"] != "wrong password" {
			t.Errorf("sign-in %v: %d %v", body, code, obj)
		}
	}
	phone.must(http.StatusBadRequest, "POST", "/api/auth/device", jmap{"user_id": 1, "password": "pw", "name": " "})
	phone.must(http.StatusBadRequest, "POST", "/api/auth/device", jmap{"user_id": 1, "password": "pw", "name": strings.Repeat("x", 64)})
	phone.must(http.StatusBadRequest, "POST", "/api/auth/device", jmap{"user_id": 1, "password": "pw"})
	phone.must(http.StatusBadRequest, "POST", "/api/auth/device", jmap{"user_id": 1, "password": "pw", "name": "Pixel 9", "extra": true})
	in, auth := signIn(t, phone, 1, "pw", "  Pixel 9 ")
	if phone.cookie != "" {
		t.Fatalf("signing a phone in set the session cookie")
	}
	dev, me := in["device"].(jmap), in["user"].(jmap)
	if dev["name"] != "Pixel 9" || dev["created_utc"] == "" || dev["last_seen_utc"] == "" || len(dev["apps"].([]any)) != 0 || len(in) != 3 {
		t.Fatalf("sign-in answer: %v", in)
	}
	if jsonID(me["id"]) != aliceID || me["name"] != "Alice" || me["is_admin"] != true || me["color"] != nil {
		t.Fatalf("sign-in user: %v", me)
	}

	// The device: who it is, whose, and what is installed.
	got := phone.must(http.StatusOK, "GET", "/api/device", nil, auth)
	if got["device"].(jmap)["id"] != dev["id"] || got["user"].(jmap)["name"] != "Alice" || got["burrow"].(jmap)["version"] != "0.1.0" {
		t.Fatalf("GET /api/device: %v", got)
	}
	apps := got["apps"].([]any)
	if len(apps) != 2 || apps[0].(jmap)["name"] != "planner" || apps[0].(jmap)["title"] != "Planner" || apps[0].(jmap)["href"] != "/planner/" ||
		apps[0].(jmap)["up"] != true || apps[0].(jmap)["version"] != "9.8.7" || apps[1].(jmap)["up"] != false {
		t.Fatalf("the device's view of the apps: %v", apps)
	}

	// Without the token, or with anything that is not one: 401, and it says how.
	for _, h := range []string{"", "Authorization: Bearer bd_nonsense", "Authorization: Bearer nonsense", "Authorization: Basic abc", auth[:len(auth)-1]} {
		var hs []string
		if h != "" {
			hs = []string{h}
		}
		for _, req := range [][2]string{{"GET", "/api/device"}, {"DELETE", "/api/device"}, {"POST", "/api/device/tokens"}, {"DELETE", "/api/device/tokens/planner"}} {
			code, obj, rec := phone.do(req[0], req[1], nil, hs...)
			if code != http.StatusUnauthorized || obj["error"] != "not signed in" || !strings.HasPrefix(rec.Header().Get("WWW-Authenticate"), "Bearer") {
				t.Errorf("%s %s with %q: %d %v %q", req[0], req[1], h, code, obj, rec.Header().Get("WWW-Authenticate"))
			}
		}
	}
	// A browser's session is not a device, and a device's token is not a session.
	alice.must(http.StatusUnauthorized, "GET", "/api/device", nil)
	alice.must(http.StatusUnauthorized, "POST", "/api/device/tokens", jmap{"app": "planner"})
	for _, p := range []string{"/api/users", "/api/tokens", "/api/updates", "/api/devices"} {
		phone.must(http.StatusUnauthorized, "GET", p, nil, auth)
	}
	phone.must(http.StatusUnauthorized, "POST", "/api/auth/password", jmap{"current_password": "pw", "new_password": "x"}, auth)
	if s := phone.must(http.StatusOK, "GET", "/api/session", nil, auth); s["user"] != nil || s["apps"] != nil {
		t.Errorf("a device's token logged /api/session in: %v", s)
	}
	// The device routes go by the token alone: what a browser would say
	// about where the request comes from does not matter to them.
	phone.must(http.StatusOK, "POST", "/api/device/tokens", jmap{"app": "tracker"}, auth, "Origin: https://elsewhere.example", "Sec-Fetch-Site: cross-site")
	phone.must(http.StatusNoContent, "DELETE", "/api/device/tokens/tracker", nil, auth, "Sec-Fetch-Site: cross-site")

	// App tokens: for an installed app, replaced when asked for again.
	if code, obj, _ := phone.do("POST", "/api/device/tokens", jmap{"app": "nosuch"}, auth); code != http.StatusNotFound || obj["error"] != "no such app" {
		t.Errorf("a token for an app that is not installed: %d %v", code, obj)
	}
	phone.must(http.StatusNotFound, "POST", "/api/device/tokens", jmap{}, auth)
	phone.must(http.StatusBadRequest, "POST", "/api/device/tokens", `{"app":"planner","x":1}`, auth)
	minted := phone.must(http.StatusOK, "POST", "/api/device/tokens", jmap{"app": "planner"}, auth)
	planner1, _ := minted["token"].(string)
	if minted["app"] != "planner" || !strings.HasPrefix(planner1, "ba_") || len(planner1) != 46 || len(minted) != 2 {
		t.Fatalf("minted: %v", minted)
	}
	planner2 := phone.must(http.StatusOK, "POST", "/api/device/tokens", jmap{"app": "planner"}, auth)["token"].(string)
	anon := e.browser()
	anon.must(http.StatusUnauthorized, "GET", "/planner/api/me", nil, "Authorization: Bearer "+planner1)
	if got := anon.must(http.StatusOK, "GET", "/planner/api/me", nil, "Authorization: Bearer "+planner2); header(got, "X-Burrow-User") != aliceID {
		t.Fatalf("the app token at its app: %v", got["headers"])
	}
	phone.must(http.StatusOK, "POST", "/api/device/tokens", jmap{"app": "tracker"}, auth)
	if got := phone.must(http.StatusOK, "GET", "/api/device", nil, auth); names(got["device"].(jmap)["apps"].([]any)) != "planner,tracker" {
		t.Errorf("the device's apps: %v", got["device"])
	}
	// An app token is not the device's.
	phone.must(http.StatusUnauthorized, "GET", "/api/device", nil, "Authorization: Bearer "+planner2)

	// The Account page's list: your own phones, yours to sign out.
	_, tabletAuth := signIn(t, e.browser(), 1, "pw", "A tablet")
	bobIn, bobAuth := signIn(t, e.browser(), bob.must(http.StatusOK, "GET", "/api/session", nil)["user"].(jmap)["id"], "b", "Pixel 9")
	mine := alice.list("GET", "/api/devices", nil)
	if len(mine) != 2 || mine[0]["name"] != "A tablet" || mine[1]["name"] != "Pixel 9" || names(mine[1]["apps"].([]any)) != "planner,tracker" ||
		len(mine[0]["apps"].([]any)) != 0 || mine[1]["id"] != dev["id"] || mine[1]["token"] != nil {
		t.Fatalf("Alice's devices: %v", mine)
	}
	if theirs := bob.list("GET", "/api/devices", nil); len(theirs) != 1 || theirs[0]["id"] != bobIn["device"].(jmap)["id"] {
		t.Fatalf("Bob's devices: %v", theirs)
	}
	e.browser().must(http.StatusUnauthorized, "GET", "/api/devices", nil)
	// Not someone else's, not even an admin's to sign out; not across sites.
	bob.must(http.StatusNotFound, "DELETE", "/api/devices/"+jsonID(dev["id"]), nil)
	alice.must(http.StatusNotFound, "DELETE", "/api/devices/"+jsonID(bobIn["device"].(jmap)["id"]), nil)
	alice.must(http.StatusNotFound, "DELETE", "/api/devices/0", nil)
	alice.must(http.StatusNotFound, "DELETE", "/api/devices/99999999999", nil)
	alice.must(http.StatusForbidden, "DELETE", "/api/devices/"+jsonID(mine[0]["id"]), nil, "Sec-Fetch-Site: cross-site")
	alice.must(http.StatusNoContent, "DELETE", "/api/devices/"+jsonID(mine[0]["id"]), nil)
	phone.must(http.StatusUnauthorized, "GET", "/api/device", nil, tabletAuth)
	alice.must(http.StatusNotFound, "DELETE", "/api/devices/"+jsonID(mine[0]["id"]), nil)
	phone.must(http.StatusOK, "GET", "/api/device", nil, auth)

	// Taking one app's token away leaves the other; again is no error.
	phone.must(http.StatusNoContent, "DELETE", "/api/device/tokens/planner", nil, auth)
	phone.must(http.StatusNoContent, "DELETE", "/api/device/tokens/planner", nil, auth)
	phone.must(http.StatusNoContent, "DELETE", "/api/device/tokens/Not%20An%20App", nil, auth)
	anon.must(http.StatusUnauthorized, "GET", "/planner/api/me", nil, "Authorization: Bearer "+planner2)
	if got := phone.must(http.StatusOK, "GET", "/api/device", nil, auth); names(got["device"].(jmap)["apps"].([]any)) != "tracker" {
		t.Errorf("after taking planner's token away: %v", got["device"])
	}

	// Signing out on the phone: the device and everything it minted.
	planner3 := phone.must(http.StatusOK, "POST", "/api/device/tokens", jmap{"app": "planner"}, auth)["token"].(string)
	phone.must(http.StatusNoContent, "DELETE", "/api/device", nil, auth)
	phone.must(http.StatusUnauthorized, "GET", "/api/device", nil, auth)
	phone.must(http.StatusUnauthorized, "DELETE", "/api/device", nil, auth)
	anon.must(http.StatusUnauthorized, "GET", "/planner/api/me", nil, "Authorization: Bearer "+planner3)
	if mine := alice.list("GET", "/api/devices", nil); len(mine) != 0 {
		t.Errorf("Alice's devices after signing out: %v", mine)
	}

	// A password changed or reset signs that user's phones out.
	_, auth = signIn(t, phone, 1, "pw", "Pixel 9")
	alice.must(http.StatusNoContent, "POST", "/api/auth/password", jmap{"current_password": "pw", "new_password": "pw2"})
	phone.must(http.StatusUnauthorized, "GET", "/api/device", nil, auth)
	phone.must(http.StatusOK, "GET", "/api/device", nil, bobAuth)
	phone.must(http.StatusUnauthorized, "POST", "/api/auth/device", jmap{"user_id": 1, "password": "pw", "name": "Pixel 9"})
	signIn(t, phone, 1, "pw2", "Pixel 9")
	alice.must(http.StatusOK, "POST", "/api/users/"+bobID+"/reset-password", nil)
	phone.must(http.StatusUnauthorized, "GET", "/api/device", nil, bobAuth)
	// Without a password there is no signing in: the user chooses one in a browser first.
	phone.must(http.StatusUnauthorized, "POST", "/api/auth/device", jmap{"user_id": bobIn["user"].(jmap)["id"], "password": "", "name": "Pixel 9"})
}

// Signing a phone in is a way to try a password, so it is counted with the others.
func TestDeviceSignInIsLimited(t *testing.T) {
	e := newEnv(t)
	e.firstUser("Alice", "pw")
	phone := e.browser()
	for i := 0; i < 10; i++ {
		phone.must(http.StatusUnauthorized, "POST", "/api/auth/device", jmap{"user_id": 1, "password": "guess", "name": "Pixel 9"})
	}
	// A name that would be refused anyway is not a guess, before or after.
	phone.must(http.StatusBadRequest, "POST", "/api/auth/device", jmap{"user_id": 1, "password": "guess", "name": ""})
	phone.must(http.StatusTooManyRequests, "POST", "/api/auth/device", jmap{"user_id": 1, "password": "pw", "name": "Pixel 9"})
	// The same count as the login page's: neither is a way round the other.
	e.browser().must(http.StatusTooManyRequests, "POST", "/api/auth/login", jmap{"user_id": 1, "password": "pw"})
}

func TestProxyAppTokens(t *testing.T) {
	e := newEnv(t)
	alice, aliceID := e.firstUser("Alice", "pw")
	e.addApp("fake", http.HandlerFunc(echo), `TOKEN_PATHS="/api/v1/"`)
	e.addApp("other", http.HandlerFunc(echo), "")
	phone, anon := e.browser(), e.browser()
	_, devAuth := signIn(t, phone, 1, "pw", "Pixel 9")
	fake := "Authorization: Bearer " + phone.must(http.StatusOK, "POST", "/api/device/tokens", jmap{"app": "fake"}, devAuth)["token"].(string)

	// The app token is its device's user on every path of its app: pages,
	// the API, the token paths; writes too, wherever a browser would say
	// they come from. The app is told what it is told for a session, and
	// never sees the token.
	for _, req := range [][2]string{{"GET", "/fake/"}, {"GET", "/fake/api/items"}, {"POST", "/fake/api/items"}, {"PUT", "/fake/api/v1/prices"}, {"DELETE", "/fake/files/a%20b"}} {
		got := anon.must(http.StatusOK, req[0], req[1], nil, fake, "Origin: https://elsewhere.example", "Sec-Fetch-Site: cross-site",
			"X-Burrow-User: 999", "X-Burrow-Auth: token", "X-Burrow-Token: forged", "Accept: text/html")
		if header(got, "X-Burrow-Auth") != "session" || header(got, "X-Burrow-User") != aliceID || header(got, "X-Burrow-Token") != "" || header(got, "Authorization") != "" {
			t.Fatalf("%s %s with an app token: %v", req[0], req[1], got["headers"])
		}
	}
	if got := anon.must(http.StatusOK, "GET", "/fake/api/items?x=1", nil, fake); got["path"] != "/api/items" || got["query"] != "x=1" || header(got, "X-Forwarded-Prefix") != "/fake" {
		t.Fatalf("forwarded: %v", got)
	}

	// Refused, and told so the way a program understands (never sent to the
	// login page): on another app, when it matches nothing, and the device's
	// own token everywhere.
	refused := func(b *browser, method, path string, headers ...string) {
		t.Helper()
		code, obj, rec := b.do(method, path, nil, append(headers, "Accept: text/html")...)
		if code != http.StatusUnauthorized || obj["error"] != "not signed in" || !strings.HasPrefix(rec.Header().Get("WWW-Authenticate"), "Bearer") {
			t.Errorf("%s %s %v: %d %v %v", method, path, headers, code, obj, rec.Header())
		}
	}
	refused(anon, "GET", "/other/", fake)
	refused(anon, "GET", "/other/api/items", fake)
	refused(anon, "GET", "/fake/", "Authorization: Bearer ba_nonsense")
	refused(anon, "GET", "/fake/api/v1/prices", "Authorization: Bearer ba_nonsense")
	refused(anon, "GET", "/fake/", devAuth)
	refused(anon, "GET", "/fake/api/items", devAuth)
	refused(anon, "GET", "/fake/api/v1/prices", devAuth)
	// A token that is no longer good is not rescued by a cookie: the phone
	// is to learn it is signed out, and its token is not to reach the app.
	refused(alice, "GET", "/fake/api/items", "Authorization: Bearer ba_nonsense")
	refused(alice, "POST", "/fake/api/items", devAuth)

	// API tokens are what they were: on the token paths, for their app.
	made := alice.must(http.StatusCreated, "POST", "/api/tokens", jmap{"app": "fake", "name": "magpie"})
	api := "Authorization: Bearer " + made["token"].(string)
	if got := anon.must(http.StatusOK, "GET", "/fake/api/v1/prices", nil, api); header(got, "X-Burrow-Auth") != "token" || header(got, "X-Burrow-Token") != "magpie" {
		t.Fatalf("an API token: %v", got["headers"])
	}
	if code, obj, _ := anon.do("GET", "/fake/api/v1/prices", nil, "Authorization: Bearer guess"); code != http.StatusUnauthorized || obj["error"] != "wrong API token" {
		t.Errorf("a wrong API token: %d %v", code, obj)
	}
	anon.must(http.StatusUnauthorized, "GET", "/fake/api/items", nil, api)
	// One carried over from elsewhere that happens to begin like a phone's
	// token is still an API token on the token paths.
	if _, err := e.st.AddToken(t.Context(), "fake", "legacy", "ba_carried-over"); err != nil {
		t.Fatal(err)
	}
	if got := anon.must(http.StatusOK, "GET", "/fake/api/v1/prices", nil, "Authorization: Bearer ba_carried-over"); header(got, "X-Burrow-Token") != "legacy" {
		t.Fatalf("an API token that begins like a phone's: %v", got["headers"])
	}
	refused(anon, "GET", "/fake/api/items", "Authorization: Bearer ba_carried-over")

	// Signed out: the app token stops at once.
	phone.must(http.StatusNoContent, "DELETE", "/api/device", nil, devAuth)
	refused(anon, "GET", "/fake/api/items", fake)

	// Idle too long: the same.
	_, devAuth = signIn(t, phone, 1, "pw", "Pixel 9")
	fake = "Authorization: Bearer " + phone.must(http.StatusOK, "POST", "/api/device/tokens", jmap{"app": "fake"}, devAuth)["token"].(string)
	anon.must(http.StatusOK, "GET", "/fake/api/items", nil, fake)
	e.exec(`UPDATE Devices SET Last_Seen_UTC = UTC_Now() - interval '61 days'`)
	refused(anon, "GET", "/fake/api/items", fake)
	refused(anon, "GET", "/api/device", devAuth)
}
