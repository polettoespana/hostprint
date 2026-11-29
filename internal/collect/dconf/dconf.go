// Package dconf is the collector of desktop settings: the keys of the user's
// dconf database (~/.config/dconf/user) that differ from the GSettings schema
// defaults, read directly from the files (no dconf/gsettings commands).
package dconf

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/polettoespana/hostprint/internal/gvariant"
	"github.com/polettoespana/hostprint/internal/gvdb"
	"github.com/polettoespana/hostprint/internal/item"
	"github.com/polettoespana/hostprint/internal/schema"
	"github.com/polettoespana/hostprint/internal/secrets"
)

// Name of the collector; Kind of its items.
const (
	Name = "dconf"
	Kind = "dconf-key"
)

// Options of a scan.
type Options struct {
	Root           string               // "/" on a real machine
	Home           string               // the user's home directory (absolute, inside Root)
	CurrentDesktop string               // $XDG_CURRENT_DESKTOP, used only to pick among several session files
	Previous       map[string]item.Item // dconf items of the previous snapshot (for "when")
	PreviousAt     time.Time            // when the previous snapshot was taken; zero if none
	Now            time.Time
}

// Result of a scan.
type Result struct {
	Available bool
	Error     string // why not available, or a warning
	Items     []item.Item
	Desktops  []string // desktop names used for the defaults
}

