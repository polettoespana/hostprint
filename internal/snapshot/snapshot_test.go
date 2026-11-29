package snapshot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/polettoespana/hostprint/internal/item"
)

func TestSaveLoadLatest(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "snaps")
	if s, err := Latest(dir); s != nil || err != nil {
		t.Fatalf("empty dir: %v %v", s, err)
	}
	t1 := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	for i, at := range []time.Time{t1, t1.Add(time.Nanosecond), t1.Add(time.Hour)} {
		s := &Snapshot{Version: Version, CreatedAt: at, Host: "devbox", Items: []item.Item{{ID: "etc:/etc/x", Value: string(rune('a' + i))}}}
		if err := Save(dir, s); err != nil {
			t.Fatal(err)
		}
		info, _ := os.Stat(s.Path)
		if info.Mode().Perm() != 0o600 {
			t.Errorf("snapshot mode %o", info.Mode().Perm())
		}
	}
	os.WriteFile(filepath.Join(dir, "notes.json"), []byte("{}"), 0o600) // not a snapshot name: ignored
	files, _ := List(dir)
	if len(files) != 3 {
		t.Fatalf("want 3 distinct files (ns names), got %v", files)
	}
	if d, _ := os.Stat(dir); d.Mode().Perm() != 0o700 {
		t.Errorf("dir mode %o", d.Mode().Perm())
	}
	last, err := Latest(dir)
	if err != nil || last.Items[0].Value != "c" {
		t.Fatalf("latest: %+v %v", last, err)
	}
	first, _ := Oldest(dir)
	if first.Items[0].Value != "a" {
		t.Fatalf("oldest: %+v", first)
	}
	// no temp files left behind
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp") {
			t.Errorf("temp file left: %s", e.Name())
		}
	}
}

func TestLoadRejectsUnknownVersion(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.json")
	os.WriteFile(p, []byte(`{"version": 99}`), 0o600)
	if _, err := Load(p); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("got %v", err)
	}
}

func TestOldestWith(t *testing.T) {
	dir := t.TempDir()
	t1 := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	old := &Snapshot{Version: Version, CreatedAt: t1, Collectors: map[string]Collector{"etc": {Available: true}}}
	newer := &Snapshot{Version: Version, CreatedAt: t1.Add(time.Hour), Collectors: map[string]Collector{"etc": {Available: true}, "apt": {Available: true}}}
	Save(dir, old)
	Save(dir, newer)
	s, err := OldestWith(dir, "apt")
	if err != nil || s == nil || !s.CreatedAt.Equal(newer.CreatedAt) {
		t.Fatalf("got %+v %v", s, err)
	}
	if s, _ := OldestWith(dir, "dconf"); s != nil {
		t.Fatal("no snapshot with dconf expected")
	}
}
