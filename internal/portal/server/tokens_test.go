package server_test

import (
	"context"
	"net/http"
	"testing"
)

func TestTokens(t *testing.T) {
	e := newEnv(t)
	alice, _ := e.firstUser("Alice", "pw")
	e.addApp("squirrel", nil, `TOKEN_PATHS="/api/v1/"`)
	e.addApp("packrat", nil, "")

	if got := alice.list("GET", "/api/tokens", nil); len(got) != 0 {
		t.Fatalf("no tokens yet: %v", got)
	}
	alice.must(http.StatusBadRequest, "POST", "/api/tokens", jmap{"app": "nosuch", "name": "x"})
	alice.must(http.StatusBadRequest, "POST", "/api/tokens", jmap{"app": "packrat", "name": "x"}) // takes no tokens
	alice.must(http.StatusBadRequest, "POST", "/api/tokens", jmap{"app": "squirrel", "name": " "})
	made := alice.must(http.StatusCreated, "POST", "/api/tokens", jmap{"app": "squirrel", "name": "magpie"})
	value, _ := made["token"].(string)
	if len(value) != 43 || made["app"] != "squirrel" || made["name"] != "magpie" || made["last_used_utc"] != nil || made["created_utc"] == "" {
		t.Fatalf("new token: %v", made)
	}
	alice.must(http.StatusConflict, "POST", "/api/tokens", jmap{"app": "squirrel", "name": "magpie"})

	// The list never shows the token again, and nothing stores it.
	list := alice.list("GET", "/api/tokens", nil)
	if len(list) != 1 || list[0]["token"] != nil || list[0]["name"] != "magpie" {
		t.Fatalf("list: %v", list)
	}
	var plain int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM API_Tokens WHERE encode(Token_Hash, 'escape') = $1`, value).Scan(&plain); err != nil || plain != 0 {
		t.Fatalf("the token itself is stored: %d %v", plain, err)
	}

	// Looking it up: for its app only, and the use is recorded.
	ctx := context.Background()
	if name, err := e.st.TokenName(ctx, "squirrel", value); err != nil || name != "magpie" {
		t.Fatalf("lookup: %q %v", name, err)
	}
	if _, err := e.st.TokenName(ctx, "packrat", value); err == nil {
		t.Fatal("a token is good for its own app only")
	}
	if _, err := e.st.TokenName(ctx, "squirrel", value+"x"); err == nil {
		t.Fatal("a wrong token was found")
	}
	if list := alice.list("GET", "/api/tokens", nil); list[0]["last_used_utc"] == nil {
		t.Fatalf("last use not recorded: %v", list)
	}

	// A token carried over from elsewhere keeps its value.
	if _, err := e.st.AddToken(ctx, "squirrel", "legacy", "an-old-token-value"); err != nil {
		t.Fatal(err)
	}
	if name, err := e.st.TokenName(ctx, "squirrel", "an-old-token-value"); err != nil || name != "legacy" {
		t.Fatalf("carried over: %q %v", name, err)
	}
	if _, err := e.st.AddToken(ctx, "squirrel", "short", "abc"); err == nil {
		t.Fatal("a token of three characters was accepted")
	}

	// Revoking.
	alice.must(http.StatusNoContent, "DELETE", "/api/tokens/"+jsonID(made["id"]), nil)
	alice.must(http.StatusNotFound, "DELETE", "/api/tokens/"+jsonID(made["id"]), nil)
	if _, err := e.st.TokenName(ctx, "squirrel", value); err == nil {
		t.Fatal("a revoked token still works")
	}
}
