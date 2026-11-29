//go:build linux && (amd64 || arm64 || riscv64)

package birth

import (
	"encoding/binary"
	"syscall"
	"time"
	"unsafe"
)

const (
	atFDCWD    = -100
	statxBtime = 0x800 // STATX_BTIME
	statxSize  = 256   // sizeof(struct statx)
	maskOff    = 0     // stx_mask (u32)
	btimeOff   = 80    // stx_btime: tv_sec (i64), tv_nsec (u32)
)

func of(path string) (time.Time, bool) {
	p, err := syscall.BytePtrFromString(path)
	if err != nil {
		return time.Time{}, false
	}
	var buf [statxSize]byte
	fd := atFDCWD
	_, _, errno := syscall.Syscall6(sysStatx, uintptr(fd), uintptr(unsafe.Pointer(p)), 0, statxBtime, uintptr(unsafe.Pointer(&buf[0])), 0)
	if errno != 0 {
		return time.Time{}, false
	}
	le := binary.LittleEndian
	if le.Uint32(buf[maskOff:])&statxBtime == 0 {
		return time.Time{}, false // the filesystem does not record it: 0 is not a date
	}
	sec := int64(le.Uint64(buf[btimeOff:]))
	nsec := int64(le.Uint32(buf[btimeOff+8:]))
	return time.Unix(sec, nsec), true
}