// Collect reads the user's dconf database and classifies every key.
func Collect(o Options) Result {
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	dbPath := filepath.Join(o.Root, o.Home, ".config/dconf/user")
	b, err := os.ReadFile(dbPath)
	if os.IsNotExist(err) {
		return Result{Error: "no dconf database (" + dbPath + "): no desktop settings to read"}
	}
	if err != nil {
		return Result{Error: err.Error()}
	}
	db, err := gvdb.Parse(b)
	if err != nil {
		return Result{Error: dbPath + ": " + err.Error()}
	}
	src, probs := schema.Load(schema.SystemDirs(o.Root, filepath.Join(o.Root, o.Home)), schema.ExtensionDirs(o.Root, filepath.Join(o.Root, o.Home)))
	if src.System == 0 {
		// without the system schemas every key would look "left by removed apps"
		msg := "no readable GSettings schemas in " + filepath.Join(o.Root, "/usr/share/glib-2.0/schemas")
		for _, p := range probs {
			msg += fmt.Sprintf("; %s: %v", p.Dir, p.Err)
		}
		return Result{Error: msg + ": desktop settings cannot be judged"}
	}
	desktops, desktopNote := Desktops(o.Root, o.CurrentDesktop)
	res := Result{Available: true, Desktops: desktops}
	var warnings []string
	for _, p := range probs {
		warnings = append(warnings, fmt.Sprintf("schemas in %s not readable: %v", p.Dir, p.Err))
	}
	if desktopNote != "" {
		warnings = append(warnings, desktopNote)
	}
	if _, err := os.Stat(filepath.Join(o.Root, "/etc/dconf/profile/user")); err == nil {
		warnings = append(warnings, "/etc/dconf/profile/user exists: system-wide dconf databases are not read yet")
	}

	// decode every value, grouped by directory (for relocatable schemas)
	type entry struct {
		path, dir, key string
		raw            []byte
		v              *gvariant.Value
		err            error
	}
	var entries []*entry
	byDir := map[string][]*entry{}
	for _, e := range db.Entries {
		if e.Type != gvdb.TypeValue || !strings.HasPrefix(e.Name, "/") || strings.HasSuffix(e.Name, "/") {
			continue
		}
		i := strings.LastIndexByte(e.Name, '/')
		en := &entry{path: e.Name, dir: e.Name[:i+1], key: e.Name[i+1:], raw: e.Value}
		en.v, en.err = gvariant.DecodeVariant(e.Value)
		entries = append(entries, en)
		byDir[en.dir] = append(byDir[en.dir], en)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].path < entries[j].path })

	// keys a tool says it wrote itself
	tools := map[string]string{}
	for _, en := range entries {
		if tool, ok := toolRecords[en.path]; ok && en.err == nil {
			for _, p := range toolKeys(en.v, src) {
				tools[p] = tool
			}
		}
	}
	// Night Theme Switcher: sunrise/sunset are the user's own times only with manual-schedule
	manualNTS := false
	for _, en := range byDir[ntsTime] {
		if en.key == "manual-schedule" && en.err == nil && en.v.Type.Code == 'b' && en.v.Bool {
			manualNTS = true
		}
	}

	// Night Theme Switcher sets color-scheme by itself at sunrise and sunset
	values := map[string]*gvariant.Value{}
	for _, en := range entries {
		if en.err == nil {
			values[en.path] = en.v
		}
	}
	ntsSchemes := nightThemeSwitcher(o.Root, filepath.Join(o.Root, o.Home), src, desktops, values)

	reloc := map[string]*schema.Schema{} // dir → matched relocatable schema
	for dir, es := range byDir {
		if src.HasPath(dir) {
			continue
		}
		keys := map[string]string{}
		for _, en := range es {
			if en.err == nil {
				keys[en.key] = en.v.Type.String()
			}
		}
		if s := matchRelocatable(src, dir, keys); s != nil {
			reloc[dir] = s
		}
	}

	for _, en := range entries {
		it := item.Item{Kind: Kind, ID: "dconf:" + en.path, State: item.StatePresent, Source: Name, Meta: map[string]string{}}
		if en.err != nil {
			it.State, it.Class, it.Value = item.StateUnreadable, item.ClassUnknown, "unreadable"
			it.Meta["error"] = en.err.Error()
			when(&it, o)
			res.Items = append(res.Items, it)
			continue
		}
		text := gvariant.Print(en.v)
		it.Value = "sha256:" + hash(en.raw)
		it.Meta["type"] = en.v.Type.String()
		keepText := true

		reason, isRule := match(rules, en.dir, en.key)
		if !isRule && en.dir == ntsTime && (en.key == "sunrise" || en.key == "sunset") && !manualNTS {
			reason, isRule = ReasonPrivate, true
		}
		var sc *schema.Schema
		var key *schema.Key
		if s, k := src.Lookup(en.path); k != nil {
			sc, key = s, k
		} else if s := reloc[en.dir]; s != nil {
			sc, key = s, s.Keys[en.key]
		}
		if sc != nil {
			it.Meta["schema"] = sc.ID
		}
		switch {
		case isRule && reason == ReasonPrivate:
			it.Class, it.Reason, it.Value = item.ClassGenerated, ReasonPrivate, "private"
			delete(it.Meta, "type")
			keepText = false
		case isRule:
			it.Class, it.Reason = item.ClassGenerated, reason
			keepText = false
		case tools[en.path] != "":
			it.Class, it.Reason = item.ClassTool, tools[en.path]
		case en.path == colorSchemeKey && en.v.Type.Code == 's' && ntsSchemes[en.v.Str]:
			// switched day/night by the extension. A manual "Dark Style" toggle lands here too while the
			// extension is active: the extension adopts it and overrides it at the next sunrise or
			// sunset (ColorSchemeSwitcher.js syncTimeToColorScheme), so it is not a lasting change of yours.
			it.Class, it.Reason = item.ClassTool, "night-theme-switcher"
			it.Meta["auto"] = "switched day/night"
		case key == nil:
			it.Class, it.Reason = item.ClassGenerated, ReasonNoSchema
		default:
			if ok, why := key.Accepts(en.v); !ok {
				it.Class, it.Reason = item.ClassGenerated, ReasonIgnored
				it.Meta["why"] = why
				break
			}
			def, _ := key.DefaultFor(desktops)
			it.Meta["default"] = gvariant.Print(def)
			if len(desktops) == 0 && len(key.Desktop) > 0 {
				it.Meta["default_uncertain"] = "the default depends on the desktop, which could not be determined"
			}
			if key.Localised {
				it.Meta["localised"] = "the default depends on the language"
			}
			switch {
			case gvariant.Equal(en.v, def):
				it.Class, it.Reason = item.ClassGenerated, ReasonDefault
			default:
				if fl, ok := firstLoginValue(o.Root, en.path); ok && fl == text {
					it.Class, it.Reason = item.ClassGenerated, ReasonFirstLogin
				} else {
					it.Class = item.ClassChanged
				}
			}
		}
		if it.Reason != ReasonPrivate {
			// on a hit nothing derived from the value is kept, not even a hash
			if why := secret(en.path, text); why != "" {
				it.Value = "secret"
				it.Meta["secret"] = why
				delete(it.Meta, "default")
				if it.Meta["why"] != "" {
					it.Meta["why"] = "value not accepted by the schema" // the detailed reason quotes the value
				}
			} else if keepText {
				it.Meta["value"] = text
			}
		}
		when(&it, o)
		res.Items = append(res.Items, it)
	}
	res.Error = strings.Join(warnings, "; ")
	return res
}

// firstLoginValue returns the value a new user gets for path at the first login.
func firstLoginValue(root, path string) (string, bool) {
	if path == inputSourcesKey {
		return systemInputSources(root)
	}
	v, ok := firstLogin[path]
	return v, ok
}

