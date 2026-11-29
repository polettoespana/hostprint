package dconf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gv "github.com/polettoespana/hostprint/internal/gvariant"
	"github.com/polettoespana/hostprint/internal/gvdb"
	"github.com/polettoespana/hostprint/internal/item"
)

const home = "/home/user"

func key(def *gv.Value, extras ...*gv.Value) []byte {
	return gv.EncodeVariant(gv.Tuple(append([]*gv.Value{def}, extras...)...))
}

func ubuntu(v *gv.Value) *gv.Value {
	return gv.Tuple(gv.Byte('d'), gv.Array("{sv}", gv.DictEntry(gv.String("ubuntu"), gv.Variant(v))))
}

type schemaDef struct {
	id, path string
	keys     map[string][]byte
}

func writeSchemas(t *testing.T, dir string, defs []schemaDef) {
	var root []gvdb.In
	for _, d := range defs {
		var keys []gvdb.In
		if d.path != "" {
			keys = append(keys, gvdb.In{Name: ".path", Parent: -1, Value: gv.EncodeVariant(gv.String(d.path))})
		}
		for n, b := range d.keys {
			keys = append(keys, gvdb.In{Name: n, Parent: -1, Value: b})
		}
		root = append(root, gvdb.In{Name: d.id, Parent: -1, Table: keys})
	}
	must(t, os.MkdirAll(dir, 0o755))
	must(t, os.WriteFile(filepath.Join(dir, "gschemas.compiled"), gvdb.Build(root), 0o644))
}

