//go:build unix

package geist

import (
	"errors"
	"os"
	"syscall"
)

const (
	noFollow = syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	noWait   = syscall.O_NONBLOCK
)

// IsFull says whether an error means that there is no space left.
func IsFull(err error) bool { return errors.Is(err, syscall.ENOSPC) }

func isReadOnly(err error) bool { return errors.Is(err, syscall.EROFS) }

// flushDir forces a folder's entries onto the drive. Some file systems can't
// do that for folders and say so.
func flushDir(f *os.File) error {
	if err := f.Sync(); err != nil && !errors.Is(err, syscall.EINVAL) && !errors.Is(err, syscall.ENOTSUP) {
		return err
	}
	return nil
}
