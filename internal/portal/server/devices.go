package server

// Phones (store/devices.go): the Burrow app signs a user in on a phone and
// lets the suite's other apps on it in as that user.
//
// Signing in, with the password and no cookie:
//
//	POST   /api/auth/device           {"user_id", "password", "name"} -> 201 {"token", "device", "user"}
//
// As the device ("Authorization: Bearer bd_..."), and on these routes only:
//
//	GET    /api/device                {"device", "user", "apps": [...], "burrow": {version, date, build}}
//	POST   /api/device/tokens         {"app"} -> {"app", "token"}: this device's token for the app, replacing any before
//	DELETE /api/device/tokens/{app}   the app's token is taken away (204, also when there was none)
//	DELETE /api/device                signs the phone out (204): the device and its app tokens are gone
//
// As a logged-in browser, for the Account page:
//
//	GET    /api/devices               your own phones [{id, name, created_utc, last_seen_utc, apps: [name, ...]}]
//	DELETE /api/devices/{id}          signs one of them out (204; 404 when it is not yours)
//
// A device's token opens nothing else: not the rest of this API (which
// goes by the session cookie alone) and no app (the proxy takes the app
// tokens it mints, see proxy.go). The device routes in turn go by the
// bearer alone and never by the cookie, which is why the cross-site check
// passes them by: a page of another site has no token to send.

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/lopezec007/burrow/internal/portal/store"
)

func init() {
	register(func(s *Server, mux *http.ServeMux) {
		mux.HandleFunc("POST /api/auth/device", s.deviceLogin)
		mux.HandleFunc("GET /api/device", s.device(s.getDevice))
		mux.HandleFunc("DELETE /api/device", s.device(s.signOutDevice))
		mux.HandleFunc("POST /api/device/tokens", s.device(s.mintAppToken))
		mux.HandleFunc("DELETE /api/device/tokens/{app}", s.device(s.deleteAppToken))
		mux.HandleFunc("GET /api/devices", s.user(s.listDevices))
		mux.HandleFunc("DELETE /api/devices/{id}", s.user(s.deleteDevice))
	})
}

// devicePath reports whether a path of the API is one of the routes a
// device's token is for.
func devicePath(p string) bool {
	return p == "/api/device" || strings.HasPrefix(p, "/api/device/")
}

// signedIn is the device a request was made by, and whose it is.
type signedIn struct {
	device store.Device
	user   store.SessionUser
}

func currentDevice(r *http.Request) signedIn {
	d, _ := r.Context().Value(ctxDevice).(signedIn)
	return d
}

func notSignedIn(w http.ResponseWriter) { unauthorizedToken(w, "not signed in") }

// device wraps a handler that needs a signed-in phone: the request carries
// a device's token, and nothing else will do (a session cookie is not
// looked at here).
func (s *Server) device(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok, ok := bearer(r)
		if !ok {
			notSignedIn(w)
			return
		}
		d, u, err := s.St.DeviceByToken(r.Context(), tok)
		if errors.Is(err, store.ErrNotFound) {
			notSignedIn(w)
			return
		}
		if err != nil {
			writeErr(w, err)
			return
		}
		h(w, r.WithContext(context.WithValue(r.Context(), ctxDevice, signedIn{device: d, user: u})))
	}
}

// deviceLogin signs a phone in: the password is checked as a login's is
// (through the same limiter), and the answer carries the device's token
// instead of setting a cookie.
func (s *Server) deviceLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		UserID   int64  `json:"user_id"`
		Password string `json:"password"`
		Name     string `json:"name"`
	}
	if err := decode(w, r, &body); err != nil {
		writeErr(w, err)
		return
	}
	// What is wrong with the name is said before the password is looked at:
	// it is not a guess at one.
	if _, err := store.CheckDeviceName(body.Name); err != nil {
		writeErr(w, err)
		return
	}
	if !s.passwordOK(w, r, body.UserID, body.Password, http.StatusUnauthorized) {
		return
	}
	d, token, err := s.St.NewDevice(r.Context(), body.UserID, body.Name)
	if err != nil {
		writeErr(w, err)
		return
	}
	_, u, err := s.St.DeviceByToken(r.Context(), token)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": token, "device": d, "user": u})
}

func (s *Server) getDevice(w http.ResponseWriter, r *http.Request) {
	in := currentDevice(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"device": in.device, "user": in.user, "apps": s.appList(r.Context()), "burrow": s.Info,
	})
}

func (s *Server) signOutDevice(w http.ResponseWriter, r *http.Request) {
	in := currentDevice(r)
	if err := s.St.DeleteDevice(r.Context(), in.user.ID, in.device.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) mintAppToken(w http.ResponseWriter, r *http.Request) {
	var body struct {
		App string `json:"app"`
	}
	if err := decode(w, r, &body); err != nil {
		writeErr(w, err)
		return
	}
	app, ok := s.Reg.App(body.App)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such app"})
		return
	}
	token, err := s.St.MintAppToken(r.Context(), currentDevice(r).device.ID, app.Name)
	if errors.Is(err, store.ErrNotFound) { // signed out between the check and now
		notSignedIn(w)
		return
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"app": app.Name, "token": token})
}

func (s *Server) deleteAppToken(w http.ResponseWriter, r *http.Request) {
	if err := s.St.DeleteAppToken(r.Context(), currentDevice(r).device.ID, r.PathValue("app")); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listDevices(w http.ResponseWriter, r *http.Request) {
	devices, err := s.St.ListDevices(r.Context(), currentUser(r).ID)
	if err != nil {
		writeErr(w, err)
		return
	}
	if devices == nil {
		devices = []store.Device{}
	}
	writeJSON(w, http.StatusOK, devices)
}

func (s *Server) deleteDevice(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := s.St.DeleteDevice(r.Context(), currentUser(r).ID, id); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
