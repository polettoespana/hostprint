package dpkg

import (
	"bufio"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Package is one entry of dpkg's status file.
type Package struct {
	Name     string
	Arch     string
	Version  string
	Priority string
	State    string // installed, config-files, half-installed, …
	Auto     bool   // Auto-Installed: 1 in apt's extended_states
}

// Installed reports whether the package is fully installed.
func (p Package) Installed() bool { return p.State == "installed" }

// Packages reads <root>/var/lib/dpkg/status and <root>/var/lib/apt/extended_states.
// Keys are "name:arch". native is the architecture of the dpkg package itself.
func Packages(root string) (pkgs map[string]Package, native string, err error) {
	pkgs = map[string]Package{}
	f, err := os.Open(filepath.Join(root, "var/lib/dpkg/status"))
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	var p Package
	flush := func() {
		if p.Name != "" {
			if p.Name == "dpkg" && p.Arch != "all" {
				native = p.Arch
			}
			pkgs[p.Name+":"+p.Arch] = p
		}
		p = Package{}
	}
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			flush()
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			continue
		}
		k, v, _ := strings.Cut(line, ":")
		v = strings.TrimSpace(v)
		switch k {
		case "Package":
			p.Name = v
		case "Architecture":
			p.Arch = v
		case "Version":
			p.Version = v
		case "Priority":
			p.Priority = v
		case "Status":
			p.State = statusState(v)
		}
	}
	flush()
	if err := sc.Err(); err != nil {
		return nil, "", err
	}
	if native == "" {
		native = "amd64"
	}
	// extended_states: stanzas Package / Architecture / Auto-Installed
	ef, err := os.Open(filepath.Join(root, "var/lib/apt/extended_states"))
	if errors.Is(err, fs.ErrNotExist) {
		return pkgs, native, nil
	}
	if err != nil {
		return nil, "", err
	}
	defer ef.Close()
	es := bufio.NewScanner(ef)
	var name, arch string
	auto := false
	eflush := func() {
		if name != "" && auto {
			key := name + ":" + arch
			if _, ok := pkgs[key]; !ok && arch == native {
				key = name + ":all" // apt writes Architecture: all packages with the native arch
			}
			if q, ok := pkgs[key]; ok { // stale entries (removed packages) are ignored
				q.Auto = true
				pkgs[key] = q
			}
		}
		name, arch, auto = "", "", false
	}
	for es.Scan() {
		line := strings.TrimSpace(es.Text())
		if line == "" {
			eflush()
			continue
		}
		k, v, _ := strings.Cut(line, ":")
		v = strings.TrimSpace(v)
		switch k {
		case "Package":
			name = v
		case "Architecture":
			arch = v
		case "Auto-Installed":
			auto = v == "1"
		}
	}
	eflush()
	return pkgs, native, es.Err()
}
