// Package apthistory reads apt's own transaction log (/var/log/apt/history.log
// and its rotated .gz copies) into structured transactions.
package apthistory

import (
	"bufio"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Pkg is one entry of an Install/Upgrade/Remove/Purge line: "name:arch (version[, automatic])".
type Pkg struct {
	Name    string
	Arch    string
	Version string // the last version listed ("" for a config-only purge "name ()")
	Auto    bool
}

// Tx is one apt transaction.
type Tx struct {
	// Start is Start-Date read as a wall clock with no zone (stored in UTC
	// only as a container): apt writes local time, the installer may write UTC.
	Start       time.Time
	HasEnd      bool
	Commandline string
	RequestedBy string
	Tool        string   // apt, apt-get, aptdaemon, packagekit, unattended-upgrade, other
	Sub         string   // install, remove, purge, autoremove, full-upgrade… ; for aptdaemon/packagekit the role
	Args        []string // package arguments (no options, no option values, no files)
	Files       []string // local .deb arguments
	Install     []Pkg
	Upgrade     []Pkg
	Remove      []Pkg
	Purge       []Pkg
	Reinstall   []Pkg
	Downgrade   []Pkg
	Error       string
}

// ReadRoot reads <root>/var/log/apt/history.log and history.log.*.gz, sorted by start time.
// A missing log is not an error (no history). A rotated copy that cannot be read
// is skipped and reported in Skipped (the current history.log must be readable).
func ReadRoot(root string) ([]Tx, error) {
	txs, _, err := ReadRootSkipping(root)
	return txs, err
}

// ReadRootSkipping is ReadRoot that also returns the rotated files it had to skip.
func ReadRootSkipping(root string) ([]Tx, []string, error) {
	dir := filepath.Join(root, "var/log/apt")
	files, _ := filepath.Glob(filepath.Join(dir, "history.log.*.gz"))
	files = append(files, filepath.Join(dir, "history.log"))
	var all []Tx
	var skipped []string
	for _, f := range files {
		txs, err := readFile(f)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			if strings.HasSuffix(f, ".gz") {
				skipped = append(skipped, filepath.Base(f)+": "+err.Error())
				continue
			}
			return nil, nil, err
		}
		all = append(all, txs...)
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].Start.Before(all[j].Start) })
	return all, skipped, nil
}

func readFile(p string) ([]Tx, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var r io.Reader = f
	if strings.HasSuffix(p, ".gz") {
		gz, err := gzip.NewReader(f)
		if err != nil {
			return nil, err
		}
		defer gz.Close()
		r = gz
	}
	return Parse(r)
}

