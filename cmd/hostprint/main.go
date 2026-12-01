// Command hostprint finds what you changed on this machine compared to a fresh
// install: files in /etc, apt packages, snapshots, diff and a timeline.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	"github.com/polettoespana/hostprint/internal/collect/apt"
	"github.com/polettoespana/hostprint/internal/collect/dconf"
	"github.com/polettoespana/hostprint/internal/collect/etc"
	"github.com/polettoespana/hostprint/internal/collect/snap"
	"github.com/polettoespana/hostprint/internal/collect/systemd"
	"github.com/polettoespana/hostprint/internal/diff"
	"github.com/polettoespana/hostprint/internal/dpkg"
	"github.com/polettoespana/hostprint/internal/item"
	"github.com/polettoespana/hostprint/internal/snapshot"
)

// version is set at release by -ldflags "-X main.version=…" (GoReleaser). A source build of
// a tagged module (go install …@v0.2.0) reports the module version instead; a plain go build
// of a working tree keeps this value.
var version = "0.4.0-dev"

// pseudoVersion matches Go's pseudo-versions (an untagged commit): …-yyyymmddhhmmss-abcdefabcdef[+dirty].
var pseudoVersion = regexp.MustCompile(`\d{14}-[0-9a-f]{12}(\+dirty)?$`)

func currentVersion() string {
	if !strings.HasSuffix(version, "-dev") {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		if v := bi.Main.Version; v != "" && v != "(devel)" && !pseudoVersion.MatchString(v) {
			return strings.TrimPrefix(v, "v") // e.g. "0.2.0", or "0.2.0+dirty" from a modified checkout of the tag
		}
	}
	return version
}

const usage = `hostprint — what you changed on this machine compared to a fresh install

Usage:
  hostprint scan [--all] [--json] [--no-save] [--install-date YYYY-MM-DD[THH:MM]]
  hostprint diff [A] [B] [--all] [--json]
  hostprint since <YYYY-MM-DD|today|yesterday|Nd> [--json]
  hostprint version

scan   looks at /etc, apt packages and desktop settings (dconf), prints what you
       changed after the install and saves a snapshot
diff   compares two snapshots (default: the latest saved one with a fresh scan);
       A and B are snapshot files or their names in the snapshot directory
since  what you did since a date: packages installed/removed, /etc files changed,
       desktop settings changed (dated only between two snapshots)
`

type exitError struct {
	code int
	msg  string
}

func (e exitError) Error() string { return e.msg }

func main() {
	err := run(os.Args[1:], os.Stdout)
	if err == nil {
		return
	}
	code := 2
	var ee exitError
	if errors.As(err, &ee) {
		code = ee.code
	}
	fmt.Fprintln(os.Stderr, "hostprint:", err)
	os.Exit(code)
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(out, usage)
		return exitError{1, "no command given"}
	}
	switch args[0] {
	case "scan":
		return cmdScan(args[1:], out)
	case "diff":
		return cmdDiff(args[1:], out)
	case "since":
		return cmdSince(args[1:], out)
	case "version", "--version":
		fmt.Fprintln(out, "hostprint", currentVersion())
		return nil
	case "help", "-h", "--help":
		fmt.Fprint(out, usage)
		return nil
	}
	fmt.Fprint(out, usage)
	return exitError{1, "unknown command " + args[0]}
}

// options shared by scan and diff (root and home are for tests only).
type scanOpts struct {
	root        string
	home        string // the user's home inside root; default: the current user's
	installDate string
	dir         string
}

func (o scanOpts) userHome() string {
	if o.home != "" {
		return o.home
	}
	h, _ := os.UserHomeDir()
	return h
}

func cmdScan(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	all := fs.Bool("all", false, "")
	asJSON := fs.Bool("json", false, "")
	noSave := fs.Bool("no-save", false, "")
	o := scanOpts{root: "/"}
	fs.StringVar(&o.installDate, "install-date", "", "")
	fs.StringVar(&o.root, "root", "/", "") // undocumented: tests
	fs.StringVar(&o.home, "home", "", "")  // undocumented: tests
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		return exitError{1, "usage: hostprint scan [--all] [--json] [--no-save] [--install-date YYYY-MM-DD[THH:MM]]"}
	}
	dir, err := snapshot.Dir()
	if err != nil {
		return err
	}
	o.dir = dir
	prevDconf, _ := snapshot.LatestWith(dir, dconf.Name)
	prevBoundary, _ := snapshot.LatestBoundary(dir)
	s, err := scan(o)
	if err != nil {
		return err
	}
	failed := failedCollectors(s)
	if !*noSave && failed == "" { // a failed scan would hide the real diff later
		if err := snapshot.Save(dir, s); err != nil {
			return fmt.Errorf("saving snapshot: %w", err)
		}
	}
	var notes []string
	if o.installDate != "" && prevBoundary != nil && !prevBoundary.InstallBoundary.Time.Equal(s.InstallBoundary.Time) {
		n := fmt.Sprintf("Note: install date changed: %s → %s.", localTime(prevBoundary.InstallBoundary.Time), localTime(s.InstallBoundary.Time))
		if s.Path != "" { // built after the save: a scan with a failed collector is not saved either
			n += " Later scans use the new one."
		} else {
			n += " This scan was not saved: give --install-date again next time."
		}
		notes = append(notes, n)
	}
	if *asJSON {
		if err := writeJSON(out, s); err != nil {
			return err
		}
	} else {
		printScan(out, s, *all, prevDconf == nil, notes)
	}
	if failed != "" {
		return exitError{2, failed + " (snapshot not saved)"}
	}
	return nil
}

