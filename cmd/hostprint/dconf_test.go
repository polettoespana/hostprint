package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gv "github.com/polettoespana/hostprint/internal/gvariant"
	"github.com/polettoespana/hostprint/internal/gvdb"
	"github.com/polettoespana/hostprint/internal/snapshot"
)

const testHome = "/home/user"

// dconfRoot adds a GNOME-like desktop to fakeRoot: schemas, a session, a user database.
func dconfRoot(t *testing.T) string {
	root := fakeRoot(t)
	key := func(def *gv.Value) []byte { return gv.EncodeVariant(gv.Tuple(def)) }
	schemas := gvdb.Build([]gvdb.In{{Name: "org.gnome.desktop.interface", Parent: -1, Table: []gvdb.In{
		{Name: ".path", Parent: -1, Value: gv.EncodeVariant(gv.String("/org/gnome/desktop/interface/"))},
		{Name: "gtk-theme", Parent: -1, Value: key(gv.String("Yaru"))},
	}}, {Name: "org.example", Parent: -1, Table: []gvdb.In{
		{Name: ".path", Parent: -1, Value: gv.EncodeVariant(gv.String("/org/example/"))},
		{Name: "window-width", Parent: -1, Value: key(gv.Int32(0))},
	}}})
	d := filepath.Join(root, "usr/share/glib-2.0/schemas")
	os.MkdirAll(d, 0o755)
	os.WriteFile(filepath.Join(d, "gschemas.compiled"), schemas, 0o644)
	os.MkdirAll(filepath.Join(root, "usr/share/wayland-sessions"), 0o755)
	os.WriteFile(filepath.Join(root, "usr/share/wayland-sessions/ubuntu.desktop"), []byte("[Desktop Entry]\nDesktopNames=ubuntu;GNOME\n"), 0o644)
	writeUserDB(t, root, "Yaru-dark", 800)
	return root
}

func writeUserDB(t *testing.T, root, theme string, width int32) {
	db := gvdb.Build([]gvdb.In{
		{Name: "/org/gnome/desktop/interface/gtk-theme", Parent: -1, Value: gv.EncodeVariant(gv.String(theme))},
		{Name: "/org/example/window-width", Parent: -1, Value: gv.EncodeVariant(gv.Int32(width))},
	})
	d := filepath.Join(root, testHome, ".config/dconf")
	os.MkdirAll(d, 0o700)
	if err := os.WriteFile(filepath.Join(d, "user"), db, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDconfScanDiffSince(t *testing.T) {
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	root := dconfRoot(t)
	args := func(a ...string) []string { return append(a, "--root", root, "--home", testHome) }

	out, err := runCmd(t, args("scan", "--details")...)
	if err != nil {
		t.Fatalf("scan: %v\n%s", err, out)
	}
	for _, want := range []string{"== Desktop settings (dconf) ==", "/org/gnome/desktop/interface/gtk-theme = 'Yaru-dark'",
		"app state (window sizes, last folders…) 1", "dconf keeps no dates", "`hostprint show dconf --all` lists them"} {
		if !strings.Contains(out, want) {
			t.Errorf("scan output lacks %q:\n%s", want, out)
		}
	}
	// an unsaved scan points to itself, never to `show` (the saved scan is another one)
	if out, _ := runCmd(t, args("scan", "--no-save", "--details")...); !strings.Contains(out, "`hostprint scan --no-save --all` lists them") || strings.Contains(out, "hostprint show") {
		t.Errorf("unsaved scan hints:\n%s", out)
	}
	// the user changes the theme; an app changes its window width
	writeUserDB(t, root, "Adwaita", 900)
	out, err = runCmd(t, args("diff")...)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "gtk-theme = 'Adwaita'") || strings.Contains(out, "window-width") || !strings.Contains(out, "(+ 1 changes to app state") {
		t.Errorf("diff must show the theme and hide the window width:\n%s", out)
	}
	if out, _ = runCmd(t, args("diff", "--all")...); !strings.Contains(out, "window-width") {
		t.Errorf("diff --all must list app state:\n%s", out)
	}
	// second scan: the change is dated between the two scans; since shows it
	if out, err = runCmd(t, args("scan")...); err != nil || strings.Contains(out, "dconf keeps no dates") {
		t.Fatalf("second scan: %v\n%s", err, out)
	}
	out, err = runCmd(t, args("since", "today")...)
	if err != nil || !strings.Contains(out, "setting /org/gnome/desktop/interface/gtk-theme = 'Adwaita'") || !strings.Contains(out, "changed between the scans of") {
		t.Errorf("since: %v\n%s", err, out)
	}

	// a change of dconf's rules version is reported
	dir := filepath.Join(data, "hostprint", "snapshots")
	files, _ := snapshot.List(dir)
	b, _ := os.ReadFile(files[len(files)-1])
	var s map[string]any
	json.Unmarshal(b, &s)
	s["rules_versions"].(map[string]any)["dconf"] = 0
	old := filepath.Join(t.TempDir(), "old.json")
	b, _ = json.Marshal(s)
	os.WriteFile(old, b, 0o600)
	out, _ = runCmd(t, args("diff", old, "--json")...)
	var r struct {
		RulesChanged bool `json:"rules_changed"`
	}
	if json.Unmarshal([]byte(out), &r); !r.RulesChanged {
		t.Errorf("rules version change not reported:\n%s", out)
	}

	// a corrupt newest snapshot does not wipe the dates
	os.WriteFile(filepath.Join(dir, "29991231T000000.000000000Z.json"), []byte("{"), 0o600)
	if prev, err := snapshot.LatestWith(dir, "dconf"); err != nil || prev == nil {
		t.Errorf("LatestWith with a corrupt snapshot: %v %v", prev, err)
	}
}

// When dconf was not available in one scan, diff says so in one line instead of listing every key.
func TestDconfUnavailableDiff(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	root := dconfRoot(t)
	if _, err := runCmd(t, "scan", "--root", root, "--home", testHome); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(root, testHome, ".config/dconf/user"))
	out, _ := runCmd(t, "diff", "--root", root, "--home", testHome)
	if !strings.Contains(out, "Desktop settings not compared") || strings.Contains(out, "dconf:/org") {
		t.Errorf("diff:\n%s", out)
	}
}
