// Package snap finds the snaps you installed or removed compared to the install:
// the seed (/var/lib/snapd/seed/seed.yaml) is what came with the system, and the
// birth time of /snap/<name> is when a snap was first installed. The tracked channel
// comes from the local snapd socket, only when snapd is already running.
package snap

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/polettoespana/hostprint/internal/birth"
	"github.com/polettoespana/hostprint/internal/item"
)

// Name of the collector; Kind of its items.
const (
	Name = "snap"
	Kind = "snap"
)

// RulesVersion changes whenever the classification below changes.
const RulesVersion = 1 // seeded snaps: only a risk change is yours (a track can be moved by the store)

// Reasons of generated (not "by you") snaps.
const (
	ReasonSystem        = "system"         // a base or snapd itself
	ReasonInstall       = "install"        // came with the system (seed, or installed by the installer)
	ReasonDependency    = "dependency"     // pulled in by a snap that asks for it
	ReasonUnusedRuntime = "unused-runtime" // a runtime no installed snap uses any more
)

// dependencyWindow: a provider born this close to a snap that asks for it was
// pulled in with it (cups, 6 s before the app that needs it, on the development machine).
const dependencyWindow = 10 * time.Minute

// Options of a scan.
type Options struct {
	Root     string
	Boundary time.Time                          // when the install finished
	Previous map[string]item.Item               // snap items of the previous snapshot (channels when snapd is not running)
	Birth    func(string) (time.Time, bool)     // tests; default birth.Of
	Timeout  time.Duration                      // for snapd; default 2 s
	Snapd    func() (map[string]apiSnap, error) // tests; default: the local socket if snapd is running
}

// Result of a scan.
type Result struct {
	Available bool
	Error     string // why not available, or warnings
	Items     []item.Item
}

type installed struct {
	inst     string
	meta     meta
	disabled bool
	born     time.Time
	when     time.Time
	whenSrc  string
}

