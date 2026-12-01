//go:build !linux

package systemd

import (
	"io/fs"
	"time"
)

func ctimeOf(info fs.FileInfo) time.Time { return info.ModTime() }
