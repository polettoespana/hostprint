package systemd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/polettoespana/hostprint/internal/item"
)

// Every file a test writes has mtime and ctime = now (ctime cannot be set), so a
// boundary in the past makes them "after the install" and one in the future "before".
var (
	past   = time.Now().Add(-time.Hour)
	future = time.Now().Add(time.Hour)
)

type tree struct {
	t          *testing.T
	root, home string
}

func newTree(t *testing.T) *tree {
	tr := &tree{t: t, root: t.TempDir(), home: t.TempDir()}
	tr.mkdir("etc/systemd/system")
	tr.mkdir("var/lib/systemd/deb-systemd-helper-enabled")
	tr.write("var/lib/dpkg/status", "")
	tr.mkdir("var/lib/dpkg/info")
	return tr
}

func (tr *tree) abs(rel string) string {
	if strings.HasPrefix(rel, "~/") {
		return filepath.Join(tr.home, rel[2:])
	}
	return filepath.Join(tr.root, rel)
}

func (tr *tree) mkdir(rel string) {
	if err := os.MkdirAll(tr.abs(rel), 0o755); err != nil {
		tr.t.Fatal(err)
	}
}

func (tr *tree) write(rel, content string) {
	p := tr.abs(rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		tr.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		tr.t.Fatal(err)
	}
}

func (tr *tree) link(rel, target string) {
	p := tr.abs(rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		tr.t.Fatal(err)
	}
	if err := os.Symlink(target, p); err != nil {
		tr.t.Fatal(err)
	}
}

// unit installs a packaged unit file.
func (tr *tree) unit(name string) { tr.write("usr/lib/systemd/system/"+name, "[Unit]\n") }

// dsh records that deb-systemd-helper turned rel on.
func (tr *tree) dsh(rel string) { tr.write("var/lib/systemd/deb-systemd-helper-enabled/"+rel, "") }

func (tr *tree) collect(boundary time.Time) (map[string]item.Item, Result) {
	r := Collect(Options{Root: tr.root, Home: tr.home, Boundary: boundary})
	m := map[string]item.Item{}
	for _, it := range r.Items {
		m[it.ID] = it
	}
	return m, r
}

func want(t *testing.T, m map[string]item.Item, id, class, reason string) item.Item {
	t.Helper()
	it, ok := m[id]
	if !ok {
		t.Fatalf("%s missing; have %v", id, keys(m))
	}
	if it.Class != class || it.Reason != reason {
		t.Errorf("%s: class %s/%s, want %s/%s", id, it.Class, it.Reason, class, reason)
	}
	return it
}

func keys(m map[string]item.Item) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	return ks
}

const sys = "systemd:/etc/systemd/system/"

func TestEnabledLinks(t *testing.T) {
	tr := newTree(t)
	tr.unit("low-memory-killer.service")
	tr.unit("kbd-daemon.service")
	tr.write("etc/systemd/system/kbd-helper.service", "[Service]\nExecStart=/usr/local/bin/kbd-helper\n")
	// turned on by its package
	tr.link("etc/systemd/system/multi-user.target.wants/low-memory-killer.service", "/usr/lib/systemd/system/low-memory-killer.service")
	tr.dsh("multi-user.target.wants/low-memory-killer.service")
	// turned on by you
	tr.link("etc/systemd/system/kbd-daemon.service.wants/kbd-helper.service", "/etc/systemd/system/kbd-helper.service")
	// an .upholds link has no dsh record: yours
	tr.link("etc/systemd/system/graphical.target.upholds/kbd-daemon.service", "/usr/lib/systemd/system/kbd-daemon.service")
	// an alias recorded by dsh: the preset is checked on the unit it points to
	tr.unit("avahi-daemon.service")
	tr.link("etc/systemd/system/dbus-org.freedesktop.Avahi.service", "/usr/lib/systemd/system/avahi-daemon.service")
	tr.dsh("dbus-org.freedesktop.Avahi.service")

	m, r := tr.collect(past)
	if !r.Available {
		t.Fatal(r.Error)
	}
	want(t, m, sys+"multi-user.target.wants/low-memory-killer.service", item.ClassGenerated, ReasonPackage)
	fb := want(t, m, sys+"kbd-daemon.service.wants/kbd-helper.service", item.ClassChanged, "")
	if fb.Meta["wanted_by"] != "kbd-daemon.service" || fb.Meta["unit"] != "kbd-helper.service" || fb.Value != "link:/etc/systemd/system/kbd-helper.service" {
		t.Errorf("kbd-helper meta/value: %v %s", fb.Meta, fb.Value)
	}
	up := want(t, m, sys+"graphical.target.upholds/kbd-daemon.service", item.ClassChanged, "")
	if up.Meta["link"] != "upholds" {
		t.Errorf("upholds: %v", up.Meta)
	}
	al := want(t, m, sys+"dbus-org.freedesktop.Avahi.service", item.ClassGenerated, ReasonPackage)
	if al.Meta["unit"] != "avahi-daemon.service" || al.Meta["alias"] != "dbus-org.freedesktop.Avahi.service" {
		t.Errorf("alias: %v", al.Meta)
	}
	want(t, m, sys+"kbd-helper.service", item.ClassChanged, "")

	// the same tree seen with the install after everything: all from the install, except the package's own
	m, _ = tr.collect(future)
	want(t, m, sys+"kbd-daemon.service.wants/kbd-helper.service", item.ClassGenerated, ReasonInstall)
	want(t, m, sys+"multi-user.target.wants/low-memory-killer.service", item.ClassGenerated, ReasonPackage)
	want(t, m, sys+"kbd-helper.service", item.ClassGenerated, ReasonInstall)
}