// Parse reads transactions separated by blank lines. Unknown fields are ignored.
func Parse(r io.Reader) ([]Tx, error) {
	br := bufio.NewReaderSize(r, 1<<20)
	var txs []Tx
	cur := map[string]string{}
	flush := func() {
		if len(cur) == 0 {
			return
		}
		if tx, ok := build(cur); ok {
			txs = append(txs, tx)
		}
		cur = map[string]string{}
	}
	for {
		line, err := br.ReadString('\n') // no line length limit
		line = strings.TrimRight(line, "\r\n")
		if strings.TrimSpace(line) == "" {
			flush()
		} else if k, v, ok := strings.Cut(line, ": "); ok {
			cur[k] = v
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	flush()
	return txs, nil
}

func build(f map[string]string) (Tx, bool) {
	start, ok := parseTime(f["Start-Date"])
	if !ok {
		return Tx{}, false
	}
	tx := Tx{
		Start: start, HasEnd: f["End-Date"] != "", Commandline: f["Commandline"], RequestedBy: f["Requested-By"],
		Install: ParsePkgs(f["Install"]), Upgrade: ParsePkgs(f["Upgrade"]), Remove: ParsePkgs(f["Remove"]),
		Purge: ParsePkgs(f["Purge"]), Reinstall: ParsePkgs(f["Reinstall"]), Downgrade: ParsePkgs(f["Downgrade"]),
		Error: f["Error"],
	}
	tx.Tool, tx.Sub, tx.Args, tx.Files = SplitCommand(tx.Commandline)
	return tx, true
}

// parseTime reads "2026-01-12  12:00:00" (apt uses two spaces) as a wall clock.
func parseTime(s string) (time.Time, bool) {
	t, err := time.Parse("2006-01-02 15:04:05", strings.Join(strings.Fields(s), " "))
	return t, err == nil
}

// ParsePkgs parses "a:amd64 (1.0), b:all (1.0, 2.0), c:amd64 (1.0, automatic), d:amd64 ()".
func ParsePkgs(s string) []Pkg {
	var out []Pkg
	for i := 0; i < len(s); {
		for i < len(s) && (s[i] == ' ' || s[i] == ',') {
			i++
		}
		open := strings.IndexByte(s[i:], '(')
		if open < 0 {
			break
		}
		name := strings.TrimSpace(s[i : i+open])
		closeAt := strings.IndexByte(s[i+open:], ')')
		if closeAt < 0 {
			break
		}
		inside := s[i+open+1 : i+open+closeAt]
		i += open + closeAt + 1
		p := Pkg{Name: name}
		if n, a, ok := strings.Cut(name, ":"); ok {
			p.Name, p.Arch = n, a
		}
		var parts []string
		for _, x := range strings.Split(inside, ",") {
			if x = strings.TrimSpace(x); x != "" {
				parts = append(parts, x)
			}
		}
		for len(parts) > 0 && parts[len(parts)-1] == "automatic" {
			p.Auto = true
			parts = parts[:len(parts)-1]
		}
		if len(parts) > 0 {
			p.Version = parts[len(parts)-1]
		}
		if p.Name != "" {
			out = append(out, p)
		}
	}
	return out
}

// options of apt/apt-get that take a separate value
var valueOpts = map[string]bool{"-o": true, "-t": true, "-c": true, "-a": true, "--option": true,
	"--target-release": true, "--default-release": true, "--config-file": true, "--host-architecture": true}

// SplitCommand splits a Commandline into tool, subcommand, package arguments and local .deb files.
func SplitCommand(cmd string) (tool, sub string, args, files []string) {
	f := strings.Fields(cmd)
	if len(f) == 0 {
		return "other", "", nil, nil
	}
	tool = path.Base(f[0])
	switch tool {
	case "aptdaemon", "packagekit":
		for _, x := range f[1:] {
			if v, ok := strings.CutPrefix(x, "role="); ok {
				sub = strings.TrimPrefix(strings.Trim(v, `'"`), "role-")
			}
		}
		return tool, sub, nil, nil
	case "apt", "apt-get":
	default:
		if strings.HasPrefix(tool, "unattended-upgrade") {
			return "unattended-upgrade", "upgrade", nil, nil
		}
		return "other", "", nil, nil
	}
	for i := 1; i < len(f); i++ {
		x := f[i]
		if strings.HasPrefix(x, "-") {
			if valueOpts[x] {
				i++ // skip the option's value
			}
			continue
		}
		if sub == "" {
			sub = x
			continue
		}
		if IsFile(x) {
			files = append(files, x)
			continue
		}
		args = append(args, x)
	}
	return tool, sub, args, files
}

// IsFile reports whether an apt argument is a local package file.
func IsFile(a string) bool {
	return strings.HasSuffix(a, ".deb") || strings.HasPrefix(a, "./") || strings.HasPrefix(a, "/") || strings.HasPrefix(a, "~")
}

// InstallType reports whether tx is a transaction where the user asked to install something.
func (tx Tx) InstallType() bool {
	switch tx.Tool {
	case "apt", "apt-get":
		return tx.Sub == "install" || tx.Sub == "reinstall"
	case "packagekit":
		return tx.Sub == "install-packages" || tx.Sub == "install-files"
	case "aptdaemon": // GNOME tools (Language Support, Software & Updates…): their installs count (U3)
		return true
	}
	return false
}

// RemoveType reports whether tx is an explicit removal command of apt/apt-get.
func (tx Tx) RemoveType() bool {
	return (tx.Tool == "apt" || tx.Tool == "apt-get") &&
		(tx.Sub == "remove" || tx.Sub == "purge" || tx.Sub == "autoremove" || tx.Sub == "autopurge")
}

// UpgradeType reports whether tx is an upgrade run (shown as one summary line).
func (tx Tx) UpgradeType() bool {
	if len(tx.Upgrade) == 0 {
		return false
	}
	switch {
	case tx.Tool == "unattended-upgrade":
		return true
	case tx.Tool == "apt" || tx.Tool == "apt-get":
		return tx.Sub == "upgrade" || tx.Sub == "full-upgrade" || tx.Sub == "dist-upgrade"
	default: // aptdaemon / packagekit updates
		return len(tx.Install) == 0 && len(tx.Remove) == 0
	}
}

// Names returns the argument names of tx, with apt's suffixes and pins removed:
// "foo:amd64" stays, "foo/suite" → "foo", "foo=1.2" → "foo"; "foo-" is returned
// in minus (asked to be removed) and "foo+" in plus.
func (tx Tx) Names() (plain, minus []string) {
	for _, a := range tx.Args {
		if i := strings.IndexAny(a, "/="); i > 0 {
			a = a[:i]
		}
		switch {
		case strings.HasSuffix(a, "-") && tx.Sub == "install":
			minus = append(minus, strings.TrimSuffix(a, "-"))
		case strings.HasSuffix(a, "+"):
			plain = append(plain, strings.TrimSuffix(a, "+"))
		default:
			plain = append(plain, a)
		}
	}
	return plain, minus
}

// MatchArg reports whether package name (with arch) is named by argument a: exact name,
// name:arch, or a shell glob. apt patterns (?…, ~…) never match.
func MatchArg(a, name, arch string) bool {
	if a == "" || a[0] == '?' || a[0] == '~' {
		return false
	}
	n, ar, hasArch := strings.Cut(a, ":")
	if hasArch && ar != arch {
		return false
	}
	if n == name {
		return true
	}
	if strings.ContainsAny(n, "*?[") {
		ok, err := path.Match(n, name)
		return err == nil && ok
	}
	return false
}
