package main

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/polettoespana/hostprint/internal/collect/systemd"
	"github.com/polettoespana/hostprint/internal/item"
)

// systemdGroups: one line per unit, not per link (turning cups off removes four links; it is one change).
func systemdGroups(items []item.Item) []group {
	var on, off, masked, files, unknown []item.Item
	for _, it := range items {
		switch {
		case it.Class == item.ClassUnknown:
			unknown = append(unknown, it)
		case it.Class != item.ClassChanged:
		case it.Kind == systemd.KindFile:
			files = append(files, it)
		case it.State == item.StateAbsent:
			off = append(off, it)
		case it.Meta["masked"] == "1":
			masked = append(masked, it)
		default:
			on = append(on, it)
		}
	}
	units := func(title, short string, its []item.Item) group {
		return group{title: title, short: short, items: its, n: countUnits(its),
			print: func(out io.Writer, g group, v view) { unitSection(out, g.title, g.items) }}
	}
	return []group{
		units("Turned on by you", "turned on", on),
		units("Turned off (their package had turned them on)", "turned off", off),
		units("Masked by you (they cannot start)", "masked", masked),
		{title: "Unit files and drop-ins you added", short: "unit files", items: files, n: len(files), print: printServiceFiles},
		plainGroup("Not readable", "not readable", unknown),
	}
}

func printServiceFiles(out io.Writer, g group, v view) {
	if len(g.items) == 0 {
		return
	}
	fmt.Fprintf(out, "\nUnit files and drop-ins you added (%d; the ones in /etc are also under \"Files in /etc\"):\n", len(g.items))
	for _, it := range g.items {
		fmt.Fprintf(out, "  %s\n", serviceFileLine(it))
	}
}

// systemdRest: what is not yours, counted (or listed with --all), and the reminder that the running state is not read.
func systemdRest(out io.Writer, items []item.Item, v view) {
	var gen []item.Item
	for _, it := range items {
		if it.Class != item.ClassChanged && it.Class != item.ClassUnknown {
			gen = append(gen, it)
		}
	}
	if len(gen) > 0 {
		if v.all {
			fmt.Fprintf(out, "\nNot changed by you (%d):\n", len(gen))
			for _, it := range gen {
				l := serviceFileLine(it)
				if it.Kind == systemd.KindLink {
					l = fmt.Sprintf("%s   %s → %s", dateOf(it.When), it.Path(), strings.TrimPrefix(it.Value, "link:"))
				}
				fmt.Fprintf(out, "  %s  (%s)\n", l, serviceReason(it.Reason))
			}
		} else {
			fmt.Fprintf(out, "\nNot changed by you: %d links and files (%s) — %s\n", len(gen), serviceReasonCounts(gen), v.hint("systemd"))
		}
	}
	fmt.Fprintln(out, "\nOnly what is set on disk is read: whether a service is running right now is not checked.")
}

// unitSection groups the links by unit: the latest date, and where each link hooks it.
func unitSection(out io.Writer, title string, items []item.Item) {
	if len(items) == 0 {
		return
	}
	type unit struct {
		name, scope string
		when        time.Time
		notes       []string
	}
	byKey := map[string]*unit{}
	var order []string
	for _, it := range items {
		key := unitKey(it)
		u := byKey[key]
		if u == nil {
			u = &unit{name: it.Meta["unit"], scope: it.Meta["scope"]}
			byKey[key] = u
			order = append(order, key)
		}
		if it.When.After(u.when) {
			u.when = it.When
		}
		if n := linkNote(it); n != "" && !contains(u.notes, n) {
			u.notes = append(u.notes, n)
		}
	}
	sort.Strings(order)
	fmt.Fprintf(out, "\n%s (%d):\n", title, len(order))
	for _, k := range order {
		u := byKey[k]
		notes := append([]string{}, u.notes...)
		switch u.scope {
		case systemd.ScopeUser:
			notes = append([]string{"your user"}, notes...)
		case systemd.ScopeGlobalUser:
			notes = append([]string{"every user"}, notes...)
		}
		date := dateOf(u.when)
		if u.when.IsZero() {
			notes = append(notes, "date unknown")
		}
		l := fmt.Sprintf("%s   %s", date, u.name)
		if len(notes) > 0 {
			l += "  (" + strings.Join(notes, "; ") + ")"
		}
		fmt.Fprintf(out, "  %s\n", l)
	}
}

