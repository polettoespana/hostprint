package etc

import (
	"crypto/md5"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/polettoespana/hostprint/internal/item"
)

// os.Chtimes cannot set ctime: every file a test writes has ctime = now. So the
// test boundary is put one hour in the future; "before" files then have both
// mtime and ctime before it, and "after" files get a future mtime.
var (
	t0     = time.Now().Add(time.Hour).Truncate(time.Second) // install boundary
	before = t0.Add(-2 * time.Hour)
	after  = t0.Add(24 * time.Hour)
)

type fakeRoot struct {
	t    *testing.T
	root string
}

func newFakeRoot(t *testing.T) *fakeRoot {
	r := &fakeRoot{t: t, root: t.TempDir()}
	r.write("var/log/installer/installer-journal.txt", "log", 0o644, t0)
	r.write("var/log/installer/curtin-install/conf.yaml", "x", 0o644, t0.Add(-time.Minute))
	return r
}

func (r *fakeRoot) write(rel, content string, mode os.FileMode, mtime time.Time) string {
	p := filepath.Join(r.root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
	if err := os.Chtimes(p, mtime, mtime); err != nil {
		r.t.Fatal(err)
	}
	if mode != 0o644 {
		os.Chmod(p, mode) // note: changes ctime to now (> boundary)
	}
	return p
}

func md5hex(s string) string { h := md5.Sum([]byte(s)); return hex.EncodeToString(h[:]) }

func collect(t *testing.T, r *fakeRoot) map[string]item.Item {
	t.Helper()
	res := Collect(Options{Root: r.root, Boundary: Boundary{Time: t0, Source: "test"}})
	if !res.Available {
		t.Fatalf("collector unavailable: %s", res.Error)
	}
	m := map[string]item.Item{}
	for _, it := range res.Items {
		if _, dup := m[it.ID]; dup {
			t.Errorf("duplicate id %s", it.ID)
		}
		m[it.ID] = it
	}
	return m
}

func TestFindBoundary(t *testing.T) {
	r := newFakeRoot(t)
	b, err := FindBoundary(r.root)
	if err != nil || !b.Time.Equal(t0) || b.Source != "installer-logs" {
		t.Fatalf("got %v %v", b, err)
	}
	// touching the directory itself does not move the boundary
	os.Chtimes(filepath.Join(r.root, "var/log/installer"), after, after)
	if b2, _ := FindBoundary(r.root); !b2.Time.Equal(t0) {
		t.Fatalf("directory mtime moved the boundary to %v", b2.Time)
	}
	if _, err := FindBoundary(t.TempDir()); err == nil || !strings.Contains(err.Error(), "--install-date") {
		t.Fatalf("missing installer dir must fail with a hint, got %v", err)
	}
}

func TestCollect(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission cases need a non-root user")
	}
	r := newFakeRoot(t)
	status := "Package: example-daemon\nStatus: install ok installed\nConffiles:\n" +
		" /etc/default/example-daemon " + md5hex("ORIG") + "\n" +
		" /etc/default/same " + md5hex("SAME") + "\n" +
		" /etc/default/gone " + md5hex("X") + "\n" +
		" /etc/default/old " + md5hex("ORIG") + "\n" +
		" /etc/sudoers " + md5hex("ORIG") + "\n" +
		" /etc/chrony.keys " + md5hex("ORIG") + "\n" +
		"Description: Early OOM Daemon\n /etc/not-a-conffile in a description\n\n" +
		"Package: amd64-microcode\nStatus: deinstall ok config-files\nConffiles:\n" +
		" /etc/default/amd64-microcode " + md5hex("Y") + "\n\n"
	r.write("var/lib/dpkg/status", status, 0o644, before)
	r.write("var/lib/dpkg/info/example-daemon.list", "/etc\n/etc/default\n/etc/default/example-daemon\n/etc/owned-after\n", 0o644, before)
	r.write("var/lib/ucf/registry", "php8.5-fpm \t /etc/php/8.5/fpm/php.ini\n", 0o644, before)
	r.write("var/lib/ucf/hashfile", md5hex("PHP")+"  /etc/php/8.5/fpm/php.ini\n", 0o644, before)

	r.write("etc/default/example-daemon", "EDITED", 0o644, after)    // modified conffile
	r.write("etc/default/same", "SAME", 0o644, after)                // conffile untouched
	r.write("etc/default/old", "FROM-IMAGE", 0o644, before)          // differed already at install
	r.write("etc/sudoers", "x", 0o440|0o000, after)                  // conffile, unreadable after chmod below
	os.Chmod(filepath.Join(r.root, "etc/sudoers"), 0o000)            //
	r.write("etc/chrony.keys", "k", 0o000, before)                   // unreadable but not touched since install: not reported
	r.write("etc/php/8.5/fpm/php.ini", "PHP", 0o644, after)          // ucf, untouched
	r.write("etc/owned-after", "x", 0o644, after)                    // owned non-conffile: out of v0.1
	r.write("etc/example/local.conf", "[ids]\n*\n", 0o644, after)    // hand-made
	r.write("etc/hostname", "devbox", 0o644, before)                 // from the installer
	r.write("etc/timezone", "Europe/Madrid", 0o644, after)           // first-boot rule
	r.write("etc/ufw/ufw.conf", "ENABLED=yes", 0o644, after)         // tool
	r.write("etc/netplan/90-NM-x.yaml", "psk: secret", 0o644, after) // secret by name
	r.write("etc/notes.conf", "password = hunter2\n", 0o644, after)  // secret by content
	r.write("etc/netplan/91-NM-locked.yaml", "psk: x", 0o644, after)
	os.Chmod(filepath.Join(r.root, "etc/netplan/91-NM-locked.yaml"), 0o000)
	r.write("etc/locked", "x", 0o644, after)
	os.Chmod(filepath.Join(r.root, "etc/locked"), 0o000)
	os.MkdirAll(filepath.Join(r.root, "etc/ssl/private"), 0o755)
	r.write("etc/ssl/private/k.key", "k", 0o644, after)
	os.Chmod(filepath.Join(r.root, "etc/ssl/private"), 0o000)
	defer os.Chmod(filepath.Join(r.root, "etc/ssl/private"), 0o755)
	os.Symlink("/usr/share/x", filepath.Join(r.root, "etc/link"))

	m := collect(t, r)
	get := func(id string) item.Item {
		it, ok := m[id]
		if !ok {
			t.Errorf("missing %s", id)
		}
		return it
	}

	if it := get("etc:/etc/default/example-daemon"); it.State != item.StateModified || it.Class != item.ClassChanged ||
		it.Kind != item.KindEtcConffile || !strings.HasPrefix(it.Value, "sha256:") || it.Meta["package"] != "example-daemon" {
		t.Errorf("example-daemon: %+v", it)
	}
	if it := get("etc:/etc/default/gone"); it.State != item.StateAbsent || it.Class != item.ClassChanged {
		t.Errorf("gone: %+v", it)
	}
	if it := get("etc:/etc/default/old"); it.Class != item.ClassGenerated || it.Reason != "install" {
		t.Errorf("old: %+v", it)
	}
	if it := get("etc:/etc/sudoers"); it.State != item.StateUnreadable || it.Class != item.ClassUnknown || it.Value == "" {
		t.Errorf("sudoers: %+v", it)
	}
	if it := get("etc:/etc/example/local.conf"); it.Class != item.ClassChanged || it.Kind != item.KindEtcFile ||
		!strings.HasPrefix(it.Value, "sha256:") || !it.When.Equal(after) {
		t.Errorf("example/local.conf: %+v", it)
	}
	if it := get("etc:/etc/timezone"); it.Class != item.ClassGenerated || it.Reason != "first-boot" {
		t.Errorf("timezone: %+v", it)
	}
	if it := get("etc:/etc/ufw/ufw.conf"); it.Class != item.ClassTool || it.Reason != "ufw" {
		t.Errorf("ufw.conf: %+v", it)
	}
	for _, id := range []string{"etc:/etc/netplan/90-NM-x.yaml", "etc:/etc/notes.conf"} {
		if it := get(id); it.Meta["secret"] == "" || !strings.HasPrefix(it.Value, "meta:") {
			t.Errorf("%s must be secret with no hash: %+v", id, it)
		}
	}
	if it := get("etc:/etc/netplan/91-NM-locked.yaml"); it.Meta["secret"] == "" || it.State != item.StateUnreadable {
		t.Errorf("unreadable secret-named file must carry ⚠: %+v", it)
	}
	if it := get("etc:/etc/locked"); it.State != item.StateUnreadable || it.Class != item.ClassUnknown {
		t.Errorf("locked: %+v", it)
	}
	if it := get("etc:/etc/ssl/private"); it.Kind != item.KindEtcDir || it.Class != item.ClassUnknown {
		t.Errorf("ssl/private: %+v", it)
	}
	for _, id := range []string{
		"etc:/etc/default/same", "etc:/etc/php/8.5/fpm/php.ini", "etc:/etc/owned-after", "etc:/etc/hostname",
		"etc:/etc/link", "etc:/etc/default/amd64-microcode", "etc:/etc/chrony.keys", "etc:/etc/not-a-conffile",
	} {
		if it, ok := m[id]; ok {
			t.Errorf("%s must not be reported: %+v", id, it)
		}
	}
	for _, it := range m {
		if it.Meta["secret"] != "" && strings.HasPrefix(it.Value, "sha256:") {
			t.Errorf("secret item with a content hash: %s", it.ID)
		}
	}
}

