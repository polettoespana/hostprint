// Package systemd finds the services you turned on, turned off or masked, and the
// unit files and drop-ins you added, compared to the install. It reads only files:
// the links under /etc/systemd and your ~/.config/systemd/user, deb-systemd-helper's
// records of what the packages turned on, the preset files and the install date.
// It never runs systemctl and never asks systemd over D-Bus: what is configured on
// disk is what a new machine needs; whether a service is running right now is not
// looked at.
package systemd

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/polettoespana/hostprint/internal/dpkg"
	"github.com/polettoespana/hostprint/internal/item"
	"github.com/polettoespana/hostprint/internal/secrets"
)

// Name of the collector, used as item Source.
const Name = "systemd"

// Kinds of its items.
const (
	KindLink = "systemd-link" // an enable/alias/mask link; State absent = turned off
	KindFile = "systemd-file" // a unit file or a drop-in
	KindDir  = "systemd-dir"  // a folder that could not be read
)

// Scopes (Meta "scope").
const (
	ScopeSystem     = "system"      // /etc/systemd/system
	ScopeGlobalUser = "global-user" // /etc/systemd/user, /etc/xdg/systemd/user: every user
	ScopeUser       = "user"        // your own ~/.config/systemd/user, ~/.local/share/systemd/user
)

// Options of a scan.
type Options struct {
	Root       string    // "/" on a real machine; a temp tree in tests
	Home       string    // the user's home (absolute, not under Root); "" = no user scope
	ConfigHome string    // $XDG_CONFIG_HOME when set (absolute); "" = <Home>/.config
	Boundary   time.Time // when the install finished
}

// Result of a scan.
type Result struct {
	Available bool
	Error     string // why not available, or warnings
	Items     []item.Item
}

type scope struct {
	name      string
	dir       string // absolute path on disk
	idPrefix  string // the path as written in IDs (~ for the home)
	dsh       string // deb-systemd-helper's enabled records (absolute), "" = none
	dshMasked string
	unitDirs  []string // absolute: where the packages' units live
	presets   presets
	boundary  bool // links/files from before the install are "from the install"
}

type collector struct {
	root  string
	o     Options
	owned map[string]bool
	items []item.Item
}

// Collect scans the systemd configuration.
func Collect(o Options) Result {
	root := o.Root
	if root == "" {
		root = "/"
	}
	j := func(p string) string { return filepath.Join(root, p) }
	if fi, err := os.Stat(j("etc/systemd/system")); err != nil || !fi.IsDir() {
		return Result{Error: "systemd not found (no /etc/systemd/system)"}
	}
	dshDir := "var/lib/systemd/deb-systemd-helper-enabled"
	if fi, err := os.Stat(j(dshDir)); err != nil || !fi.IsDir() {
		return Result{Error: "no deb-systemd-helper records (/" + dshDir + "): without them hostprint cannot tell the services you turned on from the ones the packages turned on"}
	}
	for _, d := range []string{dshDir, "var/lib/systemd/deb-systemd-helper-masked", "var/lib/systemd/deb-systemd-user-helper-enabled", "var/lib/systemd/deb-systemd-user-helper-masked"} {
		if err := readableTree(j(d)); err != nil {
			return Result{Error: "deb-systemd-helper records not readable (" + err.Error() + "): without them hostprint cannot tell the services you turned on from the ones the packages turned on"}
		}
	}
	var warnings []string
	if dpkg.Busy(root) {
		warnings = append(warnings, "dpkg is busy: links may be half-written, run again when apt has finished")
	}
	c := &collector{root: root, o: o, owned: map[string]bool{}}
	if rec, err := dpkg.Read(root); err == nil {
		c.owned = rec.Owned
	} else {
		warnings = append(warnings, "dpkg records not readable ("+err.Error()+"): unit files that belong to a package may be listed")
	}

	sysUnits := []string{j("usr/lib/systemd/system"), j("lib/systemd/system")}
	userUnits := []string{j("usr/lib/systemd/user"), j("lib/systemd/user")}
	sysPresets := readPresets(root, []string{"etc/systemd/system-preset", "usr/lib/systemd/system-preset", "lib/systemd/system-preset"})
	userPresets := readPresets(root, []string{"etc/systemd/user-preset", "usr/lib/systemd/user-preset", "lib/systemd/user-preset"})
	scopes := []scope{
		{name: ScopeSystem, dir: j("etc/systemd/system"), idPrefix: "/etc/systemd/system",
			dsh: j(dshDir), dshMasked: j("var/lib/systemd/deb-systemd-helper-masked"),
			unitDirs: sysUnits, presets: sysPresets, boundary: true},
		{name: ScopeGlobalUser, dir: j("etc/systemd/user"), idPrefix: "/etc/systemd/user",
			dsh: j("var/lib/systemd/deb-systemd-user-helper-enabled"), dshMasked: j("var/lib/systemd/deb-systemd-user-helper-masked"),
			unitDirs: userUnits, presets: userPresets, boundary: true},
		{name: ScopeGlobalUser, dir: j("etc/xdg/systemd/user"), idPrefix: "/etc/xdg/systemd/user",
			unitDirs: userUnits, presets: userPresets, boundary: true},
	}
	if o.Home != "" {
		cfg := filepath.Join(o.Home, ".config")
		if o.ConfigHome != "" && filepath.IsAbs(o.ConfigHome) {
			cfg = o.ConfigHome
		}
		for _, d := range []string{filepath.Join(cfg, "systemd/user"), filepath.Join(o.Home, ".local/share/systemd/user")} {
			scopes = append(scopes, scope{name: ScopeUser, dir: d, idPrefix: idPath(d, o.Home),
				unitDirs: userUnits, presets: userPresets})
		}
	}
	seen := map[string]bool{}
	for _, sc := range scopes {
		// Ubuntu links /etc/xdg/systemd/user to /etc/systemd/user: read each folder once,
		// with the records of the first scope that names it
		if real, err := filepath.EvalSymlinks(sc.dir); err == nil {
			if seen[real] {
				continue
			}
			seen[real] = true
		}
		c.walk(sc)
		c.turnedOff(sc)
	}
	sort.Slice(c.items, func(a, b int) bool { return c.items[a].ID < c.items[b].ID })
	if c.items == nil {
		c.items = []item.Item{}
	}
	return Result{Available: true, Error: strings.Join(warnings, "; "), Items: c.items}
}