func writeDB(t *testing.T, root string, values map[string]*gv.Value) {
	var in []gvdb.In
	dirs := map[string]bool{}
	for p, v := range values {
		in = append(in, gvdb.In{Name: p, Parent: -1, Value: gv.EncodeVariant(v)})
		dirs[p[:strings.LastIndexByte(p, '/')+1]] = true
	}
	for d := range dirs {
		in = append(in, gvdb.In{Name: d, Parent: -1, List: true}) // directory entries are skipped
	}
	dir := filepath.Join(root, home, ".config/dconf")
	must(t, os.MkdirAll(dir, 0o700))
	must(t, os.WriteFile(filepath.Join(dir, "user"), gvdb.Build(in), 0o600))
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func session(t *testing.T, root, name, names string) {
	d := filepath.Join(root, "usr/share/wayland-sessions")
	must(t, os.MkdirAll(d, 0o755))
	must(t, os.WriteFile(filepath.Join(d, name+".desktop"), []byte("[Desktop Entry]\nName=x\nDesktopNames="+names+"\n"), 0o644))
}

// fakeRoot builds a small Ubuntu-like system with one key for every class.
func fakeRoot(t *testing.T) string {
	root := t.TempDir()
	writeSchemas(t, filepath.Join(root, "usr/share/glib-2.0/schemas"), []schemaDef{
		{"org.gnome.mutter", "/org/gnome/mutter/", map[string][]byte{
			"dynamic-workspaces": key(gv.Bool(false), ubuntu(gv.Bool(true))),
			"edge-tiling":        key(gv.Bool(true)),
		}},
		{"org.gnome.desktop.interface", "/org/gnome/desktop/interface/", map[string][]byte{
			"gtk-theme":  key(gv.String("Yaru")),
			"icon-theme": key(gv.String("Yaru")),
		}},
		{"org.gnome.desktop.session", "/org/gnome/desktop/session/", map[string][]byte{"idle-delay": key(gv.Uint32(300))}},
		{"org.gnome.shell.extensions.tiling-assistant", "/org/gnome/shell/extensions/tiling-assistant/", map[string][]byte{
			"overridden-settings": key(gv.Array("{sv}")),
		}},
		{"org.gnome.system.proxy.http", "/system/proxy/http/", map[string][]byte{"authentication-password": key(gv.String(""))}},
		{"org.example.app", "/org/example/app/", map[string][]byte{"note": key(gv.String("")), "window-width": key(gv.Int32(0))}},
		{"org.gnome.settings-daemon.plugins.color", "/org/gnome/settings-daemon/plugins/color/", map[string][]byte{
			"night-light-last-coordinates": key(gv.Tuple(gv.Double(91), gv.Double(181))),
		}},
		{"org.gnome.Ptyxis.Profile", "", map[string][]byte{"palette": key(gv.String("Ubuntu")), "label": key(gv.String(""))}},
	})
	session(t, root, "ubuntu", "ubuntu;GNOME")
	writeDB(t, root, map[string]*gv.Value{
		"/org/gnome/mutter/dynamic-workspaces":                                  gv.Bool(false),
		"/org/gnome/mutter/edge-tiling":                                         gv.Bool(false),
		"/org/gnome/desktop/interface/gtk-theme":                                gv.String("Yaru"),
		"/org/gnome/desktop/interface/icon-theme":                               gv.String("Yaru-dark"),
		"/org/gnome/desktop/session/idle-delay":                                 gv.Int32(600),
		"/org/gnome/shell/extensions/tiling-assistant/overridden-settings":      gv.Array("{sv}", gv.DictEntry(gv.String("org.gnome.mutter.edge-tiling"), gv.Variant(gv.Maybe("b", nil)))),
		"/system/proxy/http/authentication-password":                            gv.String("hunter2"),
		"/org/example/app/note":                                                 gv.String("Authorization: Bearer abcdefghijklmnopqrstuv"),
		"/org/example/app/window-width":                                         gv.Int32(800),
		"/org/gnome/settings-daemon/plugins/color/night-light-last-coordinates": gv.Tuple(gv.Double(51.4779), gv.Double(-0.0015)), // Greenwich, not a real user location
		"/org/gnome/Ptyxis/Profiles/abc/palette":                                gv.String("Vs Code"),
		"/org/gnome/deja-dup/backend":                                           gv.String("google"),
	})
	return root
}

func collect(t *testing.T, o Options) map[string]item.Item {
	t.Helper()
	r := Collect(o)
	if !r.Available {
		t.Fatal(r.Error)
	}
	m := map[string]item.Item{}
	for _, it := range r.Items {
		m[strings.TrimPrefix(it.ID, "dconf:")] = it
	}
	return m
}

func TestClasses(t *testing.T) {
	root := fakeRoot(t)
	// a polluted environment must not change anything (on the development machine the VS Code snap sets these)
	bogus := t.TempDir()
	writeSchemas(t, bogus, []schemaDef{{"org.gnome.desktop.interface", "/org/gnome/desktop/interface/", map[string][]byte{"gtk-theme": key(gv.String("Other"))}}})
	t.Setenv("GSETTINGS_SCHEMA_DIR", bogus)
	t.Setenv("XDG_DATA_DIRS", bogus)

	m := collect(t, Options{Root: root, Home: home})
	want := map[string]string{
		"/org/gnome/mutter/dynamic-workspaces":                                  "changed/",                // differs from Ubuntu's default
		"/org/gnome/mutter/edge-tiling":                                         "tool/tiling-assistant",   // written by the extension
		"/org/gnome/desktop/interface/gtk-theme":                                "generated/default-value", // equal to the default
		"/org/gnome/desktop/interface/icon-theme":                               "changed/",
		"/org/gnome/desktop/session/idle-delay":                                 "generated/ignored-by-gnome", // int32 for a "u" key
		"/org/gnome/shell/extensions/tiling-assistant/overridden-settings":      "generated/app-state",
		"/system/proxy/http/authentication-password":                            "changed/",
		"/org/example/app/note":                                                 "changed/",
		"/org/example/app/window-width":                                         "generated/app-state",
		"/org/gnome/settings-daemon/plugins/color/night-light-last-coordinates": "generated/private",
		"/org/gnome/Ptyxis/Profiles/abc/palette":                                "changed/", // relocatable schema matched
		"/org/gnome/deja-dup/backend":                                           "generated/no-schema",
	}
	if len(m) != len(want) {
		t.Errorf("%d items, want %d", len(m), len(want))
	}
	for p, w := range want {
		it, ok := m[p]
		if !ok {
			t.Errorf("%s: missing", p)
			continue
		}
		if got := it.Class + "/" + it.Reason; got != w {
			t.Errorf("%s: %s, want %s", p, got, w)
		}
		if it.Kind != Kind || it.Source != Name || it.State != item.StatePresent {
			t.Errorf("%s: kind/source/state %s %s %s", p, it.Kind, it.Source, it.State)
		}
	}
	if v := m["/org/gnome/desktop/interface/icon-theme"]; v.Meta["value"] != "'Yaru-dark'" || v.Meta["default"] != "'Yaru'" || !strings.HasPrefix(v.Value, "sha256:") {
		t.Errorf("changed key: %+v", v)
	}
	if v := m["/org/gnome/mutter/dynamic-workspaces"]; v.Meta["default"] != "true" {
		t.Errorf("Ubuntu default expected: %+v", v.Meta)
	}
	if v := m["/org/gnome/desktop/session/idle-delay"]; !strings.Contains(v.Meta["why"], "type i") {
		t.Errorf("why: %q", v.Meta["why"])
	}
	// secrets: nothing derived from the value is kept, not even a hash
	for _, p := range []string{"/system/proxy/http/authentication-password", "/org/example/app/note"} {
		v := m[p]
		if v.Value != "secret" || v.Meta["secret"] == "" || v.Meta["value"] != "" || v.Meta["default"] != "" {
			t.Errorf("%s: secret kept: %+v", p, v)
		}
	}
	if m["/system/proxy/http/authentication-password"].Meta["secret"] != "name" || m["/org/example/app/note"].Meta["secret"] != "content" {
		t.Error("secret reasons")
	}
	// private: no value, no hash, no type
	if v := m["/org/gnome/settings-daemon/plugins/color/night-light-last-coordinates"]; v.Value != "private" || len(v.Meta) != 1 {
		t.Errorf("private key kept data: %+v", v)
	}
	// app state: hash kept (reclassification), no text
	if v := m["/org/example/app/window-width"]; !strings.HasPrefix(v.Value, "sha256:") || v.Meta["value"] != "" {
		t.Errorf("app state: %+v", v)
	}
	if v := m["/org/gnome/Ptyxis/Profiles/abc/palette"]; v.Meta["schema"] != "org.gnome.Ptyxis.Profile" {
		t.Errorf("relocatable: %+v", v.Meta)
	}
}

func TestWhen(t *testing.T) {
	root := fakeRoot(t)
	t0 := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	first := collect(t, Options{Root: root, Home: home, Now: t0})
	for p, it := range first {
		if !it.When.IsZero() || it.WhenSource != "unknown" {
			t.Errorf("%s: first scan cannot date anything: %v %s", p, it.When, it.WhenSource)
		}
	}
	// the user changes one key; a second scan
	writeDB(t, root, map[string]*gv.Value{
		"/org/gnome/desktop/interface/icon-theme": gv.String("Yaru-blue"),
		"/org/gnome/desktop/interface/gtk-theme":  gv.String("Yaru"),
	})
	prev := map[string]item.Item{}
	for _, it := range first {
		prev[it.ID] = it
	}
	t1 := t0.Add(24 * time.Hour)
	second := collect(t, Options{Root: root, Home: home, Previous: prev, PreviousAt: t0, Now: t1})
	ch := second["/org/gnome/desktop/interface/icon-theme"]
	if !ch.When.Equal(t1) || ch.WhenSource != "between-snapshots" || ch.Meta["after"] != t0.Format(time.RFC3339) {
		t.Errorf("changed key: %v %s %q", ch.When, ch.WhenSource, ch.Meta["after"])
	}
	same := second["/org/gnome/desktop/interface/gtk-theme"]
	if !same.When.IsZero() || same.WhenSource != "unknown" {
		t.Errorf("unchanged key keeps its date: %v %s", same.When, same.WhenSource)
	}
	// a third scan without changes keeps the dates of the second
	prev2 := map[string]item.Item{}
	for _, it := range second {
		prev2[it.ID] = it
	}
	third := collect(t, Options{Root: root, Home: home, Previous: prev2, PreviousAt: t1, Now: t1.Add(time.Hour)})
	if c := third["/org/gnome/desktop/interface/icon-theme"]; !c.When.Equal(t1) || c.Meta["after"] != t0.Format(time.RFC3339) {
		t.Errorf("date not kept: %v %q", c.When, c.Meta["after"])
	}
}

func TestDesktops(t *testing.T) {
	root := t.TempDir()
	if d, note := Desktops(root, "ubuntu:GNOME"); d != nil || note == "" {
		t.Error("no session file: uncertain")
	}
	session(t, root, "ubuntu", "ubuntu;GNOME")
	if d, _ := Desktops(root, ""); strings.Join(d, ":") != "ubuntu:GNOME" {
		t.Errorf("one session: %v", d)
	}
	session(t, root, "gnome", "GNOME")
	if d, note := Desktops(root, ""); d != nil || note == "" {
		t.Error("two sessions, no hint: uncertain")
	}
	if d, _ := Desktops(root, "GNOME"); strings.Join(d, ":") != "GNOME" {
		t.Errorf("two sessions, current desktop picks: %v", d)
	}
	// uncertain desktop: keys with desktop overrides are flagged
	r := fakeRoot(t)
	os.RemoveAll(filepath.Join(r, "usr/share/wayland-sessions"))
	m := collect(t, Options{Root: r, Home: home})
	if m["/org/gnome/mutter/dynamic-workspaces"].Meta["default_uncertain"] == "" {
		t.Error("default_uncertain not set")
	}
}

func TestNoDatabase(t *testing.T) {
	r := Collect(Options{Root: t.TempDir(), Home: home})
	if r.Available || r.Error == "" {
		t.Error("no database: not available, with a reason")
	}
}

func TestCorruptDatabase(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, home, ".config/dconf")
	must(t, os.MkdirAll(dir, 0o700))
	must(t, os.WriteFile(filepath.Join(dir, "user"), []byte("GVariant\x00\x00\x00\x00\x00\x00\x00\x00\x18\x00\x00\x00\xff\xff\x00\x00"), 0o600))
	if r := Collect(Options{Root: root, Home: home}); r.Available {
		t.Error("corrupt database must not be available")
	}
}

