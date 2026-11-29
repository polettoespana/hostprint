//go:build !(linux && (amd64 || arm64 || riscv64))

package birth

import "time"

func of(string) (time.Time, bool) { return time.Time{}, false }
