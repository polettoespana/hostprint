// Package apt is the apt collector: which packages the user installed or
// removed after the install, from dpkg's status, apt's extended_states and
// apt's history — files only, no command is run.
package apt

import (
	"regexp"
	"sort"
	"time"

	"github.com/polettoespana/hostprint/internal/apthistory"
	"github.com/polettoespana/hostprint/internal/dpkg"
	"github.com/polettoespana/hostprint/internal/item"
	"github.com/polettoespana/hostprint/internal/secrets"
)

// Name of the collector, used as item Source.
const Name = "apt"

// KindPackage is the item kind of this collector.
const KindPackage = "apt-package"

// versioned kernel packages (linux-image-7.0.0-30-generic…): never reported as removals.
var kernelVersioned = regexp.MustCompile(`^linux-.*-\d+\.\d+\.\d+-\d+`)

// Options for Collect.
type Options struct {
	Root     string
	Boundary time.Time
	// Frozen are the apt items of the first snapshot: their classification is
	// kept when the history no longer reaches the install (log rotation).
	Frozen map[string]item.Item
	// FrozenBoundary is the install date of the snapshot Frozen comes from. When it
	// differs from Boundary (the date was corrected with --install-date), frozen items
	// that carry a date from apt's history are re-dated against Boundary.
	FrozenBoundary time.Time
}

// Result of a collection.
type Result struct {
	Available bool
	Error     string
	Items     []item.Item
	Txs       []apthistory.Tx // for `since`
	// Redated counts the frozen packages whose class changed when re-dated against a
	// changed install date (only when the history does not reach the install).
	Redated int
	Reaches bool     // the history goes back to the install
	Native  string   // native architecture
	Skipped []string // rotated history files that could not be read
}

// Wall converts a history time (wall clock without zone) to local time.
func Wall(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.Local)
}

// PostInstall reports whether tx happened after the install. apt writes local
// time, the installer may write UTC: the transaction must be after the
// boundary read both ways.
func PostInstall(tx apthistory.Tx, boundary time.Time) bool {
	return Wall(tx.Start).After(boundary) && tx.Start.After(boundary)
}

// ID of a package item: "apt:name", or "apt:name:arch" for a foreign architecture.
func ID(name, arch, native string) string {
	if arch == "" || arch == native || arch == "all" {
		return "apt:" + name
	}
	return "apt:" + name + ":" + arch
}

type event struct {
	at    time.Time // wall clock (local)
	how   string
	cmd   string
	local bool
}

type state struct {
	first         string // "" | "install" | "other": first post-install event
	install       *event // last explicit install
	removal       *event // last real removal (Remove/Purge with a version)
	removalByUser bool
	removedVer    string
	upgradedAfter bool // upgraded after the last explicit install
	autoBefore    bool // its last Install before the boundary was automatic
	firstAuto     bool // its first post-install event was an automatic Install
}

// How describes who made a transaction.
func How(tx apthistory.Tx) string {
	switch tx.Tool {
	case "packagekit":
		return "GNOME Software"
	case "aptdaemon":
		return "GNOME (aptdaemon)"
	case "apt", "apt-get":
		return tx.Tool + " " + tx.Sub
	}
	return tx.Tool
}

// ExplicitRemoval reports whether removing p in tx was asked for by the user.
func ExplicitRemoval(tx apthistory.Tx, p apthistory.Pkg) bool {
	if tx.Tool == "packagekit" && tx.Sub == "remove-packages" { // GNOME Software "Uninstall" (U3)
		return true
	}
	plain, minus := tx.Names()
	if tx.RemoveType() {
		for _, a := range plain {
			if apthistory.MatchArg(a, p.Name, p.Arch) {
				return true
			}
		}
	}
	for _, a := range minus { // "apt install foo-"
		if apthistory.MatchArg(a, p.Name, p.Arch) {
			return true
		}
	}
	return false
}

// ExplicitInstalls returns the item IDs of the packages the user asked to install
// in tx (non-automatic Install entries, plus already-installed packages named in
// the arguments), mapped to the package name.
func ExplicitInstalls(tx apthistory.Tx, pkgs map[string]dpkg.Package, native string) map[string]string {
	out := map[string]string{}
	if !tx.InstallType() {
		return out
	}
	for _, p := range tx.Install {
		if !p.Auto {
			out[ID(p.Name, p.Arch, native)] = p.Name
		}
	}
	if tx.Tool == "apt" || tx.Tool == "apt-get" {
		plain, _ := tx.Names()
		for _, a := range plain {
			for _, q := range pkgs {
				arch := q.Arch
				if arch == "all" {
					arch = native
				}
				if q.Installed() && apthistory.MatchArg(a, q.Name, arch) {
					out[ID(q.Name, q.Arch, native)] = q.Name
				}
			}
		}
	}
	return out
}