func failedCollectors(s *snapshot.Snapshot) string {
	var msgs []string
	for _, n := range []string{etc.Name, apt.Name} {
		if c := s.Collectors[n]; !c.Available {
			msgs = append(msgs, fmt.Sprintf("the %s collector failed: %s", n, c.Error))
		}
	}
	return strings.Join(msgs, "; ")
}

// origin says where a snapshot's install date came from first ("" if unknown:
// snapshots from before v0.2.1 kept only the source of their own scan).
func origin(b snapshot.Boundary) string {
	if b.Origin != "" {
		return b.Origin
	}
	if b.Source != "snapshot" {
		return b.Source
	}
	return ""
}

// scan runs the collectors and builds a snapshot. The install boundary comes
// from --install-date, else from the newest saved snapshot (so it does not move
// unless you move it), else from the installer logs.
func scan(o scanOpts) (*snapshot.Snapshot, error) {
	b, err := boundary(o)
	if err != nil {
		return nil, err
	}
	host, _ := os.Hostname()
	s := &snapshot.Snapshot{
		Version: snapshot.Version, HostprintVersion: currentVersion(), RulesVersion: etc.RulesVersion,
		RulesVersions: map[string]int{etc.Name: etc.RulesVersion, dconf.Name: dconf.RulesVersion, snap.Name: snap.RulesVersion, systemd.Name: systemd.RulesVersion},
		Host:          host, CreatedAt: time.Now().UTC(),
		InstallBoundary: snapshot.Boundary{Time: b.Time.UTC(), Source: b.Source, Origin: b.Origin},
		Collectors:      map[string]snapshot.Collector{},
	}
	res := etc.Collect(etc.Options{Root: o.root, Boundary: b})
	s.Collectors[etc.Name] = snapshot.Collector{Available: res.Available, Error: res.Error}
	s.Items = res.Items
	frozen, frozenAt := frozenApt(o.dir)
	ar := apt.Collect(apt.Options{Root: o.root, Boundary: b.Time, Frozen: frozen, FrozenBoundary: frozenAt})
	aptErr := ar.Error
	if ar.Available && len(ar.Skipped) > 0 {
		aptErr = "warning: skipped unreadable history files: " + strings.Join(ar.Skipped, "; ")
	}
	if ar.Available && ar.Redated > 0 {
		n := fmt.Sprintf("Note: apt's history no longer reaches the install: %d packages from your first scan were re-dated against the new install date (%s).", ar.Redated, localTime(b.Time))
		if aptErr != "" {
			aptErr += "\n" + n
		} else {
			aptErr = n
		}
	}
	s.Collectors[apt.Name] = snapshot.Collector{Available: ar.Available, Error: aptErr}
	s.Items = append(s.Items, ar.Items...)
	sr := collectSnap(o, b.Time)
	s.Collectors[snap.Name] = snapshot.Collector{Available: sr.Available, Error: sr.Error}
	s.Items = append(s.Items, sr.Items...)
	yr := systemd.Collect(systemdOptions(o, b.Time))
	s.Collectors[systemd.Name] = snapshot.Collector{Available: yr.Available, Error: yr.Error}
	s.Items = append(s.Items, yr.Items...)
	dr := collectDconf(o, s.CreatedAt)
	s.Collectors[dconf.Name] = snapshot.Collector{Available: dr.Available, Error: dr.Error}
	s.Items = append(s.Items, dr.Items...)
	if s.Items == nil {
		s.Items = []item.Item{}
	}
	return s, nil
}

// collectSnap lists the snaps; the previous snapshot with snap keeps the
// channels when snapd is not running.
func collectSnap(o scanOpts, boundary time.Time) snap.Result {
	opts := snap.Options{Root: o.root, Boundary: boundary}
	if o.dir != "" {
		if prev, err := snapshot.LatestWith(o.dir, snap.Name); err == nil && prev != nil {
			opts.Previous = map[string]item.Item{}
			for _, it := range prev.Items {
				if it.Source == snap.Name {
					opts.Previous[it.ID] = it
				}
			}
		}
	}
	return snap.Collect(opts)
}

