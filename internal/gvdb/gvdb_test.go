package gvdb

import (
	"testing"
)

func TestBuildAndParse(t *testing.T) {
	b := Build([]In{
		{Name: "/org/", Parent: -1, List: true},
		{Name: "gnome/x", Parent: 0, Value: []byte{1, 0, 'b'}},
		{Name: "schema.id", Parent: -1, Table: []In{
			{Name: ".path", Parent: -1, Value: []byte("/a/\x00\x00s")},
			{Name: "k", Parent: -1, Value: []byte{0, 0, '(', 'b', ')'}},
		}},
	})
	tb, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(tb.Entries) != 3 {
		t.Fatalf("entries: %d", len(tb.Entries))
	}
	e := tb.Get("/org/gnome/x")
	if e == nil || e.Type != TypeValue || string(e.Value) != "\x01\x00b" {
		t.Fatalf("parent chain / value: %+v", e)
	}
	if l := tb.Get("/org/"); l == nil || l.Type != TypeList {
		t.Fatal("list entry")
	}
	s := tb.Get("schema.id")
	if s == nil || s.Table == nil || s.Table.Get(".path") == nil || s.Table.Get("k") == nil {
		t.Fatal("nested table")
	}
}

func TestRejectsBadFiles(t *testing.T) {
	good := Build([]In{{Name: "/a", Parent: -1, Value: []byte{1, 0, 'b'}}})
	for _, c := range []struct {
		name string
		b    []byte
	}{
		{"empty", nil},
		{"short", good[:10]},
		{"not gvdb", append([]byte("NOTGVDB!"), good[8:]...)},
		{"big-endian", append([]byte("raVGtnai"), good[8:]...)},
	} {
		if _, err := Parse(c.b); err == nil {
			t.Errorf("%s: want an error", c.name)
		}
	}
	// every truncation: an error or a smaller table, never a panic
	for i := range good {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("truncated at %d: panic %v", i, r)
				}
			}()
			Parse(good[:i])
		}()
	}
}

func TestParentLoop(t *testing.T) {
	b := Build([]In{{Name: "a", Parent: 1, Value: []byte{1, 0, 'b'}}, {Name: "b", Parent: 0, Value: []byte{1, 0, 'b'}}})
	if _, err := Parse(b); err == nil {
		t.Error("want an error for a parent loop")
	}
}

func FuzzParse(f *testing.F) {
	f.Add(Build([]In{{Name: "/a/", Parent: -1, List: true}, {Name: "b", Parent: 0, Value: []byte{1, 0, 'b'}}, {Name: "s", Parent: -1, Table: []In{{Name: "k", Parent: -1, Value: []byte{0, 0, '(', 'b', ')'}}}}}))
	f.Fuzz(func(t *testing.T, b []byte) { Parse(b) })
}
