package server_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUsersAdminRules(t *testing.T) {
	e := newEnv(t)
	alice, aliceID := e.firstUser("Alice", "pw")
	bob, bobID := e.person(alice, "Bob", "b")

	// Anyone logged in sees the users; only an admin manages them.
	if got := bob.list("GET", "/api/users", nil); len(got) != 2 || got[0]["name"] != "Alice" || got[0]["is_admin"] != true || got[1]["has_password"] != true {
		t.Fatalf("users: %v", got)
	}
	bob.must(http.StatusForbidden, "POST", "/api/users", jmap{"name": "Mallory"})
	bob.must(http.StatusForbidden, "DELETE", "/api/users/"+aliceID, nil)
	bob.must(http.StatusForbidden, "POST", "/api/users/"+aliceID+"/reset-password", nil)
	bob.must(http.StatusForbidden, "PATCH", "/api/users/"+aliceID, jmap{"name": "Alicia"})
	bob.must(http.StatusForbidden, "PATCH", "/api/users/"+bobID, jmap{"is_admin": true})
	bob.must(http.StatusForbidden, "GET", "/api/tokens", nil)
	bob.must(http.StatusForbidden, "GET", "/api/updates", nil)
	// Their own name and colour are theirs.
	if u := bob.must(http.StatusOK, "PATCH", "/api/users/"+bobID, jmap{"name": " Robert ", "color": "#AABBCC"}); u["name"] != "Robert" || u["color"] != "#aabbcc" {
		t.Fatalf("own name and colour: %v", u)
	}
	if u := bob.must(http.StatusOK, "PATCH", "/api/users/"+bobID, jmap{"color": nil}); u["color"] != nil {
		t.Fatalf("automatic colour: %v", u)
	}

	// What a user can be.
	alice.must(http.StatusBadRequest, "POST", "/api/users", jmap{"name": ""})
	alice.must(http.StatusBadRequest, "POST", "/api/users", jmap{"name": "X", "color": "red"})
	alice.must(http.StatusBadRequest, "POST", "/api/users", jmap{"name": "X", "is_virtual": true, "is_admin": true})
	alice.must(http.StatusBadRequest, "POST", "/api/users", jmap{"name": "X", "shoe_size": 43})
	alice.must(http.StatusConflict, "POST", "/api/users", jmap{"name": "Robert"})
	alice.must(http.StatusBadRequest, "PATCH", "/api/users/"+bobID, jmap{"shoe_size": 43})
	alice.must(http.StatusBadRequest, "PATCH", "/api/users/"+bobID, jmap{"name": 7})
	alice.must(http.StatusNotFound, "PATCH", "/api/users/999", jmap{"name": "Nobody"})
	alice.must(http.StatusNotFound, "DELETE", "/api/users/abc", nil)

	// The last admin stays one...
	if obj := alice.must(http.StatusConflict, "PATCH", "/api/users/"+aliceID, jmap{"is_admin": false}); !strings.Contains(obj["error"].(string), "only admin") {
		t.Fatalf("demoting the last admin: %v", obj)
	}
	// ...until there is another.
	if u := alice.must(http.StatusOK, "PATCH", "/api/users/"+bobID, jmap{"is_admin": true, "password": "pw"}); u["is_admin"] != true {
		t.Fatalf("promote: %v", u)
	}
	// Bob's session follows at once: the flag is read with each request.
	bob.must(http.StatusOK, "GET", "/api/tokens", nil)
	bob.must(http.StatusOK, "PATCH", "/api/users/"+aliceID, jmap{"is_admin": false})
	alice.must(http.StatusForbidden, "GET", "/api/tokens", nil)
	// Now Bob is the last one: he cannot be demoted, deleted or made virtual by anyone, himself included.
	bob.must(http.StatusConflict, "PATCH", "/api/users/"+bobID, jmap{"is_admin": false})
	bob.must(http.StatusConflict, "PATCH", "/api/users/"+bobID, jmap{"is_virtual": true})
	bob.must(http.StatusConflict, "DELETE", "/api/users/"+bobID, nil)

	// A virtual user is never an admin.
	joint := bob.must(http.StatusCreated, "POST", "/api/users", jmap{"name": "Joint", "is_virtual": true})
	jointID := jsonID(joint["id"])
	bob.must(http.StatusBadRequest, "PATCH", "/api/users/"+jointID, jmap{"is_admin": true})
	bob.must(http.StatusOK, "PATCH", "/api/users/"+aliceID, jmap{"is_admin": true, "password": "b"})
	if u := bob.must(http.StatusOK, "PATCH", "/api/users/"+aliceID, jmap{"is_virtual": true}); u["is_admin"] != false || u["has_password"] != false {
		t.Fatalf("made virtual: %v", u)
	}

	// Resetting a password logs the user out and lets them choose again.
	carol, carolID := e.person(bob, "Carol", "c")
	carol.must(http.StatusOK, "GET", "/api/users", nil)
	if u := bob.must(http.StatusOK, "POST", "/api/users/"+carolID+"/reset-password", nil); u["has_password"] != false {
		t.Fatalf("reset: %v", u)
	}
	carol.must(http.StatusUnauthorized, "GET", "/api/users", nil)
	e.browser().must(http.StatusUnauthorized, "POST", "/api/auth/login", jmap{"user_id": carol2(carolID), "password": "c"})
	e.browser().must(http.StatusOK, "POST", "/api/auth/first-password", jmap{"user_id": carol2(carolID), "password": "new"})

	// Deleting: gone, with their sessions.
	bob.must(http.StatusNoContent, "DELETE", "/api/users/"+carolID, nil)
	bob.must(http.StatusNotFound, "DELETE", "/api/users/"+carolID, nil)
	if got := bob.list("GET", "/api/users", nil); len(got) != 3 {
		t.Fatalf("after deleting: %v", got)
	}
}

