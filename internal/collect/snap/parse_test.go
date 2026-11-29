package snap

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseSeed(t *testing.T) {
	// the two list forms, a missing channel, a classic snap, extra keys
	in := `snaps:
  -
    name: core24
    channel: stable
    file: core24_1643.snap
  - name: firefox
    channel: stable/ubuntu-26.04
    file: firefox_1.snap
  - name: example-ide
    classic: true
    unasserted: true
    file: example-ide_2.snap
other:
  - name: not-a-snap
`
	got := parseSeed(strings.NewReader(in))
	want := []seedSnap{
		{Name: "core24", Channel: "stable"},
		{Name: "firefox", Channel: "stable/ubuntu-26.04"},
		{Name: "example-ide", Channel: "stable", Classic: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
}

func TestParseMeta(t *testing.T) {
	// shaped like Firefox's: apps with nested names, plugs with providers (one in
	// the legacy snap:slot form), a non-content slot, a nested "name:" later on
	app := `name: example-browser
version: 161.0-1
summary: A browser
base: core26
apps:
  example-browser:
    command: example.launcher
    plugs:
    - desktop
confinement: strict
plugs:
  gnome-46-2404:
    interface: content
    target: $SNAP/gnome-platform
    default-provider: gnome-46-2404
  icon-themes:
    interface: content
    default-provider: gtk-common-themes:icon-themes
slots:
  dbus-daemon:
    interface: dbus
    name: org.example.browser
`
	m := parseMeta(strings.NewReader(app))
	if m.Name != "example-browser" || m.Version != "161.0-1" || m.Base != "core26" || m.Type != "app" || m.Confinement != "strict" || !m.HasApps || m.ContentSlot {
		t.Errorf("app: %+v", m)
	}
	if !reflect.DeepEqual(m.Providers, []string{"gnome-46-2404", "gtk-common-themes"}) {
		t.Errorf("providers: %v", m.Providers)
	}
	// a content runtime: no apps, a content slot; a classic snap; a base
	runtime := "name: gnome-46-2404\nversion: '0+git'\nbase: core24\nslots:\n  gnome-46-2404:\n    interface: content\n    read:\n    - /\n"
	if m := parseMeta(strings.NewReader(runtime)); m.HasApps || !m.ContentSlot || m.Version != "0+git" {
		t.Errorf("runtime: %+v", m)
	}
	if m := parseMeta(strings.NewReader("name: example-ide\nconfinement: classic\napps:\n  example-ide:\n    command: bin/ide\n")); m.Confinement != "classic" {
		t.Errorf("classic: %+v", m)
	}
	if m := parseMeta(strings.NewReader("name: core24\ntype: base\n")); m.Type != "base" || m.HasApps {
		t.Errorf("base: %+v", m)
	}
}
