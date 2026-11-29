// Package snapshot saves and loads scans as JSON files.
package snapshot

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"

	"github.com/polettoespana/hostprint/internal/item"
)

// Version of the snapshot format. Load rejects any other.
const Version = 1

// Boundary is when the install finished.
type Boundary struct {
	Time   time.Time `json:"time"`
	Source string    `json:"source"`           // where this scan took it: installer-logs | flag | flag-day | snapshot
	Origin string    `json:"origin,omitempty"` // where the date came from first: installer-logs | flag | flag-day ("" in old snapshots)
}

// Collector is the outcome of one collector in a scan.
type Collector struct {
	Available bool   `json:"available"`
	Error     string `json:"error,omitempty"`
}

// Snapshot is one scan.
type Snapshot struct {
	Version          int                  `json:"version"`
	HostprintVersion string               `json:"hostprint_version"`
	RulesVersion     int                  `json:"rules_version"`            // rules of the /etc collector (kept for older snapshots)
	RulesVersions    map[string]int       `json:"rules_versions,omitempty"` // rules version of each collector that has rules
	Host             string               `json:"host"`
	CreatedAt        time.Time            `json:"created_at"`
	InstallBoundary  Boundary             `json:"install_boundary"`
	Collectors       map[string]Collector `json:"collectors"`
	Items            []item.Item          `json:"items"`

	Path string `json:"-"` // where it was loaded from / saved to
}

// Dir returns the snapshot directory: $XDG_DATA_HOME/hostprint/snapshots,
// default ~/.local/share/hostprint/snapshots.
func Dir() (string, error) {
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(base, "hostprint", "snapshots"), nil
}

// Save writes s atomically (temp file + rename) into dir and sets s.Path.
func Save(dir string, s *Snapshot) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	name := s.CreatedAt.UTC().Format("20060102T150405.000000000Z") + ".json"
	tmp, err := os.CreateTemp(dir, ".tmp-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	final := filepath.Join(dir, name)
	if err := os.Rename(tmp.Name(), final); err != nil {
		return err
	}
	s.Path = final
	return nil
}

// Load reads one snapshot file.
func Load(path string) (*Snapshot, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s Snapshot
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if s.Version != Version {
		return nil, fmt.Errorf("%s: snapshot format version %d not supported (this hostprint reads version %d)", path, s.Version, Version)
	}
	s.Path = path
	return &s, nil
}

// nameRE is the file name Save uses; other files in the directory are ignored.
var nameRE = regexp.MustCompile(`^\d{8}T\d{6}\.\d{9}Z\.json$`)

// List returns the snapshot files in dir, oldest first.
func List(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		n := e.Name()
		if !e.IsDir() && nameRE.MatchString(n) {
			out = append(out, filepath.Join(dir, n))
		}
	}
	sort.Strings(out) // names are UTC timestamps
	return out, nil
}

// Latest loads the newest snapshot in dir, or returns (nil, nil) if there is none.
func Latest(dir string) (*Snapshot, error) {
	files, err := List(dir)
	if err != nil || len(files) == 0 {
		return nil, err
	}
	return Load(files[len(files)-1])
}

// OldestWith loads the first snapshot in dir where collector ran and was
// available, or returns (nil, nil) if there is none.
func OldestWith(dir, collector string) (*Snapshot, error) {
	files, err := List(dir)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		s, err := Load(f)
		if err != nil {
			return nil, err
		}
		if c, ok := s.Collectors[collector]; ok && c.Available {
			return s, nil
		}
	}
	return nil, nil
}

// LatestWith loads the newest snapshot in dir where collector ran and was
// available, or returns (nil, nil) if there is none.
func LatestWith(dir, collector string) (*Snapshot, error) {
	files, err := List(dir)
	if err != nil {
		return nil, err
	}
	for i := len(files) - 1; i >= 0; i-- {
		s, err := Load(files[i])
		if err != nil {
			continue // a corrupt snapshot must not wipe the dates kept in the older ones
		}
		if c, ok := s.Collectors[collector]; ok && c.Available {
			return s, nil
		}
	}
	return nil, nil
}

// LatestBoundary loads the newest readable snapshot in dir that has an install
// boundary, or returns (nil, nil) if there is none. Unreadable files are skipped.
func LatestBoundary(dir string) (*Snapshot, error) {
	files, err := List(dir)
	if err != nil {
		return nil, err
	}
	for i := len(files) - 1; i >= 0; i-- {
		s, err := Load(files[i])
		if err != nil {
			continue
		}
		if !s.InstallBoundary.Time.IsZero() {
			return s, nil
		}
	}
	return nil, nil
}

// Oldest loads the first snapshot in dir, or returns (nil, nil) if there is none.
func Oldest(dir string) (*Snapshot, error) {
	files, err := List(dir)
	if err != nil || len(files) == 0 {
		return nil, err
	}
	return Load(files[0])
}
