//go:build linux && !wasip2

package vfs

import (
	"os"

	"golang.org/x/sys/unix"
)

// Exchange swaps the files name1 and name2 with renameat2(2).
func (f *osFS) Exchange(name1, name2 string) error {
	p1, err := f.path("exchange", name1)
	if err != nil {
		return err
	}
	p2, err := f.path("exchange", name2)
	if err != nil {
		return err
	}
	if err := unix.Renameat2(unix.AT_FDCWD, p1, unix.AT_FDCWD, p2, unix.RENAME_EXCHANGE); err != nil {
		return &os.LinkError{Op: "exchange", Old: name1, New: name2, Err: err}
	}
	return nil
}