// walk lists the links and files of one scope.
func (c *collector) walk(sc scope) {
	es, err := os.ReadDir(sc.dir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			c.unreadable(sc, "", err)
		}
		return
	}
	for _, e := range es {
		n := e.Name()
		switch {
		case e.Type()&fs.ModeSymlink != 0:
			c.link(sc, n)
		case e.IsDir() && (strings.HasSuffix(n, ".wants") || strings.HasSuffix(n, ".requires") || strings.HasSuffix(n, ".upholds")):
			sub, err := os.ReadDir(filepath.Join(sc.dir, n))
			if err != nil {
				c.unreadable(sc, n, err)
				continue
			}
			for _, s := range sub {
				if s.Type()&fs.ModeSymlink != 0 {
					c.link(sc, n+"/"+s.Name())
				}
			}
		case e.IsDir() && strings.HasSuffix(n, ".d"):
			sub, err := os.ReadDir(filepath.Join(sc.dir, n))
			if err != nil {
				c.unreadable(sc, n, err)
				continue
			}
			for _, s := range sub {
				if s.Type().IsRegular() && strings.HasSuffix(s.Name(), ".conf") {
					c.file(sc, n+"/"+s.Name(), filepath.Join(sc.dir, n, s.Name()))
				}
			}
		case e.Type().IsRegular() && isUnitName(n):
			c.file(sc, n, filepath.Join(sc.dir, n))
		}
	}
}

