package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/polettoespana/hostprint/internal/collect/dconf"
	"github.com/polettoespana/hostprint/internal/diff"
	"github.com/polettoespana/hostprint/internal/item"
)

// fakeRoot: one hand-made file in /etc, newer than the installer logs.
func fakeRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	future := time.Now().Add(time.Hour) // see etc_test.go: ctime is always "now"
	w := func(rel, content string, mt time.Time) {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(content), 0o644)
		os.Chtimes(p, mt, mt)
	}
	w("var/log/installer/installer-journal.txt", "x", future)
	w("var/lib/dpkg/status", "", future.Add(-2*time.Hour))
	w("var/lib/dpkg/info/base.list", "/etc\n", future.Add(-2*time.Hour))
	w("etc/example/local.conf", "[ids]\n", future.Add(time.Hour))
	return root
}

func runCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := run(args, &out)
	return out.String(), err
}

func TestScanAndDiff(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	root := fakeRoot(t)

	if _, err := runCmd(t, "diff", "--root", root); err == nil || !strings.Contains(err.Error(), "hostprint scan") {
		t.Fatalf("diff with no snapshot: %v", err)
	}
	out, err := runCmd(t, "scan", "--root", root)
	if err != nil {
		t.Fatalf("scan: %v\n%s", err, out)
	}
	// the default output is the summary: one line per source, then where the scan was saved
	if !strings.Contains(out, "1 changed by you") || strings.Contains(out, "/etc/example/local.conf") ||
		!strings.Contains(out, "Saved: ") || !strings.Contains(out, "Details: hostprint show") || strings.Contains(out, "\x1b[") {
		t.Fatalf("scan summary:\n%s", out)
	}
	// the detail comes from the saved scan
	out, err = runCmd(t, "show", "etc", "--root", root)
	if err != nil || !strings.Contains(out, "Changed by you (1)") || !strings.Contains(out, "/etc/example/local.conf") ||
		strings.Contains(out, "== Packages") {
		t.Fatalf("show etc: %v\n%s", err, out)
	}
	out, err = runCmd(t, "diff", "--root", root)
	if err != nil || !strings.Contains(out, "No differences") {
		t.Fatalf("diff right after scan: %v\n%s", err, out)
	}
	// edit the file: the diff must show it changed
	p := filepath.Join(root, "etc/example/local.conf")
	os.WriteFile(p, []byte("[ids]\n*\n"), 0o644)
	os.Chtimes(p, time.Now().Add(3*time.Hour), time.Now().Add(3*time.Hour))
	out, err = runCmd(t, "diff", "--root", root, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var r diff.Result
	if err := json.Unmarshal([]byte(out), &r); err != nil || len(r.Changed) != 1 || r.Changed[0].ID != "etc:/etc/example/local.conf" {
		t.Fatalf("diff after edit: %v\n%s", err, out)
	}
	// the boundary is kept from the snapshots even if the installer logs move
	os.Chtimes(filepath.Join(root, "var/log/installer/installer-journal.txt"), time.Now().Add(10*time.Hour), time.Now().Add(10*time.Hour))
	out, _ = runCmd(t, "scan", "--root", root, "--no-save", "--details")
	if !strings.Contains(out, "kept from your last scan, from /var/log/installer") || !strings.Contains(out, "/etc/example/local.conf") {
		t.Fatalf("boundary not kept:\n%s", out)
	}
	// an unsaved scan never points to `show` (it would show the older saved scan)
	if strings.Contains(out, "hostprint show") {
		t.Fatalf("hints of an unsaved scan:\n%s", out)
	}
	out, _ = runCmd(t, "scan", "--root", root, "--no-save")
	if !strings.Contains(out, "Not saved (--no-save)") || !strings.Contains(out, "hostprint scan --no-save --details") {
		t.Fatalf("--no-save summary:\n%s", out)
	}
}

func TestUsageErrors(t *testing.T) {
	for _, args := range [][]string{{}, {"nope"}, {"scan", "extra"}, {"diff", "a", "b", "c"}, {"scan", "--install-date", "28/11"}} {
		_, err := runCmd(t, args...)
		var ee exitError
		if !errors.As(err, &ee) || ee.code != 1 {
			t.Errorf("%v: want usage error (exit 1), got %v", args, err)
		}
	}
}

// A scan whose collector failed is not saved, so the next diff still compares
// with the last good snapshot.
func TestFailedScanNotSaved(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	root := fakeRoot(t)
	if _, err := runCmd(t, "scan", "--root", root); err != nil {
		t.Fatal(err)
	}
	busy := filepath.Join(root, "var/lib/dpkg/updates/0001")
	os.MkdirAll(filepath.Dir(busy), 0o755)
	os.WriteFile(busy, []byte("x"), 0o644)
	for _, args := range [][]string{{"scan", "--root", root}, {"scan", "--root", root, "--json"}} {
		_, err := runCmd(t, args...)
		var ee exitError
		if !errors.As(err, &ee) || ee.code != 2 {
			t.Fatalf("%v: want exit 2, got %v", args, err)
		}
	}
	os.Remove(busy)
	out, err := runCmd(t, "diff", "--root", root)
	if err != nil || !strings.Contains(out, "No differences") {
		t.Fatalf("diff after a failed scan must compare with the good one: %v\n%s", err, out)
	}
	if _, err := runCmd(t, "diff", "nope"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("unknown snapshot name: %v", err)
	}
}

func TestParseSince(t *testing.T) {
	now := time.Date(2026, 11, 28, 15, 30, 0, 0, time.Local)
	ok := map[string]time.Time{
		"today":      time.Date(2026, 11, 28, 0, 0, 0, 0, time.Local),
		"yesterday":  time.Date(2026, 11, 27, 0, 0, 0, 0, time.Local),
		"7d":         now.Add(-7 * 24 * time.Hour),
		"0d":         now,
		"2026-11-05": time.Date(2026, 11, 5, 0, 0, 0, 0, time.Local),
	}
	for arg, want := range ok {
		got, err := parseSince(arg, now)
		if err != nil || !got.Equal(want) {
			t.Errorf("%s: %v %v", arg, got, err)
		}
	}
	for _, bad := range []string{"26/11", "-1d", "1.5d", "d", "week", "200000d"} {
		if _, err := parseSince(bad, now); err == nil {
			t.Errorf("%s should be rejected", bad)
		}
	}
}

// TestVersionLdflags builds the binary as a release does and checks the injected version.
func TestVersionLdflags(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary")
	}
	goBin := filepath.Join(runtime.GOROOT(), "bin", "go")
	bin := filepath.Join(t.TempDir(), "hostprint")
	build := exec.Command(goBin, "build", "-trimpath", "-ldflags", "-s -w -X main.version=9.8.7", "-o", bin, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	out, err := exec.Command(bin, "version").Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(out)); got != "hostprint 9.8.7" {
		t.Errorf("version = %q, want %q", got, "hostprint 9.8.7")
	}
}

