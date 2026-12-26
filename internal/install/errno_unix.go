//go:build !windows

package install

import (
	"errors"
	"syscall"
)

// Unlike Windows, these systems let a file be replaced while it is open.
func isFileInUse(error) bool { return false }

func isDiskFull(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT)
}
