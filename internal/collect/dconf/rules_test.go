package dconf

import "testing"

// Every location key, by its real path (schema id → path checked with gsettings
// on Ubuntu 26.04): a rule written for the wrong directory would leak a location.
func TestPrivateKeysByRealPath(t *testing.T) {
	for _, p := range []string{
		"/org/gnome/shell/world-clocks/locations",
		"/org/gnome/clocks/world-clocks",
		"/org/gnome/shell/weather/locations",
		"/org/gnome/GWeather4/default-location",
		"/org/gnome/Weather/locations",
		"/org/gnome/settings-daemon/plugins/color/night-light-last-coordinates",
		"/org/gnome/shell/extensions/nightthemeswitcher/time/location",
		"/org/gnome/system/location/max-accuracy-level",
	} {
		i := len(p) - 1
		for p[i] != '/' {
			i--
		}
		if r, ok := match(rules, p[:i+1], p[i+1:]); !ok || r != ReasonPrivate {
			t.Errorf("%s: %q, want private", p, r)
		}
	}
	// settings that must stay settings
	for _, p := range []string{
		"/org/gnome/system/location/enabled",
		"/org/gnome/clocks/geolocation", // a boolean switch, not a location
		"/org/gnome/shell/weather/automatic-location",
		"/org/gnome/desktop/interface/cursor-blink-time",
		"/org/gnome/shell/extensions/dash-to-dock/animation-time",
		"/org/gnome/shell/extensions/tiling-assistant/window-gap",
		"/org/gnome/desktop/notifications/application/x/enable",
		"/org/gnome/desktop/app-folders/folders/54c24b45-cec8-44d7-8d14-c0a4a71bc1a0/name",
		"/org/gnome/Ptyxis/profile-uuids",
		"/org/gnome/settings-daemon/plugins/power/last-selected-power-profile",
	} {
		i := len(p) - 1
		for p[i] != '/' {
			i--
		}
		if r, ok := match(rules, p[:i+1], p[i+1:]); ok {
			t.Errorf("%s: matched %q, must stay a setting", p, r)
		}
	}
}