// A file copied with cp -p keeps an old mtime but gets a new ctime: it is a candidate.
func TestCtimeOnly(t *testing.T) {
	r := newFakeRoot(t)
	r.write("var/lib/dpkg/status", "", 0o644, before)
	r.write("var/lib/dpkg/info/base.list", "/etc\n", 0o644, before)
	old := time.Now().Add(-48 * time.Hour)
	r.write("etc/copied-p", "kept old mtime", 0o644, old)
	r.write("etc/untouched", "x", 0o644, old)
	boundary := time.Now().Add(-time.Minute) // after the old mtime, before the new ctime
	res := Collect(Options{Root: r.root, Boundary: Boundary{Time: boundary}})
	found := false
	for _, it := range res.Items {
		if it.ID == "etc:/etc/copied-p" && it.Class == item.ClassChanged {
			found = true
		}
	}
	if !found {
		t.Fatalf("cp -p file not found: %+v", res)
	}
}

func TestBusyMeansUnavailable(t *testing.T) {
	r := newFakeRoot(t)
	r.write("var/lib/dpkg/updates/0001", "x", 0o644, after)
	res := Collect(Options{Root: r.root, Boundary: Boundary{Time: t0}})
	if res.Available || !strings.Contains(res.Error, "busy") {
		t.Fatalf("got %+v", res)
	}
}
