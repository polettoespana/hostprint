package systemd

import (
	"bufio"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// RulesVersion changes whenever the classification below changes.
const RulesVersion = 1

// Reasons of generated (not "by you") items.
const (
	ReasonSnapd          = "snapd"           // written by snapd for an installed snap
	ReasonPackageScript  = "package-script"  // a package's own script, without deb-systemd-helper
	ReasonPackage        = "package"         // turned on by its package (deb-systemd-helper)
	ReasonPackageRemoved = "package-removed" // masked by deb-systemd-helper when its package was removed
	ReasonInstall        = "install"         // already there when the system was installed
)

// unit types systemd loads; anything else in a unit folder (.bak, ~, .dpkg-old) is ignored, as systemd does
var unitSuffixes = []string{".service", ".socket", ".timer", ".path", ".mount", ".automount", ".swap", ".target", ".slice"}

func isUnitName(name string) bool {
	for _, s := range unitSuffixes {
		if strings.HasSuffix(name, s) && len(name) > len(s) {
			return true
		}
	}
	return false
}

// isSnapd: snapd writes snap-<name>-<rev>.mount and snap.<name>.<app>.service (and their drop-in folders).
func isSnapd(rel, target string) bool {
	for _, part := range strings.Split(rel, "/") {
		if snapName(part) {
			return true
		}
	}
	return target != "" && snapName(path.Base(target))
}

func snapName(n string) bool {
	return (strings.HasPrefix(n, "snap-") && strings.HasSuffix(n, ".mount")) || strings.HasPrefix(n, "snap.")
}

// packageScripts: links that a package's own script makes with plain `systemctl enable` or `ln -s`,
// so deb-systemd-helper has no record of them. Checked on Ubuntu 26.04 (2026-12-01):
// systemd.postinst enables these three on new installs; gdm3.postinst recreates
// display-manager.service at every configure (see displayManager).
var packageScripts = map[string]bool{
	"getty.target.wants/getty@tty1.service":       true,
	"multi-user.target.wants/remote-fs.target":    true,
	"sysinit.target.wants/systemd-pstore.service": true,
}

// displayManager: display-manager.service pointing to the display manager named in
// /etc/X11/default-display-manager was written by that display manager's package.
func displayManager(root, target string) bool {
	b, err := os.ReadFile(filepath.Join(root, "etc/X11/default-display-manager"))
	if err != nil {
		return false
	}
	dm := path.Base(strings.TrimSpace(string(b)))
	return dm != "" && dm != "." && path.Base(target) == dm+".service"
}

// presets are the systemd preset rules in force: the first matching line wins,
// files ordered by name, a file in an earlier folder hides one with the same name
// in a later folder. No match = enable (systemd's default).
type presets []presetRule

type presetRule struct {
	enable  bool
	pattern string
}

func readPresets(root string, dirs []string) presets {
	files := map[string]string{} // basename → path
	for _, d := range dirs {
		es, err := os.ReadDir(filepath.Join(root, d))
		if err != nil {
			continue
		}
		for _, e := range es {
			if !strings.HasSuffix(e.Name(), ".preset") {
				continue
			}
			if _, seen := files[e.Name()]; !seen {
				files[e.Name()] = filepath.Join(root, d, e.Name())
			}
		}
	}
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	var ps presets
	for _, n := range names {
		f, err := os.Open(files[n])
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			fs := strings.Fields(sc.Text())
			if len(fs) < 2 || strings.HasPrefix(fs[0], "#") || strings.HasPrefix(fs[0], ";") {
				continue
			}
			switch fs[0] {
			case "enable":
				ps = append(ps, presetRule{true, fs[1]})
			case "disable":
				ps = append(ps, presetRule{false, fs[1]})
			}
		}
		f.Close()
	}
	return ps
}

// enables reports whether the presets turn the unit on at install. An instance
// (getty@tty1.service) is matched by its template name too.
func (ps presets) enables(unit string) bool {
	cands := []string{unit}
	if at := strings.IndexByte(unit, '@'); at > 0 {
		if dot := strings.LastIndexByte(unit, '.'); dot > at {
			cands = append(cands, unit[:at+1]+unit[dot:])
		}
	}
	for _, r := range ps {
		for _, c := range cands {
			if ok, _ := path.Match(r.pattern, c); ok {
				return r.enable
			}
		}
	}
	return true
}
