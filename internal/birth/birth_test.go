package birth

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOf(t *testing.T) {
	before := time.Now().Add(-2 * time.Second)
	d := filepath.Join(t.TempDir(), "x")
	if err := os.Mkdir(d, 0o755); err != nil {
		t.Fatal(err)
	}
	after := time.Now().Add(2 * time.Second)
	b, ok := Of(d)
	if !ok {
		t.Skip("no birth time on this system or filesystem")
	}
	if b.Before(before) || b.After(after) {
		t.Errorf("birth %v not between %v and %v", b, before, after)
	}
	// a later change does not move it
	old := time.Now().Add(-48 * time.Hour)
	os.Chtimes(d, old, old)
	if b2, _ := Of(d); !b2.Equal(b) {
		t.Errorf("birth moved with mtime: %v → %v", b, b2)
	}
	if _, ok := Of(filepath.Join(d, "missing")); ok {
		t.Error("a missing path has no birth time")
	}
}
