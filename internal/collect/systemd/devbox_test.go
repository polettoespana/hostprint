//go:build devbox

// Acceptance test of the systemd collector on the development machine (private data, see devboxtest):
//
//	HOSTPRINT_DEVBOX_DATA=/abs/path go test -tags devbox -run Devbox -v ./internal/collect/systemd/
//
// systemd-acceptance.txt in the private data lists the "changed by you" items that must be
// found (state + path, confirmed by the user on 2026-12-01); at most 5 others are allowed.
package systemd

import (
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

func TestDevboxAcceptance(t *testing.T) {
	b, err := os.ReadFile(devboxtest.Path(t, "systemd-acceptance.txt"))
	if err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	r := Collect(Options{Root: "/", Home: home, Boundary: installBoundary(t)})
	if !r.Available {
		t.Fatal(r.Error)
	}
	got := map[string]bool{}
	for _, it := range r.Items {
		if it.Class == item.ClassChanged {
			got[it.State+" "+it.Path()] = true
		}
	}
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		if !got[l] {
			t.Errorf("not found: %s", l)
		}
		delete(got, l)
	}
	var others []string
	for k := range got {
		others = append(others, k)
	}
	sort.Strings(others)
	t.Logf("other changed items: %d %v", len(others), others)
	if len(others) > 5 {
		t.Errorf("%d other changed items (at most 5): %v", len(others), others)
	}
}
