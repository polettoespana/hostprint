// Package schema reads compiled GSettings schemas (gschemas.compiled) and gives,
// for every key, its type, its default (including the per-desktop overrides that
// distributions ship, e.g. Ubuntu's `[org.gnome.mutter:ubuntu]`) and the values
// GSettings accepts.
//
// Where the schemas are looked up never depends on environment variables such as
// GSETTINGS_SCHEMA_DIR or XDG_DATA_DIRS: they can belong to another program (for
// example the VS Code snap points them at its own old copy of the GNOME schemas).
package schema

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/polettoespana/hostprint/internal/gvariant"
	"github.com/polettoespana/hostprint/internal/gvdb"
)

// Key is one schema key.
type Key struct {
	Name      string
	Type      string
	Default   *gvariant.Value
	Desktop   map[string]*gvariant.Value // desktop name → default for that desktop
	Choices   []string                   // enum/choices: allowed strings; flags: allowed elements
	Flags     bool                       // the value is an "as" whose elements must be in Choices
	Min, Max  *gvariant.Value            // range
	Localised bool                       // the default is translated per locale (l10n)
}

// Schema is one schema.
type Schema struct {
	ID   string
	Path string // "" for relocatable schemas
	Dir  string // the directory it was read from
	Keys map[string]*Key
}

// Source is the set of schemas visible to the user's session.
type Source struct {
	ByID        map[string]*Schema
	ByPath      map[string][]*Schema // path → schemas with that fixed path (several can share one)
	Relocatable []*Schema
	System      int // schemas read from the system/user directories (not extensions)
}

// SystemDirs returns the schema directories under root, in GLib's priority order
// for a standard session (first wins): the user's, then the system's.
func SystemDirs(root, home string) []string {
	var dirs []string
	if home != "" {
		dirs = append(dirs, filepath.Join(home, ".local/share/glib-2.0/schemas"))
	}
	for _, d := range []string{"/usr/share/ubuntu", "/usr/share/gnome", "/usr/local/share", "/usr/share", "/var/lib/snapd/desktop"} {
		dirs = append(dirs, filepath.Join(root, d, "glib-2.0/schemas"))
	}
	return dirs
}

// ExtensionDirs returns the schema directories of installed GNOME Shell
// extensions: the user's first, then the system's.
func ExtensionDirs(root, home string) []string {
	var dirs []string
	var bases []string
	if home != "" {
		bases = append(bases, filepath.Join(home, ".local/share/gnome-shell/extensions"))
	}
	bases = append(bases, filepath.Join(root, "/usr/share/gnome-shell/extensions"))
	for _, b := range bases {
		m, _ := filepath.Glob(filepath.Join(b, "*", "schemas"))
		sort.Strings(m)
		dirs = append(dirs, m...)
	}
	return dirs
}

// Problem is a schema directory that could not be read.
type Problem struct {
	Dir string
	Err error
}

// Load reads gschemas.compiled from dirs (first definition of a schema id wins)
// and then from extDirs, where an extension's own schema wins over the system
// copy, as gnome-shell does when it loads the extension. Missing directories are
// skipped; unreadable or corrupt files are returned as problems.
func Load(dirs, extDirs []string) (*Source, []Problem) {
	src := &Source{ByID: map[string]*Schema{}, ByPath: map[string][]*Schema{}}
	var probs []Problem
	read := func(d string, override bool) {
		p := filepath.Join(d, "gschemas.compiled")
		b, err := os.ReadFile(p)
		if os.IsNotExist(err) {
			if xml, _ := filepath.Glob(filepath.Join(d, "*.gschema.xml")); override && len(xml) > 0 {
				probs = append(probs, Problem{d, fmt.Errorf("schemas not compiled (only .gschema.xml): its keys count as left by removed apps")})
			}
			return
		}
		if err != nil {
			probs = append(probs, Problem{d, err})
			return
		}
		ss, err := parse(b, d)
		if err != nil {
			probs = append(probs, Problem{d, err})
			return
		}
		for _, s := range ss {
			if _, ok := src.ByID[s.ID]; ok && !override {
				continue
			}
			src.ByID[s.ID] = s
		}
	}
	for _, d := range dirs {
		read(d, false)
	}
	src.System = len(src.ByID)
	seenExt := map[string]bool{}
	for _, d := range extDirs {
		// the user's copy of an extension (listed first) wins over the system's
		name := filepath.Base(filepath.Dir(d))
		if seenExt[name] {
			continue
		}
		seenExt[name] = true
		read(d, true)
	}
	ids := make([]string, 0, len(src.ByID))
	for id := range src.ByID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		s := src.ByID[id]
		if s.Path == "" {
			src.Relocatable = append(src.Relocatable, s)
		} else {
			src.ByPath[s.Path] = append(src.ByPath[s.Path], s)
		}
	}
	return src, probs
}

func parse(b []byte, dir string) ([]*Schema, error) {
	root, err := gvdb.Parse(b)
	if err != nil {
		return nil, err
	}
	var out []*Schema
	for _, e := range root.Entries {
		if e.Type != gvdb.TypeTable {
			continue
		}
		s := &Schema{ID: e.Name, Dir: dir, Keys: map[string]*Key{}}
		for _, k := range e.Table.Entries {
			if k.Type != gvdb.TypeValue {
				continue
			}
			v, err := gvariant.DecodeVariant(k.Value)
			if err != nil {
				return nil, fmt.Errorf("schema %s key %s: %w", e.Name, k.Name, err)
			}
			if strings.HasSuffix(k.Name, "/") {
				continue // a child schema reference (<child name=…>), not a key
			}
			if strings.HasPrefix(k.Name, ".") {
				if k.Name == ".path" && v.Type.Code == 's' {
					s.Path = v.Str
				}
				continue
			}
			key, err := parseKey(k.Name, v)
			if err != nil {
				return nil, fmt.Errorf("schema %s key %s: %w", e.Name, k.Name, err)
			}
			s.Keys[k.Name] = key
		}
		out = append(out, s)
	}
	return out, nil
}