// systemInputSources builds the input sources gnome-initial-setup copies from the
// system keyboard (/etc/default/keyboard): [('xkb', 'it')], [('xkb', 'us+intl'), …].
func systemInputSources(root string) (string, bool) {
	b, err := os.ReadFile(filepath.Join(root, "/etc/default/keyboard"))
	if err != nil {
		return "", false
	}
	vals := map[string]string{}
	for _, l := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
		if ok {
			vals[k] = strings.Trim(v, `"'`)
		}
	}
	layouts := strings.Split(vals["XKBLAYOUT"], ",")
	variants := strings.Split(vals["XKBVARIANT"], ",")
	var parts []string
	for i, l := range layouts {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if i < len(variants) && strings.TrimSpace(variants[i]) != "" {
			l += "+" + strings.TrimSpace(variants[i])
		}
		parts = append(parts, "('xkb', '"+l+"')")
	}
	if len(parts) == 0 {
		return "", false
	}
	return "[" + strings.Join(parts, ", ") + "]", true
}

func hash(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// when keeps the date of an unchanged key from the previous snapshot; a new or
// changed key changed between the previous snapshot and now.
func when(it *item.Item, o Options) {
	if p, ok := o.Previous[it.ID]; ok && p.Value == it.Value {
		it.When, it.WhenSource = p.When, p.WhenSource
		if a := p.Meta["after"]; a != "" {
			it.Meta["after"] = a
		}
		return
	}
	if o.PreviousAt.IsZero() {
		it.WhenSource = "unknown" // dconf keeps no dates: known only between two snapshots
		return
	}
	it.When, it.WhenSource = o.Now.UTC(), "between-snapshots"
	it.Meta["after"] = o.PreviousAt.UTC().Format(time.RFC3339)
}

// secretWords are words of a key name that mean its value may be a secret.
var secretWords = map[string]bool{
	"password": true, "passwd": true, "pass": true, "passphrase": true, "pin": true, "secret": true,
	"token": true, "credential": true, "credentials": true, "apikey": true, "auth": true, "authentication": true,
}

var extraContents = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bbearer\s+[a-z0-9._~+/=-]{16,}`),
	regexp.MustCompile(`(?i)\bauthorization\s*:`),
}

// words splits a key or directory name into lower-case words: "-", "_", ".", "/"
// and camelCase boundaries ("authToken" → auth, token).
func words(s string) []string {
	var b strings.Builder
	for i, r := range s {
		if i > 0 && unicode.IsUpper(r) && unicode.IsLower(rune(s[i-1])) {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
	}
	return strings.FieldsFunc(strings.ToLower(b.String()), func(r rune) bool {
		return r == '-' || r == '_' || r == '.' || r == '/' || r == ' '
	})
}

// secret reports why a value must not be stored: its key path or its content.
func secret(path, text string) string {
	for _, w := range words(path) {
		if secretWords[w] {
			return "name"
		}
	}
	if secrets.ByContent([]byte(text)) {
		return "content"
	}
	for _, re := range extraContents {
		if re.MatchString(text) {
			return "content"
		}
	}
	return ""
}

// toolKeys reads a tool's record of the settings it wrote: an a{sv} whose keys
// are "<schema-id>.<key>" (tiling-assistant's overridden-settings).
func toolKeys(v *gvariant.Value, src *schema.Source) []string {
	if v.Type.String() != "a{sv}" {
		return nil
	}
	var out []string
	for _, e := range v.Children {
		full := e.Children[0].Str
		i := strings.LastIndexByte(full, '.')
		if i < 0 {
			continue
		}
		if s := src.ByID[full[:i]]; s != nil && s.Path != "" {
			out = append(out, s.Path+full[i+1:])
		}
	}
	return out
}

// matchRelocatable finds the relocatable schema used at dir: the ones whose keys
// include every key found there with the same type; among several, the one whose
// id is closest to the path (org.gnome.Ptyxis.Profile for /org/gnome/Ptyxis/Profiles/…).
// Nil when none or still ambiguous.
func matchRelocatable(src *schema.Source, dir string, keys map[string]string) *schema.Schema {
	if len(keys) == 0 {
		return nil
	}
	var cands []*schema.Schema
	for _, s := range src.Relocatable {
		ok := true
		for k, t := range keys {
			sk := s.Keys[k]
			if sk == nil || sk.Type != t {
				ok = false
				break
			}
		}
		if ok {
			cands = append(cands, s)
		}
	}
	if len(cands) <= 1 {
		if len(cands) == 1 {
			return cands[0]
		}
		return nil
	}
	best, bestScore, tie := (*schema.Schema)(nil), -1, false
	dirParts := strings.Split(strings.ToLower(strings.Trim(dir, "/")), "/")
	for _, s := range cands {
		idParts := strings.Split(strings.ToLower(s.ID), ".")
		n := 0
		for n < len(idParts) && n < len(dirParts) && strings.HasPrefix(dirParts[n], idParts[n]) {
			n++
		}
		switch {
		case n > bestScore:
			best, bestScore, tie = s, n, false
		case n == bestScore:
			tie = true
		}
	}
	if tie {
		return nil
	}
	return best
}

// Desktops returns the desktop names of the user's session, from the session
// files the system ships (DesktopNames= in /usr/share/{wayland-sessions,xsessions}/*.desktop).
// With several sessions installed, the one matching current (XDG_CURRENT_DESKTOP) is used.
// The note says why the names could not be determined.
func Desktops(root, current string) ([]string, string) {
	var sessions [][]string
	for _, d := range []string{"/usr/share/wayland-sessions", "/usr/share/xsessions"} {
		files, _ := filepath.Glob(filepath.Join(root, d, "*.desktop"))
		sort.Strings(files)
		for _, f := range files {
			if names := desktopNames(f); len(names) > 0 {
				sessions = append(sessions, names)
			}
		}
	}
	uniq := map[string][]string{}
	for _, s := range sessions {
		uniq[strings.Join(s, ":")] = s
	}
	switch {
	case len(uniq) == 1:
		for _, s := range uniq {
			return s, ""
		}
	case len(uniq) == 0:
		return nil, "no session file with DesktopNames: defaults that depend on the desktop are uncertain"
	}
	if s, ok := uniq[current]; ok {
		return s, ""
	}
	return nil, "several desktop sessions installed: defaults that depend on the desktop are uncertain"
}

func desktopNames(file string) []string {
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	inEntry := false
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(l, "[") {
			inEntry = l == "[Desktop Entry]"
			continue
		}
		if inEntry && strings.HasPrefix(l, "DesktopNames=") {
			var out []string
			for _, n := range strings.Split(strings.TrimPrefix(l, "DesktopNames="), ";") {
				if n = strings.TrimSpace(n); n != "" {
					out = append(out, n)
				}
			}
			return out
		}
	}
	return nil
}

const (
	ntsUUID        = "nightthemeswitcher@romainvigier.fr"
	ntsSchemeDir   = "/org/gnome/shell/extensions/nightthemeswitcher/color-scheme/"
	colorSchemeKey = "/org/gnome/desktop/interface/color-scheme"
)

// nightThemeSwitcher returns the color schemes Night Theme Switcher sets by day and
// by night, or nil when it is not active: its folder must exist (a UUID can stay in
// enabled-extensions after the extension is deleted), it must be in enabled-extensions
// and not in disabled-extensions, and user extensions must not be disabled. Keys the
// user never wrote take their schema default for this desktop; the day/night values
// come from the extension's own schema (read with the extension dirs).
func nightThemeSwitcher(root, home string, src *schema.Source, desktops []string, values map[string]*gvariant.Value) map[string]bool {
	found := false
	for _, d := range []string{filepath.Join(home, ".local/share/gnome-shell/extensions", ntsUUID), filepath.Join(root, "/usr/share/gnome-shell/extensions", ntsUUID)} {
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			found = true
		}
	}
	if !found {
		return nil
	}
	get := func(path string) *gvariant.Value {
		if v := values[path]; v != nil {
			return v
		}
		if _, k := src.Lookup(path); k != nil {
			v, _ := k.DefaultFor(desktops) // the bool only says whether a desktop override was used
			return v
		}
		return nil
	}
	has := func(v *gvariant.Value, s string) bool {
		if v == nil || v.Type.String() != "as" {
			return false
		}
		for _, c := range v.Children {
			if c.Str == s {
				return true
			}
		}
		return false
	}
	if v := get("/org/gnome/shell/disable-user-extensions"); v != nil && v.Type.Code == 'b' && v.Bool {
		return nil
	}
	if !has(get("/org/gnome/shell/enabled-extensions"), ntsUUID) || has(get("/org/gnome/shell/disabled-extensions"), ntsUUID) {
		return nil
	}
	out := map[string]bool{}
	for _, k := range []string{"day", "night"} {
		v := get(ntsSchemeDir + k)
		if v == nil || v.Type.Code != 's' {
			return nil // its schema is missing: it cannot be running as we know it
		}
		out[v.Str] = true
	}
	return out
}
