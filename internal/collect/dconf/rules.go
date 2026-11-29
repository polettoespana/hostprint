package dconf

import "regexp"

// RulesVersion changes whenever the rules below change, so diff can tell a
// reclassification from a real change.
const RulesVersion = 3 // 2: first-login values from the fresh-user oracle (2026-11-29); 3: Night Theme Switcher's color-scheme (2026-11-29)

// Reasons of generated (not "changed by you") keys.
const (
	ReasonAppState   = "app-state"        // written by an app or the shell while you use it (window sizes, last folder…)
	ReasonPrivate    = "private"          // location and similar: never stored, only counted
	ReasonDefault    = "default-value"    // written, but equal to the default
	ReasonNoSchema   = "no-schema"        // no schema knows it: left by an app or extension that was removed
	ReasonIgnored    = "ignored-by-gnome" // wrong type or value: GNOME uses the default instead
	ReasonFirstLogin = "first-login"      // written by the system at the first login (gnome-initial-setup, shell)
)

// rule matches a key by the directory it lives in (a regexp anchored at the start
// of the dconf path, ending with "/") and by its name (anchored at both ends).
type rule struct {
	dir, key *regexp.Regexp
	reason   string
}

func r(dir, key, reason string) rule {
	return rule{regexp.MustCompile("^" + dir), regexp.MustCompile("^(?:" + key + ")$"), reason}
}

// rules are pairs (directory, key), never bare name patterns: a bare "*-time"
// would also hide cursor-blink-time, a bare "last-*" last-selected-power-profile.
// Every rule must leave alone the keys of the restore list's subtrees (rules_test.go).
var rules = []rule{
	// window geometry and similar state, in any app
	r(``, `window-(?:size|width|height|maximized|state|position)|initial-size`, ReasonAppState),
	r(`/org/gtk/(?:gtk4/)?settings/file-chooser/`, `sidebar-width|window-.*|last-folder-uri|date-format|type-format`, ReasonAppState),
	r(`/org/gtk/(?:gtk4/)?settings/color-chooser/`, `.*`, ReasonAppState),
	r(`/org/gnome/file-roller/`, `sidebar-size|name-column-width`, ReasonAppState),
	r(`/org/gnome/papers/`, `zoom|sidebar-page|document-directory`, ReasonAppState),
	r(`/org/gnome/TextEditor/`, `last-save-directory`, ReasonAppState),
	r(`/org/gnome/control-center/`, `last-panel`, ReasonAppState),
	r(`/net/nokyan/Resources/`, `last-viewed-page`, ReasonAppState),
	// bookkeeping written by apps
	r(`/apps/update-manager/`, `first-run|launch-count|launch-time|show-details`, ReasonAppState),
	r(`/com/ubuntu/update-notifier/`, `release-check-time`, ReasonAppState),
	r(`/org/gnome/Contacts/`, `did-initial-setup`, ReasonAppState),
	r(`/org/gnome/evolution-data-server/`, `migrated`, ReasonAppState),
	r(`/org/gnome/evolution-data-server/calendar/`, `reminders-past`, ReasonAppState),
	r(`/org/gnome/evolution/`, `default-address-book`, ReasonAppState),
	r(`/org/freedesktop/folks/`, `primary-store`, ReasonAppState),
	r(`/org/gnome/nautilus/preferences/`, `migrated-gtk-settings`, ReasonAppState),
	r(`/apps/seahorse/`, `.*`, ReasonAppState),
	r(`/org/gnome/shell/`, `app-picker-layout|welcome-dialog-last-shown-version`, ReasonAppState),
	r(`/org/gnome/shell/extensions/tiling-assistant/`, `last-version-installed|overridden-settings`, ReasonAppState),
	// the shell records every app that sent a notification; enable/show-banners stay settings
	r(`/org/gnome/desktop/notifications/`, `application-children`, ReasonAppState),
	r(`/org/gnome/desktop/notifications/application/[^/]+/`, `application-id`, ReasonAppState),
	// the file-chooser portal remembers the last folder per app
	r(`/org/gnome/portal/filechooser/`, `.*`, ReasonAppState),
	// the app grid's stock folders, written by the shell from the distribution's defaults
	r(`/org/gnome/desktop/app-folders/folders/(?:System|Utilities|YaST|Pardus)/`, `.*`, ReasonAppState),
	// location: never stored (decided 2026-11-29)
	r(`/org/gnome/settings-daemon/plugins/color/`, `night-light-last-coordinates`, ReasonPrivate),
	r(`/org/gnome/shell/extensions/nightthemeswitcher/time/`, `location`, ReasonPrivate),
	// (paths checked against the schemas: org.gnome.shell.world-clocks, org.gnome.clocks,
	// org.gnome.shell.weather, org.gnome.GWeather4, org.gnome.Weather)
	r(`/org/gnome/shell/world-clocks/`, `locations`, ReasonPrivate),
	r(`/org/gnome/clocks/`, `world-clocks`, ReasonPrivate),
	r(`/org/gnome/shell/weather/`, `locations`, ReasonPrivate),
	r(`/org/gnome/GWeather4/`, `default-location`, ReasonPrivate),
	r(`/org/gnome/GWeather/`, `default-location`, ReasonPrivate),
	r(`/org/gnome/Weather/`, `locations`, ReasonPrivate),
	r(`/org/gnome/system/location/`, `max-accuracy-level`, ReasonPrivate),
}

// sunrise/sunset of Night Theme Switcher are computed from the location unless
// the user set the times by hand (manual-schedule): see classify.
const ntsTime = "/org/gnome/shell/extensions/nightthemeswitcher/time/"

// firstLogin lists the values the system writes at a user's first login
// (gnome-initial-setup, the shell, the stock extensions): a key holding exactly
// that value was not set by the user; any other value was. Measured with a new
// account on Ubuntu 26.04 (fresh-user oracle, design decision D1, 2026-11-29).
// The keyboard layout is not here: it comes from /etc/default/keyboard (see firstLoginValue).
var firstLogin = map[string]string{
	"/org/gnome/desktop/app-folders/folder-children":                "['System', 'Utilities', 'YaST', 'Pardus']",
	"/org/gnome/shell/extensions/tiling-assistant/focus-hint-color": "'rgb(203,67,20)'",
	"/org/gnome/system/location/enabled":                            "true",
}

// inputSourcesKey is set at first login from the system keyboard layout.
const inputSourcesKey = "/org/gnome/desktop/input-sources/sources"

func match(rs []rule, dir, key string) (string, bool) {
	for _, x := range rs {
		if x.dir.MatchString(dir) && x.key.MatchString(key) {
			return x.reason, true
		}
	}
	return "", false
}

// toolRecords are keys where a tool records which settings it wrote itself:
// path → how to read the value. Those settings are "changed with a tool".
var toolRecords = map[string]string{
	"/org/gnome/shell/extensions/tiling-assistant/overridden-settings": "tiling-assistant",
}
