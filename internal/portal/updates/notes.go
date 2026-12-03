package updates

// Release notes: what an update brings, said briefly, for the Updates page.
//
// After its fetch the updater leaves, per component, notes/<name>.txt: the
// material for the releases up to the latest one, read from git objects
// (never the working tree) as the checkout's owner, cut short and cleaned of
// control characters. After an install (its own or one by hand) it leaves
// notes/<name>.last.txt the same way, for the releases that install brought.
// One record per line, each saying what it is:
//
//	to v0.5.0                        the release the notes go up to
//	from v0.4.1                      the one before (the tag installed then; may be empty)
//	r v0.5.0 0.5.0: a; b; c          a release tag and its commit's subject line
//	c ## 0.5.0 (2026-12-02)          a line of the CHANGELOG.md of tag "to"
//
// Anything else is ignored. The text is untrusted (whoever can push to the
// repository wrote it): it is parsed here, cut to the limits below, cleaned
// of control and bidirectional-override characters, and sent to the page as
// JSON strings, which the page shows as text.
//
// The CHANGELOG.md contract (docs/design.md, "Release notes"): newest release
// first; a release starts at a line "## X.Y.Z", X.Y.Z its tag without the v
// (a v is allowed), optionally followed by a date or anything else in
// brackets; under it "### Title" sections of "- " (or "* ") bullets, a
// bullet's indented lines continuing it. Bullets before any section belong
// to an untitled one. Any other "## " line ends the release; everything else
// is ignored. A release with no bullets there is told by its tag's commit
// subject instead ("0.5.0: a; b; c" gives the bullets a, b and c).

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// What is shown of one summary at most; the rest is counted ("and 3 more").
const (
	MaxReleases = 5   // releases
	MaxItems    = 6   // bullets of one release, its sections together
	MaxLine     = 160 // characters of a bullet
	maxTitle    = 40  // characters of a section title or a date
	maxNotes    = 512 << 10
)

// Summary is what an update from From to To brings, newest release first.
type Summary struct {
	From     string    `json:"from"`
	To       string    `json:"to"`
	Releases []Release `json:"releases"`
	More     int       `json:"more"` // releases in the range that are not shown
}

// Release is one release's notes. Source is "changelog" or, when its
// CHANGELOG.md entry is missing or empty, "commit" (the tag's commit subject).
type Release struct {
	Version  string    `json:"version"`
	Date     string    `json:"date"`
	Source   string    `json:"source"`
	Sections []Section `json:"sections"`
	More     int       `json:"more"` // bullets that are not shown
}

// Section is a "### Title" of a release and its bullets (Title "" for bullets before any).
type Section struct {
	Title string   `json:"title"`
	Items []string `json:"items"`
}

// notes is what the updater left in one notes file.
type notes struct {
	from, to  string
	subjects  map[string]string // tag -> its commit's subject
	changelog []string
}

var (
	tagRE     = regexp.MustCompile(`^v[0-9]+(\.[0-9]+){0,3}$`)
	releaseRE = regexp.MustCompile(`^##\s+v?([0-9]+(?:\.[0-9]+){0,3})(?:\s+\((.*)\))?\s*$`)
	sectionRE = regexp.MustCompile(`^###\s+(.*\S)\s*$`)
	bulletRE  = regexp.MustCompile(`^[-*]\s+(.*\S)\s*$`)
	// "0.5.0: ", "v0.5.0 - ": the version a release commit's subject starts with.
	subjectRE = regexp.MustCompile(`^v?[0-9]+(?:\.[0-9]+){0,3}\s*(?::|\s-)\s*`)
)

