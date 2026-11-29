//go:build devbox

// Acceptance test of the snap collector on the development machine (private data, see devboxtest):
//
//	HOSTPRINT_DEVBOX_DATA=/abs/path go test -tags devbox -run Devbox -v ./internal/collect/snap/
//
// It compares, for equality, with snap-golden.txt in the private data (confirmed by the
// user on 2026-11-29): the snaps installed and removed by the user, and the counts of the
// generated ones. Channels are not compared (they move with the store).
package snap

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/polettoespana/hostprint/internal/devboxtest"
	"github.com/polettoespana/hostprint/internal/item"
)

// boundary of the development machine: the latest mtime under /var/log/installer
// (the etc collector's rule), read here without importing it.
func installBoundary(t *testing.T) time.Time {
	var latest time.Time
	var walk func(string)
	walk = func(dir string) {
		es, _ := os.ReadDir(dir)
		for _, e := range es {
			p := dir + "/" + e.Name()
			if e.IsDir() {
				walk(p)
				continue
			}
			if fi, err := e.Info(); err == nil && fi.ModTime().After(latest) {
				latest = fi.ModTime()
			}
		}
	}
	walk("/var/log/installer")
	if latest.IsZero() {
		t.Fatal("no install date in /var/log/installer")
	}
	return latest
}

func TestDevboxGolden(t *testing.T) {
	golden := devboxtest.Path(t, "snap-golden.txt")
	r := Collect(Options{Root: "/", Boundary: installBoundary(t)})
	if !r.Available {
		t.Fatal(r.Error)
	}
	var got []string
	counts := map[string]int{}
	for _, it := range r.Items {
		switch {
		case it.Class == item.ClassChanged:
			got = append(got, it.State+" "+it.Path())
		default:
			counts[it.Reason]++
		}
	}
	sort.Strings(got)
	var keys []string
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		got = append(got, fmt.Sprintf("count %s %d", k, counts[k]))
	}
	if os.Getenv("HOSTPRINT_UPDATE_GOLDEN") == "1" {
		body := "# snaps of the development machine, confirmed by the user 2026-11-29\n" + strings.Join(got, "\n") + "\n"
		if err := os.WriteFile(golden, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			want = append(want, l)
		}
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("snaps differ from the golden list:\ngot:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestDevboxParseReal: every real snap.yaml of the development machine parses to its
// own name (top-level key, not a nested one) with a known type and confinement.
func TestDevboxParseReal(t *testing.T) {
	devboxtest.Dir(t)
	dirs, _ := os.ReadDir("/snap")
	n := 0
	for _, d := range dirs {
		if !d.IsDir() || d.Name() == "bin" {
			continue
		}
		f, err := os.Open("/snap/" + d.Name() + "/current/meta/snap.yaml")
		if err != nil {
			continue // disabled
		}
		m := parseMeta(f)
		f.Close()
		n++
		if m.Name != strings.SplitN(d.Name(), "_", 2)[0] {
			t.Errorf("%s: name %q", d.Name(), m.Name)
		}
		switch m.Type {
		case "app", "base", "snapd", "os", "core", "gadget", "kernel":
		default:
			t.Errorf("%s: type %q", d.Name(), m.Type)
		}
		if m.Confinement != "strict" && m.Confinement != "classic" && m.Confinement != "devmode" {
			t.Errorf("%s: confinement %q", d.Name(), m.Confinement)
		}
	}
	if n == 0 {
		t.Fatal("no snap.yaml read")
	}
}
