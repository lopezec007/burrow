package web

import (
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
	"time"
)

// Mount returns base with further file systems appearing as directories of
// it: Mount(static, map[string]fs.FS{"_ui": ui.FS}) is an app's own files
// with the shared front end under _ui/. Given to Static, the mounted files
// are hashed, cached and written into the pages' import maps like the app's
// own, so a page links to _ui/css/base.css and a script imports
// '../_ui/js/util.js' as if the files were its neighbours.
//
// A mount point is a slash-separated path without a leading or trailing
// slash ("_ui", "vendor/burrow"); one that is not, or is the root, panics.
// A mount hides whatever base has at the same place.
func Mount(base fs.FS, mounts map[string]fs.FS) fs.FS {
	m := &mounted{base: base, mounts: mounts}
	for point := range mounts {
		if point == "." || !fs.ValidPath(point) {
			panic("web.Mount: invalid mount point " + point)
		}
		m.points = append(m.points, point)
	}
	// Longest first, so that a mount within a mount is found before the outer one.
	sort.Slice(m.points, func(i, j int) bool {
		if len(m.points[i]) != len(m.points[j]) {
			return len(m.points[i]) > len(m.points[j])
		}
		return m.points[i] < m.points[j]
	})
	return m
}

type mounted struct {
	base   fs.FS
	mounts map[string]fs.FS
	points []string
}

// within finds the mount a name is in: the mounted file system and the name
// within it ("." for the mount point itself).
func (m *mounted) within(name string) (fs.FS, string, bool) {
	for _, point := range m.points {
		if name == point {
			return m.mounts[point], ".", true
		}
		if strings.HasPrefix(name, point+"/") {
			return m.mounts[point], name[len(point)+1:], true
		}
	}
	return nil, "", false
}

// above lists the names directly inside the directory name that lead to a
// mount: the mount points there, and the directories on the way to deeper ones.
func (m *mounted) above(name string) []string {
	seen := map[string]bool{}
	var out []string
	for _, point := range m.points {
		rest := point
		if name != "." {
			if !strings.HasPrefix(point, name+"/") {
				continue
			}
			rest = point[len(name)+1:]
		}
		child, _, _ := strings.Cut(rest, "/")
		if !seen[child] {
			seen[child] = true
			out = append(out, child)
		}
	}
	return out
}

func (m *mounted) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	if fsys, sub, ok := m.within(name); ok {
		if sub == "." {
			// The mount point itself: the mounted root, under the name it has here.
			entries, err := fs.ReadDir(fsys, ".")
			if err != nil {
				return nil, &fs.PathError{Op: "open", Path: name, Err: unwrapPath(err)}
			}
			return &mountDir{name: path.Base(name), entries: entries}, nil
		}
		f, err := fsys.Open(sub)
		if err != nil {
			return nil, &fs.PathError{Op: "open", Path: name, Err: unwrapPath(err)}
		}
		return f, nil
	}
	// A directory that holds a mount is listed by us, not by base, which
	// does not know of it and may not have the directory at all.
	if name == "." || len(m.above(name)) > 0 {
		entries, err := m.ReadDir(name)
		if err != nil {
			return nil, err
		}
		return &mountDir{name: path.Base(name), entries: entries}, nil
	}
	return m.base.Open(name)
}

// ReadDir lists a directory: base's entries, with the mounts in it.
func (m *mounted) ReadDir(name string) ([]fs.DirEntry, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrInvalid}
	}
	if fsys, sub, ok := m.within(name); ok {
		return fs.ReadDir(fsys, sub)
	}
	added := m.above(name)
	entries, err := fs.ReadDir(m.base, name)
	if err != nil && len(added) == 0 {
		return nil, err
	}
	hidden := map[string]bool{}
	for _, child := range added {
		hidden[child] = true
	}
	out := make([]fs.DirEntry, 0, len(entries)+len(added))
	for _, e := range entries {
		if !hidden[e.Name()] {
			out = append(out, e)
		}
	}
	for _, child := range added {
		out = append(out, fs.FileInfoToDirEntry(dirInfo(child)))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out, nil
}

func unwrapPath(err error) error {
	if pe, ok := err.(*fs.PathError); ok {
		return pe.Err
	}
	return err
}

// dirInfo describes a directory that exists only because something is
// mounted in or at it.
type dirInfo string

func (d dirInfo) Name() string       { return string(d) }
func (d dirInfo) Size() int64        { return 0 }
func (d dirInfo) Mode() fs.FileMode  { return fs.ModeDir | 0o555 }
func (d dirInfo) ModTime() time.Time { return time.Time{} }
func (d dirInfo) IsDir() bool        { return true }
func (d dirInfo) Sys() any           { return nil }

// mountDir is such a directory, opened.
type mountDir struct {
	name    string
	entries []fs.DirEntry
	off     int
}

func (d *mountDir) Stat() (fs.FileInfo, error) { return dirInfo(d.name), nil }
func (d *mountDir) Close() error               { return nil }
func (d *mountDir) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: d.name, Err: fs.ErrInvalid}
}

func (d *mountDir) ReadDir(n int) ([]fs.DirEntry, error) {
	rest := d.entries[d.off:]
	if n <= 0 {
		d.off = len(d.entries)
		return rest, nil
	}
	if len(rest) == 0 {
		return nil, io.EOF
	}
	if n > len(rest) {
		n = len(rest)
	}
	d.off += n
	return rest[:n], nil
}
