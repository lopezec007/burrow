package server

// Updates: the portal asks, the updater (a root unit of its own) does
// (package updates). A component is the portal itself ("burrow") or an app.
//
//	GET  /api/updates                 admin: [{name, title, running, installed, latest, update, ahead, state, message, checked_utc, updated_utc}]
//	POST /api/updates/check           admin: asks for a check of every component (202)
//	POST /api/updates/{name}/install  admin: {password}, the admin's own, checked again (202);
//	                                  409 when there is no newer release to install (update is "")
//	GET  /api/updates/{name}/log      admin: text/plain, the last run's output
//
// "running" is the version the component answers with now ("" when it is
// down), "installed" the tag its checkout was left at by the last install,
// "latest" the highest v* tag the last check found. "update" is what Install
// offers: latest, when it is newer than what runs (by version order, not as
// text) or nothing answers; else "". "ahead" says that what runs is newer
// than latest: the check is older than an install (by hand, say). "state"
// is idle, queued (asked for, not yet picked up by the updater), checking,
// installing or failed.

import (
	"context"
	"net/http"

	"github.com/lopezec007/burrow/internal/portal/registry"
	"github.com/lopezec007/burrow/internal/portal/store"
	"github.com/lopezec007/burrow/internal/portal/updates"
)

func init() {
	register(func(s *Server, mux *http.ServeMux) {
		mux.HandleFunc("GET /api/updates", s.admin(s.listUpdates))
		mux.HandleFunc("POST /api/updates/check", s.admin(s.checkUpdates))
		mux.HandleFunc("POST /api/updates/{name}/install", s.admin(s.installUpdate))
		mux.HandleFunc("GET /api/updates/{name}/log", s.admin(s.updateLog))
	})
}

// components are the portal and the registered apps, the portal first.
func (s *Server) components() []registry.App {
	return append([]registry.App{s.Reg.Self()}, s.Reg.Apps()...)
}

func (s *Server) component(name string) (registry.App, bool) {
	if name == "burrow" {
		return s.Reg.Self(), true
	}
	return s.Reg.App(name)
}

type updateRow struct {
	Name       string `json:"name"`
	Title      string `json:"title"`
	Running    string `json:"running"`
	Installed  string `json:"installed"`
	Latest     string `json:"latest"`
	Update     string `json:"update"`
	Ahead      bool   `json:"ahead"`
	State      string `json:"state"`
	Message    string `json:"message"`
	CheckedUTC string `json:"checked_utc"`
	UpdatedUTC string `json:"updated_utc"`
}

func (s *Server) updateRows(ctx context.Context) []updateRow {
	comps := s.components()
	healths := s.healthOf(ctx, comps[1:], true)
	rows := make([]updateRow, 0, len(comps))
	for i, c := range comps {
		st := s.Updates.Status(c.Name)
		row := updateRow{
			Name: c.Name, Title: c.Title, Installed: st.Installed, Latest: st.Latest,
			State: st.State, Message: st.Message, CheckedUTC: st.CheckedUTC, UpdatedUTC: st.UpdatedUTC,
		}
		switch {
		case i == 0:
			row.Running = "v" + s.Info.Version
		case healths[i-1].Up && healths[i-1].Version != "":
			row.Running = "v" + healths[i-1].Version
		}
		if row.Latest != "" {
			// A version that cannot be compared is as good as none:
			// installing the latest is how to get to a known one.
			switch c, ok := updates.Compare(row.Running, row.Latest); {
			case !ok || c < 0:
				row.Update = row.Latest
			case c > 0:
				row.Ahead = true
			}
		}
		rows = append(rows, row)
	}
	return rows
}

func (s *Server) listUpdates(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.updateRows(r.Context()))
}

func (s *Server) checkUpdates(w http.ResponseWriter, r *http.Request) {
	for _, c := range s.components() {
		if err := s.Updates.Request(updates.Check, c.Name); err != nil {
			writeErr(w, err)
			return
		}
	}
	writeJSON(w, http.StatusAccepted, s.updateRows(r.Context()))
}

func (s *Server) installUpdate(w http.ResponseWriter, r *http.Request) {
	c, ok := s.component(r.PathValue("name"))
	if !ok {
		writeErr(w, store.ErrNotFound)
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if err := decode(w, r, &body); err != nil {
		writeErr(w, err)
		return
	}
	// An install runs the repository's own install script as root: the
	// admin says who they are once more, so that a browser left logged in
	// is not enough.
	if !s.passwordOK(w, r, currentUser(r).ID, body.Password, http.StatusUnauthorized) {
		return
	}
	if st := s.Updates.Status(c.Name); st.State == updates.Checking || st.State == updates.Installing {
		writeErr(w, store.Conflict("%s is being updated already", c.Title))
		return
	}
	// Only what the page offers: the updater would install the newest tag,
	// which may well be what already runs (installed by hand since the last
	// check), and run the installer and restart for nothing.
	for _, row := range s.updateRows(r.Context()) {
		if row.Name != c.Name || row.Update != "" {
			continue
		}
		if row.Latest == "" {
			writeErr(w, store.Conflict("nothing is known yet about the releases of %s: check for updates first", c.Title))
		} else {
			writeErr(w, store.Conflict("%s runs %s and the latest release known is %s: there is nothing newer to install (check for updates to look again)", c.Title, row.Running, row.Latest))
		}
		return
	}
	if err := s.Updates.Request(updates.Install, c.Name); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, s.updateRows(r.Context()))
}

func (s *Server) updateLog(w http.ResponseWriter, r *http.Request) {
	c, ok := s.component(r.PathValue("name"))
	if !ok {
		writeErr(w, store.ErrNotFound)
		return
	}
	text, err := s.Updates.Log(c.Name)
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write([]byte(text))
}
