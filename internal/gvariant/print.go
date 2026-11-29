package gvariant

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Print returns v in GVariant text format, with type annotations where GLib adds
// them (g_variant_print(v, TRUE)) — the format of `dconf dump` and `dconf write`.
func Print(v *Value) string {
	var b strings.Builder
	print(&b, v, true)
	return b.String()
}

func print(b *strings.Builder, v *Value, annotate bool) {
	t := v.Type
	switch t.Code {
	case 'b':
		if v.Bool {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case 'y':
		if annotate {
			b.WriteString("byte ")
		}
		fmt.Fprintf(b, "0x%02x", v.Uint)
	case 'n':
		if annotate {
			b.WriteString("int16 ")
		}
		b.WriteString(strconv.FormatInt(v.Int, 10))
	case 'q':
		if annotate {
			b.WriteString("uint16 ")
		}
		b.WriteString(strconv.FormatUint(v.Uint, 10))
	case 'i':
		b.WriteString(strconv.FormatInt(v.Int, 10))
	case 'u':
		if annotate {
			b.WriteString("uint32 ")
		}
		b.WriteString(strconv.FormatUint(v.Uint, 10))
	case 'x':
		if annotate {
			b.WriteString("int64 ")
		}
		b.WriteString(strconv.FormatInt(v.Int, 10))
	case 't':
		if annotate {
			b.WriteString("uint64 ")
		}
		b.WriteString(strconv.FormatUint(v.Uint, 10))
	case 'h':
		if annotate {
			b.WriteString("handle ")
		}
		b.WriteString(strconv.FormatInt(v.Int, 10))
	case 'd':
		b.WriteString(formatDouble(v.Float))
	case 's':
		b.WriteString(quote(v.Str))
	case 'o':
		if annotate {
			b.WriteString("objectpath ")
		}
		b.WriteString(quote(v.Str))
	case 'g':
		if annotate {
			b.WriteString("signature ")
		}
		b.WriteString(quote(v.Str))
	case 'v':
		b.WriteByte('<')
		print(b, v.Children[0], true)
		b.WriteByte('>')
	case 'm':
		if annotate {
			b.WriteString("@" + t.str + " ")
		}
		// GLib unwraps nested maybes: all "just" → the innermost element; a "nothing"
		// at depth i → (i-1) × "just " then "nothing"
		e, depth := v, 0
		for e.Type.Code == 'm' {
			if len(e.Children) == 0 {
				b.WriteString(strings.Repeat("just ", depth) + "nothing")
				return
			}
			e, depth = e.Children[0], depth+1
		}
		print(b, e, false)
	case 'a':
		if t.Elem.Code == 'y' && isByteString(v) {
			if annotate {
				// GLib annotates bytestrings only when empty; non-empty b'…' needs no annotation
			}
			b.WriteString(byteString(v))
			return
		}
		if len(v.Children) == 0 {
			if annotate {
				b.WriteString("@" + t.str + " ")
			}
			if t.Elem.Code == '{' {
				b.WriteString("{}")
			} else {
				b.WriteString("[]")
			}
			return
		}
		if t.Elem.Code == '{' {
			b.WriteByte('{')
			for i, e := range v.Children {
				if i > 0 {
					b.WriteString(", ")
				}
				print(b, e.Children[0], annotate)
				b.WriteString(": ")
				print(b, e.Children[1], annotate)
				annotate = false
			}
			b.WriteByte('}')
			return
		}
		b.WriteByte('[')
		for i, e := range v.Children {
			if i > 0 {
				b.WriteString(", ")
			}
			print(b, e, annotate)
			annotate = false
		}
		b.WriteByte(']')
	case '(':
		b.WriteByte('(')
		for i, e := range v.Children {
			if i > 0 {
				b.WriteString(", ")
			}
			print(b, e, annotate)
		}
		if len(v.Children) == 1 {
			b.WriteByte(',')
		}
		b.WriteByte(')')
	case '{':
		b.WriteByte('{')
		print(b, v.Children[0], annotate)
		b.WriteString(", ")
		print(b, v.Children[1], annotate)
		b.WriteByte('}')
	}
}

// formatDouble follows GLib: g_ascii_dtostr ("%.17g"), plus ".0" when the result
// has no '.', 'e', 'n' or 'N' (so it reads back as a double).
func formatDouble(f float64) string {
	s := strconv.FormatFloat(f, 'g', 17, 64)
	// C's %g writes the exponent with at least two digits ("1e+20" is fine, "1e+5" must be "1e+05")
	if i := strings.IndexAny(s, "e"); i >= 0 {
		mant, exp := s[:i], s[i+1:]
		sign := exp[:1]
		digits := exp[1:]
		if len(digits) < 2 {
			digits = "0" + digits
		}
		s = mant + "e" + sign + digits
	}
	switch s {
	case "NaN":
		s = "nan"
	case "+Inf":
		s = "inf"
	case "-Inf":
		s = "-inf"
	}
	if !strings.ContainsAny(s, ".enN") {
		s += ".0"
	}
	return s
}

// quote follows g_variant_print for strings: single quotes unless the string
// contains a single quote, backslash escapes, \uXXXX for non-printable characters.
func quote(s string) string {
	q := byte('\'')
	if strings.IndexByte(s, '\'') >= 0 {
		q = '"'
	}
	var b strings.Builder
	b.WriteByte(q)
	for _, r := range s {
		switch {
		case r == rune(q) || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == utf8.RuneError:
			b.WriteString(`�`)
		case isPrint(r):
			b.WriteRune(r)
		default:
			switch r {
			case '\a':
				b.WriteString(`\a`)
			case '\b':
				b.WriteString(`\b`)
			case '\f':
				b.WriteString(`\f`)
			case '\n':
				b.WriteString(`\n`)
			case '\r':
				b.WriteString(`\r`)
			case '\t':
				b.WriteString(`\t`)
			case '\v':
				b.WriteString(`\v`)
			default:
				if r < 0x10000 {
					fmt.Fprintf(&b, `\u%04x`, r)
				} else {
					fmt.Fprintf(&b, `\U%08x`, r)
				}
			}
		}
	}
	b.WriteByte(q)
	return b.String()
}

// isPrint approximates g_unichar_isprint: everything but controls, format,
// surrogates, unassigned and line/paragraph separators; space is printable.
func isPrint(r rune) bool {
	if r == ' ' {
		return true
	}
	if unicode.IsControl(r) || unicode.Is(unicode.Cs, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
		return false
	}
	if unicode.Is(unicode.Cf, r) {
		return false
	}
	return unicode.IsGraphic(r) || unicode.Is(unicode.Co, r)
}

func isByteString(v *Value) bool {
	n := len(v.Children)
	if n == 0 || v.Children[n-1].Uint != 0 {
		return false
	}
	for _, c := range v.Children[:n-1] {
		if c.Uint == 0 {
			return false
		}
	}
	return true
}

// byteString follows GLib: b'…' (b"…" when it holds a single quote) around
// g_strescape: \b \f \n \r \t \v \\ \" and 3-digit octal for other bytes
// below 0x20 or from 0x7f.
func byteString(v *Value) string {
	n := len(v.Children)
	raw := make([]byte, n-1)
	for i, c := range v.Children[:n-1] {
		raw[i] = byte(c.Uint)
	}
	var b strings.Builder
	for _, c := range raw {
		switch c {
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\v':
			b.WriteString(`\v`)
		case '\\', '"':
			b.WriteByte('\\')
			b.WriteByte(c)
		default:
			if c < 0x20 || c >= 0x7f {
				fmt.Fprintf(&b, `\%03o`, c)
			} else {
				b.WriteByte(c)
			}
		}
	}
	if strings.IndexByte(string(raw), '\'') >= 0 {
		return `b"` + b.String() + `"`
	}
	return "b'" + b.String() + "'"
}
