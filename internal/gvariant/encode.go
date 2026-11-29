package gvariant

import (
	"math"
)

// Encode serialises v in normal form (the inverse of Decode). Used to build test
// databases; it also documents the format.
func Encode(v *Value) []byte { return encode(v) }

// EncodeVariant serialises v boxed in a "v", as GVDB stores values.
func EncodeVariant(v *Value) []byte {
	return append(append(encode(v), 0), v.Type.str...)
}

func encode(v *Value) []byte {
	t := v.Type
	switch t.Code {
	case 'b':
		if v.Bool {
			return []byte{1}
		}
		return []byte{0}
	case 'y':
		return []byte{byte(v.Uint)}
	case 'n':
		return le.AppendUint16(nil, uint16(v.Int))
	case 'q':
		return le.AppendUint16(nil, uint16(v.Uint))
	case 'i', 'h':
		return le.AppendUint32(nil, uint32(v.Int))
	case 'u':
		return le.AppendUint32(nil, uint32(v.Uint))
	case 'x':
		return le.AppendUint64(nil, uint64(v.Int))
	case 't':
		return le.AppendUint64(nil, v.Uint)
	case 'd':
		return le.AppendUint64(nil, math.Float64bits(v.Float))
	case 's', 'o', 'g':
		return append([]byte(v.Str), 0)
	case 'v':
		return EncodeVariant(v.Children[0])
	case 'm':
		if len(v.Children) == 0 {
			return nil
		}
		b := encode(v.Children[0])
		if t.Elem.fixed == 0 {
			b = append(b, 0)
		}
		return b
	case 'a':
		if t.Elem.fixed != 0 {
			var b []byte
			for _, c := range v.Children {
				b = append(b, encode(c)...)
			}
			return b
		}
		var body []byte
		var ends []int
		for _, c := range v.Children {
			body = pad(body, t.Elem.align)
			body = append(body, encode(c)...)
			ends = append(ends, len(body))
		}
		return frame(body, ends)
	case '(', '{':
		if len(t.Items) == 0 {
			return []byte{0}
		}
		var body []byte
		var ends []int
		for i, c := range v.Children {
			body = pad(body, t.Items[i].align)
			body = append(body, encode(c)...)
			if t.Items[i].fixed == 0 && i < len(t.Items)-1 {
				ends = append(ends, len(body))
			}
		}
		if t.fixed != 0 {
			for len(body) < t.fixed {
				body = append(body, 0)
			}
			return body
		}
		// tuples store the offsets in reverse order (the first one last)
		for i, j := 0, len(ends)-1; i < j; i, j = i+1, j-1 {
			ends[i], ends[j] = ends[j], ends[i]
		}
		return frame(body, ends)
	}
	return nil
}

func pad(b []byte, align int) []byte {
	for len(b)%align != 0 {
		b = append(b, 0)
	}
	return b
}

// frame appends the framing offsets with the smallest offset size that fits.
func frame(body []byte, ends []int) []byte {
	if len(ends) == 0 {
		return body
	}
	size := 1
	for offsetSize(len(body)+len(ends)*size) > size {
		size *= 2
	}
	b := body
	for _, e := range ends {
		switch size {
		case 1:
			b = append(b, byte(e))
		case 2:
			b = le.AppendUint16(b, uint16(e))
		case 4:
			b = le.AppendUint32(b, uint32(e))
		default:
			b = le.AppendUint64(b, uint64(e))
		}
	}
	return b
}

// Constructors, for building values in code.

func mustType(s string) *Type {
	t, err := ParseType(s)
	if err != nil {
		panic(err)
	}
	return t
}

// Bool, Int32, Uint32, Int64, Double and String build basic values.
func Bool(b bool) *Value      { return &Value{Type: mustType("b"), Bool: b} }
func Int32(i int32) *Value    { return &Value{Type: mustType("i"), Int: int64(i)} }
func Uint32(u uint32) *Value  { return &Value{Type: mustType("u"), Uint: uint64(u)} }
func Int64(i int64) *Value    { return &Value{Type: mustType("x"), Int: i} }
func Byte(y byte) *Value      { return &Value{Type: mustType("y"), Uint: uint64(y)} }
func Double(f float64) *Value { return &Value{Type: mustType("d"), Float: f} }
func String(s string) *Value  { return &Value{Type: mustType("s"), Str: s} }
func Variant(c *Value) *Value { return &Value{Type: mustType("v"), Children: []*Value{c}} }

// Array builds an array of type "a"+elem from children.
func Array(elem string, children ...*Value) *Value {
	return &Value{Type: mustType("a" + elem), Children: children}
}

// Maybe builds a maybe of type "m"+elem (nil child = nothing).
func Maybe(elem string, child *Value) *Value {
	v := &Value{Type: mustType("m" + elem)}
	if child != nil {
		v.Children = []*Value{child}
	}
	return v
}

// Tuple builds a tuple of the children.
func Tuple(children ...*Value) *Value {
	s := "("
	for _, c := range children {
		s += c.Type.str
	}
	return &Value{Type: mustType(s + ")"), Children: children}
}

// DictEntry builds a dict entry {k, v}.
func DictEntry(k, v *Value) *Value {
	return &Value{Type: mustType("{" + k.Type.str + v.Type.str + "}"), Children: []*Value{k, v}}
}
