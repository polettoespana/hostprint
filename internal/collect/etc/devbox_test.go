//go:build devbox

// Acceptance test of v0.1 on the development machine (private data, see
// devboxtest):
//
//	HOSTPRINT_DEVBOX_DATA=/abs/path go test -tags devbox -run Acceptance -v ./internal/collect/etc/
//
// It must find the post-install /etc files of the hand-kept restore list
// (etc-acceptance.txt) as "changed by you", with no hand-written ignore, and
// at most 5 other "changed" items.
package etc

import (
	"bufio"
	"os"
	"path"
	"strings"
	"testing"

	"github.com/polettoespana/hostprint/internal/devboxtest"
	"github.com/polettoespana/hostprint/internal/item"
)

// devboxAcceptance reads the private acceptance list (relative to /etc).
func devboxAcceptance(t *testing.T) []string {
	t.Helper()
	f, err := os.Open(devboxtest.Path(t, "etc-acceptance.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var list []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if l := strings.TrimSpace(sc.Text()); l != "" && !strings.HasPrefix(l, "#") {
			list = append(list, l)
		}
	}
	if err := sc.Err(); err != nil || len(list) == 0 {
		t.Fatalf("empty or unreadable acceptance list: %v", err)
	}
	return list
}

// TestDevboxCandidates checks the rules against every /etc candidate measured
// on the development machine, labelled by hand.
func TestDevboxCandidates(t *testing.T) {
	seen := checkCandidates(t, devboxtest.Path(t, "etc-candidates.txt"))
	if !seen["none/acceptance"] {
		t.Error("no acceptance lines read")
	}
}

func TestDevboxAcceptanceFilesHaveNoRule(t *testing.T) {
	for _, rel := range devboxAcceptance(t) {
		if class, reason := Classify(rel); class != "" {
			t.Errorf("acceptance file %s matched %s/%s", rel, class, reason)
		}
	}
}

func TestAcceptanceOnDevbox(t *testing.T) {
	acceptance := devboxAcceptance(t)
	b, err := FindBoundary("/")
	if err != nil {
		t.Fatal(err)
	}
	res := Collect(Options{Root: "/", Boundary: b})
	if !res.Available {
		t.Fatalf("collector unavailable: %s", res.Error)
	}
	t.Logf("install boundary: %s", b.Time)

	found := map[string]item.Item{}
	var others []item.Item
	counts := map[string]int{}
	for _, it := range res.Items {
		counts[it.Class]++
		if it.Class != item.ClassChanged {
			continue
		}
		rel := strings.TrimPrefix(it.Path(), "/etc/")
		hit := false
		for _, a := range acceptance {
			if ok, _ := path.Match(a, rel); ok || match(a, rel) {
				found[a] = it
				hit = true
			}
		}
		if !hit {
			others = append(others, it)
		}
	}
	for _, a := range acceptance {
		if it, ok := found[a]; ok {
			t.Logf("✓ %-45s %s", a, it.State)
		} else {
			t.Errorf("✗ acceptance item not found as changed: /etc/%s", a)
		}
	}
	for _, it := range others {
		t.Logf("other changed: %s (%s)", it.Path(), it.State)
	}
	if len(others) > 5 {
		t.Errorf("%d other changed items, at most 5 allowed", len(others))
	}
	t.Logf("classes: %v", counts)
}