// parseKey decodes a key entry: a tuple (default, (y …)…) where the byte says
// what follows: l = l10n, r = range, e = enum, f = flags, c = choices,
// d = per-desktop defaults, a = aliases (GLib's gsettingsschema.c).
func parseKey(name string, v *gvariant.Value) (*Key, error) {
	if v.Type.Code != '(' || len(v.Children) == 0 {
		return nil, fmt.Errorf("unexpected key format %s", v.Type)
	}
	k := &Key{Name: name, Default: v.Children[0], Type: v.Children[0].Type.String()}
	for _, x := range v.Children[1:] {
		if x.Type.Code != '(' || len(x.Children) != 2 || x.Children[0].Type.Code != 'y' {
			continue
		}
		data := x.Children[1]
		switch byte(x.Children[0].Uint) {
		case 'l':
			k.Localised = true
		case 'r':
			if len(data.Children) == 2 {
				k.Min, k.Max = data.Children[0], data.Children[1]
			}
		case 'e', 'c':
			k.Choices = strinfo(data)
		case 'f':
			k.Choices, k.Flags = strinfo(data), true
		case 'd':
			k.Desktop = map[string]*gvariant.Value{}
			for _, de := range data.Children {
				if len(de.Children) == 2 && len(de.Children[1].Children) == 1 {
					k.Desktop[de.Children[0].Str] = de.Children[1].Children[0]
				}
			}
		}
	}
	return k, nil
}

// strinfo decodes GLib's packed string table (an "au", see GLib's strinfo.c):
// a sequence of entries, each one word holding the enum value, then the name
// as 0xff (0xfe for an alias), the bytes, a nul, padding, the block ending in a
// word whose last byte is 0xff. Aliases are skipped. A malformed table yields
// the names read so far.
func strinfo(v *gvariant.Value) []string {
	b := make([]byte, 0, 4*len(v.Children))
	for _, w := range v.Children {
		b = binary.LittleEndian.AppendUint32(b, uint32(w.Uint))
	}
	var out []string
	for pos := 0; pos+8 <= len(b); {
		pos += 4 // the value word
		marker := b[pos]
		if marker != 0xff && marker != 0xfe {
			break
		}
		end := pos + 1
		for end < len(b) && b[end] != 0 {
			end++
		}
		if end >= len(b) {
			break
		}
		if marker == 0xff {
			out = append(out, string(b[pos+1:end]))
		}
		// skip to the end of the block: the first word (from the one holding the nul) ending in 0xff
		w := end / 4 * 4
		for w+4 <= len(b) && b[w+3] != 0xff {
			w += 4
		}
		pos = w + 4
	}
	return out
}

// DefaultFor returns the key's default for the given desktops (the first desktop
// that has an override wins, as in GLib), and whether a desktop override was used.
func (k *Key) DefaultFor(desktops []string) (*gvariant.Value, bool) {
	for _, d := range desktops {
		if v, ok := k.Desktop[d]; ok {
			return v, true
		}
	}
	return k.Default, false
}

// Accepts reports whether GSettings would use v for this key, and why not:
// wrong type, not one of the choices, outside the range.
func (k *Key) Accepts(v *gvariant.Value) (bool, string) {
	if v.Type.String() != k.Type {
		return false, fmt.Sprintf("type %s, schema says %s", v.Type, k.Type)
	}
	if len(k.Choices) > 0 {
		in := func(s string) bool {
			for _, c := range k.Choices {
				if c == s {
					return true
				}
			}
			return false
		}
		if k.Flags {
			for _, c := range v.Children {
				if !in(c.Str) {
					return false, fmt.Sprintf("%q is not one of the flags", c.Str)
				}
			}
		} else if v.Type.Code == 's' && !in(v.Str) {
			return false, fmt.Sprintf("%q is not one of the choices", v.Str)
		}
	}
	if k.Min != nil && k.Max != nil && (less(v, k.Min) || less(k.Max, v)) {
		return false, "outside the allowed range"
	}
	return true, ""
}

func less(a, b *gvariant.Value) bool {
	switch a.Type.Code {
	case 'n', 'i', 'x', 'h':
		return a.Int < b.Int
	case 'y', 'q', 'u', 't':
		return a.Uint < b.Uint
	case 'd':
		return a.Float < b.Float
	}
	return false
}

// Lookup finds the schema key for a full dconf key path with a fixed-path schema.
func (s *Source) Lookup(path string) (*Schema, *Key) {
	i := strings.LastIndexByte(path, '/')
	dir, name := path[:i+1], path[i+1:]
	for _, sc := range s.ByPath[dir] {
		if k, ok := sc.Keys[name]; ok {
			return sc, k
		}
	}
	return nil, nil
}

// HasPath reports whether some fixed-path schema owns dir.
func (s *Source) HasPath(dir string) bool { return len(s.ByPath[dir]) > 0 }