func TestRelocatableMatching(t *testing.T) {
	root := t.TempDir()
	writeSchemas(t, filepath.Join(root, "usr/share/glib-2.0/schemas"), []schemaDef{
		{"org.gnome.Ptyxis.Profile", "", map[string][]byte{"palette": key(gv.String("Ubuntu"))}},
		{"org.gnome.Terminal.Legacy.Profile", "", map[string][]byte{"palette": key(gv.Array("s"))}}, // same name, other type
		{"org.example.one", "", map[string][]byte{"name": key(gv.String(""))}},
		{"org.other.two", "", map[string][]byte{"name": key(gv.String(""))}},
		{"org.gnome.desktop.app-folders.folder", "", map[string][]byte{"name": key(gv.String("")), "apps": key(gv.Array("s"))}},
		{"org.example.fixed", "/org/example/fixed/", map[string][]byte{"k": key(gv.Bool(false))}},
	})
	session(t, root, "ubuntu", "ubuntu;GNOME")
	writeDB(t, root, map[string]*gv.Value{
		"/org/gnome/Ptyxis/Profiles/u1/palette":         gv.String("Vs Code"), // type picks Ptyxis
		"/org/example/one/x/name":                       gv.String("a"),       // two candidates, the path picks org.example.one
		"/somewhere/else/name":                          gv.String("b"),       // two candidates, no path hint → none
		"/org/gnome/desktop/app-folders/folders/f/name": gv.String("Office"),  // subset of the folder schema's keys
		"/org/example/fixed/gone":                       gv.Bool(true),        // fixed-path dir, key not in the schema
	})
	m := collect(t, Options{Root: root, Home: home})
	check := func(p, class, schema string) {
		t.Helper()
		it := m[p]
		if got := it.Class + "/" + it.Reason; got != class || it.Meta["schema"] != schema {
			t.Errorf("%s: %s schema %q, want %s %q", p, got, it.Meta["schema"], class, schema)
		}
	}
	check("/org/gnome/Ptyxis/Profiles/u1/palette", "changed/", "org.gnome.Ptyxis.Profile")
	check("/org/example/one/x/name", "changed/", "org.example.one")
	check("/somewhere/else/name", "generated/no-schema", "")
	check("/org/gnome/desktop/app-folders/folders/f/name", "changed/", "org.gnome.desktop.app-folders.folder")
	check("/org/example/fixed/gone", "generated/no-schema", "")
}