// link makes the item of one link (rel is relative to the scope folder).
func (c *collector) link(sc scope, rel string) {
	p := filepath.Join(sc.dir, rel)
	info, err := os.Lstat(p)
	if err != nil {
		return // vanished while walking
	}
	target, err := os.Readlink(p)
	if err != nil {
		c.unreadable(sc, rel, err)
		return
	}
	unit := path.Base(rel)
	it := item.Item{
		Kind: KindLink, ID: "systemd:" + sc.idPrefix + "/" + rel, State: item.StatePresent, Source: Name,
		Value: "link:" + idPath(target, c.o.Home), When: info.ModTime(), WhenSource: "mtime",
		Meta: map[string]string{"scope": sc.name, "unit": unit},
	}
	presetUnit := unit
	masked := target == "/dev/null"
	if d := path.Dir(rel); d != "." {
		it.Meta["wanted_by"] = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(d, ".wants"), ".requires"), ".upholds")
		it.Meta["link"] = path.Ext(d)[1:] // wants | requires | upholds
	} else if masked {
		it.Meta["masked"] = "1"
	} else if path.Base(target) == unit && !c.inDirs(target, sc.unitDirs) {
		it.Meta["linked"] = idPath(target, c.o.Home) // systemctl link: the unit file lives elsewhere
	} else {
		// an alias belongs to the unit it points to: one line per unit in the output
		it.Meta["alias"] = unit
		it.Meta["unit"] = path.Base(target)
		presetUnit = path.Base(target)
	}
	if !masked {
		abs := target
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(filepath.Dir(p), abs)
		} else {
			abs = filepath.Join(c.root, abs)
		}
		if _, err := os.Stat(abs); err != nil {
			it.Meta["missing"] = "1" // the unit it points to is gone
		}
	}

	switch {
	case isSnapd(rel, target):
		it.Class, it.Reason = item.ClassGenerated, ReasonSnapd
	case sc.name == ScopeSystem && sc.dsh != "" && (packageScripts[rel] || (rel == "display-manager.service" && displayManager(c.root, target))):
		it.Class, it.Reason = item.ClassGenerated, ReasonPackageScript
	case masked && exists(sc.dshMasked, rel):
		it.Class, it.Reason = item.ClassGenerated, ReasonPackageRemoved
	case !masked && exists(sc.dsh, rel) && sc.presets.enables(presetUnit):
		it.Class, it.Reason = item.ClassGenerated, ReasonPackage
	case sc.boundary && !after(info, c.o.Boundary):
		it.Class, it.Reason = item.ClassGenerated, ReasonInstall
	default:
		it.Class = item.ClassChanged
	}
	c.items = append(c.items, it)

	if it.Meta["linked"] != "" {
		l := target
		abs := filepath.Join(c.root, l)
		if fi, err := os.Lstat(abs); err == nil && fi.Mode().IsRegular() {
			f := c.fileItem(sc, path.Base(l), abs, idPath(l, c.o.Home), fi)
			f.Class, f.Reason = it.Class, it.Reason
			f.Meta["linked_from"] = it.Path()
			c.items = append(c.items, f)
		}
	}
}

// turnedOff lists the units a package turned on whose link is gone.
func (c *collector) turnedOff(sc scope) {
	if sc.dsh == "" {
		return
	}
	_ = filepath.WalkDir(sc.dsh, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		n := d.Name()
		if strings.HasSuffix(n, ".dsh-also") || strings.HasPrefix(n, ".") {
			return nil
		}
		rel := filepath.ToSlash(mustRel(sc.dsh, p))
		if _, err := os.Lstat(filepath.Join(sc.dir, rel)); err == nil {
			return nil // still on
		}
		unit := path.Base(rel)
		if strings.Contains(unit, "@.") {
			return nil // a template without DefaultInstance: deb-systemd-helper records a link systemd never makes
		}
		if !sc.presets.enables(unit) || !c.installed(sc, unit) {
			return nil // never on by default, or its package is gone (removed, not purged)
		}
		it := item.Item{
			Kind: KindLink, ID: "systemd:" + sc.idPrefix + "/" + rel, State: item.StateAbsent, Class: item.ClassChanged,
			Source: Name, Value: "absent", WhenSource: "unknown",
			Meta: map[string]string{"scope": sc.name, "unit": unit},
		}
		if dir := path.Dir(rel); dir != "." {
			it.Meta["wanted_by"] = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(dir, ".wants"), ".requires"), ".upholds")
		}
		c.items = append(c.items, it)
		return nil
	})
}

// file makes the item of a unit file or drop-in (rel is relative to the scope folder).
func (c *collector) file(sc scope, rel, p string) {
	if sc.name != ScopeUser && c.owned[sc.idPrefix+"/"+rel] {
		return // it belongs to a package: a change to it is the /etc collector's business
	}
	info, err := os.Lstat(p)
	if err != nil {
		return
	}
	it := c.fileItem(sc, rel, p, sc.idPrefix+"/"+rel, info)
	if dir := path.Dir(rel); dir != "." {
		it.Meta["dropin"] = "1"
		it.Meta["unit"] = strings.TrimSuffix(dir, ".d")
	} else if c.inUnitDirs(sc, rel) {
		it.Meta["overrides"] = "1" // replaces the package's unit of the same name
	}
	if it.State == item.StateUnreadable {
		c.items = append(c.items, it)
		return
	}
	switch {
	case isSnapd(rel, ""):
		it.Class, it.Reason = item.ClassGenerated, ReasonSnapd
	case sc.boundary && !after(info, c.o.Boundary):
		it.Class, it.Reason = item.ClassGenerated, ReasonInstall
	default:
		it.Class = item.ClassChanged
	}
	c.items = append(c.items, it)
}