// clean makes untrusted text one line of plain characters: valid UTF-8, no
// control or bidirectional-override characters, white space collapsed, and
// at most max characters (cut with an ellipsis).
func clean(s string, max int) string {
	s = strings.ToValidUTF8(s, "")
	var b strings.Builder
	space := false
	for _, r := range s {
		switch {
		case unicode.IsSpace(r):
			space = true
			continue
		case unicode.IsControl(r), r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069, r == 0x200e, r == 0x200f, r == 0xfeff:
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	out := b.String()
	if utf8.RuneCountInString(out) > max {
		out = string([]rune(out)[:max-1]) + "…"
	}
	return out
}

// entry is one release of a CHANGELOG.md, all of it.
type entry struct {
	version, date string
	sections      []Section
}

func (e entry) items() int {
	n := 0
	for _, s := range e.sections {
		n += len(s.Items)
	}
	return n
}

// parseChangelog reads a CHANGELOG.md (see the top of this file).
func parseChangelog(lines []string) []entry {
	var out []entry
	var cur *entry
	inBullet := false
	for _, raw := range lines {
		line := strings.TrimRight(raw, " \t\r")
		if m := releaseRE.FindStringSubmatch(line); m != nil {
			out = append(out, entry{version: m[1], date: clean(m[2], maxTitle)})
			cur, inBullet = &out[len(out)-1], false
			continue
		}
		if strings.HasPrefix(line, "## ") || line == "##" || strings.HasPrefix(line, "# ") {
			cur, inBullet = nil, false // another heading: not a release
			continue
		}
		if cur == nil {
			continue
		}
		if m := sectionRE.FindStringSubmatch(line); m != nil {
			cur.sections = append(cur.sections, Section{Title: clean(m[1], maxTitle)})
			inBullet = false
			continue
		}
		if m := bulletRE.FindStringSubmatch(line); m != nil {
			if len(cur.sections) == 0 {
				cur.sections = append(cur.sections, Section{})
			}
			s := &cur.sections[len(cur.sections)-1]
			s.Items = append(s.Items, m[1])
			inBullet = true
			continue
		}
		if inBullet && line != "" && (line[0] == ' ' || line[0] == '\t') {
			s := &cur.sections[len(cur.sections)-1]
			s.Items[len(s.Items)-1] += " " + strings.TrimSpace(line)
			continue
		}
		inBullet = false
	}
	return out
}

// subjectItems makes a release commit's subject into bullets: "0.5.0: a; b"
// gives a and b. A subject that is the version alone says nothing.
func subjectItems(subject string) []string {
	s := subjectRE.ReplaceAllString(strings.TrimSpace(subject), "")
	if _, ok := parseVersion(s); ok || s == "" {
		return nil
	}
	var items []string
	for _, part := range strings.Split(s, "; ") {
		if part = strings.TrimSpace(part); part != "" {
			items = append(items, part)
		}
	}
	return items
}

// summarize is what an update from `from` to n.to brings. Without a version
// to start from (none known, or not one that compares), only n.to itself.
func (n notes) summarize(from string) *Summary {
	if !tagRE.MatchString(n.to) {
		return nil
	}
	_, fromOK := parseVersion(from)
	inRange := func(v string) bool {
		c, ok := Compare(v, n.to)
		if !ok || c > 0 {
			return false
		}
		if !fromOK {
			return c == 0
		}
		c, ok = Compare(v, from)
		return ok && c > 0
	}
	entries := parseChangelog(n.changelog)
	// Every release in the range, from the tags and from the changelog, once each.
	var versions []string
	seen := func(v string) bool {
		for _, w := range versions {
			if c, _ := Compare(v, w); c == 0 {
				return true
			}
		}
		return false
	}
	for tag := range n.subjects {
		if inRange(tag) && !seen(tag) {
			versions = append(versions, tag)
		}
	}
	for _, e := range entries {
		if inRange(e.version) && !seen(e.version) {
			versions = append(versions, e.version)
		}
	}
	sort.Slice(versions, func(i, j int) bool { c, _ := Compare(versions[i], versions[j]); return c > 0 })

	sum := &Summary{From: from, To: n.to}
	for _, v := range versions {
		rel := Release{Version: strings.TrimPrefix(v, "v"), Source: "changelog"}
		var e *entry
		for i := range entries {
			if c, _ := Compare(entries[i].version, v); c == 0 {
				e = &entries[i]
				break
			}
		}
		var sections []Section
		if e != nil && e.items() > 0 {
			rel.Date, sections = e.date, e.sections
		} else {
			subject := ""
			for tag, s := range n.subjects {
				if c, _ := Compare(tag, v); c == 0 {
					subject = s
				}
			}
			items := subjectItems(subject)
			if len(items) == 0 {
				continue // neither says anything: nothing rather than noise
			}
			rel.Source, sections = "commit", []Section{{Items: items}}
		}
		if len(sum.Releases) == MaxReleases {
			sum.More++
			continue
		}
		left := MaxItems
		for _, s := range sections {
			if len(s.Items) == 0 {
				continue
			}
			if left == 0 {
				rel.More += len(s.Items)
				continue
			}
			kept := Section{Title: s.Title}
			for _, it := range s.Items {
				if left == 0 {
					rel.More++
					continue
				}
				if it = clean(it, MaxLine); it != "" {
					kept.Items = append(kept.Items, it)
					left--
				}
			}
			if len(kept.Items) > 0 {
				rel.Sections = append(rel.Sections, kept)
			}
		}
		if len(rel.Sections) > 0 {
			sum.Releases = append(sum.Releases, rel)
		}
	}
	if len(sum.Releases) == 0 {
		return nil
	}
	return sum
}

// parseNotes reads a notes file's records (see the top of this file).
func parseNotes(data []byte) notes {
	n := notes{subjects: map[string]string{}}
	for _, line := range strings.Split(string(data), "\n") {
		kind, rest, _ := strings.Cut(line, " ")
		switch kind {
		case "to":
			n.to = strings.TrimSpace(rest)
		case "from":
			if f := strings.TrimSpace(rest); tagRE.MatchString(f) {
				n.from = f
			}
		case "r":
			tag, subject, _ := strings.Cut(rest, " ")
			if tagRE.MatchString(tag) && len(n.subjects) < 200 {
				n.subjects[tag] = subject
			}
		case "c":
			n.changelog = append(n.changelog, rest)
		}
	}
	return n
}

// The notes files are read on every look at the Updates page: each is
// parsed again only when it has changed.
var notesCache struct {
	sync.Mutex
	m map[string]cachedNotes
}

type cachedNotes struct {
	mod  time.Time
	size int64
	n    notes
}

// readNotes reads a notes file: a regular file of at most maxNotes bytes.
func (d Dir) readNotes(file string) (notes, bool) {
	path := filepath.Join(string(d), "notes", file)
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxNotes {
		return notes{}, false
	}
	notesCache.Lock()
	defer notesCache.Unlock()
	if c, ok := notesCache.m[path]; ok && c.mod.Equal(fi.ModTime()) && c.size == fi.Size() {
		return c.n, true
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) > maxNotes {
		return notes{}, false
	}
	n := parseNotes(data)
	if notesCache.m == nil {
		notesCache.m = map[string]cachedNotes{}
	}
	notesCache.m[path] = cachedNotes{mod: fi.ModTime(), size: fi.Size(), n: n}
	return n, true
}

// PendingNotes is what installing `to` over `from` (what runs, or what was
// installed last) brings, from what the last check left; nil when there is
// nothing to say, or the notes are for another release than `to`.
func (d Dir) PendingNotes(name, from, to string) *Summary {
	if !nameRE.MatchString(name) {
		return nil
	}
	n, ok := d.readNotes(name + ".txt")
	if !ok || n.to != to {
		return nil
	}
	return n.summarize(from)
}

// LastNotes is what the last install of the component brought (by the
// updater or by hand); nil when there is nothing to say.
func (d Dir) LastNotes(name string) *Summary {
	if !nameRE.MatchString(name) {
		return nil
	}
	n, ok := d.readNotes(name + ".last.txt")
	if !ok {
		return nil
	}
	return n.summarize(n.from)
}
