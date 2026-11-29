package snap

import (
	"bufio"
	"io"
	"strings"
)

// seedSnap is one snap of the install's seed (seed.yaml).
type seedSnap struct {
	Name    string
	Channel string // as written; default "stable"
	Classic bool
}

// parseSeed reads seed.yaml: `snaps:` followed by a list whose items start either
// with "-" on its own line or with "- name: x"; only name, channel and classic are
// used (no YAML library: the shape is fixed and written by the image builder).
func parseSeed(r io.Reader) []seedSnap {
	var out []seedSnap
	var cur *seedSnap
	flush := func() {
		if cur != nil && cur.Name != "" {
			if cur.Channel == "" {
				cur.Channel = "stable"
			}
			out = append(out, *cur)
		}
		cur = nil
	}
	in := false
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), " \t\r")
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "-") { // a top-level key
			flush()
			in = trim == "snaps:"
			continue
		}
		if !in {
			continue
		}
		if strings.HasPrefix(trim, "-") {
			flush()
			cur = &seedSnap{}
			trim = strings.TrimSpace(strings.TrimPrefix(trim, "-"))
			if trim == "" {
				continue
			}
		}
		if cur == nil {
			continue
		}
		k, v, ok := strings.Cut(trim, ":")
		if !ok {
			continue
		}
		v = unquote(strings.TrimSpace(v))
		switch strings.TrimSpace(k) {
		case "name":
			cur.Name = v
		case "channel":
			cur.Channel = v
		case "classic":
			cur.Classic = v == "true"
		}
	}
	flush()
	return out
}

// meta is what hostprint reads from a snap's meta/snap.yaml.
type meta struct {
	Name, Version, Type, Base, Confinement string
	HasApps                                bool
	ContentSlot                            bool     // it offers a content slot (a runtime or a theme set)
	Providers                              []string // default-provider values (snaps it asks for)
}

// parseMeta reads the few keys hostprint needs from snap.yaml: name, version,
// type, base and confinement at the top level only (apps and hooks have nested
// "name:" keys), whether apps has entries, whether a top-level slot uses the
// content interface, and every default-provider (the legacy "snap:slot" form is
// cut at ":").
func parseMeta(r io.Reader) meta {
	m := meta{Type: "app", Confinement: "strict"}
	section, slot := "", ""
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), " \t\r")
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		k, v, _ := strings.Cut(trim, ":")
		k, v = strings.TrimSpace(k), unquote(strings.TrimSpace(v))
		if indent == 0 {
			section, slot = k, ""
			switch k {
			case "name":
				m.Name = v
			case "version":
				m.Version = v
			case "type":
				m.Type = v
			case "base":
				m.Base = v
			case "confinement":
				m.Confinement = v
			}
			continue
		}
		if k == "default-provider" && v != "" {
			p, _, _ := strings.Cut(v, ":")
			m.Providers = append(m.Providers, p)
		}
		switch section {
		case "apps":
			m.HasApps = true // any line under apps: is an app or part of one
		case "slots":
			if indent == 2 {
				slot = k
				if v == "content" { // shorthand "name: content"
					m.ContentSlot = true
				}
			} else if slot != "" && k == "interface" && v == "content" {
				m.ContentSlot = true
			}
		}
	}
	return m
}

func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '"' && s[len(s)-1] == '"' || s[0] == '\'' && s[len(s)-1] == '\'') {
		return s[1 : len(s)-1]
	}
	return s
}