func TestPseudoVersion(t *testing.T) {
	for v, want := range map[string]bool{
		"v0.0.0-20261129203000-abcdefabcdef":         true,
		"v0.2.1-0.20261129203000-abcdefabcdef":       true,
		"v0.2.1-0.20261129203000-abcdefabcdef+dirty": true,
		"v0.2.0":       false,
		"v0.2.0+dirty": false,
	} {
		if got := pseudoVersion.MatchString(v); got != want {
			t.Errorf("pseudoVersion(%q) = %v, want %v", v, got, want)
		}
	}
}

// TestInstallDateKept: --install-date given once is kept by later scans, with notes.
func TestInstallDateKept(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	root := fakeRoot(t)
	if _, err := runCmd(t, "scan", "--root", root); err != nil {
		t.Fatal(err)
	}
	// correct the date: a note says it changed and is kept
	out, err := runCmd(t, "scan", "--root", root, "--install-date", "2026-10-01T09:15")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Note: install date changed:") || !strings.Contains(out, "Later scans use the new one.") {
		t.Fatalf("no change note:\n%s", out)
	}
	// next scan without the flag: the corrected date, labelled
	out, _ = runCmd(t, "scan", "--root", root, "--json", "--no-save")
	var s struct {
		InstallBoundary struct {
			Time           time.Time
			Source, Origin string
		} `json:"install_boundary"`
	}
	if err := json.Unmarshal([]byte(out), &s); err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 10, 1, 9, 15, 0, 0, time.Local)
	if !s.InstallBoundary.Time.Equal(want) || s.InstallBoundary.Source != "snapshot" || s.InstallBoundary.Origin != "flag" {
		t.Fatalf("date not kept: %+v", s.InstallBoundary)
	}
	out, _ = runCmd(t, "scan", "--root", root, "--no-save")
	if !strings.Contains(out, "kept from your last scan, from --install-date") || strings.Contains(out, "install date changed") {
		t.Fatalf("label or spurious note:\n%s", out)
	}
	// the same date again: no note
	out, _ = runCmd(t, "scan", "--root", root, "--install-date", "2026-10-01T09:15", "--no-save")
	if strings.Contains(out, "install date changed") {
		t.Fatalf("note for an unchanged date:\n%s", out)
	}
	// a different date with --no-save: says it is not kept
	out, _ = runCmd(t, "scan", "--root", root, "--install-date", "2026-09-30", "--no-save")
	if !strings.Contains(out, "This scan was not saved: give --install-date again next time.") {
		t.Fatalf("no-save note missing:\n%s", out)
	}
	// diff between the first scan (installer date) and the corrected one: the note
	dir := filepath.Join(os.Getenv("XDG_DATA_HOME"), "hostprint", "snapshots")
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	if len(files) != 2 {
		t.Fatalf("want 2 saved snapshots, got %d", len(files))
	}
	out, _ = runCmd(t, "diff", files[0], files[1])
	if !strings.Contains(out, "Note: the install date changed between these scans") {
		t.Fatalf("diff note missing:\n%s", out)
	}
}

