//go:build windows

package local

import (
	"errors"
	"os"
	"syscall"
)

// hasMultipleHardLinks reports whether the file has more than one hard link.
// A hard link is a second name for the same file content. Windows does not
// put the link count in os.FileInfo, so the function reads it from the file
// handle. If the function cannot read the link count, it returns an error.
func hasMultipleHardLinks(path string, info os.FileInfo) (bool, error) {
	// A symbolic link has its own link count on Unix. Open follows the link
	// on Windows, so skip it to keep the same result on each platform.
	if info.Mode()&os.ModeSymlink != 0 {
		return false, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	var data syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(file.Fd()), &data); err != nil {
		return false, err
	}
	return data.NumberOfLinks > 1, nil
}

// isDirectoryNotEmpty reports whether a remove failed because the directory
// still has entries. Windows returns ERROR_DIR_NOT_EMPTY, not ENOTEMPTY.
func isDirectoryNotEmpty(err error) bool {
	return errors.Is(err, syscall.ERROR_DIR_NOT_EMPTY) || errors.Is(err, syscall.ENOTEMPTY)
}
