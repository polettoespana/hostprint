// Package birth reads a file's birth (creation) time on Linux with statx(2),
// which Go's syscall package does not wrap on amd64/arm64/riscv64.
package birth

import "time"

// Of returns the birth time of path, and false when the system or the
// filesystem does not record it.
func Of(path string) (time.Time, bool) { return of(path) }
