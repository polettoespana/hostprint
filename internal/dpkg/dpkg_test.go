package dpkg

import (
	"os"
	"path/filepath"
	"testing"
)

// fixtureRoot builds a fake root whose var/lib/dpkg and var/lib/ucf are the
// fixtures in testdata/fixtures: stock Ubuntu stanzas in the real format plus
// an invented package (example-daemon) standing in for one the user installed.
func fixtureRoot(t *testing.T) string {
	t.Helper()
	return rootFrom(t, "../../testdata/fixtures")
}

func rootFrom(t *testing.T, dir string) string {
	t.Helper()
	root := t.TempDir()
	copyDir(t, filepath.Join(dir, "dpkg"), filepath.Join(root, "var/lib/dpkg"))
	copyDir(t, filepath.Join(dir, "ucf"), filepath.Join(root, "var/lib/ucf"))
	return root
}

func copyDir(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestReadFixtures(t *testing.T) {
	r, err := Read(fixtureRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	byPath := map[string]Conffile{}
	for _, c := range r.Conffiles {
		byPath[c.Path] = c
	}

	// plain conffiles with md5
	want := map[string]string{
		"/etc/default/example-daemon": "0f1e2d3c4b5a69788796a5b4c3d2e1f0",
		"/etc/sudo.conf":              "031f8305ee0c554fb2433a949bebe9be",
		"/etc/gprofng.rc":             "e1194f90530fa9cb266131837f7f68ee", // remove-on-upgrade = normal conffile
		"/etc/example-data/data.conf": "11112222333344445555666677778888", // Architecture: all
	}
	for p, md5 := range want {
		c, ok := byPath[p]
		if !ok || c.MD5 != md5 || c.Manager != "dpkg" {
			t.Errorf("%s: got %+v, want md5 %s from dpkg", p, c, md5)
		}
	}
	if byPath["/etc/default/example-daemon"].Package != "example-daemon" {
		t.Errorf("example-daemon package not recorded: %+v", byPath["/etc/default/example-daemon"])
	}
	// newconffile (md5 slot) and obsolete are skipped
	for _, p := range []string{"/etc/gnome/defaults.list", "/etc/dbus-1/system.d/com.hp.hplip.conf"} {
		if _, ok := byPath[p]; ok {
			t.Errorf("%s should be skipped", p)
		}
	}
	// config-files package: kept but marked Removed
	if c := byPath["/etc/default/amd64-microcode"]; !c.Removed {
		t.Errorf("amd64-microcode conffile should be Removed: %+v", c)
	}
	// Description continuation lines (incl. " .") are not conffiles
	for p := range byPath {
		if p == "" || p[0] != '/' {
			t.Errorf("bad path %q", p)
		}
	}
	// ucf: registry entry with hashfile md5
	if c := byPath["/etc/chrony/chrony.conf"]; c.Manager != "ucf" || c.MD5 != "69dabfafcceff8920c71d41b783eb532" || c.Package != "chrony" {
		t.Errorf("chrony.conf ucf record wrong: %+v", c)
	}
	// ucf: hashfile only (ufw has no registry entry)
	if c := byPath["/etc/ufw/before.rules"]; c.Manager != "ucf" || c.MD5 == "" || c.Package != "" {
		t.Errorf("ufw before.rules ucf record wrong: %+v", c)
	}
	// owned: .list (incl. multi-arch name), diversions, conffiles
	for _, p := range []string{
		"/usr/bin/example-daemon",
		"/lib/x86_64-linux-gnu/libhistory.so.8.2", "/lib/x86_64-linux-gnu/libhistory.so.8.2.usr-is-merged",
		"/etc/chrony/chrony.conf", "/etc/ufw/before.rules",
	} {
		if !r.Owned[p] {
			t.Errorf("%s should be owned", p)
		}
	}
	if !r.Owned["/etc/ld.so.conf.d/x86_64-linux-gnu.conf"] {
		t.Error("multi-arch libc6:amd64.list not read")
	}
	for _, p := range []string{"/etc/example/local.conf", "/etc/hosts"} {
		if r.Owned[p] {
			t.Errorf("%s should NOT be owned", p)
		}
	}
}

func TestParseConffileLine(t *testing.T) {
	cases := []struct {
		line string
		ok   bool
		path string
	}{
		{" /etc/a b.conf 0123456789abcdef0123456789abcdef", true, "/etc/a b.conf"},
		{" /etc/x newconffile remove-on-upgrade", false, ""},
		{" /etc/x 0123 obsolete", false, ""},
		{" /etc/x 0123 remove-on-upgrade", true, "/etc/x"},
		{" This is a description line", false, ""},
	}
	for _, c := range cases {
		got, ok := parseConffileLine(c.line)
		if ok != c.ok || (ok && got.Path != c.path) {
			t.Errorf("%q: got %+v %v", c.line, got, ok)
		}
	}
}

func TestBusy(t *testing.T) {
	root := t.TempDir()
	if Busy(root) {
		t.Fatal("no updates dir = not busy")
	}
	os.MkdirAll(filepath.Join(root, "var/lib/dpkg/updates"), 0o755)
	if Busy(root) {
		t.Fatal("empty updates = not busy")
	}
	os.WriteFile(filepath.Join(root, "var/lib/dpkg/updates/0001"), []byte("x"), 0o644)
	if !Busy(root) {
		t.Fatal("pending journal = busy")
	}
}