// Collect lists the snaps and classifies them.
func Collect(o Options) Result {
	if o.Birth == nil {
		o.Birth = birth.Of
	}
	if o.Timeout == 0 {
		o.Timeout = 2 * time.Second
	}
	lib := filepath.Join(o.Root, "var/lib/snapd")
	if fi, err := os.Stat(lib); err != nil || !fi.IsDir() {
		return Result{Error: "snapd is not installed"}
	}
	var warnings []string

	// the seed: what came with the system
	seed := map[string]seedSnap{}
	seedPath := filepath.Join(lib, "seed/seed.yaml")
	if f, err := os.Open(seedPath); err == nil {
		for _, s := range parseSeed(f) {
			seed[s.Name] = s
		}
		f.Close()
	} else if fi, err2 := os.Stat(filepath.Join(lib, "seed/systems")); err2 == nil && fi.IsDir() {
		warnings = append(warnings, "the seed is in a format hostprint does not read yet (seed/systems): the install's snaps are told apart by date only")
	} else {
		warnings = append(warnings, "no seed ("+seedPath+"): the install's snaps are told apart by date only")
	}

	// installed instances: /snap/<instance> directories and /var/lib/snapd/snaps/<instance>_<rev>.snap files
	names := map[string]bool{}
	if es, err := os.ReadDir(filepath.Join(o.Root, "snap")); err == nil {
		for _, e := range es {
			if e.IsDir() && e.Name() != "bin" {
				names[e.Name()] = true
			}
		}
	}
	files, _ := filepath.Glob(filepath.Join(lib, "snaps", "*.snap"))
	for _, f := range files {
		b := strings.TrimSuffix(filepath.Base(f), ".snap")
		if i := strings.LastIndexByte(b, '_'); i > 0 {
			names[b[:i]] = true
		}
	}

	var snaps []*installed
	byInst := map[string]*installed{}
	for n := range names {
		s := &installed{inst: n, meta: meta{Name: n, Type: "app", Confinement: "strict"}}
		dir := filepath.Join(o.Root, "snap", n)
		if f, err := os.Open(filepath.Join(dir, "current/meta/snap.yaml")); err == nil {
			s.meta = parseMeta(f)
			f.Close()
		} else {
			s.disabled = true // `snap disable`, or in the middle of a refresh: still installed
		}
		if t, ok := o.Birth(dir); ok {
			s.born, s.when, s.whenSrc = t, t, "birth"
		} else if fi, err := os.Lstat(filepath.Join(dir, "current")); err == nil {
			s.when, s.whenSrc = fi.ModTime(), "revision" // when the current revision was linked
		}
		snaps = append(snaps, s)
		byInst[n] = s
	}
	sort.Slice(snaps, func(i, j int) bool { return snaps[i].inst < snaps[j].inst })

	// channels from snapd, or from the previous scan
	var api map[string]apiSnap
	if o.Snapd == nil {
		sock := filepath.Join(o.Root, "run/snapd.socket")
		o.Snapd = func() (map[string]apiSnap, error) {
			if !snapdRunning(o.Root) {
				return nil, fmt.Errorf("snapd is not running")
			}
			return fromSnapd(sock, o.Timeout)
		}
	}
	if m, err := o.Snapd(); err == nil {
		api = m
	} else {
		warnings = append(warnings, "channels unknown ("+err.Error()+"): kept from the previous scan where known")
	}

	// who asks for whom (base: and default-provider:)
	consumers := map[string][]*installed{}
	for _, s := range snaps {
		asks := append([]string{}, s.meta.Providers...)
		if s.meta.Base != "" {
			asks = append(asks, s.meta.Base)
		}
		seen := map[string]bool{}
		for _, p := range asks {
			if p != s.inst && !seen[p] {
				seen[p] = true
				consumers[p] = append(consumers[p], s)
			}
		}
	}

	var items []item.Item
	for _, s := range snaps {
		it := item.Item{
			Kind: Kind, ID: "snap:" + s.inst, State: item.StatePresent, Source: Name,
			Value: s.meta.Confinement, When: s.when, WhenSource: s.whenSrc,
			Meta: map[string]string{"type": s.meta.Type, "confinement": s.meta.Confinement},
		}
		if s.meta.Version != "" {
			it.Meta["version"] = s.meta.Version
		}
		if s.disabled {
			it.Meta["disabled"] = "1"
		}
		if a, ok := api[s.inst]; ok {
			it.Meta["channel"], it.Meta["revision"] = a.TrackingChannel, a.Revision
		} else if p, ok := o.Previous[it.ID]; ok && p.Meta["channel"] != "" {
			it.Meta["channel"], it.Meta["channel_from"] = p.Meta["channel"], "previous scan"
		}
		var users []string
		for _, c := range consumers[s.inst] {
			users = append(users, c.inst)
		}
		sort.Strings(users)

		sd, seeded := seed[s.inst]
		if seeded {
			it.Meta["seeded"] = "1"
		}
		switch {
		case s.meta.Type == "base" || s.meta.Type == "snapd" || s.meta.Type == "os" || s.meta.Type == "core":
			it.Class, it.Reason = item.ClassGenerated, ReasonSystem
		case seeded:
			it.Class, it.Reason = item.ClassGenerated, ReasonInstall
			if ch := it.Meta["channel"]; ch != "" && trackRisk(ch) != trackRisk(sd.Channel) {
				was, now := trackRisk(sd.Channel), trackRisk(ch)
				if risk(was) != risk(now) {
					// stable → beta/edge/candidate: only you do that
					it.Class, it.Reason = item.ClassChanged, ""
					it.Meta["note"] = "channel changed from " + was + " to " + now
				} else {
					// a new track only (1 → latest): the store can redirect a track by itself (seen on
					// the development machine for three seeded snaps), so it is not counted as yours
					it.Meta["note"] = "track moved from " + was + " to " + now + " (by the store or by you)"
				}
			}
		case pulledIn(s, consumers[s.inst]):
			it.Class, it.Reason = item.ClassGenerated, ReasonDependency
		case len(users) == 0 && s.meta.ContentSlot && !s.meta.HasApps:
			it.Class, it.Reason = item.ClassGenerated, ReasonUnusedRuntime
		case !s.born.IsZero() && !o.Boundary.IsZero() && !s.born.After(o.Boundary):
			it.Class, it.Reason = item.ClassGenerated, ReasonInstall // by the installer, not in the seed
		default:
			it.Class = item.ClassChanged
			if len(users) > 0 {
				it.Meta["note"] = "also used by " + strings.Join(users, ", ")
			}
		}
		if len(users) > 0 {
			it.Meta["used_by"] = strings.Join(users, ",")
		}
		items = append(items, it)
	}

	// seeded snaps no longer installed: removed by you
	var gone []string
	for n := range seed {
		if byInst[n] == nil && !systemName(n) {
			gone = append(gone, n)
		}
	}
	sort.Strings(gone)
	for _, n := range gone {
		items = append(items, item.Item{
			Kind: Kind, ID: "snap:" + n, State: item.StateAbsent, Class: item.ClassChanged, Source: Name,
			Value: "removed", WhenSource: "unknown", Meta: map[string]string{"channel": seed[n].Channel, "seeded": "1"},
		})
	}
	return Result{Available: true, Error: strings.Join(warnings, "; "), Items: items}
}

// pulledIn reports whether s was installed together with a snap that asks for it
// (born within dependencyWindow of one of them).
func pulledIn(s *installed, users []*installed) bool {
	if s.born.IsZero() {
		return false
	}
	for _, c := range users {
		if c.born.IsZero() {
			continue
		}
		d := c.born.Sub(s.born)
		if d < 0 {
			d = -d
		}
		if d <= dependencyWindow {
			return true
		}
	}
	return false
}

// risk returns the risk part of a track/risk channel.
func risk(trackRisk string) string {
	_, r, _ := strings.Cut(trackRisk, "/")
	return r
}

var risks = map[string]bool{"stable": true, "candidate": true, "beta": true, "edge": true}

// trackRisk normalises a channel to track/risk: the branch is dropped (snapd drops
// a closed branch by itself), a missing track is "latest", a missing risk "stable".
// "stable/ubuntu-26.04" → "latest/stable"; "2/stable/ubuntu-26.04" → "2/stable"; "2" → "2/stable".
func trackRisk(ch string) string {
	p := strings.Split(ch, "/")
	switch {
	case len(p) == 1 && risks[p[0]]:
		return "latest/" + p[0]
	case len(p) == 1:
		return p[0] + "/stable"
	case risks[p[0]]: // risk/branch
		return "latest/" + p[0]
	default: // track/risk[/branch]
		return p[0] + "/" + p[1]
	}
}

// systemName reports whether a seeded snap is snapd itself or a base, by name (the
// seed has no type): those are not apps the user removes.
func systemName(n string) bool {
	if n == "snapd" || n == "bare" || n == "core" {
		return true
	}
	if rest, ok := strings.CutPrefix(n, "core"); ok && rest != "" && strings.Trim(rest, "0123456789") == "" {
		return true
	}
	return false
}