// collectDconf scans the desktop settings; the previous snapshot with dconf
// dates what changed since then.
func collectDconf(o scanOpts, now time.Time) dconf.Result {
	opts := dconf.Options{Root: o.root, Home: o.userHome(), CurrentDesktop: os.Getenv("XDG_CURRENT_DESKTOP"), Now: now}
	if o.dir != "" {
		if prev, err := snapshot.LatestWith(o.dir, dconf.Name); err == nil && prev != nil {
			opts.PreviousAt = prev.CreatedAt
			opts.Previous = map[string]item.Item{}
			for _, it := range prev.Items {
				if it.Source == dconf.Name {
					opts.Previous[it.ID] = it
				}
			}
		}
	}
	return dconf.Collect(opts)
}

// frozenApt returns the apt items of the first snapshot with apt, and that
// snapshot's install date: their classification survives the rotation of apt's
// history (re-dated by apt.Collect when the install date was changed since).
func frozenApt(dir string) (map[string]item.Item, time.Time) {
	if dir == "" {
		return nil, time.Time{}
	}
	first, err := snapshot.OldestWith(dir, apt.Name)
	if err != nil || first == nil {
		return nil, time.Time{}
	}
	m := map[string]item.Item{}
	for _, it := range first.Items {
		if it.Source == apt.Name {
			m[it.ID] = it
		}
	}
	return m, first.InstallBoundary.Time
}

func boundary(o scanOpts) (etc.Boundary, error) {
	if o.installDate != "" {
		if t, err := time.ParseInLocation("2006-01-02T15:04", o.installDate, time.Local); err == nil {
			return etc.Boundary{Time: t, Source: "flag", Origin: "flag"}, nil
		}
		t, err := time.ParseInLocation("2006-01-02", o.installDate, time.Local)
		if err != nil {
			return etc.Boundary{}, exitError{1, "--install-date must be YYYY-MM-DD or YYYY-MM-DDTHH:MM"}
		}
		return etc.Boundary{Time: t.Add(24*time.Hour - time.Nanosecond), Source: "flag-day", Origin: "flag-day"}, nil
	}
	if o.dir != "" {
		// the newest snapshot's date: every saved scan carries it forward, so a date
		// given once with --install-date is kept
		prev, err := snapshot.LatestBoundary(o.dir)
		if err != nil {
			return etc.Boundary{}, err
		}
		if prev != nil {
			return etc.Boundary{Time: prev.InstallBoundary.Time, Source: "snapshot", Origin: origin(prev.InstallBoundary)}, nil
		}
	}
	return etc.FindBoundary(o.root)
}

func cmdDiff(args []string, out io.Writer) error {
	var files []string
	asJSON, all := false, false
	o := scanOpts{root: "/"}
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--json":
			asJSON = true
		case a == "--all":
			all = true
		case a == "--root" && i+1 < len(args): // tests
			o.root = args[i+1]
			i++
		case a == "--home" && i+1 < len(args): // tests
			o.home = args[i+1]
			i++
		case strings.HasPrefix(a, "-"):
			return exitError{1, "usage: hostprint diff [A] [B] [--all] [--json]"}
		default:
			files = append(files, a)
		}
	}
	if len(files) > 2 {
		return exitError{1, "usage: hostprint diff [A] [B] [--all] [--json]"}
	}
	dir, err := snapshot.Dir()
	if err != nil {
		return err
	}
	o.dir = dir
	var a, b *snapshot.Snapshot
	switch len(files) {
	case 0:
		if a, err = snapshot.Latest(dir); err != nil {
			return err
		}
		if a == nil {
			return exitError{1, "no saved snapshot: run `hostprint scan` first"}
		}
	default:
		if a, err = loadArg(dir, files[0]); err != nil {
			return err
		}
	}
	if len(files) == 2 {
		if b, err = loadArg(dir, files[1]); err != nil {
			return err
		}
	} else if b, err = scan(o); err != nil {
		return err
	}
	r := diff.Compare(a, b)
	if asJSON {
		return writeJSON(out, r)
	}
	hidden := 0
	if !all {
		r, hidden = hideNoise(r)
	}
	printDiff(out, a, b, r)
	if hidden > 0 {
		fmt.Fprintf(out, "\n(+ %d changes to app state or automatic switches, like window sizes or the day/night theme, not listed — `hostprint diff --all` lists them)\n", hidden)
	}
	return nil
}

