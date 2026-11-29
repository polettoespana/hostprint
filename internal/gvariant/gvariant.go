// Package gvariant decodes GVariant serialised data (any type) into a small value
// tree, compares values, and prints them in GVariant text format exactly as
// `dconf dump` does (g_variant_print with type annotations).
//
// Reference: the GVariant specification ("Serialisation" chapter) and GLib's
// gvariant-serialiser.c / gvariant.c. Only data in normal form is accepted;
// anything malformed is an error, never a panic.
package gvariant

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// Type is a parsed GVariant type.
type Type struct {
	Code  byte    // b y n q i u x t h d s o g v a m ( {
	Elem  *Type   // a, m
	Items []*Type // ( {
	str   string
	align int // alignment - 1 is the mask; 1,2,4,8
	fixed int // fixed size, 0 if variable
}

// String returns the type string.
func (t *Type) String() string { return t.str }

// ParseType parses a complete type string.
func ParseType(s string) (*Type, error) {
	t, rest, err := parseType(s, 0)
	if err != nil {
		return nil, err
	}
	if rest != "" {
		return nil, fmt.Errorf("gvariant: trailing %q in type %q", rest, s)
	}
	return t, nil
}

var basicSize = map[byte]int{'b': 1, 'y': 1, 'n': 2, 'q': 2, 'i': 4, 'u': 4, 'h': 4, 'x': 8, 't': 8, 'd': 8}

func parseType(s string, depth int) (*Type, string, error) {
	if depth > 64 {
		return nil, "", errors.New("gvariant: type nested too deep")
	}
	if s == "" {
		return nil, "", errors.New("gvariant: empty type")
	}
	c := s[0]
	t := &Type{Code: c}
	rest := s[1:]
	switch c {
	case 'b', 'y', 'n', 'q', 'i', 'u', 'h', 'x', 't', 'd':
		t.fixed = basicSize[c]
		t.align = t.fixed
	case 's', 'o', 'g':
		t.align = 1
	case 'v':
		t.align = 8
	case 'a', 'm':
		e, r, err := parseType(rest, depth+1)
		if err != nil {
			return nil, "", err
		}
		t.Elem, rest = e, r
		t.align = e.align
	case '(', '{':
		end := byte(')')
		if c == '{' {
			end = '}'
		}
		t.align = 1
		for {
			if rest == "" {
				return nil, "", fmt.Errorf("gvariant: unterminated %q", s)
			}
			if rest[0] == end {
				rest = rest[1:]
				break
			}
			e, r, err := parseType(rest, depth+1)
			if err != nil {
				return nil, "", err
			}
			t.Items = append(t.Items, e)
			if e.align > t.align {
				t.align = e.align
			}
			rest = r
		}
		if c == '{' && len(t.Items) != 2 {
			return nil, "", fmt.Errorf("gvariant: dict entry needs 2 items in %q", s)
		}
		// fixed size: every item fixed
		off, fixed := 0, true
		for _, e := range t.Items {
			if e.fixed == 0 {
				fixed = false
				break
			}
			off = alignUp(off, e.align) + e.fixed
		}
		if fixed {
			if len(t.Items) == 0 {
				t.fixed = 1
			} else {
				t.fixed = alignUp(off, t.align)
			}
		}
	default:
		return nil, "", fmt.Errorf("gvariant: unknown type code %q", c)
	}
	t.str = s[:len(s)-len(rest)]
	return t, rest, nil
}

func alignUp(n, a int) int { return (n + a - 1) &^ (a - 1) }

// Value is a decoded GVariant.
type Value struct {
	Type     *Type
	Bool     bool
	Int      int64   // y n i x h (signed), also q u t stored as uint64 in Uint
	Uint     uint64  // y q u t
	Float    float64 // d
	Str      string  // s o g
	Children []*Value
	// Maybe: Children has 0 (nothing) or 1 (just) element.
	// Variant: Children[0] is the boxed value.
}

var le = binary.LittleEndian

// Decode decodes data of the given type.
func Decode(t *Type, data []byte) (*Value, error) { return decode(t, data, 0) }

// DecodeVariant decodes a serialised "v" (as stored in GVDB) and returns the boxed value.
func DecodeVariant(data []byte) (*Value, error) {
	vt, _ := ParseType("v")
	v, err := decode(vt, data, 0)
	if err != nil {
		return nil, err
	}
	return v.Children[0], nil
}

func offsetSize(n int) int {
	switch {
	case n == 0:
		return 0
	case n <= 0xff:
		return 1
	case n <= 0xffff:
		return 2
	case n <= 0xffffffff:
		return 4
	}
	return 8
}

func readOffset(b []byte, size int) int {
	switch size {
	case 1:
		return int(b[0])
	case 2:
		return int(le.Uint16(b))
	case 4:
		return int(le.Uint32(b))
	}
	v := le.Uint64(b)
	if v > math.MaxInt32 {
		return -1
	}
	return int(v)
}

