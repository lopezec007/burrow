package server

// Updates: the portal asks, the updater (a root unit of its own) does
// (package updates). A component is the portal itself ("burrow") or an app.
//
//	GET  /api/updates                 admin: [{name, title, running, installed, latest, update, ahead, notes,
//	                                  last_from, last_to, state, message, checked_utc, updated_utc}]
//	POST /api/updates/check           admin: asks for a check of every component (202)
//	POST /api/updates/{name}/install  admin: {password}, the admin's own, checked again (202);
//	                                  409 when there is no newer release to install (update is "")
//	POST /api/updates/install-all     admin: {password, names?}: Update all, an install of each
//	                                  component named (what the page listed and the admin
//	                                  confirmed), or without names of each with a newer release
//	                                  (202); 409 when one named has none, or without names when
//	                                  none has
//	GET  /api/updates/{name}/log      admin: text/plain, the last run's output
//	GET  /api/updates/{name}/notes    admin: {pending, last}: release notes (updates.Summary, or null)
//
// "running" is the version the component answers with now ("" when it is
// down), "installed" the tag its checkout was left at by the last install,
// "latest" the highest v* tag the last check found. "update" is what Install
// offers: latest, when it is newer than what runs (by version order, not as
// text) or nothing answers; else "". "ahead" says that what runs is newer
// than latest: the check is older than an install (by hand, say). "state"
// is idle, queued (asked for, not yet picked up by the updater), checking,
// installing or failed. "notes" says that there are release notes for the
// update (what installing it brings, from what runs to latest); "last_from"
// and "last_to" that there are for the last install ("" when there are none).
//
// Update all leaves one install request per component, the portal's first.
// The updater installs one component per run, the portal first, and puts
// the rest back as requests (queued) for its next run, which the portal's
// restart does not interrupt; one that fails does not stop the others, and
// each component's status says how its own install went.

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
		mux.HandleFunc("POST /api/updates/install-all", s.admin(s.installAll))
		mux.HandleFunc("GET /api/updates/{name}/log", s.admin(s.updateLog))
		mux.HandleFunc("GET /api/updates/{name}/notes", s.admin(s.updateNotes))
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
	Notes      bool   `json:"notes"`
	LastFrom   string `json:"last_from"`
	LastTo     string `json:"last_to"`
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
		row.Notes = s.pendingNotes(row) != nil
		if last := s.Updates.LastNotes(c.Name); last != nil {
			row.LastFrom, row.LastTo = last.From, last.To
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
	for _, row := range s.updateRows(r.Context()) {
		if row.Name != c.Name {
			continue
		}
		if err := notInstallable(row); err != nil {
			writeErr(w, err)
			return
		}
	}
	if err := s.Updates.Request(updates.Install, c.Name); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, s.updateRows(r.Context()))
}

// notInstallable says why a row's Install is not offered, or nil when it is.
// Only what the page offers: the updater would install the newest tag, which
// may well be what already runs (installed by hand since the last check),
// and run the installer and restart for nothing.
func notInstallable(row updateRow) error {
	switch {
	case row.State == updates.Checking || row.State == updates.Installing:
		return store.Conflict("%s is being updated already", row.Title)
	case row.Update != "":
		return nil
	case row.Latest == "":
		return store.Conflict("nothing is known yet about the releases of %s: check for updates first", row.Title)
	default:
		return store.Conflict("%s runs %s and the latest release known is %s: there is nothing newer to install (check for updates to look again)", row.Title, row.Running, row.Latest)
	}
}

// installAll is Update all: an install of each component the admin named,
// each of which must be installable as its own Install button is; without
// names, of every component that is. The requests are left in the
// components' order, the portal first, so that an updater started by the
// first of them takes the portal first even if it sees no other yet.
func (s *Server) installAll(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string   `json:"password"`
		Names    []string `json:"names"`
	}
	if err := decode(w, r, &body); err != nil {
		writeErr(w, err)
		return
	}
	if !s.passwordOK(w, r, currentUser(r).ID, body.Password, http.StatusUnauthorized) {
		return
	}
	if body.Names != nil && len(body.Names) == 0 {
		writeErr(w, store.Invalid("names: at least one component, or leave it out for all that have a newer release"))
		return
	}
	named := map[string]bool{}
	for _, name := range body.Names {
		if _, ok := s.component(name); !ok {
			writeErr(w, store.ErrNotFound)
			return
		}
		named[name] = true
	}
	var todo []string
	for _, row := range s.updateRows(r.Context()) {
		err := notInstallable(row)
		switch {
		case body.Names == nil && err == nil:
			todo = append(todo, row.Name)
		case named[row.Name] && err != nil:
			writeErr(w, err)
			return
		case named[row.Name]:
			todo = append(todo, row.Name)
		}
	}
	if len(todo) == 0 {
		writeErr(w, store.Conflict("there is nothing to install: no component has a newer release known than what it runs (check for updates to look again)"))
		return
	}
	for _, name := range todo {
		if err := s.Updates.Request(updates.Install, name); err != nil {
			writeErr(w, err)
			return
		}
	}
	writeJSON(w, http.StatusAccepted, s.updateRows(r.Context()))
}

// pendingNotes is what installing the row's update brings: the releases
// after what runs (or, when that does not compare, what was installed last)
// up to latest; nil when there is no update or nothing to say about it.
func (s *Server) pendingNotes(row updateRow) *updates.Summary {
	if row.Update == "" {
		return nil
	}
	from := row.Running
	if _, ok := updates.Compare(from, from); !ok {
		from = row.Installed
	}
	return s.Updates.PendingNotes(row.Name, from, row.Latest)
}

func (s *Server) updateNotes(w http.ResponseWriter, r *http.Request) {
	c, ok := s.component(r.PathValue("name"))
	if !ok {
		writeErr(w, store.ErrNotFound)
		return
	}
	var body struct {
		Pending *updates.Summary `json:"pending"`
		Last    *updates.Summary `json:"last"`
	}
	for _, row := range s.updateRows(r.Context()) {
		if row.Name == c.Name {
			body.Pending = s.pendingNotes(row)
		}
	}
	body.Last = s.Updates.LastNotes(c.Name)
	writeJSON(w, http.StatusOK, body)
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