// noise: dconf keys written by apps while you use them (app state, private), and
// settings an extension switches by itself (day/night theme).
func noise(it *item.Item) bool {
	return it == nil || (it.Source == dconf.Name && ((it.Class == item.ClassGenerated &&
		(it.Reason == dconf.ReasonAppState || it.Reason == dconf.ReasonPrivate)) || it.Meta["auto"] != ""))
}

// hideNoise drops changes where both sides are app state (an app that appears or
// a window that moved); a key that becomes or stops being yours stays.
func hideNoise(r diff.Result) (diff.Result, int) {
	n := 0
	keep := func(cs []diff.Change) []diff.Change {
		out := []diff.Change{}
		for _, c := range cs {
			if noise(c.A) && noise(c.B) {
				n++
				continue
			}
			out = append(out, c)
		}
		return out
	}
	r.Added, r.Removed, r.Changed = keep(r.Added), keep(r.Removed), keep(r.Changed)
	return r, n
}

func loadArg(dir, arg string) (*snapshot.Snapshot, error) {
	p := arg
	if _, err := os.Stat(p); err != nil {
		p = filepath.Join(dir, arg)
		if !strings.HasSuffix(p, ".json") {
			p += ".json"
		}
		if _, err := os.Stat(p); err != nil {
			return nil, exitError{1, fmt.Sprintf("snapshot %q not found (neither a file nor a name in %s)", arg, dir)}
		}
	}
	return snapshot.Load(p)
}

