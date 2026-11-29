//go:build devbox

// Package devboxtest gives the devbox-tagged tests the folder with the real
// captures of the development machine. The data is private and lives outside
// this repo: point HOSTPRINT_DEVBOX_DATA at it (absolute path).
//
//	HOSTPRINT_DEVBOX_DATA=/abs/path go test -count=1 -tags devbox ./...
package devboxtest

import (
	"os"
	"path/filepath"
	"testing"
)

// Env is the variable that names the private data folder.
const Env = "HOSTPRINT_DEVBOX_DATA"

// Dir returns the private data folder. It fails the test (never skips) when
// the variable is missing, relative or not a directory: a devbox run without
// its data must not look green.
func Dir(t testing.TB) string {
	t.Helper()
	d := os.Getenv(Env)
	if d == "" {
		t.Fatalf("%s is not set: the devbox tests need the private data folder", Env)
	}
	if !filepath.IsAbs(d) {
		t.Fatalf("%s must be an absolute path", Env)
	}
	if fi, err := os.Stat(d); err != nil || !fi.IsDir() {
		t.Fatalf("%s is not a readable directory: %v", Env, err)
	}
	return d
}

// Path joins elem to the private data folder.
func Path(t testing.TB, elem ...string) string {
	t.Helper()
	return filepath.Join(append([]string{Dir(t)}, elem...)...)
}
