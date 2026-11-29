//go:build devbox

// Checks every key of the development machine's schemas (type and default, without a desktop and for
// Ubuntu's "ubuntu:GNOME") against GLib, captured by scripts/capture-dconf-oracle.py:
//
//	HOSTPRINT_DEVBOX_DATA=/abs/path go test -tags devbox -run Devbox -v ./internal/schema/
package schema

import (
	"bufio"
	"github.com/polettoespana/hostprint/internal/devboxtest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/polettoespana/hostprint/internal/gvariant"
)

// dconfDir is the folder of the real dconf captures (private, local only).
func dconfDir(t testing.TB) string { return devboxtest.Path(t, "dconf") + "/" }

func TestDevboxSchemasMatchGLib(t *testing.T) {
	ext, _ := filepath.Glob(dconfDir(t) + "ext/*/schemas")
	src, probs := Load([]string{dconfDir(t)}, ext)
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	for _, tc := range []struct {
		file     string
		desktops []string
	}{{"schemas-oracle.tsv", nil}, {"schemas-oracle-ubuntu.tsv", []string{"ubuntu", "GNOME"}}} {
		f, err := os.Open(dconfDir(t) + tc.file)
		if err != nil {
			t.Fatal(err)
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		n := 0
		for sc.Scan() {
			p := strings.Split(sc.Text(), "\t")
			id, path, key, typ, def := p[0], p[1], p[2], p[3], strings.ReplaceAll(strings.ReplaceAll(p[4], `\t`, "\t"), `\n`, "\n")
			s := src.ByID[id]
			if s == nil {
				t.Errorf("%s: schema missing", id)
				continue
			}
			if want := map[bool]string{true: "", false: path}[path == "-"]; s.Path != want {
				t.Errorf("%s: path %q, want %q", id, s.Path, want)
			}
			k := s.Keys[key]
			if k == nil {
				t.Errorf("%s %s: key missing", id, key)
				continue
			}
			if k.Type != typ {
				t.Errorf("%s %s: type %s, want %s", id, key, k.Type, typ)
			}
			d, _ := k.DefaultFor(tc.desktops)
			if got := gvariant.Print(d); got != def && !k.Localised {
				t.Errorf("%s %s (%s): default %s, want %s", id, key, tc.file, got, def)
			}
			if ok, why := k.Accepts(d); !ok {
				t.Errorf("%s %s: default not accepted: %s", id, key, why)
			}
			n++
		}
		f.Close()
		t.Logf("%s: %d keys compared", tc.file, n)
	}
}
