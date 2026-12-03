// Package updates is the portal's side of updating: asking for a check or
// an install, and reading back what came of it.
//
// The portal runs nothing privileged. To ask, it creates an empty file
// requests/<action>-<name> in the update directory (/var/lib/burrow/update),
// <action> being "check" or "install" and <name> "burrow" or an app's name.
// (The installers leave a third kind, installed-<name>, when they are run by
// hand: see deploy/install-lib.sh.) A systemd path unit sees the file and
// starts the updater (root,
// deploy/update.sh), which reads nothing but the file's name, does the work
// and writes status/<name>.json and log/<name>.log, which this package
// reads. The updater is a separate unit so that it survives the portal
// being restarted by its own update.
package updates

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// The actions that can be asked for. Installed is the installers' own
// (deploy/install-lib.sh): a component was just installed by hand, and the
// updater is to record what and check again; the portal does not ask for it.
const (
	Check     = "check"
	Install   = "install"
	Installed = "installed"
)

// States a component's status can be in. Queued is the portal's own: a
// request file is waiting and the updater has not picked it up (yet).
const (
	Idle       = "idle"
	Queued     = "queued"
	Checking   = "checking"
	Installing = "installing"
	Failed     = "failed"
)

// Status is what the updater last wrote about one component (JSON as it
// writes it), with State adjusted for a request still waiting.
type Status struct {
	Name       string `json:"name"`
	State      string `json:"state"`
	Installed  string `json:"installed"` // the tag the checkout was at after the last install
	Latest     string `json:"latest"`    // the highest v* tag found by the last check
	CheckedUTC string `json:"checked_utc"`
	UpdatedUTC string `json:"updated_utc"`
	Message    string `json:"message"`
}

// Busy reports whether work is waiting or in progress.
func (s Status) Busy() bool {
	return s.State == Queued || s.State == Checking || s.State == Installing
}

// Dir is the update directory, with requests/, status/ and log/ in it.
type Dir string

var nameRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)

// Request asks the updater to check or install a component. Asking again
// while the request is still waiting is not an error, whoever left it (the
// updater puts back, as its own, what it leaves for its next run).
func (d Dir) Request(action, name string) error {
	if action != Check && action != Install {
		return fmt.Errorf("unknown update action %q", action)
	}
	if !nameRE.MatchString(name) {
		return fmt.Errorf("invalid component name %q", name)
	}
	f, err := os.OpenFile(filepath.Join(string(d), "requests", action+"-"+name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return f.Close()
}

// pending is the action of a request for name that is still waiting ("" for
// none); an install outranks the others.
func (d Dir) pending(name string) string {
	for _, action := range []string{Install, Installed, Check} {
		if _, err := os.Lstat(filepath.Join(string(d), "requests", action+"-"+name)); err == nil {
			return action
		}
	}
	return ""
}

// Status reads a component's status. A missing file is a component nothing
// is known about yet (idle); a file that cannot be read or parsed (the
// updater replaces it atomically, but it may be someone's half-written
// copy) is the same with the reason as its message.
func (d Dir) Status(name string) Status {
	s := Status{Name: name, State: Idle}
	if !nameRE.MatchString(name) {
		return s
	}
	data, err := os.ReadFile(filepath.Join(string(d), "status", name+".json"))
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		s.Message = "the update status could not be read: " + err.Error()
	default:
		var got Status
		if err := json.Unmarshal(data, &got); err != nil {
			s.Message = "the update status could not be read: it is not valid JSON"
		} else {
			got.Name = name
			s = got
		}
	}
	switch s.State {
	case Idle, Checking, Installing, Failed:
	default:
		s.State = Idle
	}
	if !s.Busy() && d.pending(name) != "" {
		s.State = Queued
	}
	return s
}

// maxLog is how much of a log is returned: its end, where a failure is.
const maxLog = 256 << 10

// Log returns the output of the component's last run ("" when there has
// been none), cut to its last maxLog bytes.
func (d Dir) Log(name string) (string, error) {
	if !nameRE.MatchString(name) {
		return "", os.ErrNotExist
	}
	f, err := os.Open(filepath.Join(string(d), "log", name+".log"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	cut := false
	if fi, err := f.Stat(); err == nil && fi.Size() > maxLog {
		if _, err := f.Seek(-maxLog, io.SeekEnd); err != nil {
			return "", err
		}
		cut = true
	}
	data, err := io.ReadAll(io.LimitReader(f, maxLog))
	if err != nil {
		return "", err
	}
	if cut {
		return "[...]\n" + string(data), nil
	}
	return string(data), nil
}

// Compare orders two versions, a release tag ("v1.2.3") or what a component
// says it runs ("1.2.3"): one to four numbers, a missing one being 0, so
// v1.2 is v1.2.0. It returns -1, 0 or 1 as a is older than, the same as or
// newer than b, and false when either is not of that form.
func Compare(a, b string) (int, bool) {
	x, ok := parseVersion(a)
	if !ok {
		return 0, false
	}
	y, ok := parseVersion(b)
	if !ok {
		return 0, false
	}
	for i := range x {
		switch {
		case x[i] < y[i]:
			return -1, true
		case x[i] > y[i]:
			return 1, true
		}
	}
	return 0, true
}

func parseVersion(v string) ([4]uint64, bool) {
	var out [4]uint64
	parts := strings.Split(strings.TrimPrefix(v, "v"), ".")
	if len(parts) > len(out) {
		return out, false
	}
	for i, p := range parts {
		// Digits only: ParseUint alone would take "+1".
		if p == "" || strings.Trim(p, "0123456789") != "" {
			return out, false
		}
		n, err := strconv.ParseUint(p, 10, 64)
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