func TestNoSystemSchemas(t *testing.T) {
	root := t.TempDir()
	writeDB(t, root, map[string]*gv.Value{"/org/gnome/desktop/interface/gtk-theme": gv.String("Yaru")})
	r := Collect(Options{Root: root, Home: home})
	if r.Available || !strings.Contains(r.Error, "schemas") {
		t.Errorf("without schemas dconf must not be available (every key would look left by removed apps): %+v", r.Error)
	}
}

func TestSecretWords(t *testing.T) {
	for p, want := range map[string]string{
		"/org/x/authToken":                           "name",
		"/org/x/api_key_value":                       "",
		"/org/secret-store/foo":                      "name",
		"/org/gnome/desktop/interface/x":             "",
		"/system/proxy/http/authentication-password": "name",
	} {
		if got := secret(p, "'v'"); got != want {
			t.Errorf("%s: %q, want %q", p, got, want)
		}
	}
	if secret("/org/x/cmd", "'curl -H \"Authorization: Bearer abcdefghijklmnopqrst\"'") != "content" {
		t.Error("bearer token in a value")
	}
}

func TestFirstLogin(t *testing.T) {
	root := fakeRoot(t)
	must(t, os.MkdirAll(filepath.Join(root, "etc/default"), 0o755))
	must(t, os.WriteFile(filepath.Join(root, "etc/default/keyboard"), []byte("XKBMODEL=\"pc105\"\nXKBLAYOUT=\"it,us\"\nXKBVARIANT=\",intl\"\n"), 0o644))
	writeSchemas(t, filepath.Join(root, "usr/share/glib-2.0/schemas"), []schemaDef{
		{"org.gnome.desktop.input-sources", "/org/gnome/desktop/input-sources/", map[string][]byte{"sources": key(gv.Array("(ss)"))}},
		{"org.gnome.system.location", "/org/gnome/system/location/", map[string][]byte{"enabled": key(gv.Bool(false))}},
		{"org.gnome.desktop.app-folders", "/org/gnome/desktop/app-folders/", map[string][]byte{"folder-children": key(gv.Array("s"))}},
	})
	src := func(l ...string) *gv.Value {
		var c []*gv.Value
		for _, x := range l {
			c = append(c, gv.Tuple(gv.String("xkb"), gv.String(x)))
		}
		return gv.Array("(ss)", c...)
	}
	folders := func(extra ...string) *gv.Value {
		var c []*gv.Value
		for _, x := range append([]string{"System", "Utilities", "YaST", "Pardus"}, extra...) {
			c = append(c, gv.String(x))
		}
		return gv.Array("s", c...)
	}
	for _, tc := range []struct {
		name string
		v    *gv.Value
		path string
		want string
	}{
		{"keyboard from the system", src("it", "us+intl"), "/org/gnome/desktop/input-sources/sources", "generated/first-login"},
		{"keyboard the user added", src("it", "us+intl", "de"), "/org/gnome/desktop/input-sources/sources", "changed/"},
		{"location as set up", gv.Bool(true), "/org/gnome/system/location/enabled", "generated/first-login"},
		{"stock app folders", folders(), "/org/gnome/desktop/app-folders/folder-children", "generated/first-login"},
		{"a folder the user made", folders("54c24b45"), "/org/gnome/desktop/app-folders/folder-children", "changed/"},
	} {
		writeDB(t, root, map[string]*gv.Value{tc.path: tc.v})
		m := collect(t, Options{Root: root, Home: home})
		if it := m[tc.path]; it.Class+"/"+it.Reason != tc.want {
			t.Errorf("%s: %s/%s, want %s", tc.name, it.Class, it.Reason, tc.want)
		}
	}
}

