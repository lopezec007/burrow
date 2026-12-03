package updates

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// notesFile builds a notes file as the updater writes it.
func notesFile(from, to string, tags [][2]string, changelog string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "to %s\nfrom %s\n", to, from)
	for _, t := range tags {
		fmt.Fprintf(&b, "r %s %s\n", t[0], t[1])
	}
	if changelog != "" {
		for _, line := range strings.Split(strings.TrimSuffix(changelog, "\n"), "\n") {
			b.WriteString("c " + line + "\n")
		}
	}
	return b.String()
}

func writeNotes(t *testing.T, d Dir, file, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(string(d), "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(string(d), "notes", file), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// brief is a summary as one comparable string: "0.5.0[changelog 2026-12-02]{Changed: a | b}{Fixed: c}+1 ..."
func brief(s *Summary) string {
	if s == nil {
		return "nil"
	}
	var parts []string
	for _, r := range s.Releases {
		p := fmt.Sprintf("%s[%s %s]", r.Version, r.Source, r.Date)
		for _, sec := range r.Sections {
			p += fmt.Sprintf("{%s: %s}", sec.Title, strings.Join(sec.Items, " | "))
		}
		if r.More > 0 {
			p += fmt.Sprintf("+%d", r.More)
		}
		parts = append(parts, p)
	}
	out := strings.Join(parts, " ")
	if s.More > 0 {
		out += fmt.Sprintf(" (+%d releases)", s.More)
	}
	return out
}

const changelog = `# Changelog

Some words about this file, which are ignored.

## Unreleased

### Changed
- Not released yet: never shown.

## 0.5.0 (2026-12-02)

### Changed
- A layout that fills the width.
- Compartments are places: things can be put
  in a pocket of a bag.

### Fixed
* The total no longer counts retired items.

## v0.4.1

## 0.4.0 (December 2026)
- Bullets before any section.

### Fixed
- One fix.

## 0.3.0 (2026-11-01)

### Changed
- Old news.
`

func TestSummary(t *testing.T) {
	tags := [][2]string{
		{"v0.5.0", "0.5.0: a layout that fills the width; compartments as places"},
		{"v0.4.1", "0.4.1: checkboxes show focus; radio buttons too"},
		{"v0.4.0", "0.4.0: should not be used, the changelog has it"},
		{"v0.3.0", "0.3.0: old news"},
		{"v0.2.0", "v0.2.0"},
	}
	n := parseNotes([]byte(notesFile("v0.3.0", "v0.5.0", tags, changelog)))
	got := brief(n.summarize("v0.3.0"))
	want := "0.5.0[changelog 2026-12-02]{Changed: A layout that fills the width. | Compartments are places: things can be put in a pocket of a bag.}{Fixed: The total no longer counts retired items.}" +
		" 0.4.1[commit ]{: checkboxes show focus | radio buttons too}" +
		" 0.4.0[changelog December 2026]{: Bullets before any section.}{Fixed: One fix.}"
	if got != want {
		t.Fatalf("summary:\n got %s\nwant %s", got, want)
	}

	// Without a version to start from: the release itself only.
	if got := brief(n.summarize("")); got != "0.5.0[changelog 2026-12-02]{Changed: A layout that fills the width. | Compartments are places: things can be put in a pocket of a bag.}{Fixed: The total no longer counts retired items.}" {
		t.Fatalf("from nothing: %s", got)
	}
	if got := brief(n.summarize("dev")); !strings.HasPrefix(got, "0.5.0[") || strings.Contains(got, "0.4.") {
		t.Fatalf("from a version that does not compare: %s", got)
	}
	// From the version that is "to": nothing to say.
	if got := n.summarize("v0.5.0"); got != nil {
		t.Fatalf("nothing in the range: %s", brief(got))
	}
	// The version alone says nothing: v0.2.0 is not shown, from v0.1.0.
	if got := brief(n.summarize("v0.1.0")); strings.Contains(got, "0.2.0") || !strings.Contains(got, "0.3.0[changelog 2026-11-01]{Changed: Old news.}") {
		t.Fatalf("from v0.1.0: %s", got)
	}
	// No CHANGELOG.md, no tag subjects: nothing at all.
	if got := parseNotes([]byte(notesFile("v0.1.0", "v0.2.0", nil, ""))).summarize("v0.1.0"); got != nil {
		t.Fatalf("nothing known: %s", brief(got))
	}
	// A "to" that is not a release tag.
	if got := parseNotes([]byte(notesFile("", "main", tags, changelog))).summarize(""); got != nil {
		t.Fatalf("not a tag: %s", brief(got))
	}
}

func TestSummaryLimits(t *testing.T) {
	var cl strings.Builder
	cl.WriteString("# Changelog\n")
	var tags [][2]string
	for i := 20; i >= 1; i-- {
		fmt.Fprintf(&cl, "## 1.%d.0\n### Changed\n", i)
		for j := 1; j <= 5; j++ {
			fmt.Fprintf(&cl, "- change %d of 1.%d.0\n", j, i)
		}
		cl.WriteString("### Fixed\n")
		for j := 1; j <= 4; j++ {
			fmt.Fprintf(&cl, "- fix %d\n", j)
		}
		tags = append(tags, [2]string{fmt.Sprintf("v1.%d.0", i), "x"})
	}
	n := parseNotes([]byte(notesFile("v1.0.0", "v1.20.0", tags, cl.String())))
	s := n.summarize("v1.0.0")
	if len(s.Releases) != MaxReleases || s.More != 20-MaxReleases {
		t.Fatalf("releases: %d shown, %d more", len(s.Releases), s.More)
	}
	if s.Releases[0].Version != "1.20.0" || s.Releases[4].Version != "1.16.0" {
		t.Fatalf("newest first: %s", brief(s))
	}
	r := s.Releases[0]
	if len(r.Sections) != 2 || len(r.Sections[0].Items) != 5 || len(r.Sections[1].Items) != 1 || r.More != 3 {
		t.Fatalf("bullets of a release: %s", brief(s))
	}

	// A long line is cut; control and direction-override characters go; white space collapses.
	long := strings.Repeat("é", 500)
	hostile := "## 2.0.0\n- \x1b[31mred\x1b[0m ‮gnp.exe‬ <script>alert(1)</script>\t\ttabs\n- " + long + "\n- \xff\xfeinvalid\n### " + strings.Repeat("T", 100) + "\n- x\n"
	s = parseNotes([]byte(notesFile("v1.0.0", "v2.0.0", nil, hostile))).summarize("v1.0.0")
	items := s.Releases[0].Sections[0].Items
	if items[0] != "[31mred[0m gnp.exe <script>alert(1)</script> tabs" {
		t.Errorf("cleaned: %q", items[0])
	}
	if n := len([]rune(items[1])); n != MaxLine || !strings.HasSuffix(items[1], "…") {
		t.Errorf("a long line: %d characters", n)
	}
	if items[2] != "invalid" {
		t.Errorf("invalid UTF-8: %q", items[2])
	}
	if title := s.Releases[0].Sections[1].Title; len([]rune(title)) != maxTitle {
		t.Errorf("a long title: %q", title)
	}
	data, _ := json.Marshal(s)
	for _, c := range string(data) {
		if c < 0x20 || (c >= 0x202a && c <= 0x202e) {
			t.Fatalf("a control character got through: %q", data)
		}
	}
}

func TestNotesFiles(t *testing.T) {
	d := newDir(t)
	if s := d.PendingNotes("fake", "v1.0.0", "v1.1.0"); s != nil {
		t.Fatalf("no notes yet: %s", brief(s))
	}
	writeNotes(t, d, "fake.txt", notesFile("v1.0.0", "v1.1.0", [][2]string{{"v1.1.0", "1.1.0: a new thing"}}, ""))
	if got := brief(d.PendingNotes("fake", "v1.0.0", "v1.1.0")); got != "1.1.0[commit ]{: a new thing}" {
		t.Fatalf("pending: %s", got)
	}
	// Notes for another release than the latest the status says (an older check's).
	if s := d.PendingNotes("fake", "v1.0.0", "v1.2.0"); s != nil {
		t.Fatalf("stale notes: %s", brief(s))
	}
	// Read again when changed.
	writeNotes(t, d, "fake.txt", notesFile("v1.0.0", "v1.1.0", [][2]string{{"v1.1.0", "1.1.0: a newer text"}}, ""))
	os.Chtimes(filepath.Join(string(d), "notes", "fake.txt"), timeLater(), timeLater())
	if got := brief(d.PendingNotes("fake", "v1.0.0", "v1.1.0")); got != "1.1.0[commit ]{: a newer text}" {
		t.Fatalf("changed: %s", got)
	}
	// The last update: from what was installed before.
	writeNotes(t, d, "fake.last.txt", notesFile("v0.9.0", "v1.0.0", [][2]string{{"v1.0.0", "1.0.0: the first"}, {"v0.9.0", "0.9.0: before"}}, ""))
	if s := d.LastNotes("fake"); brief(s) != "1.0.0[commit ]{: the first}" || s.From != "v0.9.0" || s.To != "v1.0.0" {
		t.Fatalf("last: %+v", s)
	}
	// Too big, not a regular file, a bad name: nothing, and no error.
	writeNotes(t, d, "big.txt", "to v1.0.0\n"+strings.Repeat("c x\n", maxNotes/4+1))
	if s := d.PendingNotes("big", "", "v1.0.0"); s != nil {
		t.Fatal("an oversized notes file was read")
	}
	os.Symlink(filepath.Join(string(d), "notes", "fake.txt"), filepath.Join(string(d), "notes", "link.txt"))
	if s := d.PendingNotes("link", "v1.0.0", "v1.1.0"); s != nil {
		t.Fatal("a link was followed")
	}
	if s := d.LastNotes("../notes/fake"); s != nil {
		t.Fatal("a bad name was read")
	}
}

func timeLater() time.Time { return time.Now().Add(time.Minute) }

// Burrow's own CHANGELOG.md keeps to the contract: newest first, every
// release with bullets none of which is cut short, and one for this version.
func TestOwnChangelog(t *testing.T) {
	data, err := os.ReadFile("../../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	main, err := os.ReadFile("../../../main.go")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`\bVersion\s*=\s*"([^"]+)"`).FindSubmatch(main)
	entries := parseChangelog(strings.Split(string(data), "\n"))
	if len(entries) == 0 || m == nil || entries[0].version != string(m[1]) {
		t.Fatalf("the newest entry is not this version (%s)", m[1])
	}
	for i, e := range entries {
		if i > 0 {
			if c, _ := Compare(e.version, entries[i-1].version); c >= 0 {
				t.Errorf("%s is not older than %s", e.version, entries[i-1].version)
			}
		}
		if e.items() == 0 || e.date == "" {
			t.Errorf("%s: no bullets or no date", e.version)
		}
		for _, s := range e.sections {
			for _, it := range s.Items {
				if clean(it, MaxLine) != it {
					t.Errorf("%s: too long for the page (%d characters): %s", e.version, len([]rune(it)), it)
				}
			}
		}
	}
}