func TestPresetDisable(t *testing.T) {
	tr := newTree(t)
	tr.write("usr/lib/systemd/system-preset/90-systemd.preset", "# comment\ndisable systemd-journal-remote.*\nenable getty@.service\n")
	tr.unit("systemd-journal-remote.service")
	tr.unit("systemd-journal-remote.socket")
	// dsh records the remote socket although the preset left it off; you turned the service on later
	tr.dsh("sockets.target.wants/systemd-journal-remote.socket")
	tr.dsh("multi-user.target.wants/systemd-journal-remote.service")
	tr.link("etc/systemd/system/multi-user.target.wants/systemd-journal-remote.service", "/usr/lib/systemd/system/systemd-journal-remote.service")

	// an alias of a unit the preset leaves off: the preset of the unit it points to decides
	tr.link("etc/systemd/system/journal-remote-alias.service", "/usr/lib/systemd/system/systemd-journal-remote.service")
	tr.dsh("journal-remote-alias.service")

	m, _ := tr.collect(past)
	want(t, m, sys+"multi-user.target.wants/systemd-journal-remote.service", item.ClassChanged, "")
	want(t, m, sys+"journal-remote-alias.service", item.ClassChanged, "")
	if _, ok := m[sys+"sockets.target.wants/systemd-journal-remote.socket"]; ok {
		t.Error("a unit the preset leaves off is not \"turned off\"")
	}
}

func TestTurnedOff(t *testing.T) {
	tr := newTree(t)
	tr.unit("crash-reporter.path")
	tr.dsh("multi-user.target.wants/crash-reporter.path")
	tr.write("var/lib/systemd/deb-systemd-helper-enabled/crash-reporter.path.dsh-also", "/etc/systemd/system/multi-user.target.wants/crash-reporter.path\n")
	// package removed, not purged: dsh keeps the entry, the unit is gone
	tr.dsh("multi-user.target.wants/gone.service")
	// template instance: the template is installed
	tr.write("usr/lib/systemd/system/getty@.service", "[Unit]\n")
	tr.dsh("getty.target.wants/getty@tty2.service")

	m, _ := tr.collect(past)
	off := want(t, m, sys+"multi-user.target.wants/crash-reporter.path", item.ClassChanged, "")
	if off.State != item.StateAbsent || !off.When.IsZero() || off.WhenSource != "unknown" {
		t.Errorf("turned off: %+v", off)
	}
	want(t, m, sys+"getty.target.wants/getty@tty2.service", item.ClassChanged, "")
	if _, ok := m[sys+"multi-user.target.wants/gone.service"]; ok {
		t.Error("a removed package's unit is not \"turned off\"")
	}
	for id := range m {
		if strings.Contains(id, "dsh-also") {
			t.Errorf("dsh-also listed: %s", id)
		}
	}
}

func TestMasked(t *testing.T) {
	tr := newTree(t)
	tr.link("etc/systemd/system/caddy.service", "/dev/null")
	tr.write("var/lib/systemd/deb-systemd-helper-masked/caddy.service", "")
	tr.link("etc/systemd/system/cups.service", "/dev/null")

	m, _ := tr.collect(past)
	want(t, m, sys+"caddy.service", item.ClassGenerated, ReasonPackageRemoved)
	cu := want(t, m, sys+"cups.service", item.ClassChanged, "")
	if cu.Meta["masked"] != "1" || cu.Meta["missing"] != "" {
		t.Errorf("masked meta: %v", cu.Meta)
	}
}

