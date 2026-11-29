// Package diff compares two snapshots item by item.
package diff

import (
	"sort"

	"github.com/polettoespana/hostprint/internal/item"
	"github.com/polettoespana/hostprint/internal/snapshot"
)

// Change is one item that differs between A and B.
type Change struct {
	ID string     `json:"id"`
	A  *item.Item `json:"a,omitempty"`
	B  *item.Item `json:"b,omitempty"`
}

// Result of a comparison.
type Result struct {
	Added        []Change `json:"added"`
	Removed      []Change `json:"removed"`
	Changed      []Change `json:"changed"`      // Value or State differ
	Reclassified []Change `json:"reclassified"` // only Class/Reason differ (e.g. hostprint's rules changed)
	Unknown      []Change `json:"unknown"`      // the collector was unavailable in A or B
	RulesChanged bool     `json:"rules_changed"`
	// NewCollectors did not run in A at all (older hostprint): their items are not compared.
	NewCollectors []string `json:"new_collectors,omitempty"`
}

// Empty reports whether nothing differs.
func (r Result) Empty() bool {
	return len(r.Added)+len(r.Removed)+len(r.Changed)+len(r.Reclassified)+len(r.Unknown) == 0
}

// rulesChanged reports whether the rules of a collector present in both differ.
func rulesChanged(a, b *snapshot.Snapshot) bool {
	if a.RulesVersion != b.RulesVersion {
		return true
	}
	for name, va := range a.RulesVersions {
		if vb, ok := b.RulesVersions[name]; ok && va != vb {
			return true
		}
	}
	return false
}

// Compare returns what changed from a to b.
func Compare(a, b *snapshot.Snapshot) Result {
	r := Result{
		RulesChanged: rulesChanged(a, b),
		Added:        []Change{}, Removed: []Change{}, Changed: []Change{}, Reclassified: []Change{}, Unknown: []Change{},
	}
	ia, ib := index(a), index(b)
	ids := map[string]bool{}
	for id := range ia {
		ids[id] = true
	}
	for id := range ib {
		ids[id] = true
	}
	sorted := make([]string, 0, len(ids))
	for id := range ids {
		sorted = append(sorted, id)
	}
	sort.Strings(sorted)

	newc := map[string]bool{}
	for name := range b.Collectors {
		if _, ok := a.Collectors[name]; !ok {
			newc[name] = true
			r.NewCollectors = append(r.NewCollectors, name)
		}
	}
	sort.Strings(r.NewCollectors)
	for _, id := range sorted {
		x, inA := ia[id]
		y, inB := ib[id]
		src := x.Source
		if !inA {
			src = y.Source
		}
		if newc[src] {
			continue
		}
		if !available(a, src) || !available(b, src) {
			if !inA || !inB || differs(x, y) {
				r.Unknown = append(r.Unknown, change(id, x, inA, y, inB))
			}
			continue
		}
		switch {
		case !inA:
			r.Added = append(r.Added, change(id, x, false, y, true))
		case !inB:
			r.Removed = append(r.Removed, change(id, x, true, y, false))
		case x.Value != y.Value || x.State != y.State:
			r.Changed = append(r.Changed, change(id, x, true, y, true))
		case x.Class != y.Class || x.Reason != y.Reason:
			r.Reclassified = append(r.Reclassified, change(id, x, true, y, true))
		}
	}
	return r
}

func differs(x, y item.Item) bool {
	return x.Value != y.Value || x.State != y.State || x.Class != y.Class || x.Reason != y.Reason
}

func available(s *snapshot.Snapshot, collector string) bool {
	c, ok := s.Collectors[collector]
	return ok && c.Available
}

func index(s *snapshot.Snapshot) map[string]item.Item {
	m := make(map[string]item.Item, len(s.Items))
	for _, it := range s.Items {
		m[it.ID] = it
	}
	return m
}

func change(id string, x item.Item, inA bool, y item.Item, inB bool) Change {
	c := Change{ID: id}
	if inA {
		xx := x
		c.A = &xx
	}
	if inB {
		yy := y
		c.B = &yy
	}
	return c
}