// fileItem hashes a file, unless the secrets filter matches it (then only its metadata).
func (c *collector) fileItem(sc scope, rel, p, idPath string, info fs.FileInfo) item.Item {
	it := item.Item{
		Kind: KindFile, ID: "systemd:" + idPath, State: item.StatePresent, Source: Name,
		When: info.ModTime(), WhenSource: "mtime",
		Meta: map[string]string{"scope": sc.name, "unit": path.Base(rel)},
	}
	f, err := os.Open(p)
	if err != nil {
		return unreadableFile(it, info, err, rel)
	}
	defer f.Close()
	h := sha256.New()
	head := &capped{max: secrets.MaxScan}
	if _, err := io.Copy(io.MultiWriter(h, head), f); err != nil {
		return unreadableFile(it, info, err, rel)
	}
	it.Value = "sha256:" + hex.EncodeToString(h.Sum(nil))
	why := secrets.ByName(rel)
	if why == "" && secrets.ByContent(head.buf) {
		why = "content"
	}
	if why != "" {
		it.Meta["secret"] = why
		it.Value = fingerprint(info)
	}
	return it
}

func unreadableFile(it item.Item, info fs.FileInfo, err error, rel string) item.Item {
	it.State, it.Class = item.StateUnreadable, item.ClassUnknown
	it.Meta["error"] = errText(err)
	it.Value = fingerprint(info)
	if why := secrets.ByName(rel); why != "" {
		it.Meta["secret"] = why
	}
	return it
}

func (c *collector) unreadable(sc scope, rel string, err error) {
	id := sc.idPrefix
	if rel != "" {
		id += "/" + rel
	}
	c.items = append(c.items, item.Item{
		Kind: KindDir, ID: "systemd:" + id, State: item.StateUnreadable, Class: item.ClassUnknown,
		Source: Name, Value: "unreadable", Meta: map[string]string{"scope": sc.name, "error": errText(err)},
	})
}

// installed reports whether a unit (or its template) exists in the packages' unit folders or in the scope folder.
func (c *collector) installed(sc scope, unit string) bool {
	names := []string{unit}
	if at := strings.IndexByte(unit, '@'); at > 0 {
		if dot := strings.LastIndexByte(unit, '.'); dot > at {
			names = append(names, unit[:at+1]+unit[dot:])
		}
	}
	for _, d := range append([]string{sc.dir}, sc.unitDirs...) {
		for _, n := range names {
			if _, err := os.Stat(filepath.Join(d, n)); err == nil {
				return true
			}
		}
	}
	return false
}

func (c *collector) inUnitDirs(sc scope, name string) bool {
	for _, d := range sc.unitDirs {
		if _, err := os.Stat(filepath.Join(d, name)); err == nil {
			return true
		}
	}
	return false
}

// inDirs reports whether target (an absolute path on the machine) is in one of dirs (absolute, under root).
func (c *collector) inDirs(target string, dirs []string) bool {
	if !filepath.IsAbs(target) {
		return true // relative: next to the link
	}
	t := filepath.Join(c.root, filepath.Dir(target))
	for _, d := range dirs {
		if t == d {
			return true
		}
	}
	return false
}

// idPath writes a path under the home as ~/…, so IDs do not carry the user name.
func idPath(p, home string) string {
	if home != "" {
		if r, err := filepath.Rel(home, p); err == nil && !strings.HasPrefix(r, "..") {
			return "~/" + filepath.ToSlash(r)
		}
	}
	return p
}

func exists(dir, rel string) bool {
	if dir == "" {
		return false
	}
	_, err := os.Lstat(filepath.Join(dir, rel))
	return err == nil
}

// after: changed after the install. ctime counts too: it cannot be set by hand,
// so a file copied with its old date (cp -a, rsync -a, a restore) is still seen.
func after(info fs.FileInfo, boundary time.Time) bool {
	return info.ModTime().After(boundary) || ctimeOf(info).After(boundary)
}

func errText(err error) string {
	if errors.Is(err, fs.ErrPermission) {
		return "permission denied"
	}
	return err.Error()
}

// fingerprint is the compared Value of a file whose content is not hashed.
func fingerprint(info fs.FileInfo) string {
	return fmt.Sprintf("meta:%d:%d:%d:%o", info.Size(), info.ModTime().UnixNano(), ctimeOf(info).UnixNano(), info.Mode().Perm())
}

func mustRel(base, p string) string {
	r, err := filepath.Rel(base, p)
	if err != nil {
		return p
	}
	return r
}

// capped keeps the first max bytes written to it.
type capped struct {
	max int
	buf []byte
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - len(c.buf); room > 0 {
		if len(p) < room {
			room = len(p)
		}
		c.buf = append(c.buf, p[:room]...)
	}
	return len(p), nil
}

// readableTree reports the first folder under dir that cannot be read (a missing dir is fine:
// it means "no records"). An unreadable record folder must not look empty: every link
// would then look like yours.
func readableTree(dir string) error {
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		return err
	})
}
