//go:build devbox

package dpkg

import (
	"testing"

	"github.com/polettoespana/hostprint/internal/devboxtest"
)

// TestReadDevboxExcerpts reads the dpkg/ucf excerpts captured on the
// development machine (private data, see devboxtest).
func TestReadDevboxExcerpts(t *testing.T) {
	r, err := Read(rootFrom(t, devboxtest.Dir(t)))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Conffiles) == 0 || len(r.Owned) == 0 {
		t.Fatalf("nothing read: %d conffiles, %d owned", len(r.Conffiles), len(r.Owned))
	}
	ucf, removed := 0, 0
	for _, c := range r.Conffiles {
		if c.Path == "" || c.Path[0] != '/' || (c.MD5 == "" && c.Manager == "dpkg") {
			t.Errorf("bad conffile %+v", c)
		}
		if c.Manager == "ucf" {
			ucf++
		}
		if c.Removed {
			removed++
		}
	}
	if ucf == 0 || removed == 0 {
		t.Errorf("want ucf and config-files records, got ucf=%d removed=%d", ucf, removed)
	}
	if !r.Owned["/lib/x86_64-linux-gnu/libhistory.so.8.2.usr-is-merged"] {
		t.Error("diversion not owned")
	}
}