// Collect runs the apt collector.
func Collect(o Options) Result {
	root := o.Root
	if root == "" {
		root = "/"
	}
	if dpkg.Busy(root) {
		return Result{Error: "dpkg is busy (pending journal in /var/lib/dpkg/updates): run again when apt has finished"}
	}
	pkgs, native, err := dpkg.Packages(root)
	if err != nil {
		return Result{Error: err.Error()}
	}
	txs, skipped, err := apthistory.ReadRootSkipping(root)
	if err != nil {
		return Result{Error: "reading apt history: " + err.Error()}
	}
	keyToID := func(name, arch string) string { return ID(name, arch, native) }

	st := map[string]*state{}
	get := func(id string) *state {
		s, ok := st[id]
		if !ok {
			s = &state{}
			st[id] = s
		}
		return s
	}
	reaches := false
	redatedN := 0
	for _, tx := range txs {
		if !PostInstall(tx, o.Boundary) {
			reaches = true
			for _, p := range tx.Install { // was it pulled in automatically back then?
				get(keyToID(p.Name, p.Arch)).autoBefore = p.Auto
			}
			continue
		}
		at, how := Wall(tx.Start), How(tx)
		explicit := ExplicitInstalls(tx, pkgs, native)
		named := map[string]bool{}
		plain, _ := tx.Names()
		for _, a := range plain {
			named[a] = true
		}
		for _, p := range tx.Install {
			s := get(keyToID(p.Name, p.Arch))
			if s.first == "" {
				s.first = "install"
				s.firstAuto = p.Auto
			}
		}
		for id, name := range explicit {
			s := get(id)
			local := false
			if len(tx.Files) > 0 && !named[name] { // came from one of the .deb files
				for _, p := range tx.Install {
					if p.Name == name && !p.Auto {
						local = true
					}
				}
			}
			s.install = &event{at: at, how: how, cmd: tx.Commandline, local: local}
			s.upgradedAfter = false
		}
		for _, list := range [][]apthistory.Pkg{tx.Upgrade, tx.Reinstall, tx.Downgrade} {
			for _, p := range list {
				s := get(keyToID(p.Name, p.Arch))
				if s.first == "" {
					s.first = "other"
				}
				if s.install != nil {
					s.upgradedAfter = true
				}
			}
		}
		for _, list := range [][]apthistory.Pkg{tx.Remove, tx.Purge} {
			for _, p := range list {
				if p.Version == "" { // "name ()": only leftover config purged, the package was already gone
					continue
				}
				s := get(keyToID(p.Name, p.Arch))
				if s.first == "" {
					s.first = "other"
				}
				s.removal = &event{at: at, how: how, cmd: tx.Commandline}
				s.removalByUser = ExplicitRemoval(tx, p)
				s.removedVer = p.Version
			}
		}
	}

	var items []item.Item
	installedIDs := map[string]bool{}
	for _, q := range pkgs {
		if !q.Installed() {
			continue
		}
		id := keyToID(q.Name, q.Arch)
		installedIDs[id] = true
		if q.Auto {
			continue
		}
		it := item.Item{
			Kind: KindPackage, ID: id, State: item.StatePresent, Value: "manual", Source: Name,
			Meta: map[string]string{"version": q.Version, "arch": q.Arch, "priority": q.Priority},
		}
		s := st[id]
		switch {
		case s != nil && s.install != nil:
			it.Class, it.When, it.WhenSource = item.ClassChanged, s.install.at, "apt-history"
			it.Meta["how"] = s.install.how
			if s.install.local && !s.upgradedAfter {
				it.Meta["local_deb"] = "1"
			}
		case s != nil && (s.firstAuto || (s.first == "" && s.autoBefore)):
			// pulled in automatically (after the install, or by the image), manual now:
			// the user marked it manual (apt-mark manual, or asked for it with nothing to install)
			it.Class, it.WhenSource = item.ClassChanged, "unknown"
			it.Meta["how"] = "marked manual"
		case reaches:
			it.Class, it.Reason, it.WhenSource = item.ClassGenerated, "install", "apt-history"
		default:
			var redated bool
			it, redated = fallback(it, q, o)
			if redated {
				redatedN++
			}
		}
		items = append(items, it)
	}
	for id, s := range st {
		if s.removal == nil || !s.removalByUser || installedIDs[id] {
			continue
		}
		name := nameOf(id)
		if kernelVersioned.MatchString(name) {
			continue
		}
		it := item.Item{
			Kind: KindPackage, ID: id, State: item.StateAbsent, Value: "removed", Source: Name,
			When: s.removal.at, WhenSource: "apt-history",
			Meta: map[string]string{"version": s.removedVer, "how": s.removal.how},
		}
		switch {
		case !reaches:
			f, ok := o.Frozen[id] // removals here are all after the install (else the history would reach it)
			if ok && o.redate() && f.State == item.StatePresent && f.WhenSource == "apt-history" && !f.When.IsZero() {
				// installed by a dated transaction: with the corrected install date it was
				// there at the install (came with the system), or added later by you
				was := f.Class
				if !f.When.After(o.Boundary) {
					f.Class, f.Reason = item.ClassGenerated, "install"
				} else {
					f.Class, f.Reason = item.ClassChanged, ""
				}
				if f.Class != was {
					redatedN++
				}
				if f.Class == item.ClassChanged {
					continue // added by you after the install, then removed: nothing to restore (as when the history reaches)
				}
			}
			switch {
			case ok && f.State == item.StateAbsent:
				it.Class = f.Class
			case ok && f.Class == item.ClassGenerated && f.Reason == "install": // it was there at the install
				it.Class = item.ClassChanged
				it.Meta["frozen"] = "1"
			default:
				it.Class = item.ClassUnknown
				it.Meta["note"] = "the apt history does not reach the install: maybe not a default package"
			}
		case s.first == "install": // added after the install, then removed: nothing to restore (only in `since`)
			continue
		default:
			it.Class = item.ClassChanged
		}
		items = append(items, it)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	if reaches {
		redatedN = 0
	}
	return Result{Available: true, Items: items, Txs: txs, Reaches: reaches, Native: native, Skipped: skipped, Redated: redatedN}
}

// redate reports whether the frozen items must be re-dated: the install date
// changed since the snapshot they come from.
func (o Options) redate() bool {
	return !o.FrozenBoundary.IsZero() && !o.FrozenBoundary.Equal(o.Boundary)
}

// fallback classifies a manual package when the history does not reach the install.
// When the install date changed since the frozen snapshot (o.redate), a frozen item
// dated from apt's history is classified again against the current date (reported
// as true): installed at or before it → part of the install, after it → by you.
func fallback(it item.Item, q dpkg.Package, o Options) (item.Item, bool) {
	if f, ok := o.Frozen[it.ID]; ok && f.State == item.StatePresent {
		it.Class, it.Reason, it.When, it.WhenSource = f.Class, f.Reason, f.When, f.WhenSource
		it.Meta["frozen"] = "1"
		if o.redate() && f.WhenSource == "apt-history" && !f.When.IsZero() {
			if f.When.After(o.Boundary) {
				it.Class, it.Reason = item.ClassChanged, ""
			} else {
				it.Class, it.Reason = item.ClassGenerated, "install"
			}
			return it, it.Class != f.Class
		}
		return it, false
	}
	if q.Priority == "required" || q.Priority == "important" {
		it.Class, it.Reason, it.WhenSource = item.ClassGenerated, "install", "priority"
		return it, false
	}
	it.Class, it.WhenSource = item.ClassChanged, "unknown"
	it.Meta["history"] = "none"
	return it, false
}

func splitKey(k string) (name, arch string) {
	for i := len(k) - 1; i >= 0; i-- {
		if k[i] == ':' {
			return k[:i], k[i+1:]
		}
	}
	return k, ""
}

func nameOf(id string) string {
	s := id[len("apt:"):]
	for i := 0; i < len(s); i++ {
		if s[i] == ':' {
			return s[:i]
		}
	}
	return s
}

// ---- since ----

// Event is one line of `hostprint since`.
type Event struct {
	At          time.Time `json:"at"`
	Kind        string    `json:"kind"` // installed, removed, upgraded, removed-by-system
	Packages    []string  `json:"packages,omitempty"`
	Count       int       `json:"count,omitempty"`
	How         string    `json:"how"`
	Command     string    `json:"command,omitempty"`
	Interrupted bool      `json:"interrupted,omitempty"`
	Installer   bool      `json:"installer,omitempty"` // before the install boundary
}

// Events lists the apt events at or after since.
func Events(txs []apthistory.Tx, pkgs map[string]dpkg.Package, native string, since, boundary time.Time) []Event {
	var out []Event
	for _, tx := range txs {
		at := Wall(tx.Start)
		if at.Before(since) {
			continue
		}
		base := Event{At: at, How: How(tx), Command: maskCommand(tx.Commandline), Interrupted: !tx.HasEnd,
			Installer: !PostInstall(tx, boundary)}
		if ex := ExplicitInstalls(tx, pkgs, native); len(ex) > 0 {
			e := base
			e.Kind = "installed"
			for _, n := range ex {
				e.Packages = append(e.Packages, n)
			}
			e.Packages = dedup(e.Packages)
			out = append(out, e)
		}
		var removed []string
		for _, list := range [][]apthistory.Pkg{tx.Remove, tx.Purge} {
			for _, p := range list {
				if p.Version != "" && ExplicitRemoval(tx, p) {
					removed = append(removed, p.Name)
				}
			}
		}
		if len(removed) > 0 {
			e := base
			e.Kind, e.Packages = "removed", dedup(removed)
			out = append(out, e)
		}
		if tx.UpgradeType() {
			e := base
			e.Kind, e.Count = "upgraded", len(tx.Upgrade)
			out = append(out, e)
		}
		if tx.Tool == "aptdaemon" && len(tx.Remove)+len(tx.Purge) > 0 {
			e := base
			e.Kind, e.Count = "removed-by-system", len(tx.Remove)+len(tx.Purge)
			out = append(out, e)
		}
	}
	return out
}

func maskCommand(c string) string {
	if secrets.ByContent([]byte(c)) {
		return "(command hidden: it may contain a secret)"
	}
	return c
}

func dedup(xs []string) []string {
	sort.Strings(xs)
	out := xs[:0]
	for i, x := range xs {
		if i == 0 || x != xs[i-1] {
			out = append(out, x)
		}
	}
	return out
}