func TestPackageScriptsAndSnapd(t *testing.T) {
	tr := newTree(t)
	tr.write("etc/X11/default-display-manager", "/usr/sbin/gdm3\n")
	tr.unit("gdm3.service")
	tr.unit("lightdm.service")
	tr.link("etc/systemd/system/display-manager.service", "/lib/systemd/system/gdm3.service")
	tr.write("usr/lib/systemd/system/getty@.service", "[Unit]\n")
	tr.link("etc/systemd/system/getty.target.wants/getty@tty1.service", "/usr/lib/systemd/system/getty@.service")
	tr.write("etc/systemd/system/snap-firefox-1.mount", "[Mount]\n")
	tr.link("etc/systemd/system/multi-user.target.wants/snap-firefox-1.mount", "/etc/systemd/system/snap-firefox-1.mount")
	tr.write("etc/systemd/system/snap.cups.cupsd.service.d/override.conf", "[Service]\n")

	m, _ := tr.collect(past)
	want(t, m, sys+"display-manager.service", item.ClassGenerated, ReasonPackageScript)
	want(t, m, sys+"getty.target.wants/getty@tty1.service", item.ClassGenerated, ReasonPackageScript)
	want(t, m, sys+"snap-firefox-1.mount", item.ClassGenerated, ReasonSnapd)
	want(t, m, sys+"multi-user.target.wants/snap-firefox-1.mount", item.ClassGenerated, ReasonSnapd)
	want(t, m, sys+"snap.cups.cupsd.service.d/override.conf", item.ClassGenerated, ReasonSnapd)

	// you switched to another display manager by hand: yours
	tr2 := newTree(t)
	tr2.write("etc/X11/default-display-manager", "/usr/sbin/gdm3\n")
	tr2.unit("lightdm.service")
	tr2.link("etc/systemd/system/display-manager.service", "/lib/systemd/system/lightdm.service")
	m, _ = tr2.collect(past)
	want(t, m, sys+"display-manager.service", item.ClassChanged, "")
}

func TestFiles(t *testing.T) {
	tr := newTree(t)
	tr.unit("cloud-init-network.service")
	tr.write("etc/systemd/system/cloud-init-network.service", "[Service]\n")           // full override
	tr.write("etc/systemd/system/cleanup.timer.d/schedule.conf", "[Timer]\n")          // drop-in
	tr.write("etc/systemd/system/cleanup.timer.d/notes.txt", "x")                      // not a drop-in
	tr.write("etc/systemd/system/x.service.bak", "x")                                  // not a unit
	tr.write("etc/systemd/system/tunnel.service", "ExecStart=/x run --token eyJabc\n") // secret
	tr.write("etc/systemd/system/owned.service", "[Unit]\n")                           // belongs to a package
	tr.write("var/lib/dpkg/info/pkg.list", "/etc/systemd/system/owned.service\n")

	m, _ := tr.collect(past)
	ov := want(t, m, sys+"cloud-init-network.service", item.ClassChanged, "")
	if ov.Meta["overrides"] != "1" || !strings.HasPrefix(ov.Value, "sha256:") {
		t.Errorf("override: %v %s", ov.Meta, ov.Value)
	}
	di := want(t, m, sys+"cleanup.timer.d/schedule.conf", item.ClassChanged, "")
	if di.Meta["dropin"] != "1" || di.Meta["unit"] != "cleanup.timer" {
		t.Errorf("drop-in: %v", di.Meta)
	}
	se := want(t, m, sys+"tunnel.service", item.ClassChanged, "")
	if se.Meta["secret"] != "content" || !strings.HasPrefix(se.Value, "meta:") {
		t.Errorf("secret: %v %s", se.Meta, se.Value)
	}
	for _, id := range []string{"cleanup.timer.d/notes.txt", "x.service.bak", "owned.service"} {
		if _, ok := m[sys+id]; ok {
			t.Errorf("%s should not be listed", id)
		}
	}
}

// A unit file copied with its old date (cp -a, a restore) still counts: ctime moves.
func TestRestoredFileKeepsOldMtime(t *testing.T) {
	tr := newTree(t)
	tr.write("etc/systemd/system/kbd-helper.service", "[Service]\n")
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(tr.abs("etc/systemd/system/kbd-helper.service"), old, old); err != nil {
		t.Fatal(err)
	}
	m, _ := tr.collect(time.Now().Add(-24 * time.Hour)) // install between the mtime and the ctime
	want(t, m, sys+"kbd-helper.service", item.ClassChanged, "")
}