// TestNightThemeSwitcher: color-scheme switched by the extension is "changed by an
// extension" (auto) only while the extension is really active, for both its day and
// its night value; otherwise the usual classification applies.
func TestNightThemeSwitcher(t *testing.T) {
	const uuid = "nightthemeswitcher@romainvigier.fr"
	// folder: "home" (normal), "" (deleted), "schema-only" (deleted, but its schema installed system-wide)
	build := func(t *testing.T, enabledDefault []string, folder string, db map[string]*gv.Value) string {
		root := t.TempDir()
		strs := func(ss []string) *gv.Value {
			var vs []*gv.Value
			for _, s := range ss {
				vs = append(vs, gv.String(s))
			}
			return gv.Array("s", vs...)
		}
		nts := schemaDef{"org.gnome.shell.extensions.nightthemeswitcher.color-scheme", "/org/gnome/shell/extensions/nightthemeswitcher/color-scheme/", map[string][]byte{
			"day": key(gv.String("default")), "night": key(gv.String("prefer-dark")),
		}}
		system := []schemaDef{
			{"org.gnome.desktop.interface", "/org/gnome/desktop/interface/", map[string][]byte{"color-scheme": key(gv.String("default"))}},
			{"org.gnome.shell", "/org/gnome/shell/", map[string][]byte{
				"enabled-extensions":      key(strs(enabledDefault)),
				"disabled-extensions":     key(strs(nil)),
				"disable-user-extensions": key(gv.Bool(false)),
			}},
		}
		if folder == "schema-only" {
			system = append(system, nts)
		}
		writeSchemas(t, filepath.Join(root, "usr/share/glib-2.0/schemas"), system)
		if folder == "home" {
			writeSchemas(t, filepath.Join(root, home, ".local/share/gnome-shell/extensions", uuid, "schemas"), []schemaDef{nts})
		}
		session(t, root, "ubuntu", "ubuntu;GNOME")
		writeDB(t, root, db)
		return root
	}
	enabled := gv.Array("s", gv.String("other@example.org"), gv.String(uuid))
	cs := "/org/gnome/desktop/interface/color-scheme"
	cases := []struct {
		name           string
		enabledDefault []string
		folder         string
		db             map[string]*gv.Value
		want           string // class/reason
	}{
		{"night value", nil, "home", map[string]*gv.Value{cs: gv.String("prefer-dark"), "/org/gnome/shell/enabled-extensions": enabled}, "tool/night-theme-switcher"},
		{"day value", nil, "home", map[string]*gv.Value{cs: gv.String("default"), "/org/gnome/shell/enabled-extensions": enabled}, "tool/night-theme-switcher"},
		{"custom night value", nil, "home", map[string]*gv.Value{cs: gv.String("prefer-light"), "/org/gnome/shell/enabled-extensions": enabled,
			"/org/gnome/shell/extensions/nightthemeswitcher/color-scheme/night": gv.String("prefer-light")}, "tool/night-theme-switcher"},
		{"value it never sets", nil, "home", map[string]*gv.Value{cs: gv.String("prefer-light"), "/org/gnome/shell/enabled-extensions": enabled}, "changed/"},
		{"enabled by the schema default", []string{uuid}, "home", map[string]*gv.Value{cs: gv.String("prefer-dark")}, "tool/night-theme-switcher"},
		{"not enabled", nil, "home", map[string]*gv.Value{cs: gv.String("prefer-dark")}, "changed/"},
		{"disabled", nil, "home", map[string]*gv.Value{cs: gv.String("prefer-dark"), "/org/gnome/shell/enabled-extensions": enabled,
			"/org/gnome/shell/disabled-extensions": gv.Array("s", gv.String(uuid))}, "changed/"},
		{"user extensions off", nil, "home", map[string]*gv.Value{cs: gv.String("prefer-dark"), "/org/gnome/shell/enabled-extensions": enabled,
			"/org/gnome/shell/disable-user-extensions": gv.Bool(true)}, "changed/"},
		{"folder deleted", nil, "", map[string]*gv.Value{cs: gv.String("prefer-dark"), "/org/gnome/shell/enabled-extensions": enabled}, "changed/"},
		{"folder deleted, schema left system-wide", nil, "schema-only", map[string]*gv.Value{cs: gv.String("prefer-dark"), "/org/gnome/shell/enabled-extensions": enabled}, "changed/"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := collect(t, Options{Root: build(t, c.enabledDefault, c.folder, c.db), Home: home})
			it := m[cs]
			if got := it.Class + "/" + it.Reason; got != c.want {
				t.Fatalf("color-scheme = %s, want %s", got, c.want)
			}
			if auto := it.Meta["auto"] != ""; auto != strings.HasPrefix(c.want, "tool/") {
				t.Errorf("auto = %v", auto)
			}
			if it.Meta["value"] == "" {
				t.Errorf("value not kept: %+v", it)
			}
		})
	}
}
