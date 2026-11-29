package apt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/polettoespana/hostprint/internal/apthistory"
	"github.com/polettoespana/hostprint/internal/item"
)

// boundary of the fake machine: the install finished 2025-11-09 11:52:05 local.
var boundary = time.Date(2025, 11, 9, 11, 52, 5, 0, time.Local)

type fake struct {
	t    *testing.T
	root string
}

func newFake(t *testing.T) *fake { return &fake{t: t, root: t.TempDir()} }

func (f *fake) write(rel, content string) {
	p := filepath.Join(f.root, rel)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// status builds dpkg's status: "name state priority" per entry (state: installed | config-files).
func (f *fake) status(entries ...string) {
	var b strings.Builder
	b.WriteString("Package: dpkg\nStatus: install ok installed\nPriority: required\nArchitecture: amd64\nVersion: 1\n\n")
	for _, e := range entries {
		x := strings.Fields(e)
		want := "install"
		if x[1] != "installed" {
			want = "deinstall"
		}
		b.WriteString("Package: " + x[0] + "\nStatus: " + want + " ok " + x[1] + "\nPriority: " + x[2] + "\nArchitecture: amd64\nVersion: 1.0\n\n")
	}
	f.write("var/lib/dpkg/status", b.String())
}

func (f *fake) auto(names ...string) {
	var b strings.Builder
	for _, n := range names {
		b.WriteString("Package: " + n + "\nArchitecture: amd64\nAuto-Installed: 1\n\n")
	}
	f.write("var/lib/apt/extended_states", b.String())
}

func tx(start, cmd string, fields ...string) string {
	return "Start-Date: " + start + "\nCommandline: " + cmd + "\n" + strings.Join(fields, "\n") + "\nEnd-Date: " + start + "\n\n"
}

func (f *fake) history(txs ...string) { f.write("var/log/apt/history.log", strings.Join(txs, "")) }

func collect(t *testing.T, f *fake, frozen map[string]item.Item) map[string]item.Item {
	t.Helper()
	r := Collect(Options{Root: f.root, Boundary: boundary, Frozen: frozen})
	if !r.Available {
		t.Fatalf("unavailable: %s", r.Error)
	}
	m := map[string]item.Item{}
	for _, it := range r.Items {
		if _, dup := m[it.ID]; dup {
			t.Errorf("duplicate %s", it.ID)
		}
		m[it.ID] = it
	}
	return m
}

func TestClassification(t *testing.T) {
	f := newFake(t)
	f.status(
		"ubuntu-desktop installed optional",    // from the install
		"example-cli installed optional",       // installed by the user
		"curl installed optional",              // already there, named in `apt install example-cli curl`
		"dep installed optional",               // automatic
		"mydeb installed optional",             // from a local .deb, never upgraded
		"example-browser installed optional",   // from a .deb, later upgraded from its repo
		"example-sync installed optional",      // GNOME Software
		"langpack installed optional",          // Language Support (aptdaemon) install
		"example-remote config-files optional", // default, purged by the user (config left? no: config-files = absent)
		"amd64-microcode config-files optional",
	)
	f.auto("dep")
	f.history(
		tx("2025-08-27  05:36:10", "apt-get install ubuntu-desktop", "Install: ubuntu-desktop:amd64 (1.0), curl:amd64 (1.0), example-remote:amd64 (1.0), grub-pc:amd64 (1.0), example-mail:amd64 (1.0), info:amd64 (1.0), kmod-x:amd64 (1.0)"),
		// installer, logged in UTC (10:50 UTC = 11:50 local): before the boundary read either way
		tx("2025-11-09  10:50:48", "apt-get --quiet install efibootmgr", "Remove: grub-pc:amd64 (1.0)"),
		tx("2025-11-09  12:33:45", "apt install -y example-cli curl", "Requested-By: user (1000)", "Install: example-cli:amd64 (1.0), dep:amd64 (1.0, automatic)"),
		tx("2025-11-09  13:07:16", "aptdaemon role='role-commit-packages' sender=':1.3'", "Install: langpack:amd64 (1.0)"),
		tx("2025-11-09  13:08:09", "aptdaemon role='role-commit-packages' sender=':1.3'", "Remove: kmod-x:amd64 (1.0)"),
		tx("2025-11-09  17:16:47", "packagekit role='install-packages'", "Install: example-sync:amd64 (1.0)"),
		tx("2025-11-09  18:02:38", "apt-get install -y /tmp/dl/mydeb_1.deb", "Install: mydeb:amd64 (1.0)"),
		tx("2025-11-09  18:13:54", "apt-get purge -y --autoremove example-remote", "Purge: example-remote:amd64 (1.0), example-remote-common:amd64 (1.0)"),
		tx("2025-11-09  18:14:13", "apt purge info", "Purge: info:amd64 (1.0)"),
		tx("2025-11-09  18:15:32", "apt-get install -y info", "Install: info:amd64 (1.0)"),
		tx("2025-11-09  18:16:13", "apt purge info", "Purge: info:amd64 (1.0)"), // default, removed, reinstalled, removed again
		tx("2025-11-09  21:52:10", "apt install ./Downloads/example-browser.deb", "Install: example-browser:amd64 (1.0)"),
		tx("2025-11-10  20:31:58", "apt-get full-upgrade", "Upgrade: example-browser:amd64 (1.0, 1.1)"),
		tx("2025-11-20  20:11:35", "apt-get purge -y grub-pc", "Purge: grub-pc:amd64 ()"), // config only: the installer removed it
		tx("2025-11-21  09:24:04", "apt purge example-mail example-mail-locale-*", "Purge: example-mail:amd64 (1.0)"),
		tx("2025-11-29  11:53:13", "apt install ./example-desk.deb", "Install: example-desk:amd64 (1.0)"),
		tx("2025-11-29  13:34:39", "apt purge -y example-desk", "Purge: example-desk:amd64 (1.0)"), // added then removed: not in scan
		tx("2025-11-29  13:34:49", "apt autoremove -y", "Remove: leftover:amd64 (1.0)"),
	)
	m := collect(t, f, nil)
	want := map[string]string{ // id → class/reason/state
		"apt:ubuntu-desktop":  "generated/install/present",
		"apt:example-cli":     "changed//present",
		"apt:curl":            "changed//present",
		"apt:mydeb":           "changed//present",
		"apt:example-browser": "changed//present",
		"apt:example-sync":    "changed//present",
		"apt:langpack":        "changed//present",
		"apt:example-remote":  "changed//absent",
		"apt:example-mail":    "changed//absent",
		"apt:info":            "changed//absent",
	}
	for id, w := range want {
		it, ok := m[id]
		if !ok {
			t.Errorf("missing %s", id)
			continue
		}
		if got := it.Class + "/" + it.Reason + "/" + it.State; got != w {
			t.Errorf("%s: got %s, want %s", id, got, w)
		}
	}
	for _, id := range []string{"apt:dep", "apt:grub-pc", "apt:example-remote-common", "apt:kmod-x", "apt:example-desk", "apt:leftover", "apt:dpkg", "apt:amd64-microcode"} {
		if it, ok := m[id]; ok && !(id == "apt:dpkg" && it.Class == item.ClassGenerated) {
			t.Errorf("%s must not be reported: %+v", id, it)
		}
	}
	if m["apt:mydeb"].Meta["local_deb"] != "1" || m["apt:example-browser"].Meta["local_deb"] == "1" {
		t.Errorf("local_deb: mydeb=%q example-browser=%q", m["apt:mydeb"].Meta["local_deb"], m["apt:example-browser"].Meta["local_deb"])
	}
	if m["apt:example-sync"].Meta["how"] != "GNOME Software" || !m["apt:example-cli"].When.Equal(time.Date(2025, 11, 9, 12, 33, 45, 0, time.Local)) {
		t.Errorf("how/when: %+v %+v", m["apt:example-sync"], m["apt:example-cli"])
	}
	if len(m) != len(want)+1 { // + dpkg (generated/install)
		t.Errorf("unexpected items: %d", len(m))
		for id := range m {
			if _, ok := want[id]; !ok {
				t.Logf("extra: %s", id)
			}
		}
	}
}

// When the history no longer reaches the install (rotation), the first snapshot's
// classification is kept; without it, the Priority fallback is used.
func TestRotatedHistory(t *testing.T) {
	f := newFake(t)
	f.status("ubuntu-desktop installed optional", "coreutils installed required", "example-cli installed optional", "example-remote config-files optional")
	f.history(
		tx("2025-12-02  10:00:00", "apt install example-cli", "Install: example-cli:amd64 (1.0)"),
		tx("2025-12-03  10:00:00", "apt purge example-remote", "Purge: example-remote:amd64 (1.0)"),
	)
	m := collect(t, f, nil)
	if c := m["apt:ubuntu-desktop"]; c.Class != item.ClassChanged || c.WhenSource != "unknown" {
		t.Errorf("fallback optional: %+v", c)
	}
	if c := m["apt:coreutils"]; c.Class != item.ClassGenerated {
		t.Errorf("fallback required: %+v", c)
	}
	if c := m["apt:example-remote"]; c.Class != item.ClassUnknown {
		t.Errorf("removal with history not reaching the install must be unknown: %+v", c)
	}
	if c := m["apt:example-cli"]; c.Class != item.ClassChanged || c.WhenSource != "apt-history" {
		t.Errorf("explicit install still wins: %+v", c)
	}
	frozen := map[string]item.Item{
		"apt:ubuntu-desktop": {ID: "apt:ubuntu-desktop", State: item.StatePresent, Class: item.ClassGenerated, Reason: "install"},
		"apt:example-remote": {ID: "apt:example-remote", State: item.StateAbsent, Class: item.ClassChanged},
	}
	m = collect(t, f, frozen)
	if c := m["apt:ubuntu-desktop"]; c.Class != item.ClassGenerated || c.Meta["frozen"] != "1" {
		t.Errorf("frozen not used: %+v", c)
	}
	if c := m["apt:example-remote"]; c.Class != item.ClassChanged {
		t.Errorf("frozen removal not used: %+v", c)
	}
}

func TestPostInstallTimeZones(t *testing.T) {
	saved := time.Local
	defer func() { time.Local = saved }()
	for _, tz := range []struct {
		name   string
		offset int
	}{{"UTC-5", -5 * 3600}, {"UTC+1", 3600}} {
		time.Local = time.FixedZone(tz.name, tz.offset)
		b := time.Date(2025, 11, 9, 11, 52, 5, 0, time.Local) // install finished, local
		utcInstaller := b.UTC().Add(-time.Minute)             // installer logs UTC one minute earlier
		wallInstaller := time.Date(utcInstaller.Year(), utcInstaller.Month(), utcInstaller.Day(), utcInstaller.Hour(), utcInstaller.Minute(), 0, 0, time.UTC)
		if PostInstall(apthistory.Tx{Start: wallInstaller}, b) {
			t.Errorf("%s: installer transaction counted as post-install", tz.name)
		}
		user := time.Date(2025, 11, 10, 12, 0, 0, 0, time.UTC) // next day, local wall clock
		if !PostInstall(apthistory.Tx{Start: user}, b) {
			t.Errorf("%s: user transaction the next day not post-install", tz.name)
		}
	}
}

func TestEvents(t *testing.T) {
	f := newFake(t)
	f.status("example-cli installed optional")
	f.history(
		tx("2025-11-09  12:33:45", "apt install -y example-cli", "Install: example-cli:amd64 (1.0)"),
		tx("2025-11-09  13:08:09", "aptdaemon role='role-commit-packages'", "Remove: a:amd64 (1), b:amd64 (1)"),
		tx("2025-11-10  20:31:58", "apt-get full-upgrade", "Upgrade: example-cli:amd64 (1.0, 1.1)"),
		tx("2025-11-29  13:34:39", "apt purge -y example-desk", "Purge: example-desk:amd64 (1.0)"),
		tx("2025-11-29  14:00:00", "apt-get -o Acquire::http::Proxy=http://u:password=x@h install foo", "Install: foo:amd64 (1)"),
	)
	r := Collect(Options{Root: f.root, Boundary: boundary})
	evs := Events(r.Txs, nil, "amd64", time.Date(2025, 11, 2, 0, 0, 0, 0, time.Local), boundary)
	var kinds []string
	for _, e := range evs {
		kinds = append(kinds, e.Kind)
	}
	if strings.Join(kinds, " ") != "installed removed-by-system upgraded removed installed" {
		t.Fatalf("kinds: %v", kinds)
	}
	if evs[1].Count != 2 || evs[3].Packages[0] != "example-desk" || !strings.Contains(evs[4].Command, "hidden") {
		t.Errorf("events: %+v", evs)
	}
	if late := Events(r.Txs, nil, "amd64", time.Date(2025, 11, 29, 0, 0, 0, 0, time.Local), boundary); len(late) != 2 {
		t.Errorf("since filter: %+v", late)
	}
}

// Architecture: all packages are written with the native arch in extended_states and history.
func TestArchAll(t *testing.T) {
	f := newFake(t)
	f.write("var/lib/dpkg/status", "Package: dpkg\nStatus: install ok installed\nPriority: required\nArchitecture: amd64\nVersion: 1\n\n"+
		"Package: tzdata\nStatus: install ok installed\nPriority: important\nArchitecture: all\nVersion: 1\n\n"+
		"Package: php-cli\nStatus: install ok installed\nPriority: optional\nArchitecture: all\nVersion: 1\n\n")
	f.write("var/lib/apt/extended_states", "Package: tzdata\nArchitecture: amd64\nAuto-Installed: 1\n\n")
	f.history(
		tx("2025-08-27  05:36:10", "apt-get install x", "Install: tzdata:amd64 (1, automatic)"),
		tx("2025-11-09  13:04:20", "apt install -y php-cli", "Install: php-cli:amd64 (1)"),
	)
	m := collect(t, f, nil)
	if _, ok := m["apt:tzdata"]; ok {
		t.Errorf("tzdata is automatic (arch all joined with amd64): %+v", m["apt:tzdata"])
	}
	if c := m["apt:php-cli"]; c.Class != item.ClassChanged {
		t.Errorf("php-cli: %+v", c)
	}
	r := Collect(Options{Root: f.root, Boundary: boundary})
	evs := Events(r.Txs, nil, r.Native, time.Time{}, boundary)
	for _, e := range evs {
		if e.Kind == "installed" && len(e.Packages) != 1 {
			t.Errorf("duplicate names in since: %v", e.Packages)
		}
	}
}

func TestMarkedManualAndRemovalKinds(t *testing.T) {
	f := newFake(t)
	f.status("libfoo installed optional", "libbar installed optional", "app config-files optional", "linux-image-7.0.0-30-generic config-files optional")
	f.history(
		tx("2025-08-27  05:36:10", "apt-get install x", "Install: libfoo:amd64 (1, automatic), app:amd64 (1), linux-image-7.0.0-30-generic:amd64 (1)"),
		tx("2025-11-10  10:00:00", "apt install y", "Install: y:amd64 (1), libbar:amd64 (1, automatic)"),
		tx("2025-11-11  10:00:00", "packagekit role='remove-packages'", "Remove: app:amd64 (1)"),
		tx("2025-11-12  10:00:00", "apt purge linux-image-7.0.0-30-generic", "Purge: linux-image-7.0.0-30-generic:amd64 (1)"),
		"Start-Date: 2025-11-13  10:00:00\nCommandline: apt install z\nInstall: z:amd64 (1)\n\n", // interrupted: no End-Date
	)
	m := collect(t, f, nil)
	for _, id := range []string{"apt:libfoo", "apt:libbar"} {
		if c := m[id]; c.Class != item.ClassChanged || c.Meta["how"] != "marked manual" {
			t.Errorf("%s (automatic, manual now): %+v", id, c)
		}
	}
	if c := m["apt:app"]; c.Class != item.ClassChanged || c.State != item.StateAbsent || c.Meta["how"] != "GNOME Software" {
		t.Errorf("GNOME Software uninstall: %+v", c)
	}
	if _, ok := m["apt:linux-image-7.0.0-30-generic"]; ok {
		t.Error("versioned kernel package reported as a removal")
	}
	r := Collect(Options{Root: f.root, Boundary: boundary})
	evs := Events(r.Txs, nil, r.Native, time.Time{}, boundary)
	last := evs[len(evs)-1]
	if !last.Interrupted || last.Packages[0] != "z" {
		t.Errorf("interrupted transaction: %+v", last)
	}
}

// TestRedatedFrozen: the install date was corrected (moved later) after the first
// scan, and apt's history has since rotated. Frozen packages dated before the new
// date become part of the install; those after it stay yours; undated ones keep
// their class.
func TestRedatedFrozen(t *testing.T) {
	f := newFake(t)
	f.status("tool-a installed optional", "tool-b installed optional", "tool-c installed optional", "example-cli installed optional")
	f.history(tx("2025-12-02  10:00:00", "apt install example-cli", "Install: example-cli:amd64 (1.0)"))
	oldBoundary := boundary.AddDate(0, 0, -30)
	frozen := map[string]item.Item{
		// installed between the old and the new install date: part of the install now
		"apt:tool-a": {ID: "apt:tool-a", State: item.StatePresent, Class: item.ClassChanged, When: boundary.AddDate(0, 0, -10), WhenSource: "apt-history"},
		// installed after the new date: still yours
		"apt:tool-b": {ID: "apt:tool-b", State: item.StatePresent, Class: item.ClassChanged, When: boundary.AddDate(0, 0, 5), WhenSource: "apt-history"},
		// no date (marked manual): unchanged
		"apt:tool-c": {ID: "apt:tool-c", State: item.StatePresent, Class: item.ClassChanged, WhenSource: "unknown"},
	}
	run := func(fb time.Time) (map[string]item.Item, Result) {
		r := Collect(Options{Root: f.root, Boundary: boundary, Frozen: frozen, FrozenBoundary: fb})
		m := map[string]item.Item{}
		for _, it := range r.Items {
			m[it.ID] = it
		}
		return m, r
	}
	m, r := run(oldBoundary)
	if r.Reaches {
		t.Fatal("the history must not reach the install in this test")
	}
	if c := m["apt:tool-a"]; c.Class != item.ClassGenerated || c.Reason != "install" || c.Meta["frozen"] != "1" {
		t.Errorf("tool-a not re-dated into the install: %+v", c)
	}
	if c := m["apt:tool-b"]; c.Class != item.ClassChanged {
		t.Errorf("tool-b must stay yours: %+v", c)
	}
	if c := m["apt:tool-c"]; c.Class != item.ClassChanged || c.WhenSource != "unknown" {
		t.Errorf("tool-c must keep its class: %+v", c)
	}
	if r.Redated != 1 {
		t.Errorf("Redated = %d, want 1 (only tool-a changed class)", r.Redated)
	}
	// same date as the frozen snapshot: nothing re-dated
	m, r = run(boundary)
	if c := m["apt:tool-a"]; c.Class != item.ClassChanged || r.Redated != 0 {
		t.Errorf("same date must keep the frozen class: %+v, redated %d", c, r.Redated)
	}
	// moved earlier: tool-a (after the new date) stays yours, and a frozen
	// "install" item dated after the new date becomes yours
	frozen["apt:tool-a"] = item.Item{ID: "apt:tool-a", State: item.StatePresent, Class: item.ClassGenerated, Reason: "install", When: boundary.AddDate(0, 0, -10), WhenSource: "apt-history"}
	r = Collect(Options{Root: f.root, Boundary: boundary.AddDate(0, 0, -20), Frozen: frozen, FrozenBoundary: boundary})
	for _, it := range r.Items {
		if it.ID == "apt:tool-a" && it.Class != item.ClassChanged {
			t.Errorf("date moved earlier: tool-a installed after it must be yours: %+v", it)
		}
	}
}

// TestRedatedRemovals: with a corrected install date and a rotated history, a frozen
// package removed since is "removed by you (came with the system)" when it was
// installed before the new date, and left out when it was added after it.
func TestRedatedRemovals(t *testing.T) {
	f := newFake(t)
	f.status("tool-a config-files optional", "tool-b config-files optional", "example-cli installed optional")
	f.history(
		tx("2025-12-02  10:00:00", "apt install example-cli", "Install: example-cli:amd64 (1.0)"),
		tx("2025-12-03  10:00:00", "apt purge tool-a tool-b", "Purge: tool-a:amd64 (1.0), tool-b:amd64 (1.0)"),
	)
	frozen := map[string]item.Item{
		"apt:tool-a": {ID: "apt:tool-a", State: item.StatePresent, Class: item.ClassChanged, When: boundary.AddDate(0, 0, -10), WhenSource: "apt-history"},
		"apt:tool-b": {ID: "apt:tool-b", State: item.StatePresent, Class: item.ClassChanged, When: boundary.AddDate(0, 0, 5), WhenSource: "apt-history"},
	}
	r := Collect(Options{Root: f.root, Boundary: boundary, Frozen: frozen, FrozenBoundary: boundary.AddDate(0, 0, -30)})
	m := map[string]item.Item{}
	for _, it := range r.Items {
		m[it.ID] = it
	}
	if c, ok := m["apt:tool-a"]; !ok || c.Class != item.ClassChanged || c.State != item.StateAbsent {
		t.Errorf("tool-a (installed before the new date) must be removed by you: %+v", c)
	}
	if c, ok := m["apt:tool-b"]; ok {
		t.Errorf("tool-b (added after the install, then removed) must be left out: %+v", c)
	}
}

// TestRedateNoEffectWhenHistoryReaches: when the history reaches the install, the
// frozen base is not used, so a different frozen date changes nothing.
func TestRedateNoEffectWhenHistoryReaches(t *testing.T) {
	f := newFake(t)
	f.status("ubuntu-desktop installed optional", "example-cli installed optional", "example-gone config-files optional")
	f.history(
		tx("2025-11-09  11:00:00", "/usr/bin/apt-get install ubuntu-desktop", "Install: ubuntu-desktop:amd64 (1.0)"),
		tx("2025-12-02  10:00:00", "apt install example-cli", "Install: example-cli:amd64 (1.0)"),
		tx("2025-12-03  10:00:00", "apt purge example-gone", "Purge: example-gone:amd64 (1.0)"),
	)
	frozen := map[string]item.Item{
		"apt:ubuntu-desktop": {ID: "apt:ubuntu-desktop", State: item.StatePresent, Class: item.ClassChanged, When: boundary.AddDate(0, 0, 1), WhenSource: "apt-history"},
	}
	key := func(r Result) string {
		var b strings.Builder
		for _, it := range r.Items {
			b.WriteString(it.ID + "=" + it.Class + "/" + it.Reason + ";")
		}
		return b.String()
	}
	plain := Collect(Options{Root: f.root, Boundary: boundary})
	if !plain.Reaches {
		t.Fatal("the history must reach the install in this test")
	}
	with := Collect(Options{Root: f.root, Boundary: boundary, Frozen: frozen, FrozenBoundary: boundary.AddDate(0, 0, -30)})
	if key(plain) != key(with) || with.Redated != 0 {
		t.Errorf("frozen base used although the history reaches:\n%s\n%s (redated %d)", key(plain), key(with), with.Redated)
	}
}
