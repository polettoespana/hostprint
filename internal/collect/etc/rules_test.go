package etc

import (
	"bufio"
	"os"
	"strings"
	"testing"

	"github.com/polettoespana/hostprint/internal/item"
)

// TestFixtureCandidates checks the rules against hand-labelled candidates
// (testdata/fixtures/etc-candidates.txt): every rule's class/reason must
// appear, and the 'none' lines (files the user changed) must stay unmatched.
func TestFixtureCandidates(t *testing.T) {
	seen := checkCandidates(t, "../../../testdata/fixtures/etc-candidates.txt")
	for _, r := range rules {
		if !seen[r.class+"/"+r.reason] {
			t.Errorf("no candidate for %s/%s", r.class, r.reason)
		}
	}
	for _, k := range []string{"none/kept", "none/other"} {
		if !seen[k] {
			t.Errorf("no %s candidate", k)
		}
	}
}

// checkCandidates classifies every line of a candidates file and returns the
// class/reason pairs it saw.
func checkCandidates(t *testing.T, path string) map[string]bool {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	seen := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, " ", 3)
		if len(parts) != 3 {
			t.Fatalf("bad line %q", line)
		}
		wantClass, wantReason, rel := parts[0], parts[1], parts[2]
		seen[wantClass+"/"+wantReason] = true
		class, reason := Classify(rel)
		if wantClass == "none" {
			if class != "" {
				t.Errorf("%s: no rule should match (%s), got %s/%s", rel, wantReason, class, reason)
			}
			continue
		}
		if class != wantClass || reason != wantReason {
			t.Errorf("%s: want %s/%s, got %s/%s", rel, wantClass, wantReason, class, reason)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return seen
}

func TestEachRuleHasAMatch(t *testing.T) {
	examples := map[string]string{
		"**/*.O":                       "cups/printers.conf.O",
		"**/*-":                        "passwd-",
		"**/*.orig":                    "example/example.conf.orig",
		"**/*.bak":                     "x/y.bak",
		"**/*.old":                     "xml/catalog.old",
		"**/*~":                        "hosts~",
		"**/*.dpkg-old":                "ca-certificates.conf.dpkg-old",
		"**/*.dpkg-dist":               "a.dpkg-dist",
		"**/*.ucf-*":                   "php.ini.ucf-dist",
		"systemd/system/snap-*.mount":  `systemd/system/snap-gnome\x2d46\x2d2404-184.mount`,
		"systemd/user/snap-*.mount":    "systemd/user/snap-x-1.mount",
		"systemd/system/snap.*":        "systemd/system/snap.cups.cupsd.service",
		"systemd/user/snap.*":          "systemd/user/snap.firmware-updater.firmware-notifier.timer",
		"udev/rules.d/70-snap.*.rules": "udev/rules.d/70-snap.firefox.rules",
		"ssh/ssh_host_*":               "ssh/ssh_host_ed25519_key",
		"ssl/certs/**":                 "ssl/certs/java/cacerts",
		"dconf/db/*":                   "dconf/db/ibus",
		"xml/*.xml":                    "xml/polkitd.xml",
		"cups/ppd/*":                   "cups/ppd/HP.ppd",
		"pam.d/common-*":               "pam.d/common-auth",
		"apparmor.d/local/*":           "apparmor.d/local/mariadbd",
		".java/**":                     ".java/.systemPrefs/.system.lock",
		"texmf/**":                     "texmf/web2c/texmf.cnf",
		"libreoffice/registry/**":      "libreoffice/registry/main.xcd",
	}
	for _, r := range rules {
		ex, ok := examples[r.pattern]
		if !ok {
			ex = r.pattern // literal pattern: matches itself
		}
		if !match(r.pattern, ex) {
			t.Errorf("rule %q does not match its example %q", r.pattern, ex)
		}
	}
}

func TestMatch(t *testing.T) {
	cases := []struct {
		p, s string
		want bool
	}{
		{"**/*.O", "a.O", true},
		{"**/*.O", "a/b/c.O", true},
		{"ssl/certs/**", "ssl/certs", true},
		{"ssl/certs/**", "ssl/certsx/a", false},
		{"timezone", "timezone", true},
		{"timezone", "x/timezone", false},
		{"pam.d/common-*", "pam.d/sub/common-auth", false},
	}
	for _, c := range cases {
		if got := match(c.p, c.s); got != c.want {
			t.Errorf("match(%q,%q)=%v", c.p, c.s, got)
		}
	}
}

// keptShapes are invented files with the shapes of the ones a user changes by
// hand (a php-fpm pool, a udev rule, a unit, a generator conf, a default…):
// no rule may hide them. The devbox twin checks the real list.
var keptShapes = []string{
	"hosts", "example/local.conf", "default/example-daemon", "php/8.5/fpm/pool.d/example.conf",
	"php/8.5/fpm/conf.d/99-example.ini", "udev/rules.d/90-example.rules", "systemd/example-generator.conf",
	"systemd/system/example.service", "example-web/Examplefile", "example/local-overrides.quirks", "example.conf",
	"example/config.toml",
}

func TestKeptShapesHaveNoRule(t *testing.T) {
	for _, rel := range keptShapes {
		if class, reason := Classify(rel); class != "" {
			t.Errorf("user-changed shape %s matched %s/%s", rel, class, reason)
		}
	}
	_ = item.ClassChanged
}