func TestUserScope(t *testing.T) {
	tr := newTree(t)
	tr.write("~/.config/systemd/user/cloud-sync.service", "[Service]\nExecStart=/usr/bin/cloud-sync --watch x\n")
	tr.write("~/.config/systemd/user/cloud-sync.service.bak", "old")
	tr.link("~/.config/systemd/user/default.target.wants/cloud-sync.service", filepath.Join(tr.home, ".config/systemd/user/cloud-sync.service"))
	tr.link("~/.config/systemd/user/default.target.wants/snap.prompting-client.daemon.service", "/etc/systemd/user/snap.prompting-client.daemon.service")
	tr.write("~/.local/share/systemd/user/backup.timer", "[Timer]\n")
	// a link to a unit file outside the unit folders (systemctl --user link)
	tr.write("~/tools/sync.service", "[Service]\n")
	tr.link("~/.config/systemd/user/sync.service", filepath.Join(tr.home, "tools/sync.service"))

	// the install date does not apply to your own folders: everything there is yours
	m, _ := tr.collect(future)
	u := "systemd:~/.config/systemd/user/"
	want(t, m, u+"cloud-sync.service", item.ClassChanged, "")
	l := want(t, m, u+"default.target.wants/cloud-sync.service", item.ClassChanged, "")
	if l.Meta["scope"] != ScopeUser {
		t.Errorf("scope: %v", l.Meta)
	}
	want(t, m, u+"default.target.wants/snap.prompting-client.daemon.service", item.ClassGenerated, ReasonSnapd)
	want(t, m, "systemd:~/.local/share/systemd/user/backup.timer", item.ClassChanged, "")
	if _, ok := m[u+"cloud-sync.service.bak"]; ok {
		t.Error(".bak listed")
	}
	// note: the link target is absolute on the machine; under a test root it is
	// resolved inside the root, so here it shows as missing — the real-tree test covers it.
	for id := range m {
		if strings.Contains(id, tr.home) {
			t.Errorf("the home path leaks into an ID: %s", id)
		}
	}
}

func TestDanglingAndLinked(t *testing.T) {
	tr := newTree(t)
	tr.link("etc/systemd/system/multi-user.target.wants/gone.service", "/usr/lib/systemd/system/gone.service")
	tr.write("opt/app/app.service", "[Service]\n")
	tr.link("etc/systemd/system/app.service", "/opt/app/app.service")

	m, _ := tr.collect(past)
	g := want(t, m, sys+"multi-user.target.wants/gone.service", item.ClassChanged, "")
	if g.Meta["missing"] != "1" {
		t.Errorf("dangling: %v", g.Meta)
	}
	a := want(t, m, sys+"app.service", item.ClassChanged, "")
	if a.Meta["linked"] != "/opt/app/app.service" {
		t.Errorf("linked: %v", a.Meta)
	}
	f := want(t, m, "systemd:/opt/app/app.service", item.ClassChanged, "")
	if f.Kind != KindFile || !strings.HasPrefix(f.Value, "sha256:") {
		t.Errorf("linked file: %+v", f)
	}
}

func TestNotAvailable(t *testing.T) {
	tr := newTree(t)
	if err := os.RemoveAll(tr.abs("var/lib/systemd/deb-systemd-helper-enabled")); err != nil {
		t.Fatal(err)
	}
	if _, r := tr.collect(past); r.Available || !strings.Contains(r.Error, "deb-systemd-helper") {
		t.Errorf("missing dsh records must make the collector unavailable: %+v", r)
	}
	if r := Collect(Options{Root: t.TempDir()}); r.Available {
		t.Error("no /etc/systemd/system: not available")
	}
}