// carol2 turns an id from a path back into the number a JSON body wants.
func carol2(id string) int {
	n := 0
	for _, c := range id {
		n = n*10 + int(c-'0')
	}
	return n
}

// A user an app's rows refer to cannot be deleted, and the refusal says
// where they are in use.
func TestUserInUseByAnApp(t *testing.T) {
	e := newEnv(t)
	alice, _ := e.firstUser("Alice", "pw")
	joint := alice.must(http.StatusCreated, "POST", "/api/users", jmap{"name": "Joint", "is_virtual": true})
	// The stand-in app's table lands in the first schema of the search
	// path, as an app's does, and points at Core's Users.
	e.exec(`CREATE TABLE Accounts (ID serial PRIMARY KEY, Owner_ID smallint NOT NULL,
		CONSTRAINT FK_Accounts_Owner_ID FOREIGN KEY (Owner_ID) REFERENCES Users (ID))`)
	e.exec(`INSERT INTO Accounts (Owner_ID) VALUES ($1)`, joint["id"])

	obj := alice.must(http.StatusConflict, "DELETE", "/api/users/"+jsonID(joint["id"]), nil)
	if msg := obj["error"].(string); !strings.Contains(msg, "Joint is in use in T_") || !strings.Contains(msg, "accounts") {
		t.Fatalf("in use: %q", msg)
	}
	e.exec(`DELETE FROM Accounts`)
	alice.must(http.StatusNoContent, "DELETE", "/api/users/"+jsonID(joint["id"]), nil)
}

