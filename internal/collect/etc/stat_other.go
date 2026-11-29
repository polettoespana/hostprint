//go:build !linux

package etc

import (
	"io/fs"
	"time"
)

// The /etc collector targets Debian/Ubuntu; elsewhere these fall back to mtime
// and "unknown" so the package still builds.

func ctimeOf(info fs.FileInfo) time.Time { return info.ModTime() }

func devOf(fs.FileInfo) uint64 { return 0 }

func ownerOf(fs.FileInfo) (uint32, uint32, bool) { return 0, 0, false }
