package schema

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	gv "github.com/polettoespana/hostprint/internal/gvariant"
	"github.com/polettoespana/hostprint/internal/gvdb"
)

// strinfoWords packs names like glib-compile-schemas: value word, 0xff name nul, padding, block ending in 0xff.
func strinfoWords(values []uint32, names []string) *gv.Value {
	var b []byte
	for i, n := range names {
		b = binary.LittleEndian.AppendUint32(b, values[i])
		blk := append(append([]byte{0xff}, n...), 0)
		for (len(blk)+1)%4 != 0 {
			blk = append(blk, 0)
		}
		b = append(append(b, blk...), 0xff)
	}
	var ws []*gv.Value
	for i := 0; i < len(b); i += 4 {
		ws = append(ws, gv.Uint32(binary.LittleEndian.Uint32(b[i:])))
	}
	return gv.Array("u", ws...)
}

func key(def *gv.Value, extras ...*gv.Value) []byte {
	return gv.EncodeVariant(gv.Tuple(append([]*gv.Value{def}, extras...)...))
}

func writeSchemas(t *testing.T, dir string, schemas map[string][]gvdb.In) {
	var root []gvdb.In
	for id, keys := range schemas {
		root = append(root, gvdb.In{Name: id, Parent: -1, Table: keys})
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "gschemas.compiled"), gvdb.Build(root), 0o644); err != nil {
		t.Fatal(err)
	}
}

func path(p string) gvdb.In {
	return gvdb.In{Name: ".path", Parent: -1, Value: gv.EncodeVariant(gv.String(p))}
}
func k(name string, b []byte) gvdb.In { return gvdb.In{Name: name, Parent: -1, Value: b} }

func TestKeys(t *testing.T) {
	d := t.TempDir()
	writeSchemas(t, d, map[string][]gvdb.In{
		"org.example": {
			path("/org/example/"),
			k("dyn", key(gv.Bool(false), gv.Tuple(gv.Byte('d'), gv.Array("{sv}", gv.DictEntry(gv.String("ubuntu"), gv.Variant(gv.Bool(true))))))),
			k("mode", key(gv.String("a"), gv.Tuple(gv.Byte('e'), strinfoWords([]uint32{0xffffffff, 1}, []string{"a", "bb"})))),
			k("n", key(gv.Int32(5), gv.Tuple(gv.Byte('r'), gv.Tuple(gv.Int32(0), gv.Int32(10))))),
			k("fmt", key(gv.String("24h"), gv.Tuple(gv.Byte('l'), gv.Tuple(gv.Byte('t'), gv.String("'24h'"))))),
			{Name: "child/", Parent: -1, Value: gv.EncodeVariant(gv.String("org.example.child"))},
		},
		"org.example.reloc": {k("palette", key(gv.String("Ubuntu")))},
	})
	src, probs := Load([]string{d}, nil)
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	s := src.ByID["org.example"]
	if s == nil || s.Path != "/org/example/" || len(src.ByPath["/org/example/"]) != 1 || len(src.Relocatable) != 1 {
		t.Fatalf("schemas: %+v", src)
	}
	if _, ok := s.Keys["child/"]; ok {
		t.Error("a child reference is not a key")
	}
	dyn := s.Keys["dyn"]
	if v, over := dyn.DefaultFor([]string{"ubuntu", "GNOME"}); !v.Bool || !over {
		t.Error("ubuntu override not used")
	}
	if v, over := dyn.DefaultFor([]string{"GNOME"}); v.Bool || over {
		t.Error("GNOME has no override here")
	}
	mode := s.Keys["mode"]
	if len(mode.Choices) != 2 || mode.Choices[0] != "a" || mode.Choices[1] != "bb" {
		t.Errorf("enum names (one value is -1): %q", mode.Choices)
	}
	if ok, _ := mode.Accepts(gv.String("bb")); !ok {
		t.Error("bb is a choice")
	}
	if ok, _ := mode.Accepts(gv.String("c")); ok {
		t.Error("c is not a choice")
	}
	n := s.Keys["n"]
	if ok, _ := n.Accepts(gv.Int32(11)); ok {
		t.Error("11 is out of range")
	}
	if ok, _ := n.Accepts(gv.Uint32(5)); ok {
		t.Error("wrong type must not be accepted")
	}
	if ok, _ := n.Accepts(gv.Int32(10)); !ok {
		t.Error("10 is in range")
	}
	if !s.Keys["fmt"].Localised {
		t.Error("l10n not read")
	}
	if sc, kk := src.Lookup("/org/example/n"); sc != s || kk != n {
		t.Error("lookup")
	}
}

func TestLoadPrecedence(t *testing.T) {
	base := t.TempDir()
	user, sys, ext := filepath.Join(base, "user"), filepath.Join(base, "sys"), filepath.Join(base, "ext/x@y/schemas")
	one := func(v string) map[string][]gvdb.In {
		return map[string][]gvdb.In{"org.s": {path("/org/s/"), k("k", key(gv.String(v)))}}
	}
	writeSchemas(t, user, one("user"))
	writeSchemas(t, sys, one("sys"))
	src, _ := Load([]string{user, sys}, nil)
	if d := src.ByID["org.s"].Keys["k"].Default.Str; d != "user" {
		t.Errorf("first directory must win, got %s", d)
	}
	writeSchemas(t, ext, one("ext"))
	src, _ = Load([]string{user, sys}, []string{ext})
	if d := src.ByID["org.s"].Keys["k"].Default.Str; d != "ext" {
		t.Errorf("an extension's own schema must win, got %s", d)
	}
	if len(src.ByPath["/org/s/"]) != 1 {
		t.Error("one schema per id")
	}
	// corrupt file: a problem, not a crash
	os.WriteFile(filepath.Join(sys, "gschemas.compiled"), []byte("GVariant\x00\x00\x00\x00junk"), 0o644)
	if _, probs := Load([]string{sys}, nil); len(probs) != 1 {
		t.Error("corrupt file must be reported")
	}
}

// Environment variables never change where schemas are read from.
func TestDirsIgnoreEnvironment(t *testing.T) {
	t.Setenv("GSETTINGS_SCHEMA_DIR", "/bogus")
	t.Setenv("XDG_DATA_DIRS", "/bogus")
	for _, d := range SystemDirs("/r", "/r/home/user") {
		if filepath.HasPrefix(d, "/bogus") {
			t.Errorf("environment leaked into %s", d)
		}
	}
}

// The user's copy of an extension wins over the system's copy of the same extension.
func TestUserExtensionWins(t *testing.T) {
	base := t.TempDir()
	user, sys := filepath.Join(base, "home/.local/share/gnome-shell/extensions/dock@x/schemas"), filepath.Join(base, "usr/share/gnome-shell/extensions/dock@x/schemas")
	one := func(v string) map[string][]gvdb.In {
		return map[string][]gvdb.In{"org.dock": {path("/org/dock/"), k("k", key(gv.String(v)))}}
	}
	writeSchemas(t, user, one("user"))
	writeSchemas(t, sys, one("system"))
	src, _ := Load(nil, []string{user, sys})
	if d := src.ByID["org.dock"].Keys["k"].Default.Str; d != "user" {
		t.Errorf("got %s", d)
	}
	// an extension shipping only XML is reported
	xml := filepath.Join(base, "ext2/schemas")
	os.MkdirAll(xml, 0o755)
	os.WriteFile(filepath.Join(xml, "org.e.gschema.xml"), []byte("<schemalist/>"), 0o644)
	if _, probs := Load(nil, []string{xml}); len(probs) != 1 {
		t.Errorf("XML-only extension not reported: %v", probs)
	}
}