func TestUnreadableDir(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	tr := newTree(t)
	tr.mkdir("etc/systemd/system/secret.service.d")
	if err := os.Chmod(tr.abs("etc/systemd/system/secret.service.d"), 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(tr.abs("etc/systemd/system/secret.service.d"), 0o755)
	m, r := tr.collect(past)
	if !r.Available {
		t.Fatal(r.Error)
	}
	d := want(t, m, sys+"secret.service.d", item.ClassUnknown, "")
	if d.Kind != KindDir || d.State != item.StateUnreadable {
		t.Errorf("unreadable dir: %+v", d)
	}
}

func TestGlobalUserScope(t *testing.T) {
	tr := newTree(t)
	tr.write("usr/lib/systemd/user/pipewire.service", "[Unit]\n")
	tr.write("usr/lib/systemd/user/reporter.path", "[Unit]\n")
	tr.link("etc/systemd/user/default.target.wants/pipewire.service", "/usr/lib/systemd/user/pipewire.service")
	tr.write("var/lib/systemd/deb-systemd-user-helper-enabled/default.target.wants/pipewire.service", "")
	tr.write("var/lib/systemd/deb-systemd-user-helper-enabled/default.target.wants/reporter.path", "")
	tr.write("usr/lib/systemd/user/helper.service", "[Unit]\n")
	tr.link("etc/xdg/systemd/user/default.target.wants/helper.service", "/usr/lib/systemd/user/helper.service")

	m, _ := tr.collect(past)
	u := "systemd:/etc/systemd/user/"
	want(t, m, u+"default.target.wants/pipewire.service", item.ClassGenerated, ReasonPackage)
	off := want(t, m, u+"default.target.wants/reporter.path", item.ClassChanged, "")
	if off.State != item.StateAbsent || off.Meta["scope"] != ScopeGlobalUser {
		t.Errorf("global user turned off: %+v", off)
	}
	want(t, m, "systemd:/etc/xdg/systemd/user/default.target.wants/helper.service", item.ClassChanged, "")
}

// On Ubuntu /etc/xdg/systemd/user is a link to /etc/systemd/user: read once, with the package records.
func TestXdgUserIsALink(t *testing.T) {
	tr := newTree(t)
	tr.write("usr/lib/systemd/user/pipewire.service", "[Unit]\n")
	tr.link("etc/systemd/user/default.target.wants/pipewire.service", "/usr/lib/systemd/user/pipewire.service")
	tr.write("var/lib/systemd/deb-systemd-user-helper-enabled/default.target.wants/pipewire.service", "")
	tr.mkdir("etc/xdg/systemd")
	tr.link("etc/xdg/systemd/user", "../../systemd/user")

	m, _ := tr.collect(past)
	want(t, m, "systemd:/etc/systemd/user/default.target.wants/pipewire.service", item.ClassGenerated, ReasonPackage)
	for id := range m {
		if strings.HasPrefix(id, "systemd:/etc/xdg/") {
			t.Errorf("read twice through the xdg link: %s", id)
		}
	}
}

// deb-systemd-helper quirks: a multi-value Alias= is recorded as one bogus name, and a
// template without DefaultInstance gets a record systemd never turns into a link.
func TestDshQuirks(t *testing.T) {
	tr := newTree(t)
	tr.unit("multi.service")
	tr.dsh("alias-a.service alias-b.service")
	tr.write("usr/lib/systemd/system/worker@.service", "[Unit]\n")
	tr.dsh("multi-user.target.wants/worker@.service")

	m, _ := tr.collect(past)
	if len(m) != 0 {
		t.Errorf("no item expected, got %v", keys(m))
	}
}

func TestUnreadableRecords(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	tr := newTree(t)
	tr.dsh("multi-user.target.wants/x.service")
	d := tr.abs("var/lib/systemd/deb-systemd-helper-enabled/multi-user.target.wants")
	if err := os.Chmod(d, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(d, 0o755)
	if _, r := tr.collect(past); r.Available || !strings.Contains(r.Error, "not readable") {
		t.Errorf("unreadable records must make the collector unavailable: %+v", r)
	}
}

func TestHomeNotInValues(t *testing.T) {
	tr := newTree(t)
	tr.write("~/.config/systemd/user/sync.service", "[Service]\n")
	tr.link("~/.config/systemd/user/default.target.wants/sync.service", filepath.Join(tr.home, ".config/systemd/user/sync.service"))
	cfg := t.TempDir() // $XDG_CONFIG_HOME elsewhere
	if err := os.MkdirAll(filepath.Join(cfg, "systemd/user"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := Collect(Options{Root: tr.root, Home: tr.home, Boundary: past})
	for _, it := range r.Items {
		if strings.Contains(it.Value, tr.home) || strings.Contains(it.ID, tr.home) {
			t.Errorf("home path in %s = %s", it.ID, it.Value)
		}
	}
	// with $XDG_CONFIG_HOME set, ~/.config/systemd/user is not read
	r = Collect(Options{Root: tr.root, Home: tr.home, ConfigHome: cfg, Boundary: past})
	for _, it := range r.Items {
		if strings.HasPrefix(it.ID, "systemd:~/.config/") {
			t.Errorf("read ~/.config although $XDG_CONFIG_HOME is set: %s", it.ID)
		}
	}
}
