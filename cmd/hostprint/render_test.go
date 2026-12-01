package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/polettoespana/hostprint/internal/collect/dconf"
	"github.com/polettoespana/hostprint/internal/collect/systemd"
	"github.com/polettoespana/hostprint/internal/item"
	"github.com/polettoespana/hostprint/internal/snapshot"
)

func TestUseColor(t *testing.T) {
	dev, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0) // a character device, like a terminal
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	file, err := os.Create(filepath.Join(t.TempDir(), "out.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")
	if !useColor(dev) {
		t.Error("a character device should get colour")
	}
	if useColor(file) {
		t.Error("a regular file must not get colour")
	}
	var buf strings.Builder
	if useColor(&buf) {
		t.Error("a buffer must not get colour")
	}
	t.Setenv("NO_COLOR", "1")
	if useColor(dev) {
		t.Error("NO_COLOR must turn colour off")
	}
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "dumb")
	if useColor(dev) {
		t.Error("TERM=dumb must turn colour off")
	}
}

func TestShowEdges(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	// no scan yet: a message, not an error
	out, err := runCmd(t, "show")
	if err != nil || !strings.Contains(out, "No scan saved yet") {
		t.Fatalf("show with no scan: %v\n%s", err, out)
	}
	// unknown source
	if _, err := runCmd(t, "show", "flatpak"); err == nil || !strings.HasPrefix(err.Error(), "unknown source") {
		t.Errorf("unknown source: %v", err)
	}
	// --json with --details is a usage error
	if _, err := runCmd(t, "scan", "--json", "--details"); err == nil || !strings.HasPrefix(err.Error(), "usage:") {
		t.Errorf("--json --details: %v", err)
	}
	// a scan saved by an older hostprint, without some sources, and old
	dir, err := snapshot.Dir()
	if err != nil {
		t.Fatal(err)
	}
	old := &snapshot.Snapshot{
		Version: snapshot.Version, HostprintVersion: "0.3.0", CreatedAt: time.Now().Add(-72 * time.Hour).UTC(),
		InstallBoundary: snapshot.Boundary{Time: time.Now().Add(-100 * 24 * time.Hour).UTC(), Source: "installer-logs"},
		Collectors:      map[string]snapshot.Collector{"etc": {Available: true}, "apt": {Available: true}},
	}
	if err := snapshot.Save(dir, old); err != nil {
		t.Fatal(err)
	}
	out, err = runCmd(t, "show")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"3 days ago)", "Run `hostprint scan` for an up-to-date view",
		"== Services (systemd) ==\nnot in this scan (made by hostprint 0.3.0): run `hostprint scan`"} {
		if !strings.Contains(out, want) {
			t.Errorf("show of an old scan lacks %q:\n%s", want, out)
		}
	}
	out, _ = runCmd(t, "show", "systemd")
	if !strings.Contains(out, "not in this scan") || strings.Contains(out, "== Files in /etc") {
		t.Errorf("show systemd of an old scan:\n%s", out)
	}
}

// The summary counts are the default lists of `show`, for every source: services by unit,
// ⚠ only for what is listed.
func TestSummaryMatchesShow(t *testing.T) {
	now := time.Now().UTC()
	it := func(src, kind, id, class string, meta map[string]string) item.Item {
		return item.Item{Source: src, Kind: kind, ID: id, Class: class, State: item.StatePresent, Meta: meta, When: now}
	}
	s := &snapshot.Snapshot{
		CreatedAt: now, InstallBoundary: snapshot.Boundary{Time: now.Add(-time.Hour), Source: "installer-logs"},
		Collectors: map[string]snapshot.Collector{"etc": {Available: true}, "apt": {Available: true}, "snap": {Available: true},
			"systemd": {Available: true}, "dconf": {Available: true}},
		Items: []item.Item{
			it("etc", item.KindEtcFile, "etc:/etc/a", item.ClassChanged, map[string]string{"secret": "name"}),
			it("etc", item.KindEtcFile, "etc:/etc/b", item.ClassGenerated, map[string]string{"secret": "content"}), // not listed: not counted
			it("etc", item.KindEtcFile, "etc:/etc/c", item.ClassUnknown, nil),
			// one service turned on in two places: one unit
			it("systemd", systemd.KindLink, "systemd:/etc/systemd/system/multi-user.target.wants/x.service", item.ClassChanged, map[string]string{"scope": "system", "unit": "x.service"}),
			it("systemd", systemd.KindLink, "systemd:/etc/systemd/system/sockets.target.wants/x.service", item.ClassChanged, map[string]string{"scope": "system", "unit": "x.service"}),
			it("dconf", dconf.Kind, "dconf:/a/b", item.ClassChanged, nil),
		},
	}
	var sum strings.Builder
	printSummary(&sum, s, view{}, nil)
	for _, want := range []string{"1 changed by you · 1 not readable · ⚠ 1 may hold a secret", "Services (systemd)        1 turned on\n",
		"Packages (apt)            nothing changed by you"} {
		if !strings.Contains(sum.String(), want) {
			t.Errorf("summary lacks %q:\n%s", want, sum.String())
		}
	}
	var det strings.Builder
	printDetail(&det, s, "", view{saved: true})
	for _, want := range []string{"Changed by you (1):", "Not readable as this user (run with sudo later to check them) (1):", "Turned on by you (1):"} {
		if !strings.Contains(det.String(), want) {
			t.Errorf("detail lacks %q:\n%s", want, det.String())
		}
	}
	if !strings.Contains(det.String(), "== Packages (apt) ==\n\nNothing changed by you.") {
		t.Errorf("an empty source must say so:\n%s", det.String())
	}
	if strings.Count(det.String(), "⚠") != 1 {
		t.Errorf("detail ⚠ count:\n%s", det.String())
	}
}