func writeJSON(out io.Writer, v any) error {
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// ---- text output ----

func localTime(t time.Time) string { return t.Local().Format("2006-01-02 15:04:05") }

func printScan(out io.Writer, s *snapshot.Snapshot, all, firstDconf bool, notes []string) {
	fmt.Fprintf(out, "hostprint scan — %s · install finished %s (%s)\n",
		s.CreatedAt.Local().Format("2006-01-02 15:04"), localTime(s.InstallBoundary.Time),
		boundaryLabel(s.InstallBoundary))
	bySource := map[string][]item.Item{}
	for _, it := range s.Items {
		bySource[it.Source] = append(bySource[it.Source], it)
	}

	fmt.Fprintln(out, "\n== Files in /etc ==")
	if c := s.Collectors[etc.Name]; !c.Available {
		fmt.Fprintf(out, "not available — %s\n", c.Error)
	} else {
		groups := byClass(bySource[etc.Name])
		section(out, "Changed by you", groups[item.ClassChanged])
		section(out, "Changed with a tool", groups[item.ClassTool])
		section(out, "Not readable as this user (run with sudo later to check them)", groups[item.ClassUnknown])
		generatedLine(out, "Generated by the system", groups[item.ClassGenerated], all, true)
	}

	fmt.Fprintln(out, "\n== Packages (apt) ==")
	if c := s.Collectors[apt.Name]; !c.Available {
		fmt.Fprintf(out, "not available — %s\n", c.Error)
	} else {
		if c.Error != "" {
			fmt.Fprintln(out, c.Error)
		}
		var installed, removed []item.Item
		groups := byClass(bySource[apt.Name])
		for _, it := range groups[item.ClassChanged] {
			if it.State == item.StateAbsent {
				removed = append(removed, it)
			} else {
				installed = append(installed, it)
			}
		}
		section(out, "Installed by you", installed)
		section(out, "Removed by you (they came with the system)", removed)
		section(out, "Removed, origin unknown (the apt history does not reach the install)", groups[item.ClassUnknown])
		generatedLine(out, "From the install", groups[item.ClassGenerated], all, false)
	}
	fmt.Fprintln(out, "\n== Apps (snap) ==")
	if c := s.Collectors[snap.Name]; !c.Available {
		fmt.Fprintf(out, "not available — %s\n", c.Error)
	} else {
		if c.Error != "" {
			fmt.Fprintln(out, "Note: "+c.Error)
		}
		var installed, channel, removed, fromInstall, system []item.Item
		for _, it := range bySource[snap.Name] {
			switch {
			case it.Class == item.ClassChanged && it.State == item.StateAbsent:
				removed = append(removed, it)
			case it.Class == item.ClassChanged && it.Meta["seeded"] == "1":
				channel = append(channel, it)
			case it.Class == item.ClassChanged:
				installed = append(installed, it)
			case it.Reason == snap.ReasonInstall:
				fromInstall = append(fromInstall, it)
			default:
				system = append(system, it)
			}
		}
		section(out, "Installed by you", installed)
		section(out, "Came with the system, channel changed by you (stable → beta, edge…)", channel)
		section(out, "Removed by you (they came with the system)", removed)
		if all {
			section(out, "From the install", fromInstall)
			section(out, "System and dependencies (bases, runtimes)", system)
		} else if len(fromInstall)+len(system) > 0 {
			fmt.Fprintf(out, "\nFrom the install: %d · system and dependencies: %d (bases, runtimes) — `hostprint scan --all` lists them\n", len(fromInstall), len(system))
		}
	}

	printServices(out, s, bySource[systemd.Name], all)

	fmt.Fprintln(out, "\n== Desktop settings (dconf) ==")
	if c := s.Collectors[dconf.Name]; !c.Available {
		fmt.Fprintf(out, "not available — %s\n", c.Error)
	} else {
		if c.Error != "" {
			fmt.Fprintln(out, "Note: "+c.Error)
		}
		groups := byClass(bySource[dconf.Name])
		section(out, "Changed by you", groups[item.ClassChanged])
		section(out, "Changed by an extension or app", groups[item.ClassTool])
		section(out, "Not readable", groups[item.ClassUnknown])
		generatedLine(out, "Not changed by you", groups[item.ClassGenerated], all, true)
		if firstDconf {
			fmt.Fprintln(out, "\ndconf keeps no dates: from the next scan on, hostprint dates what changed between two scans.")
		}
	}

	if origin(s.InstallBoundary) == "flag-day" {
		fmt.Fprintln(out, "\nNote: --install-date without a time counts the whole install day as \"the install\"; add THH:MM to be precise.")
	}
	for _, n := range notes {
		fmt.Fprintln(out, "\n"+n)
	}
	if s.Path != "" {
		fmt.Fprintf(out, "\nSnapshot saved: %s\n", s.Path)
	}
}

func byClass(items []item.Item) map[string][]item.Item {
	g := map[string][]item.Item{}
	for _, it := range items {
		g[it.Class] = append(g[it.Class], it)
	}
	return g
}

func generatedLine(out io.Writer, title string, gen []item.Item, all, reasons bool) {
	if len(gen) == 0 {
		return
	}
	if all {
		section(out, title, gen)
		return
	}
	detail := ""
	if reasons {
		byReason := map[string]int{}
		for _, it := range gen {
			byReason[it.Reason]++
		}
		keys := make([]string, 0, len(byReason))
		for r := range byReason {
			keys = append(keys, r)
		}
		sort.Slice(keys, func(i, j int) bool {
			if byReason[keys[i]] != byReason[keys[j]] {
				return byReason[keys[i]] > byReason[keys[j]]
			}
			return keys[i] < keys[j]
		})
		parts := make([]string, len(keys))
		for i, r := range keys {
			parts[i] = fmt.Sprintf("%s %d", reasonLabel(r), byReason[r])
		}
		detail = " (" + strings.Join(parts, ", ") + ")"
	}
	fmt.Fprintf(out, "\n%s: %d%s — `hostprint scan --all` lists them\n", title, len(gen), detail)
}

// reasonLabel says a reason code in plain words (dconf's; /etc's are already words).
func reasonLabel(r string) string {
	switch r {
	case dconf.ReasonAppState:
		return "app state (window sizes, last folders…)"
	case dconf.ReasonDefault:
		return "set to the default"
	case dconf.ReasonNoSchema:
		return "left by removed apps"
	case dconf.ReasonPrivate:
		return "location, not stored"
	case dconf.ReasonIgnored:
		return "ignored by GNOME (invalid value)"
	case dconf.ReasonFirstLogin:
		return "set at first login"
	}
	return r
}

func section(out io.Writer, title string, items []item.Item) {
	if len(items) == 0 {
		return
	}
	fmt.Fprintf(out, "\n%s (%d):\n", title, len(items))
	for _, it := range items {
		fmt.Fprintf(out, "  %s\n", line(it))
	}
}

func line(it item.Item) string {
	date := "          "
	if !it.When.IsZero() {
		date = it.When.Local().Format("2006-01-02")
	}
	var notes []string
	if it.Kind == item.KindEtcConffile {
		if p := it.Meta["package"]; p != "" {
			notes = append(notes, "config of "+p)
		} else {
			notes = append(notes, "managed by "+it.Meta["manager"])
		}
	}
	if it.Kind == snap.Kind {
		var sn []string
		if ch := it.Meta["channel"]; ch != "" && it.State != item.StateAbsent {
			sn = append(sn, ch)
		}
		if c := it.Meta["confinement"]; c == "classic" || c == "devmode" {
			sn = append(sn, c)
		}
		if it.Meta["disabled"] == "1" {
			sn = append(sn, "disabled")
		}
		if n := it.Meta["note"]; n != "" {
			sn = append(sn, n)
		}
		if it.WhenSource == "revision" {
			sn = append(sn, "date of the last update")
		}
		if it.Reason != "" {
			sn = append(sn, it.Reason)
		}
		s := fmt.Sprintf("%s   %-10s %s", date, it.State, it.Path())
		if len(sn) > 0 {
			s += "  (" + strings.Join(sn, ", ") + ")"
		}
		return s
	}
	if it.Kind == systemd.KindFile {
		return serviceFileLine(it)
	}
	if it.Kind == systemd.KindLink {
		s := fmt.Sprintf("%s   %-10s %s", date, it.State, it.Path())
		if t := strings.TrimPrefix(it.Value, "link:"); t != it.Value {
			s += " → " + t
		}
		if n := linkNote(it); n != "" {
			s += "  (" + n + ")"
		}
		return s
	}
	if it.Kind == apt.KindPackage {
		if h := it.Meta["how"]; h != "" {
			notes = append(notes, h)
		}
		if it.Meta["local_deb"] == "1" {
			notes = append(notes, "from a local .deb: keep the file")
		}
		if n := it.Meta["note"]; n != "" {
			notes = append(notes, n)
		}
	}
	if it.Reason != "" && it.Kind != apt.KindPackage {
		notes = append(notes, it.Reason)
	}
	if e := it.Meta["error"]; e != "" && it.State == item.StateUnreadable {
		notes = append(notes, e)
	}
	warn := "  "
	if it.Meta["secret"] != "" {
		warn = "⚠ "
		if it.Kind == dconf.Kind {
			notes = append(notes, "may hold a secret: value not stored")
		} else {
			notes = append(notes, "may hold a secret: content not hashed")
		}
	}
	if it.Kind == dconf.Kind {
		if why := it.Meta["why"]; why != "" {
			notes = append(notes, why)
		}
		if a := it.Meta["auto"]; a != "" {
			notes = append(notes, a)
		}
		if it.Meta["default_uncertain"] != "" {
			notes = append(notes, "default uncertain: it depends on the desktop")
		}
		if it.Meta["localised"] != "" {
			notes = append(notes, "the default depends on the language")
		}
		if a := it.Meta["after"]; a != "" && !it.When.IsZero() {
			if t, err := time.Parse(time.RFC3339, a); err == nil {
				date = t.Local().Format("2006-01-02") + "…" + it.When.Local().Format("01-02")
			}
		}
		s := fmt.Sprintf("%s %s%s", date, warn, it.Path())
		if v := it.Meta["value"]; v != "" {
			s += " = " + v
		}
		if len(notes) > 0 {
			s += "  (" + strings.Join(notes, "; ") + ")"
		}
		return s
	}
	s := fmt.Sprintf("%s %s%-10s %s", date, warn, it.State, it.Path())
	if len(notes) > 0 {
		s += "  (" + strings.Join(notes, "; ") + ")"
	}
	return s
}

func boundaryLabel(b snapshot.Boundary) string {
	from := map[string]string{
		"installer-logs": "from /var/log/installer",
		"flag":           "from --install-date",
		"flag-day":       "from --install-date",
	}
	if b.Source == "snapshot" {
		if f := from[origin(b)]; f != "" {
			return "kept from your last scan, " + f
		}
		return "kept from your last scan"
	}
	if f := from[b.Source]; f != "" {
		return f
	}
	return b.Source
}

func printDiff(out io.Writer, a, b *snapshot.Snapshot, r diff.Result) {
	name := func(s *snapshot.Snapshot) string {
		if s.Path != "" {
			return filepath.Base(s.Path)
		}
		return "now (not saved)"
	}
	fmt.Fprintf(out, "hostprint diff — %s → %s\n", name(a), name(b))
	newNote := func() {
		if len(r.NewCollectors) > 0 {
			fmt.Fprintf(out, "\nNote: %s did not exist in the older snapshot: its items are not compared (run `hostprint scan` to save a new baseline).\n", strings.Join(r.NewCollectors, ", "))
		}
	}
	if ab, bb := a.InstallBoundary.Time, b.InstallBoundary.Time; !ab.IsZero() && !bb.IsZero() && !ab.Equal(bb) {
		fmt.Fprintf(out, "\nNote: the install date changed between these scans (%s → %s): files in /etc and packages may show as added, removed or reclassified because of it, not because of something you did.\n", localTime(ab), localTime(bb))
	}
	if r.Empty() {
		fmt.Fprintln(out, "\nNo differences.")
		newNote()
		return
	}
	if r.RulesChanged {
		fmt.Fprintln(out, "\nNote: hostprint's rules changed between the two snapshots: see \"Reclassified\".")
	}
	diffSection(out, "Added", r.Added, func(c diff.Change) string { return line(*c.B) })
	diffSection(out, "Removed", r.Removed, func(c diff.Change) string { return line(*c.A) })
	diffSection(out, "Changed", r.Changed, func(c diff.Change) string {
		s := line(*c.B)
		if c.A.State != c.B.State {
			s += fmt.Sprintf("  [%s → %s]", c.A.State, c.B.State)
		}
		return s
	})
	diffSection(out, "Reclassified (class changed — by hostprint's rules or by what you did)", r.Reclassified, func(c diff.Change) string {
		return fmt.Sprintf("%s  [%s → %s]", c.B.Path(), cls(*c.A), cls(*c.B))
	})
	var unknown []diff.Change
	unknownBy := map[string]int{}
	for _, c := range r.Unknown {
		if strings.HasPrefix(c.ID, "dconf:") {
			unknownBy[dconf.Name]++
			continue
		}
		unknown = append(unknown, c)
	}
	diffSection(out, "Unknown (a collector was not available)", unknown, func(c diff.Change) string { return c.ID })
	if n := unknownBy[dconf.Name]; n > 0 {
		fmt.Fprintf(out, "\nDesktop settings not compared: dconf was not available in one of the two scans (%d keys).\n", n)
	}
	newNote()
}

func cls(it item.Item) string {
	if it.Reason != "" {
		return it.Class + "/" + it.Reason
	}
	return it.Class
}

func diffSection(out io.Writer, title string, cs []diff.Change, f func(diff.Change) string) {
	if len(cs) == 0 {
		return
	}
	fmt.Fprintf(out, "\n%s (%d):\n", title, len(cs))
	for _, c := range cs {
		fmt.Fprintf(out, "  %s\n", f(c))
	}
}

// ---- since ----

// parseSince accepts YYYY-MM-DD, today, yesterday or <N>d (N×24 hours ago).
func parseSince(arg string, now time.Time) (time.Time, error) {
	day := func(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local) }
	switch arg {
	case "today":
		return day(now), nil
	case "yesterday":
		return day(now).AddDate(0, 0, -1), nil
	}
	if n, ok := strings.CutSuffix(arg, "d"); ok {
		var days int
		if _, err := fmt.Sscanf(n, "%d", &days); err == nil && days >= 0 && days <= 36500 && fmt.Sprint(days) == n {
			return now.Add(-time.Duration(days) * 24 * time.Hour), nil
		}
	}
	t, err := time.ParseInLocation("2006-01-02", arg, time.Local)
	if err != nil {
		return time.Time{}, exitError{1, "since: the date must be YYYY-MM-DD, today, yesterday or <N>d (e.g. 7d)"}
	}
	return t, nil
}