// Installing an update asks for the admin's password so that a browser left
// logged in is not enough. Neither may that browser make itself an admin
// whose password it knows: whatever grants admin, or leaves an admin's
// password to be chosen by whoever comes first, asks for the caller's own
// password as well.
func TestAdminGrantsNeedThePassword(t *testing.T) {
	e := newEnv(t)
	alice, _ := e.firstUser("Alice", "secret")
	bob, bobID := e.person(alice, "Bob", "b")
	_, carolID := e.person(alice, "Carol", "c")
	alice.must(http.StatusOK, "PATCH", "/api/users/"+carolID, jmap{"is_admin": true, "password": "secret"})
	_ = bob

	// Someone with Alice's cookie and nothing else.
	thief := e.browser()
	thief.cookie = alice.cookie
	thief.must(http.StatusUnauthorized, "POST", "/api/updates/burrow/install", jmap{"password": "guess"})

	// A new admin: not without the password, not with a wrong one.
	for _, body := range []jmap{
		{"name": "Mallory", "is_admin": true},
		{"name": "Mallory", "is_admin": true, "password": ""},
		{"name": "Mallory", "is_admin": true, "password": "guess"},
	} {
		if obj := thief.must(http.StatusForbidden, "POST", "/api/users", body); obj["error"] == "" {
			t.Fatalf("create an admin with %v: no message", body)
		}
	}
	// An existing user made admin: the same.
	thief.must(http.StatusForbidden, "PATCH", "/api/users/"+bobID, jmap{"is_admin": true})
	thief.must(http.StatusForbidden, "PATCH", "/api/users/"+bobID, jmap{"is_admin": true, "password": "guess"})
	thief.must(http.StatusForbidden, "PATCH", "/api/users/"+bobID, jmap{"name": "Bobby", "is_admin": true})
	// An admin's password put up for grabs: the same.
	thief.must(http.StatusForbidden, "POST", "/api/users/"+carolID+"/reset-password", nil)
	thief.must(http.StatusForbidden, "POST", "/api/users/"+carolID+"/reset-password", jmap{"password": "guess"})
	for _, u := range alice.list("GET", "/api/users", nil) {
		switch u["name"] {
		case "Mallory", "Bobby":
			t.Fatalf("a refused request left its mark: %v", u)
		case "Bob":
			if u["is_admin"] != false {
				t.Fatalf("Bob was made an admin: %v", u)
			}
		case "Carol":
			if u["has_password"] != true {
				t.Fatalf("Carol's password was reset: %v", u)
			}
		}
	}
	entries, _ := os.ReadDir(filepath.Join(e.updDir, "requests"))
	if len(entries) != 0 {
		t.Fatalf("an install was asked for: %v", entries)
	}

	// What grants nothing asks nothing: ordinary users, a box already ticked, demoting, a non-admin's reset.
	danaID := jsonID(thief.must(http.StatusCreated, "POST", "/api/users", jmap{"name": "Dana"})["id"])
	thief.must(http.StatusCreated, "POST", "/api/users", jmap{"name": "Joint", "is_virtual": true})
	thief.must(http.StatusOK, "PATCH", "/api/users/"+carolID, jmap{"is_admin": true})
	thief.must(http.StatusOK, "POST", "/api/users/"+bobID+"/reset-password", nil)

	// With the password, all three work.
	if u := alice.must(http.StatusCreated, "POST", "/api/users", jmap{"name": "Erin", "is_admin": true, "password": "secret"}); u["is_admin"] != true {
		t.Fatalf("create an admin: %v", u)
	}
	alice.must(http.StatusOK, "PATCH", "/api/users/"+bobID, jmap{"is_admin": true, "password": "secret"})
	if u := alice.must(http.StatusOK, "POST", "/api/users/"+carolID+"/reset-password", jmap{"password": "secret"}); u["has_password"] != false {
		t.Fatalf("reset an admin: %v", u)
	}

	// The password is checked through the limiter like any other.
	for i := 0; i < 10; i++ {
		thief.must(http.StatusForbidden, "PATCH", "/api/users/"+danaID, jmap{"is_admin": true, "password": "guess"})
	}
	thief.must(http.StatusTooManyRequests, "POST", "/api/users", jmap{"name": "Mallory", "is_admin": true, "password": "secret"})
}
