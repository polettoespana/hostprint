//go:build devbox

// Acceptance test of the apt collector on the development machine (private data, see devboxtest):
//
//	HOSTPRINT_DEVBOX_DATA=/abs/path go test -tags devbox -run Acceptance -v ./internal/collect/apt/
//
// It compares, for equality, with apt/golden.txt in the private data (frozen after the
// user checked the list): the exact set of packages installed and removed by the
// user, and the class of every package of the hand-kept restore list.
package apt

import (
	"bufio"
	"github.com/polettoespana/hostprint/internal/devboxtest"
	"os"
	"os/exec"
	"sort"
	"strings"
	"testing"

	"github.com/polettoespana/hostprint/internal/collect/etc"
	"github.com/polettoespana/hostprint/internal/item"
)

func TestAcceptanceOnDevbox(t *testing.T) {
	b, err := etc.FindBoundary("/")
	if err != nil {
		t.Fatal(err)
	}
	r := Collect(Options{Root: "/", Boundary: b.Time})
	if !r.Available {
		t.Fatal(r.Error)
	}
	got := map[string]string{} // name → tag
	for _, it := range r.Items {
		n := it.ID[len("apt:"):]
		switch {
		case it.Class == item.ClassChanged && it.State == item.StatePresent:
			got[n] = "installed"
		case it.Class == item.ClassChanged && it.State == item.StateAbsent:
			got[n] = "removed"
		default:
			got[n] = it.Class + "/" + it.Reason
		}
	}
	want := map[string]string{}
	f, err := os.Open(devboxtest.Path(t, "apt", "golden.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		tag, name, _ := strings.Cut(line, " ")
		want[name] = tag
	}
	var errs []string
	for name, tag := range want {
		if got[name] != tag {
			errs = append(errs, "want "+tag+" "+name+", got "+orNone(got[name]))
		}
	}
	for name, tag := range got { // nothing extra among installed/removed
		if (tag == "installed" || tag == "removed") && want[name] != tag {
			errs = append(errs, "unexpected "+tag+" "+name)
		}
		if tag == item.ClassUnknown+"/" {
			errs = append(errs, "unexpected unknown "+name)
		}
	}
	// independent check: the manual set must equal apt's own `apt-mark showmanual`
	// (the test may run commands; hostprint itself never does)
	out, err := exec.Command("apt-mark", "showmanual").Output()
	if err != nil {
		t.Fatal(err)
	}
	manual := map[string]bool{}
	for _, n := range strings.Fields(string(out)) {
		manual[strings.TrimSuffix(n, ":amd64")] = true
	}
	mine := map[string]bool{}
	for _, it := range r.Items {
		if it.State == item.StatePresent {
			mine[it.ID[len("apt:"):]] = true
		}
	}
	for n := range manual {
		if !mine[n] {
			errs = append(errs, "manual per apt-mark but not reported: "+n)
		}
	}
	for n := range mine {
		if !manual[n] {
			errs = append(errs, "reported as manual but apt-mark disagrees: "+n)
		}
	}
	t.Logf("manual: hostprint %d, apt-mark %d", len(mine), len(manual))
	sort.Strings(errs)
	for _, e := range errs {
		t.Error(e)
	}
	t.Logf("golden: %d entries, all equal: %v", len(want), len(errs) == 0)
}

func orNone(s string) string {
	if s == "" {
		return "(not reported)"
	}
	return s
}
