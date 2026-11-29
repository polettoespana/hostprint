package gvariant

import (
	"bytes"
	"math"
	"testing"
)

// Expected texts follow g_variant_print(v, TRUE), as `dconf dump` prints.
func TestRoundTripAndPrint(t *testing.T) {
	cases := []struct {
		v    *Value
		want string
	}{
		{Bool(true), "true"},
		{Int32(-5), "-5"},
		{Uint32(7), "uint32 7"},
		{Int64(1795766890), "int64 1795766890"},
		{Byte(0x65), "byte 0x65"},
		{Double(1), "1.0"},
		{Double(1.0180718680089487), "1.0180718680089487"},
		{Double(-7.2043299999999997), "-7.2043299999999997"},
		{Double(1e20), "1e+20"},
		{Double(math.Inf(1)), "inf"},
		{String("Yaru-dark"), "'Yaru-dark'"},
		{String("it's"), `"it's"`},
		{String("a\\b\n\tc"), `'a\\b\n\tc'`},
		{String("€ ok"), "'€ ok'"},
		{String("\x01"), `'\u0001'`},
		{Array("s"), "@as []"},
		{Array("s", String("<Super>1")), "['<Super>1']"},
		{Array("u", Uint32(1), Uint32(2)), "[uint32 1, 2]"},
		{Tuple(Uint32(184), Uint32(48)), "(uint32 184, uint32 48)"},
		{Tuple(Int32(980), Int32(640), Bool(false)), "(980, 640, false)"},
		{Tuple(String("x")), "('x',)"},
		{Tuple(Array("s")), "(@as [],)"},
		// checked against GLib (python-gi print_(True)), 2026-11-29
		{&Value{Type: mustType("ao"), Children: []*Value{{Type: mustType("o"), Str: "/a"}, {Type: mustType("o"), Str: "/b"}}}, "[objectpath '/a', '/b']"},
		{&Value{Type: mustType("(sg)"), Children: []*Value{String("x"), {Type: mustType("g"), Str: "a{sv}"}}}, "('x', signature 'a{sv}')"},
		{Maybe("mi", Maybe("i", Int32(4))), "@mmi 4"},
		{Maybe("mi", nil), "@mmi nothing"},
		{Maybe("mi", Maybe("i", nil)), "@mmi just nothing"},
		{Array("y", Byte('a'), Byte('"'), Byte('b'), Byte(7), Byte(1), Byte(0)), `b'a\"b\007\001'`},
		{Array("y", Byte('i'), Byte('t'), Byte('\''), Byte('s'), Byte(0)), `b"it's"`},
		{Array("y", Byte(0x7f), Byte(0xff), Byte(0)), `b'\177\377'`},
		{String("tab\there\x01\u200b"), `'tab\there\u0001\u200b'`},
		{Array("(ss)", Tuple(String("xkb"), String("it"))), "[('xkb', 'it')]"},
		{Array("(ss)"), "@a(ss) []"},
		{Array("{sv}", DictEntry(String("ubuntu"), Variant(Bool(true)))), "{'ubuntu': <true>}"},
		{Array("{sv}"), "@a{sv} {}"},
		{Array("{sv}", DictEntry(String("a"), Variant(Maybe("b", nil)))), "{'a': <@mb nothing>}"},
		{Maybe("s", String("/home/user/x")), "@ms '/home/user/x'"},
		{Maybe("s", nil), "@ms nothing"},
		{Variant(Uint32(3)), "<uint32 3>"},
		{Array("y", Byte('h'), Byte('i'), Byte(0)), "b'hi'"},
		{Array("a{sv}", Array("{sv}", DictEntry(String("k"), Variant(Int32(1))))), "[{'k': <1>}]"},
		{Tuple(String("ab"), Array("s", String("c")), Int32(1)), "('ab', ['c'], 1)"},
	}
	for _, c := range cases {
		b := Encode(c.v)
		d, err := Decode(c.v.Type, b)
		if err != nil {
			t.Errorf("%s: decode: %v", c.want, err)
			continue
		}
		if !Equal(c.v, d) {
			t.Errorf("%s: round trip differs", c.want)
		}
		if !bytes.Equal(Encode(d), b) {
			t.Errorf("%s: re-encoding differs", c.want)
		}
		if got := Print(d); got != c.want {
			t.Errorf("print: got %s, want %s", got, c.want)
		}
		// as GVDB stores it
		bv, err := DecodeVariant(EncodeVariant(c.v))
		if err != nil || !Equal(bv, c.v) {
			t.Errorf("%s: variant round trip: %v", c.want, err)
		}
	}
}

func TestEqual(t *testing.T) {
	if Equal(Int32(1), Uint32(1)) {
		t.Error("different types must not be equal")
	}
	if !Equal(Array("s", String("a")), Array("s", String("a"))) || Equal(Array("s", String("a")), Array("s", String("b"))) {
		t.Error("array equality")
	}
	if Equal(Double(0), Double(math.Copysign(0, -1))) {
		t.Error("0.0 and -0.0 are different values (like g_variant_equal)")
	}
}

// Malformed data must give an error, never a panic.
func TestMalformedNeverPanics(t *testing.T) {
	types := []string{"b", "i", "s", "as", "a(ss)", "a{sv}", "(uu)", "(sasi)", "ms", "mi", "v", "aa{sv}", "(bdddd)", "a(dddd)"}
	samples := [][]byte{nil, {0}, {1}, {2}, {0xff}, {'a', 'b'}, {'a', 0, 5}, {0, 0, 0, 0, 0, 0, 0, 0, 0xff}, bytes.Repeat([]byte{0xff}, 33), []byte("x\x00\x00s"), []byte("\x00(")}
	for _, ts := range types {
		ty, err := ParseType(ts)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range samples {
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("%s % x: panic %v", ts, s, r)
					}
				}()
				Decode(ty, s)
				DecodeVariant(s)
			}()
		}
	}
	// truncations of a real value
	full := EncodeVariant(Array("{sv}", DictEntry(String("org.gnome.mutter.edge-tiling"), Variant(Maybe("b", nil)))))
	for i := range full {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("truncated at %d: panic %v", i, r)
				}
			}()
			DecodeVariant(full[:i])
		}()
	}
}

func TestBadTypes(t *testing.T) {
	for _, s := range []string{"", "(", "a", "{s}", "{sss}", "z", "ss", "(s"} {
		if _, err := ParseType(s); err == nil {
			t.Errorf("%q: want an error", s)
		}
	}
}

// go test -fuzz FuzzDecode ./internal/gvariant/ — any input: an error or a value, never a panic.
func FuzzDecode(f *testing.F) {
	f.Add(EncodeVariant(Array("{sv}", DictEntry(String("a"), Variant(Maybe("b", nil))))))
	f.Add(EncodeVariant(Tuple(String("ab"), Array("s", String("c")), Int32(1))))
	f.Add(EncodeVariant(Array("(dddd)", Tuple(Double(1), Double(2), Double(3), Double(4)))))
	f.Fuzz(func(t *testing.T, b []byte) {
		if v, err := DecodeVariant(b); err == nil {
			Print(v)
			Encode(v)
		}
	})
}
