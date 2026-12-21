//go:build !windows

package local

import (
	"errors"
	"os"
	"syscall"
)

// hasMultipleHardLinks reports whether the file has more than one hard link.
// A hard link is a second name for the same file content.
func hasMultipleHardLinks(_ string, info os.FileInfo) (bool, error) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Nlink > 1, nil
}

// isDirectoryNotEmpty reports whether a remove failed because the directory
// still has entries.
func isDirectoryNotEmpty(err error) bool {
	return errors.Is(err, syscall.ENOTEMPTY)
}
