package geist

import (
	"errors"
	"os"
	"syscall"
)

// Windows has neither flag. Read looks at the file before it opens it, and
// os.Root refuses links that lead away.
const (
	noFollow = 0
	noWait   = 0
)

// IsFull says whether an error means that there is no space left.
func IsFull(err error) bool {
	return errors.Is(err, syscall.Errno(112)) || errors.Is(err, syscall.Errno(39)) // DISK_FULL, HANDLE_DISK_FULL
}

func isReadOnly(err error) bool { return errors.Is(err, syscall.Errno(19)) } // WRITE_PROTECT

// flushDir has nothing to do: Windows can't flush a folder, and writes the
// entry of a renamed file by itself.
func flushDir(*os.File) error { return nil }
