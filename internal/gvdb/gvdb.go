// Package gvdb reads GVDB files: the on-disk hash tables used by dconf
// (~/.config/dconf/user) and by GSettings (gschemas.compiled).
//
// It does not look anything up by hash: it walks every item of a table, which is
// all hostprint needs (it reads whole databases). Every offset is bounds-checked:
// a corrupt or truncated file gives an error, never a panic.
package gvdb

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// Item types.
const (
	TypeValue = 'v' // a GVariant of type "v"
	TypeTable = 'H' // a nested hash table
	TypeList  = 'L' // a list of child items (dconf directories); skipped by readers
)

// Entry is one item of a table, with its full name (the parent chain joined).
type Entry struct {
	Name  string
	Type  byte
	Value []byte // TypeValue: serialised GVariant of type "v"
	Table *Table // TypeTable
}

// Table is a decoded hash table.
type Table struct {
	Entries []Entry
}

// Get returns the entry called name, or nil.
func (t *Table) Get(name string) *Entry {
	for i := range t.Entries {
		if t.Entries[i].Name == name {
			return &t.Entries[i]
		}
	}
	return nil
}

var le = binary.LittleEndian

const (
	headerSize = 24
	itemSize   = 24
)

// Parse decodes a whole GVDB file.
func Parse(b []byte) (*Table, error) {
	if len(b) < headerSize {
		return nil, errors.New("gvdb: file too short")
	}
	switch string(b[:8]) {
	case "GVariant":
	case "raVGtnai":
		return nil, errors.New("gvdb: big-endian files are not supported")
	default:
		return nil, errors.New("gvdb: not a GVDB file")
	}
	start, end := le.Uint32(b[16:]), le.Uint32(b[20:])
	return parseTable(b, start, end, 0)
}

func slice(b []byte, start, end uint32) ([]byte, error) {
	if start > end || uint64(end) > uint64(len(b)) {
		return nil, fmt.Errorf("gvdb: pointer %d..%d out of the file (%d bytes)", start, end, len(b))
	}
	return b[start:end], nil
}

func parseTable(file []byte, start, end uint32, depth int) (*Table, error) {
	if depth > 8 {
		return nil, errors.New("gvdb: tables nested too deep")
	}
	if start%4 != 0 {
		return nil, errors.New("gvdb: misaligned table")
	}
	t, err := slice(file, start, end)
	if err != nil {
		return nil, err
	}
	if len(t) < 8 {
		return nil, errors.New("gvdb: table header too short")
	}
	nBloom := uint64(le.Uint32(t[0:]) & (1<<27 - 1))
	nBuckets := uint64(le.Uint32(t[4:]))
	off := 8 + 4*nBloom + 4*nBuckets
	if off > uint64(len(t)) {
		return nil, errors.New("gvdb: table header larger than the table")
	}
	rest := t[off:]
	n := len(rest) / itemSize
	names := make([]string, n)
	resolved := make([]bool, n)
	var name func(i int, seen int) (string, error)
	name = func(i int, seen int) (string, error) {
		if resolved[i] {
			return names[i], nil
		}
		if seen > n {
			return "", errors.New("gvdb: parent loop")
		}
		it := rest[i*itemSize:]
		parent := le.Uint32(it[4:])
		kstart := le.Uint32(it[8:])
		ksize := uint32(le.Uint16(it[12:]))
		k, err := slice(file, kstart, kstart+ksize)
		if err != nil {
			return "", err
		}
		s := string(k)
		if parent != 0xffffffff {
			if uint64(parent) >= uint64(n) {
				return "", errors.New("gvdb: parent out of range")
			}
			p, err := name(int(parent), seen+1)
			if err != nil {
				return "", err
			}
			s = p + s
		}
		names[i], resolved[i] = s, true
		return s, nil
	}
	out := &Table{}
	for i := 0; i < n; i++ {
		it := rest[i*itemSize:]
		nm, err := name(i, 0)
		if err != nil {
			return nil, err
		}
		e := Entry{Name: nm, Type: it[14]}
		ps, pe := le.Uint32(it[16:]), le.Uint32(it[20:])
		switch e.Type {
		case TypeValue:
			if e.Value, err = slice(file, ps, pe); err != nil {
				return nil, err
			}
		case TypeTable:
			if e.Table, err = parseTable(file, ps, pe, depth+1); err != nil {
				return nil, err
			}
		case TypeList:
		case 0:
			continue // unused slot (glib-compile-schemas writes one for an empty schema: hash of "", no value)
		default:
			return nil, fmt.Errorf("gvdb: unknown item type %q", e.Type)
		}
		out.Entries = append(out.Entries, e)
	}
	return out, nil
}
