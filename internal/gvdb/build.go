package gvdb

import "encoding/binary"

// In describes an item to write with Build: a value (serialised "v") or a nested table.
type In struct {
	Name   string
	Parent int // index of the parent item in the same table, -1 for none (Name is then the full name)
	Value  []byte
	Table  []In
	List   bool // a dconf directory entry (type 'L', no children recorded)
}

// Build writes a little-endian GVDB file. It writes no bloom filter and no hash
// buckets (only hostprint's reader, which walks every item, can use the result):
// it exists to build test databases.
func Build(items []In) []byte {
	b := make([]byte, 24)
	copy(b, "GVariant")
	start, end := writeTable(&b, items)
	binary.LittleEndian.PutUint32(b[16:], start)
	binary.LittleEndian.PutUint32(b[20:], end)
	return b
}

func align(b *[]byte, n int) {
	for len(*b)%n != 0 {
		*b = append(*b, 0)
	}
}

func writeTable(b *[]byte, items []In) (uint32, uint32) {
	align(b, 4)
	start := len(*b)
	*b = append(*b, make([]byte, 8+24*len(items))...) // header (0 bloom words, 0 buckets) + items
	end := len(*b)
	for i, it := range items {
		align(b, 8)
		ks := len(*b)
		*b = append(*b, it.Name...)
		var ps, pe uint32
		typ := byte(TypeValue)
		switch {
		case it.Table != nil:
			typ = TypeTable
			ps, pe = writeTable(b, it.Table)
		case it.List:
			typ = TypeList
		default:
			align(b, 8)
			ps = uint32(len(*b))
			*b = append(*b, it.Value...)
			pe = uint32(len(*b))
		}
		rec := (*b)[start+8+24*i:]
		le := binary.LittleEndian
		parent := uint32(0xffffffff)
		if it.Parent >= 0 {
			parent = uint32(it.Parent)
		}
		le.PutUint32(rec[0:], 0)
		le.PutUint32(rec[4:], parent)
		le.PutUint32(rec[8:], uint32(ks))
		le.PutUint16(rec[12:], uint16(len(it.Name)))
		rec[14] = typ
		le.PutUint32(rec[16:], ps)
		le.PutUint32(rec[20:], pe)
	}
	return uint32(start), uint32(end)
}
