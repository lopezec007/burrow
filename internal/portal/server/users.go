package server

// The users, who are every app's users too.
//
//	GET    /api/users                      every user {id, name, color, is_virtual, is_admin, has_password}
//	POST   /api/users                      admin: {name, color?, is_virtual?, is_admin?, password?} (201)
//	PATCH  /api/users/{id}                 admin: any of those; anyone: their own name and color
//	DELETE /api/users/{id}                 admin (204); 409 when an app's rows refer to the user
//	POST   /api/users/{id}/reset-password  admin: {password?}; the user chooses a new password at the next login
//
// You cannot lock yourself out: not delete yourself, make yourself virtual
// or reset your own password (store/users.go keeps the last admin).
//
// Whatever makes someone an admin who was not, or puts an admin's account up
// for whoever chooses its password next (creating a user with is_admin,
// setting is_admin, resetting an admin's password), also takes "password":
// the caller's own, checked again through the limiter (403 when missing or
// wrong). Installing an update asks for the admin's password so that a
// browser left logged in is not enough to run something as root; without
// this, the same browser could make itself a second admin with a password
// of its choosing and install as that one.

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/lopezec007/burrow/internal/portal/store"
)

func init() {
	register(func(s *Server, mux *http.ServeMux) {
		mux.HandleFunc("GET /api/users", s.user(s.listUsers))
		mux.HandleFunc("POST /api/users", s.admin(s.createUser))
		mux.HandleFunc("PATCH /api/users/{id}", s.user(s.patchUser))
		mux.HandleFunc("DELETE /api/users/{id}", s.admin(s.deleteUser))
		mux.HandleFunc("POST /api/users/{id}/reset-password", s.admin(s.resetPassword))
	})
}

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.St.ListUsers(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	if users == nil {
		users = []store.User{}
	}
	writeJSON(w, http.StatusOK, users)
}

// confirmed checks the caller's own password where a request needs it said
// again (see the top of this file), answering the request itself when it
// is missing or wrong.
func (s *Server) confirmed(w http.ResponseWriter, r *http.Request, password *string, what string) bool {
	if password == nil || *password == "" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": what + ` needs your own password again (send it as "password")`})
		return false
	}
	return s.passwordOK(w, r, currentUser(r).ID, *password, http.StatusForbidden)
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name      string  `json:"name"`
		Color     *string `json:"color"`
		IsVirtual bool    `json:"is_virtual"`
		IsAdmin   bool    `json:"is_admin"`
		Password  *string `json:"password"`
	}
	if err := decode(w, r, &body); err != nil {
		writeErr(w, err)
		return
	}
	if body.IsAdmin && !body.IsVirtual && !s.confirmed(w, r, body.Password, "making someone an admin") {
		return
	}
	u, err := s.St.CreateUser(r.Context(), store.NewUser{Name: body.Name, Color: body.Color, IsVirtual: body.IsVirtual, IsAdmin: body.IsAdmin})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, u)
}

// decodePatch reads a partial user: which keys are present matters, and a
// null colour means "automatic". password is the caller's own, when sent.
func decodePatch(w http.ResponseWriter, r *http.Request) (p store.UserPatch, password *string, err error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBody)
	var raw map[string]json.RawMessage
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&raw); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return p, nil, err
		}
		return p, nil, store.Invalid("invalid JSON body: %v", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return p, nil, store.Invalid("invalid JSON body: unexpected data after the object")
	}
	if raw == nil {
		return p, nil, store.Invalid("invalid JSON body: expected an object")
	}
	for key, val := range raw {
		var err error
		switch key {
		case "name":
			err = json.Unmarshal(val, &p.Name)
			if err == nil && p.Name == nil {
				err = errors.New("null")
			}
		case "color":
			if string(val) == "null" {
				p.ClearColor = true
			} else {
				err = json.Unmarshal(val, &p.Color)
			}
		case "is_virtual":
			err = json.Unmarshal(val, &p.IsVirtual)
			if err == nil && p.IsVirtual == nil {
				err = errors.New("null")
			}
		case "password":
			err = json.Unmarshal(val, &password)
		case "is_admin":
			err = json.Unmarshal(val, &p.IsAdmin)
			if err == nil && p.IsAdmin == nil {
				err = errors.New("null")
			}
		default:
			return p, nil, store.Invalid("unknown field %q", key)
		}
		if err != nil {
			return p, nil, store.Invalid("%s has the wrong type", key)
		}
	}
	return p, password, nil
}

func (s *Server) patchUser(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	p, password, err := decodePatch(w, r)
	if err != nil {
		writeErr(w, err)
		return
	}
	me := currentUser(r)
	if !me.IsAdmin && (id != me.ID || p.IsVirtual != nil || p.IsAdmin != nil) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "only an admin can do this (your own name and colour are yours to change)"})
		return
	}
	if id == me.ID && p.IsVirtual != nil && *p.IsVirtual {
		writeErr(w, store.Conflict("you cannot make yourself virtual: you would be logged out for good"))
		return
	}
	if p.IsAdmin != nil && *p.IsAdmin {
		// Only when it changes something: ticking a box that is ticked asks nothing.
		cur, err := s.St.GetUser(r.Context(), id)
		if err != nil {
			writeErr(w, err)
			return
		}
		// (A virtual user cannot be made one at all: the store says so.)
		virtual := cur.IsVirtual
		if p.IsVirtual != nil {
			virtual = *p.IsVirtual
		}
		if !cur.IsAdmin && !virtual && !s.confirmed(w, r, password, "making someone an admin") {
			return
		}
	}
	u, err := s.St.UpdateUser(r.Context(), id, p)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	if id == currentUser(r).ID {
		writeErr(w, store.Conflict("you cannot delete yourself"))
		return
	}
	if err := s.St.DeleteUser(r.Context(), id); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) resetPassword(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	if id == currentUser(r).ID {
		writeErr(w, store.Conflict("change your own password under Account instead"))
		return
	}
	// The body is optional: only resetting an admin needs anything in it.
	var body struct {
		Password *string `json:"password"`
	}
	if r.ContentLength != 0 {
		if err := decode(w, r, &body); err != nil {
			writeErr(w, err)
			return
		}
	}
	cur, err := s.St.GetUser(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	// An admin without a password is an admin for whoever chooses it next.
	if cur.IsAdmin && !s.confirmed(w, r, body.Password, "resetting an admin's password") {
		return
	}
	u, err := s.St.ResetPassword(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, u)
}
