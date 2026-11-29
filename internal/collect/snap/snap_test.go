package snap

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/polettoespana/hostprint/internal/item"
)

var boundary = time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)

type fakeRoot struct {
	t      *testing.T
	root   string
	births map[string]time.Time
}

func newRoot(t *testing.T, seed string) *fakeRoot {
	f := &fakeRoot{t: t, root: t.TempDir(), births: map[string]time.Time{}}
	f.write("var/lib/snapd/seed/seed.yaml", seed)
	return f
}

func (f *fakeRoot) write(rel, content string) {
	p := filepath.Join(f.root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// snap installs a snap: /snap/<inst>/<rev>/meta/snap.yaml, current → <rev>, born at born.
func (f *fakeRoot) snap(inst, yaml string, born time.Time) {
	f.write("snap/"+inst+"/1/meta/snap.yaml", yaml)
	if err := os.Symlink("1", filepath.Join(f.root, "snap", inst, "current")); err != nil {
		f.t.Fatal(err)
	}
	f.write("var/lib/snapd/snaps/"+inst+"_1.snap", "")
	f.births[filepath.Join(f.root, "snap", inst)] = born
}

func (f *fakeRoot) collect(api map[string]apiSnap, prev map[string]item.Item) (map[string]item.Item, Result) {
	r := Collect(Options{
		Root: f.root, Boundary: boundary, Previous: prev,
		Birth: func(p string) (time.Time, bool) { t, ok := f.births[p]; return t, ok },
		Snapd: func() (map[string]apiSnap, error) {
			if api == nil {
				return nil, errors.New("snapd is not running")
			}
			return api, nil
		},
	})
	m := map[string]item.Item{}
	for _, it := range r.Items {
		m[it.ID] = it
	}
	return m, r
}

const seedYAML = `snaps:
  -
    name: core24
    channel: stable
  -
    name: snapd
    channel: stable
  -
    name: example-browser
    channel: stable/ubuntu-26.04
  -
    name: example-mail
    channel: stable/ubuntu-26.04
  -
    name: example-store
    channel: 2/stable/ubuntu-26.04
  -
    name: example-center
    channel: 1/stable/ubuntu-26.04
`

func app(name, base string, providers ...string) string {
	s := "name: " + name + "\nversion: '1.0'\nbase: " + base + "\napps:\n  " + name + ":\n    command: bin/x\nplugs:\n"
	for _, p := range providers {
		s += "  " + p + ":\n    interface: content\n    default-provider: " + p + "\n"
	}
	return s
}

func runtime(name string) string {
	return "name: " + name + "\nversion: '0+git'\nbase: core24\nslots:\n  " + name + ":\n    interface: content\n    read:\n    - /\n"
}

func TestClassify(t *testing.T) {
	f := newRoot(t, seedYAML)
	atInstall := boundary.Add(-time.Hour)
	f.snap("core24", "name: core24\ntype: base\n", atInstall)
	f.snap("snapd", "name: snapd\ntype: snapd\n", atInstall)
	f.snap("core26", "name: core26\ntype: base\n", boundary.AddDate(0, 0, 5))
	f.snap("example-browser", app("example-browser", "core24", "example-runtime"), atInstall)
	f.snap("example-runtime", runtime("example-runtime"), atInstall)                                   // not seeded, born at install
	f.snap("example-store", app("example-store", "core24"), atInstall)                                 // seeded, channel changed (below)
	f.snap("example-app", app("example-app", "core26", "example-printing"), boundary.AddDate(0, 0, 7)) // yours
	f.snap("example-printing", app("example-printing", "core26"), boundary.AddDate(0, 0, 7).Add(-6*time.Second))
	f.snap("example-center", app("example-center", "core24"), atInstall) // seeded, track moved 1 → latest (below)
	f.snap("example-ide", "name: example-ide\nconfinement: classic\nbase: core24\napps:\n  example-ide:\n    command: x\n", boundary.AddDate(0, 0, 9))
	f.snap("example-cli", app("example-cli", "core24"), boundary.AddDate(0, 0, 2))
	f.snap("example-ui", app("example-ui", "core24", "example-cli"), boundary.AddDate(0, 0, 20)) // uses example-cli, installed much later
	f.snap("example-oldrt", runtime("example-oldrt"), boundary.AddDate(0, 0, 3))                 // its app was removed
	f.snap("example-browser_x1", app("example-browser", "core24"), boundary.AddDate(0, 0, 4))    // parallel install
	api := map[string]apiSnap{
		"example-browser": {TrackingChannel: "latest/stable"},
		"example-store":   {TrackingChannel: "2/beta"},
		"example-center":  {TrackingChannel: "latest/stable"},
		"example-app":     {TrackingChannel: "latest/stable", Revision: "77"},
	}
	m, r := f.collect(api, nil)
	if !r.Available || r.Error != "" {
		t.Fatalf("available %v, error %q", r.Available, r.Error)
	}
	want := map[string]string{
		"snap:core24":             "generated/system",
		"snap:snapd":              "generated/system",
		"snap:core26":             "generated/system",
		"snap:example-browser":    "generated/install",    // seeded; stable/ubuntu-26.04 == latest/stable
		"snap:example-runtime":    "generated/dependency", // born with the browser
		"snap:example-store":      "changed/",             // 2/stable → 2/beta: the risk, yours
		"snap:example-center":     "generated/install",    // 1/stable → latest/stable: the track, maybe the store
		"snap:example-app":        "changed/",
		"snap:example-printing":   "generated/dependency", // 6 s before the app that asks for it
		"snap:example-ide":        "changed/",
		"snap:example-cli":        "changed/", // used by example-ui, but installed 18 days before it
		"snap:example-ui":         "changed/",
		"snap:example-oldrt":      "generated/unused-runtime",
		"snap:example-browser_x1": "changed/",
		"snap:example-mail":       "changed/", // seeded, not installed: removed
	}
	for id, w := range want {
		it, ok := m[id]
		if !ok {
			t.Errorf("%s missing", id)
			continue
		}
		if got := it.Class + "/" + it.Reason; got != w {
			t.Errorf("%s = %s, want %s (%+v)", id, got, w, it.Meta)
		}
	}
	if len(m) != len(want) {
		t.Errorf("%d items, want %d", len(m), len(want))
	}
	if it := m["snap:example-mail"]; it.State != item.StateAbsent || it.Value != "removed" {
		t.Errorf("removed seeded snap: %+v", it)
	}
	if it := m["snap:example-store"]; !strings.Contains(it.Meta["note"], "2/stable to 2/beta") {
		t.Errorf("channel note: %q", it.Meta["note"])
	}
	if it := m["snap:example-center"]; !strings.Contains(it.Meta["note"], "track moved from 1/stable to latest/stable") {
		t.Errorf("track note: %q", it.Meta["note"])
	}
	if it := m["snap:example-cli"]; it.Meta["note"] != "also used by example-ui" {
		t.Errorf("also used by: %q", it.Meta["note"])
	}
	if it := m["snap:example-ide"]; it.Value != "classic" || it.Meta["confinement"] != "classic" {
		t.Errorf("classic: %+v", it)
	}
	if it := m["snap:example-app"]; !it.When.Equal(boundary.AddDate(0, 0, 7)) || it.WhenSource != "birth" || it.Meta["revision"] != "77" {
		t.Errorf("app when/revision: %+v", it)
	}
}

func TestTrackRisk(t *testing.T) {
	for in, want := range map[string]string{
		"stable": "latest/stable", "stable/ubuntu-26.04": "latest/stable", "latest/stable": "latest/stable",
		"2/stable/ubuntu-26.04": "2/stable", "2": "2/stable", "latest/beta": "latest/beta", "1/edge": "1/edge",
	} {
		if got := trackRisk(in); got != want {
			t.Errorf("trackRisk(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestNoSnapd: channels kept from the previous scan, and a refresh (new revision)
// or snapd being down never changes the Value.
func TestNoSnapd(t *testing.T) {
	f := newRoot(t, seedYAML)
	f.snap("example-app", app("example-app", "core24"), boundary.AddDate(0, 0, 7))
	on, _ := f.collect(map[string]apiSnap{"example-app": {TrackingChannel: "latest/beta", Revision: "5"}}, nil)
	off, r := f.collect(nil, on)
	if !strings.Contains(r.Error, "channels unknown") {
		t.Errorf("no warning: %q", r.Error)
	}
	a, b := on["snap:example-app"], off["snap:example-app"]
	if a.Value != b.Value {
		t.Errorf("Value changed with snapd down: %q → %q", a.Value, b.Value)
	}
	if b.Meta["channel"] != "latest/beta" || b.Meta["channel_from"] != "previous scan" {
		t.Errorf("channel not kept: %+v", b.Meta)
	}
}

func TestDisabledAndMissing(t *testing.T) {
	f := newRoot(t, seedYAML)
	// a seeded snap disabled: /snap/<name> and its .snap file exist, no current
	f.write("snap/example-mail/1/.keep", "")
	f.write("var/lib/snapd/snaps/example-mail_1.snap", "")
	m, _ := f.collect(nil, nil)
	if it := m["snap:example-mail"]; it.State != item.StatePresent || it.Meta["disabled"] != "1" || it.Class != item.ClassGenerated {
		t.Errorf("disabled seeded snap must be present, from the install: %+v", it)
	}
	// a removed seeded base is not "removed by you"
	if _, ok := m["snap:core24"]; ok {
		t.Errorf("a seeded base missing must not be reported: %+v", m["snap:core24"])
	}
	// no snapd at all: not available
	if r := Collect(Options{Root: t.TempDir()}); r.Available || r.Error != "snapd is not installed" {
		t.Errorf("no snapd: %+v", r)
	}
	// no seed, seed/systems present
	g := &fakeRoot{t: t, root: t.TempDir(), births: map[string]time.Time{}}
	g.write("var/lib/snapd/seed/systems/20260101/model", "")
	_, r := g.collect(nil, nil)
	if !strings.Contains(r.Error, "format hostprint does not read yet") {
		t.Errorf("systems seed warning: %q", r.Error)
	}
}