type sinceEvent struct {
	At          time.Time `json:"at"`
	Source      string    `json:"source"`
	Kind        string    `json:"kind"`
	What        []string  `json:"what"`
	How         string    `json:"how,omitempty"`
	Command     string    `json:"command,omitempty"`
	Count       int       `json:"count,omitempty"`
	Interrupted bool      `json:"interrupted,omitempty"`
	Installer   bool      `json:"installer,omitempty"`
	After       time.Time `json:"after,omitempty"` // dconf: changed between After and At
}

func cmdSince(args []string, out io.Writer) error {
	asJSON := false
	o := scanOpts{root: "/"}
	var dateArg string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--json":
			asJSON = true
		case a == "--root" && i+1 < len(args): // tests
			o.root = args[i+1]
			i++
		case a == "--home" && i+1 < len(args): // tests
			o.home = args[i+1]
			i++
		case strings.HasPrefix(a, "-") || dateArg != "":
			return exitError{1, "usage: hostprint since <YYYY-MM-DD|today|yesterday|Nd> [--json]"}
		default:
			dateArg = a
		}
	}
	if dateArg == "" {
		return exitError{1, "usage: hostprint since <YYYY-MM-DD|today|yesterday|Nd> [--json]"}
	}
	since, err := parseSince(dateArg, time.Now())
	if err != nil {
		return err
	}
	dir, err := snapshot.Dir()
	if err != nil {
		return err
	}
	o.dir = dir
	b, err := boundary(o)
	if err != nil {
		return err
	}
	var events []sinceEvent
	ar := apt.Collect(apt.Options{Root: o.root, Boundary: b.Time})
	if ar.Available {
		pkgs, _, _ := dpkg.Packages(o.root)
		for _, e := range apt.Events(ar.Txs, pkgs, ar.Native, since, b.Time) {
			events = append(events, sinceEvent{At: e.At, Source: apt.Name, Kind: e.Kind, What: e.Packages, How: e.How,
				Command: e.Command, Count: e.Count, Interrupted: e.Interrupted, Installer: e.Installer})
		}
	}
	er := etc.Collect(etc.Options{Root: o.root, Boundary: b})
	generated := 0
	if er.Available {
		for _, it := range er.Items {
			if it.When.IsZero() || it.When.Before(since) {
				continue
			}
			if it.Class == item.ClassGenerated {
				generated++
				continue
			}
			events = append(events, sinceEvent{At: it.When, Source: etc.Name, Kind: it.State + "/" + it.Class, What: []string{it.Path()}})
		}
	}
	sr := collectSnap(o, b.Time)
	if sr.Available {
		for _, it := range sr.Items {
			// installs of yours, dated by the folder's birth (a fallback date is a refresh, not an install)
			if it.Class != item.ClassChanged || it.State != item.StatePresent || it.WhenSource != "birth" || it.Meta["seeded"] == "1" || it.When.Before(since) {
				continue
			}
			events = append(events, sinceEvent{At: it.When, Source: snap.Name, Kind: "snap-installed", What: []string{it.Path()}})
		}
	}
	yr := systemd.Collect(systemdOptions(o, b.Time))
	if yr.Available {
		events = append(events, serviceEvents(yr.Items, since)...)
	}
	dr := collectDconf(o, time.Now())
	if dr.Available {
		for _, it := range dr.Items {
			if it.When.IsZero() || it.When.Before(since) || !sinceSetting(it) {
				continue
			}
			what := it.Path()
			if v := it.Meta["value"]; v != "" {
				what += " = " + v
			}
			e := sinceEvent{At: it.When, Source: dconf.Name, Kind: "setting/" + it.Class, What: []string{what}}
			if a, err := time.Parse(time.RFC3339, it.Meta["after"]); err == nil {
				e.After = a
			}
			events = append(events, e)
		}
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].At.Before(events[j].At) })
	if asJSON {
		if events == nil {
			events = []sinceEvent{}
		}
		return writeJSON(out, events)
	}
	fmt.Fprintf(out, "hostprint since %s\n\n", since.Format("2006-01-02 15:04"))
	if len(events) == 0 {
		fmt.Fprintln(out, "Nothing found.")
	}
	for _, e := range events {
		fmt.Fprintf(out, "%s  %s\n", e.At.Local().Format("2006-01-02 15:04"), sinceLine(e))
	}
	if generated > 0 {
		fmt.Fprintf(out, "\n(+ %d files in /etc written by the system, not listed)\n", generated)
	}
	if !ar.Available {
		fmt.Fprintf(out, "\napt: not available — %s\n", ar.Error)
	}
	if !er.Available {
		fmt.Fprintf(out, "\n/etc: not available — %s\n", er.Error)
	}
	return nil
}

