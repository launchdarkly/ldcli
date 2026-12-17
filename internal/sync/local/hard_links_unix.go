//go:build !windows

package local

import (
	"os"
	"syscall"
)

// hardLinkCount reports how many hard links the file has, and false when the
// platform does not say.
func hardLinkCount(_ string, info os.FileInfo) (uint64, bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return uint64(stat.Nlink), true
}