// TestInstallDateFlagDayRoundTrip: a whole-day date survives the JSON round trip
// (23:59:59.999999999) and keeps its "whole day" note in later scans.
func TestInstallDateFlagDayRoundTrip(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	root := fakeRoot(t)
	if _, err := runCmd(t, "scan", "--root", root, "--install-date", "2026-10-01"); err != nil {
		t.Fatal(err)
	}
	out, _ := runCmd(t, "scan", "--root", root, "--install-date", "2026-10-01", "--no-save")
	if strings.Contains(out, "install date changed") {
		t.Fatalf("flag-day date changed after a round trip:\n%s", out)
	}
	out, _ = runCmd(t, "scan", "--root", root, "--no-save")
	if !strings.Contains(out, "counts the whole install day") {
		t.Fatalf("flag-day note lost in later scans:\n%s", out)
	}
}

// TestAutoSwitchHidden: a setting an extension switches by itself (day/night) is
// hidden from diff unless --all, and from since; a key that becomes or stops being
// automatic is still shown.
func TestAutoSwitchHidden(t *testing.T) {
	auto := func(v string) *item.Item {
		return &item.Item{ID: "dconf:/org/gnome/desktop/interface/color-scheme", Source: dconf.Name, Class: item.ClassTool,
			Reason: "night-theme-switcher", Value: v, Meta: map[string]string{"auto": "switched day/night"}}
	}
	mine := &item.Item{ID: "dconf:/org/gnome/desktop/interface/color-scheme", Source: dconf.Name, Class: item.ClassChanged, Value: "sha256:x", Meta: map[string]string{}}
	r := diff.Result{Changed: []diff.Change{
		{ID: "day-to-night", A: auto("sha256:day"), B: auto("sha256:night")},
		{ID: "became-auto", A: mine, B: auto("sha256:night")},
	}}
	got, hidden := hideNoise(r)
	if hidden != 1 || len(got.Changed) != 1 || got.Changed[0].ID != "became-auto" {
		t.Fatalf("hidden %d, kept %+v", hidden, got.Changed)
	}
	if sinceSetting(*auto("sha256:night")) {
		t.Error("an automatic switch must not be in since")
	}
	if !sinceSetting(*mine) {
		t.Error("a change of yours must be in since")
	}
}

// TestSnapCLI: the snap block of scan, diff (a new revision is not a change, a new
// confinement is) and since (an install of yours).
func TestSnapCLI(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	root := fakeRoot(t)
	w := func(rel, content string) {
		p := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w("var/lib/snapd/seed/seed.yaml", "snaps:\n  -\n    name: example-mail\n    channel: stable/ubuntu-26.04\n")
	w("snap/example-app/1/meta/snap.yaml", "name: example-app\nversion: '1.0'\nbase: core24\napps:\n  example-app:\n    command: x\n")
	if err := os.Symlink("1", filepath.Join(root, "snap/example-app/current")); err != nil {
		t.Fatal(err)
	}
	// the snap folder is born now, after this install date
	out, err := runCmd(t, "scan", "--root", root, "--install-date", "2020-01-01T00:00")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "1 installed · 1 removed · see the note below") || !strings.Contains(out, "Note — Apps (snap): channels unknown") {
		t.Fatalf("snap summary:\n%s", out)
	}
	out, err = runCmd(t, "show", "snap")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"== Apps (snap) ==", "Installed by you (1):", "example-app", "Removed by you (they came with the system) (1):", "example-mail", "channels unknown"} {
		if !strings.Contains(out, want) {
			t.Fatalf("scan lacks %q:\n%s", want, out)
		}
	}
	// a new revision (version) is not a change
	w("snap/example-app/1/meta/snap.yaml", "name: example-app\nversion: '2.0'\nbase: core24\napps:\n  example-app:\n    command: x\n")
	out, _ = runCmd(t, "diff", "--root", root)
	if strings.Contains(out, "example-app") {
		t.Fatalf("a new version shows in diff:\n%s", out)
	}
	// a new confinement is
	w("snap/example-app/1/meta/snap.yaml", "name: example-app\nversion: '2.0'\nbase: core24\nconfinement: classic\napps:\n  example-app:\n    command: x\n")
	out, _ = runCmd(t, "diff", "--root", root)
	if !strings.Contains(out, "example-app") {
		t.Fatalf("a confinement change is missing from diff:\n%s", out)
	}
	out, _ = runCmd(t, "since", "1d", "--root", root)
	if !strings.Contains(out, "installed snap example-app") {
		t.Fatalf("since lacks the snap install:\n%s", out)
	}
}