// linkNote says in words where a link hooks the unit.
func linkNote(it item.Item) string {
	var n string
	switch wb := it.Meta["wanted_by"]; {
	case wb == "multi-user.target" || wb == "graphical.target":
		n = "at boot"
	case wb == "default.target" && it.Meta["scope"] != systemd.ScopeSystem:
		n = "at login"
	case wb == "timers.target":
		n = "on its schedule"
	case wb == "sockets.target" || wb == "paths.target":
		n = "when something asks for it"
	case wb != "":
		n = "with " + wb
	case it.Meta["alias"] != "":
		n = "also as " + it.Meta["alias"]
	case it.Meta["linked"] != "":
		n = "unit file linked from " + it.Meta["linked"]
	}
	if it.State == item.StateAbsent && it.Meta["wanted_by"] != "" {
		switch wb := it.Meta["wanted_by"]; wb {
		case "multi-user.target", "graphical.target":
			n = "it used to start at boot"
		case "default.target":
			n = "it used to start at login"
		default:
			n = "it used to start with " + wb
		}
	}
	if it.Meta["missing"] == "1" {
		if n != "" {
			n += ", "
		}
		n += "its unit is missing"
	}
	return n
}

func serviceFileLine(it item.Item) string {
	var notes []string
	switch {
	case it.Meta["dropin"] == "1":
		notes = append(notes, "drop-in for "+it.Meta["unit"])
	case it.Meta["overrides"] == "1":
		notes = append(notes, "replaces the package's unit")
	}
	if l := it.Meta["linked_from"]; l != "" {
		notes = append(notes, "linked as "+l)
	}
	if e := it.Meta["error"]; e != "" {
		notes = append(notes, e)
	}
	warn := "  "
	if it.Meta["secret"] != "" {
		warn = "⚠ "
		notes = append(notes, "may hold a secret: content not hashed")
	}
	s := fmt.Sprintf("%s %s%s", dateOf(it.When), warn, it.Path())
	if len(notes) > 0 {
		s += "  (" + strings.Join(notes, "; ") + ")"
	}
	return s
}

func serviceReason(r string) string {
	switch r {
	case systemd.ReasonPackage:
		return "turned on by its package"
	case systemd.ReasonPackageScript:
		return "set by its package's script"
	case systemd.ReasonPackageRemoved:
		return "masked when its package was removed"
	case systemd.ReasonInstall:
		return "from the install"
	case systemd.ReasonSnapd:
		return "snapd"
	}
	return r
}

func serviceReasonCounts(gen []item.Item) string {
	n := map[string]int{}
	for _, it := range gen {
		n[it.Reason]++
	}
	labels := []struct{ r, l string }{
		{systemd.ReasonPackage, "turned on by their packages"}, {systemd.ReasonSnapd, "snapd"},
		{systemd.ReasonInstall, "from the install"}, {systemd.ReasonPackageScript, "set by package scripts"},
		{systemd.ReasonPackageRemoved, "masked when their package was removed"},
	}
	var parts []string
	for _, x := range labels {
		if n[x.r] > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", x.l, n[x.r]))
		}
	}
	return strings.Join(parts, ", ")
}

func dateOf(t time.Time) string {
	if t.IsZero() {
		return "          "
	}
	return t.Local().Format("2006-01-02")
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

// serviceEvents are the timeline entries of the systemd collector: units turned on or
// masked, and unit files you added outside /etc (the /etc collector already dates those).
// A unit turned off has no date and is not in the timeline.
func serviceEvents(items []item.Item, since time.Time) []sinceEvent {
	var evs []sinceEvent
	seen := map[string]bool{}
	for _, it := range items {
		if it.Class != item.ClassChanged || it.State != item.StatePresent || it.When.IsZero() || it.When.Before(since) {
			continue
		}
		kind, what := "service-on", it.Meta["unit"]
		switch {
		case it.Kind == systemd.KindFile:
			if strings.HasPrefix(it.Path(), "/etc/") {
				continue
			}
			kind, what = "unit-file", it.Path()
		case it.Meta["masked"] == "1":
			kind = "service-masked"
		}
		if kind != "unit-file" {
			switch it.Meta["scope"] {
			case systemd.ScopeUser:
				what += " (your user)"
			case systemd.ScopeGlobalUser:
				what += " (every user)"
			}
		}
		key := kind + what + it.When.Format("200601021504")
		if seen[key] {
			continue
		}
		seen[key] = true
		evs = append(evs, sinceEvent{At: it.When, Source: systemd.Name, Kind: kind, What: []string{what}})
	}
	return evs
}

// systemdOptions: $XDG_CONFIG_HOME is honoured only for the real user (not with --home, used by tests).
func systemdOptions(o scanOpts, boundary time.Time) systemd.Options {
	opts := systemd.Options{Root: o.root, Home: o.userHome(), Boundary: boundary}
	if o.home == "" {
		opts.ConfigHome = os.Getenv("XDG_CONFIG_HOME")
	}
	return opts
}
