//go:build devbox

// Tests on the development machine and on its captured schemas (private data, see devboxtest):
//
//	HOSTPRINT_DEVBOX_DATA=/abs/path go test -tags devbox -v ./internal/collect/dconf/
package dconf

import (
	"bufio"
	"github.com/polettoespana/hostprint/internal/devboxtest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// restoreList is what the hand-kept restore list saves of dconf: subtrees,
// single keys, and a filter on key names it leaves out. Private data
// (dconf-restore-list.txt, see devboxtest).
type restoreList struct {
	dirs, keys []string
	filter     *regexp.Regexp
}

func loadRestoreList(t *testing.T) restoreList {
	t.Helper()
	b, err := os.ReadFile(devboxtest.Path(t, "dconf-restore-list.txt"))
	if err != nil {
		t.Fatal(err)
	}
	var rl restoreList
	for _, l := range strings.Split(string(b), "\n") {
		kind, v, _ := strings.Cut(strings.TrimSpace(l), " ")
		switch kind {
		case "dir":
			rl.dirs = append(rl.dirs, v)
		case "key":
			rl.keys = append(rl.keys, v)
		case "filter":
			rl.filter = regexp.MustCompile(v)
		}
	}
	if len(rl.dirs) == 0 || rl.filter == nil {
		t.Fatal("dconf-restore-list.txt: no dirs or no filter")
	}
	return rl
}

func (rl restoreList) covers(path string) bool {
	for _, k := range rl.keys {
		if strings.HasSuffix(path, k) {
			return true
		}
	}
	for _, d := range rl.dirs {
		if strings.HasPrefix(path, d) {
			return true
		}
	}
	return false
}

// No rule may hide a schema key of the restore list's subtrees, unless the restore list filters it too.
// Also lists, for every rule, the schema keys it matches (to review rules against all keys, not only the development machine's).
func TestDevboxRulesLeaveRestoreListAlone(t *testing.T) {
	rl := loadRestoreList(t)
	f, err := os.Open(devboxtest.Path(t, "dconf", "schemas-oracle-ubuntu.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	hits := map[string][]string{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		p := strings.Split(sc.Text(), "\t")
		if p[1] == "-" {
			continue
		}
		dir, key := p[1], p[2]
		for _, x := range rules {
			if x.dir.MatchString(dir) && x.key.MatchString(key) {
				hits[x.dir.String()+" "+x.key.String()] = append(hits[x.dir.String()+" "+x.key.String()], dir+key)
				if rl.covers(dir+key) && !rl.filter.MatchString(key) {
					t.Errorf("rule %s %s hides %s%s (in the restore list's subtrees)", x.dir, x.key, dir, key)
				}
			}
		}
	}
	names := make([]string, 0, len(hits))
	for n := range hits {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		t.Logf("%s → %d schema keys: %s", n, len(hits[n]), strings.Join(hits[n], " "))
	}
}

// The acceptance of design 2026-11-28-dconf-collector.md: every key of the restore list's
// subtrees that differs from the default (and that the restore list does not filter) is
// "changed" (or "tool"), and at most 20 other keys are "changed".
func TestDevboxAcceptance(t *testing.T) {
	rl := loadRestoreList(t)
	home, _ := os.UserHomeDir()
	r := Collect(Options{Root: "/", Home: home, CurrentDesktop: os.Getenv("XDG_CURRENT_DESKTOP")})
	if !r.Available {
		t.Fatal(r.Error)
	}
	others := 0
	for _, it := range r.Items {
		p := strings.TrimPrefix(it.ID, "dconf:")
		key := p[strings.LastIndexByte(p, '/')+1:]
		mine := it.Class == "changed" || it.Class == "tool"
		differs := mine || (it.Class == "generated" && it.Reason != ReasonDefault)
		switch {
		case rl.covers(p) && !rl.filter.MatchString(key) && differs && !mine && it.Reason != ReasonPrivate:
			t.Errorf("%s: in the restore list's subtrees but %s/%s", p, it.Class, it.Reason)
		case !rl.covers(p) && it.Class == "changed":
			others++
			t.Logf("other: %s = %s", p, it.Meta["value"])
		}
	}
	if others > 20 {
		t.Errorf("%d other changed keys, at most 20", others)
	}
	t.Logf("%d items, %d other changed keys, desktops %v", len(r.Items), others, r.Desktops)
}

// Fresh-user oracle (design decision D1): the database of a new account on the development machine,
// copied after its first login (dconf/fresh-user in the private data, local only: the
// night-light coordinates are real). Nothing written there was set by a user, so
// no key may come out as "changed".
func TestDevboxFreshUserHasNoChanges(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"usr/share/glib-2.0", "usr/share/wayland-sessions", "usr/share/gnome-shell", "etc/default"} {
		os.MkdirAll(filepath.Dir(filepath.Join(root, d)), 0o755)
		if err := os.Symlink("/"+d, filepath.Join(root, d)); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(devboxtest.Path(t, "dconf", "fresh-user"))
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(root, "home/user/.config/dconf"), 0o700)
	os.WriteFile(filepath.Join(root, "home/user/.config/dconf/user"), b, 0o600)
	r := Collect(Options{Root: root, Home: "/home/user"})
	if !r.Available {
		t.Fatal(r.Error)
	}
	for _, it := range r.Items {
		if it.Class == "changed" {
			t.Errorf("a new user's key counted as changed: %s = %s", it.ID, it.Meta["value"])
		}
	}
	t.Logf("%d keys in the new user's database", len(r.Items))
}

// Golden list: the keys "changed by you" (and by a tool) on the development machine, confirmed by the
// user on 2026-11-29. Paths only, no values (dconf-golden.txt in the private data).
// HOSTPRINT_WRITE_GOLDEN=1 rewrites it from the current machine.
func TestDevboxGolden(t *testing.T) {
	home, _ := os.UserHomeDir()
	r := Collect(Options{Root: "/", Home: home, CurrentDesktop: os.Getenv("XDG_CURRENT_DESKTOP")})
	if !r.Available {
		t.Fatal(r.Error)
	}
	var got []string
	for _, it := range r.Items {
		if it.Class == "changed" || it.Class == "tool" {
			got = append(got, it.Class+" "+strings.TrimPrefix(it.ID, "dconf:"))
		}
	}
	sort.Strings(got)
	golden := devboxtest.Path(t, "dconf-golden.txt")
	if os.Getenv("HOSTPRINT_WRITE_GOLDEN") == "1" {
		if err := os.WriteFile(golden, []byte("# dconf keys changed on the development machine, confirmed by the user 2026-11-29 (paths only)\n"+strings.Join(got, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{}
	for _, l := range strings.Split(string(b), "\n") {
		if l != "" && !strings.HasPrefix(l, "#") {
			want[l] = true
		}
	}
	for _, g := range got {
		if !want[g] {
			t.Errorf("not in the golden list: %s", g)
		}
		delete(want, g)
	}
	for w := range want {
		t.Errorf("in the golden list, not found: %s", w)
	}
}
