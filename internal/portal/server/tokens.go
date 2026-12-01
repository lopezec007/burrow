package server

// API tokens, for programs (store/tokens.go).
//
//	GET    /api/tokens       admin: [{id, app, name, created_utc, last_used_utc}]
//	POST   /api/tokens       admin: {app, name} -> the same plus "token", shown this once (201)
//	DELETE /api/tokens/{id}  admin (204)

import (
	"net/http"

	"github.com/lopezec007/burrow/internal/portal/store"
)

func init() {
	register(func(s *Server, mux *http.ServeMux) {
		mux.HandleFunc("GET /api/tokens", s.admin(s.listTokens))
		mux.HandleFunc("POST /api/tokens", s.admin(s.createToken))
		mux.HandleFunc("DELETE /api/tokens/{id}", s.admin(s.deleteToken))
	})
}

func (s *Server) listTokens(w http.ResponseWriter, r *http.Request) {
	tokens, err := s.St.ListTokens(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	if tokens == nil {
		tokens = []store.Token{}
	}
	writeJSON(w, http.StatusOK, tokens)
}

func (s *Server) createToken(w http.ResponseWriter, r *http.Request) {
	var body struct {
		App  string `json:"app"`
		Name string `json:"name"`
	}
	if err := decode(w, r, &body); err != nil {
		writeErr(w, err)
		return
	}
	app, ok := s.Reg.App(body.App)
	if !ok {
		writeErr(w, store.Invalid("choose the app the token is for"))
		return
	}
	if len(app.TokenPaths) == 0 {
		writeErr(w, store.Invalid("%s has nothing that takes an API token", app.Title))
		return
	}
	t, value, err := s.St.CreateToken(r.Context(), body.App, body.Name)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, struct {
		store.Token
		Value string `json:"token"`
	}{t, value})
}

func (s *Server) deleteToken(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := s.St.DeleteToken(r.Context(), id); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
