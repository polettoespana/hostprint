package diff

import (
	"testing"

	"github.com/polettoespana/hostprint/internal/item"
	"github.com/polettoespana/hostprint/internal/snapshot"
)

func snap(rules int, available bool, items ...item.Item) *snapshot.Snapshot {
	return &snapshot.Snapshot{
		Version: 1, RulesVersion: rules,
		Collectors: map[string]snapshot.Collector{"etc": {Available: available}},
		Items:      items,
	}
}

func it(id, value, state, class string) item.Item {
	return item.Item{ID: id, Value: value, State: state, Class: class, Source: "etc", Meta: map[string]string{"mode": value}}
}

func TestCompare(t *testing.T) {
	a := snap(1, true,
		it("etc:/etc/a", "v1", "present", "changed"),
		it("etc:/etc/b", "v1", "present", "changed"),
		it("etc:/etc/c", "v1", "present", "changed"),
		it("etc:/etc/d", "v1", "present", "changed"),
		it("etc:/etc/same", "v1", "present", "changed"),
	)
	b := snap(2, true,
		it("etc:/etc/b", "v2", "present", "changed"),   // changed value
		it("etc:/etc/c", "v1", "present", "generated"), // reclassified only
		it("etc:/etc/d", "v1", "unreadable", "unknown"),
		it("etc:/etc/e", "v1", "present", "changed"), // added
		it("etc:/etc/same", "v1", "present", "changed"),
	)
	b.Items[4].Meta["mode"] = "different" // Meta is never compared
	r := Compare(a, b)
	check := func(name string, got []Change, want ...string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s: got %d %+v, want %v", name, len(got), got, want)
		}
		for i := range want {
			if got[i].ID != want[i] {
				t.Errorf("%s[%d] = %s, want %s", name, i, got[i].ID, want[i])
			}
		}
	}
	check("added", r.Added, "etc:/etc/e")
	check("removed", r.Removed, "etc:/etc/a")
	check("changed", r.Changed, "etc:/etc/b", "etc:/etc/d")
	check("reclassified", r.Reclassified, "etc:/etc/c")
	check("unknown", r.Unknown)
	if !r.RulesChanged {
		t.Error("rules version change not reported")
	}
}

// A collector that failed in one snapshot must not make all its items look removed.
func TestUnavailableCollectorIsUnknownNotRemoved(t *testing.T) {
	a := snap(1, true, it("etc:/etc/a", "v1", "present", "changed"))
	b := snap(1, false)
	r := Compare(a, b)
	if len(r.Removed) != 0 || len(r.Unknown) != 1 {
		t.Fatalf("got %+v", r)
	}
	if !Compare(a, a).Empty() {
		t.Fatal("identical snapshots must be empty")
	}
}

// A snapshot taken before a collector existed: that collector's items are not compared.
func TestNewCollectorNotCompared(t *testing.T) {
	a := snap(1, true, it("etc:/etc/a", "v1", "present", "changed"))
	b := snap(1, true, it("etc:/etc/a", "v1", "present", "changed"),
		item.Item{ID: "apt:gh", Value: "manual", State: "present", Class: "changed", Source: "apt"})
	b.Collectors["apt"] = snapshot.Collector{Available: true}
	r := Compare(a, b)
	if !r.Empty() || len(r.NewCollectors) != 1 || r.NewCollectors[0] != "apt" {
		t.Fatalf("got %+v", r)
	}
}