// sinceSetting reports whether a dconf item belongs in the timeline: a change of
// yours or of a tool, but not a setting an extension switches by itself (day/night).
func sinceSetting(it item.Item) bool {
	return (it.Class == item.ClassChanged || it.Class == item.ClassTool) && it.Meta["auto"] == ""
}

func sinceLine(e sinceEvent) string {
	var s string
	switch e.Kind {
	case "installed":
		s = "installed " + strings.Join(e.What, " ")
	case "snap-installed":
		s = "installed snap " + strings.Join(e.What, " ")
	case "removed":
		s = "removed " + strings.Join(e.What, " ")
	case "service-on":
		s = "turned on service " + strings.Join(e.What, " ")
	case "service-masked":
		s = "masked service " + strings.Join(e.What, " ")
	case "unit-file":
		s = "added unit file " + strings.Join(e.What, " ")
	case "upgraded":
		s = "upgraded " + plural(e.Count, "package")
	case "removed-by-system":
		s = plural(e.Count, "package") + " removed by a GNOME tool (Software Updater / Language Support)"
	case "setting/" + item.ClassChanged, "setting/" + item.ClassTool:
		s = "setting " + strings.Join(e.What, " ")
		if e.Kind == "setting/"+item.ClassTool {
			s = "setting changed by an extension: " + strings.Join(e.What, " ")
		}
		if !e.After.IsZero() {
			s += "  (changed between the scans of " + e.After.Local().Format("2006-01-02 15:04") + " and " + e.At.Local().Format("2006-01-02 15:04") + ")"
		}
		return s
	default: // /etc: kind is "<state>/<class>"
		state, class, _ := strings.Cut(e.Kind, "/")
		verb := map[string]string{item.ClassChanged: "changed", item.ClassTool: "changed with a tool", item.ClassUnknown: "changed (not readable)"}[class]
		if state == item.StateAbsent {
			verb = "deleted"
		}
		s = verb + " " + strings.Join(e.What, " ")
	}
	var notes []string
	if e.How != "" && (e.Kind == "installed" || e.Kind == "removed") {
		notes = append(notes, e.How)
	}
	if e.Installer {
		notes = append(notes, "during the install")
	}
	if e.Interrupted {
		notes = append(notes, "interrupted")
	}
	if len(notes) > 0 {
		s += "  (" + strings.Join(notes, "; ") + ")"
	}
	return s
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