func decode(t *Type, d []byte, depth int) (*Value, error) {
	if depth > 64 {
		return nil, errors.New("gvariant: value nested too deep")
	}
	v := &Value{Type: t}
	if t.fixed != 0 && len(d) != t.fixed {
		return nil, fmt.Errorf("gvariant: %s needs %d bytes, got %d", t, t.fixed, len(d))
	}
	switch t.Code {
	case 'b':
		if d[0] > 1 {
			return nil, errors.New("gvariant: boolean not 0 or 1")
		}
		v.Bool = d[0] == 1
	case 'y':
		v.Uint = uint64(d[0])
	case 'n':
		v.Int = int64(int16(le.Uint16(d)))
	case 'q':
		v.Uint = uint64(le.Uint16(d))
	case 'i', 'h':
		v.Int = int64(int32(le.Uint32(d)))
	case 'u':
		v.Uint = uint64(le.Uint32(d))
	case 'x':
		v.Int = int64(le.Uint64(d))
	case 't':
		v.Uint = le.Uint64(d)
	case 'd':
		v.Float = math.Float64frombits(le.Uint64(d))
	case 's', 'o', 'g':
		if len(d) == 0 || d[len(d)-1] != 0 {
			return nil, errors.New("gvariant: string not nul-terminated")
		}
		for _, c := range d[:len(d)-1] {
			if c == 0 {
				return nil, errors.New("gvariant: nul inside a string")
			}
		}
		v.Str = string(d[:len(d)-1])
	case 'v':
		i := len(d) - 1
		for i >= 0 && d[i] != 0 {
			i--
		}
		if i < 0 {
			return nil, errors.New("gvariant: variant without type")
		}
		ct, err := ParseType(string(d[i+1:]))
		if err != nil {
			return nil, err
		}
		c, err := decode(ct, d[:i], depth+1)
		if err != nil {
			return nil, err
		}
		v.Children = []*Value{c}
	case 'm':
		if len(d) == 0 {
			return v, nil
		}
		body := d
		if t.Elem.fixed == 0 {
			if d[len(d)-1] != 0 {
				return nil, errors.New("gvariant: maybe without trailing nul")
			}
			body = d[:len(d)-1]
		}
		c, err := decode(t.Elem, body, depth+1)
		if err != nil {
			return nil, err
		}
		v.Children = []*Value{c}
	case 'a':
		if len(d) == 0 {
			return v, nil
		}
		e := t.Elem
		if e.fixed != 0 {
			if len(d)%e.fixed != 0 {
				return nil, errors.New("gvariant: array size not a multiple of the element size")
			}
			for off := 0; off < len(d); off += e.fixed {
				c, err := decode(e, d[off:off+e.fixed], depth+1)
				if err != nil {
					return nil, err
				}
				v.Children = append(v.Children, c)
			}
			return v, nil
		}
		os := offsetSize(len(d))
		last := readOffset(d[len(d)-os:], os)
		if last < 0 || last > len(d) || (len(d)-last)%os != 0 {
			return nil, errors.New("gvariant: bad array framing")
		}
		n := (len(d) - last) / os
		start := 0
		for i := 0; i < n; i++ {
			end := readOffset(d[last+i*os:], os)
			start = alignUp(start, e.align)
			if end < start || end > last {
				return nil, errors.New("gvariant: bad array element offset")
			}
			c, err := decode(e, d[start:end], depth+1)
			if err != nil {
				return nil, err
			}
			v.Children = append(v.Children, c)
			start = end
		}
	case '(', '{':
		if len(t.Items) == 0 {
			if len(d) != 1 || d[0] != 0 {
				return nil, errors.New("gvariant: bad unit value")
			}
			return v, nil
		}
		os := offsetSize(len(d))
		frameEnd := len(d) // offsets are read backwards from the end
		off := 0
		for i, e := range t.Items {
			off = alignUp(off, e.align)
			var end int
			switch {
			case e.fixed != 0:
				end = off + e.fixed
			case i == len(t.Items)-1:
				end = frameEnd
			default:
				frameEnd -= os
				if os == 0 || frameEnd < 0 {
					return nil, errors.New("gvariant: bad tuple framing")
				}
				end = readOffset(d[frameEnd:], os)
			}
			if off > end || end > len(d) || (e.fixed == 0 && i == len(t.Items)-1 && end < off) {
				return nil, errors.New("gvariant: bad tuple member offset")
			}
			c, err := decode(e, d[off:end], depth+1)
			if err != nil {
				return nil, err
			}
			v.Children = append(v.Children, c)
			off = end
		}
	}
	return v, nil
}

// Equal reports whether a and b are the same value of the same type (like g_variant_equal).
func Equal(a, b *Value) bool {
	if a.Type.str != b.Type.str {
		return false
	}
	switch a.Type.Code {
	case 'b':
		return a.Bool == b.Bool
	case 'n', 'i', 'h', 'x':
		return a.Int == b.Int
	case 'y', 'q', 'u', 't':
		return a.Uint == b.Uint
	case 'd':
		return math.Float64bits(a.Float) == math.Float64bits(b.Float)
	case 's', 'o', 'g':
		return a.Str == b.Str
	}
	if len(a.Children) != len(b.Children) {
		return false
	}
	for i := range a.Children {
		if !Equal(a.Children[i], b.Children[i]) {
			return false
		}
	}
	return true
}
