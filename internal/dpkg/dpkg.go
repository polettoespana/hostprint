// Package dpkg reads the package manager's own records (dpkg and ucf) without
// running any command: which paths packages own, and the pristine md5 of every
// configuration file a package manages.
package dpkg

import (
	"bufio"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Conffile is a configuration file whose pristine md5 is recorded by dpkg or ucf.
type Conffile struct {
	Path    string
	MD5     string // "" when ucf knows the file but has no hash for it
	Package string // "" when unknown (ucf hashfile without registry entry)
	Manager string // "dpkg" or "ucf"
	// Removed is true when the owning package is only in config-files state
	// (removed, configuration kept): a missing file is then not a change.
	Removed bool
}

// Records is everything read from dpkg and ucf.
type Records struct {
	Owned     map[string]bool // every path listed by a package, diverted or managed by ucf
	Conffiles []Conffile      // sorted by Path, one per path
}

// Read loads the records under root (normally "/").
func Read(root string) (*Records, error) {
	r := &Records{Owned: map[string]bool{}}
	if err := r.readLists(root); err != nil {
		return nil, err
	}
	if err := r.readDiversions(root); err != nil {
		return nil, err
	}
	byPath := map[string]Conffile{}
	if err := readStatus(filepath.Join(root, "var/lib/dpkg/status"), byPath); err != nil {
		return nil, err
	}
	if err := readUCF(root, byPath); err != nil {
		return nil, err
	}
	for p, c := range byPath {
		r.Owned[p] = true
		r.Conffiles = append(r.Conffiles, c)
	}
	sort.Slice(r.Conffiles, func(i, j int) bool { return r.Conffiles[i].Path < r.Conffiles[j].Path })
	return r, nil
}

// Busy reports whether dpkg has a pending journal (a package operation is in
// progress or was interrupted): the .list files may then be half-written.
func Busy(root string) bool {
	entries, err := os.ReadDir(filepath.Join(root, "var/lib/dpkg/updates"))
	return err == nil && len(entries) > 0
}

// readLists reads every info/*.list (including multi-arch "pkg:arch.list").
func (r *Records) readLists(root string) error {
	lists, err := filepath.Glob(filepath.Join(root, "var/lib/dpkg/info/*.list"))
	if err != nil {
		return err
	}
	if len(lists) == 0 {
		return errors.New("no dpkg .list files found (not a Debian/Ubuntu system?)")
	}
	for _, l := range lists {
		f, err := os.Open(l)
		if err != nil {
			return err
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			if p := sc.Text(); p != "" {
				r.Owned[p] = true
			}
		}
		err = sc.Err()
		f.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// readDiversions reads var/lib/dpkg/diversions: groups of three lines
// (diverted path, divert-to path, package). Both paths count as owned.
func (r *Records) readDiversions(root string) error {
	b, err := os.ReadFile(filepath.Join(root, "var/lib/dpkg/diversions"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	for i := 0; i+2 < len(lines); i += 3 {
		r.Owned[lines[i]] = true
		r.Owned[lines[i+1]] = true
	}
	return nil
}

// readStatus parses the Conffiles field of every package stanza in dpkg's
// status file. A conffile line is " <path> <md5|newconffile> [obsolete] [remove-on-upgrade]";
// it is parsed from the right because paths may contain spaces.
func readStatus(path string, out map[string]Conffile) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)

	var pkg, status string
	var pending []Conffile
	inConffiles := false
	flush := func() {
		state := statusState(status)
		if state != "not-installed" {
			for _, c := range pending {
				c.Package = pkg
				c.Removed = state == "config-files"
				if _, dup := out[c.Path]; !dup { // multi-arch: first stanza wins
					out[c.Path] = c
				}
			}
		}
		pkg, status, pending, inConffiles = "", "", nil, false
	}
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			flush()
		case strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t"):
			if inConffiles {
				if c, ok := parseConffileLine(line); ok {
					pending = append(pending, c)
				}
			}
		default:
			inConffiles = false
			name, value, _ := strings.Cut(line, ":")
			value = strings.TrimSpace(value)
			switch name {
			case "Package":
				pkg = value
			case "Status":
				status = value
			case "Conffiles":
				inConffiles = true
			}
		}
	}
	flush()
	return sc.Err()
}

// statusState returns the third word of "Status: want flag state".
func statusState(s string) string {
	f := strings.Fields(s)
	if len(f) < 3 {
		return "not-installed"
	}
	return f[2]
}

func parseConffileLine(line string) (Conffile, bool) {
	f := strings.Fields(line)
	// strip trailing flags
	for len(f) > 0 && (f[len(f)-1] == "obsolete" || f[len(f)-1] == "remove-on-upgrade") {
		if f[len(f)-1] == "obsolete" {
			return Conffile{}, false // no longer managed by the package
		}
		f = f[:len(f)-1]
	}
	if len(f) < 2 {
		return Conffile{}, false
	}
	md5 := f[len(f)-1]
	if md5 == "newconffile" { // not yet configured: nothing to compare with
		return Conffile{}, false
	}
	p := strings.Join(f[:len(f)-1], " ")
	if !strings.HasPrefix(p, "/") {
		return Conffile{}, false
	}
	return Conffile{Path: p, MD5: md5, Manager: "dpkg"}, true
}

// readUCF reads var/lib/ucf/registry ("pkg <ws> path") and var/lib/ucf/hashfile
// ("md5  path"). Some packages (ufw) use the hashfile without a registry entry,
// so the union of both counts.
func readUCF(root string, out map[string]Conffile) error {
	ucf := map[string]Conffile{}
	if err := eachLine(filepath.Join(root, "var/lib/ucf/registry"), func(f []string) {
		if len(f) >= 2 {
			p := f[len(f)-1]
			c := ucf[p]
			c.Path, c.Package, c.Manager = p, f[0], "ucf"
			ucf[p] = c
		}
	}); err != nil {
		return err
	}
	if err := eachLine(filepath.Join(root, "var/lib/ucf/hashfile"), func(f []string) {
		if len(f) >= 2 {
			p := f[len(f)-1]
			c := ucf[p]
			c.Path, c.MD5, c.Manager = p, f[0], "ucf"
			ucf[p] = c
		}
	}); err != nil {
		return err
	}
	for p, c := range ucf {
		if _, dup := out[p]; !dup {
			out[p] = c
		}
	}
	return nil
}

func eachLine(path string, fn func([]string)) error {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fn(strings.Fields(sc.Text()))
	}
	return sc.Err()
}
