package main

import (
	"fmt"
	"os"
	"syscall"
)

// tmpfsMagic is the type of a tmpfs in the answer of statfs.
const tmpfsMagic = 0x01021994

// needTmpfs returns an error when the temporary folder is not on a tmpfs.
// The goldens hold the answers of the references on a tmpfs, and du, ls
// -U, lsattr, stat, df and tree answer otherwise on another file system,
// such as the ext4 of /tmp on a runner of CI.
func needTmpfs() error {
	dir := os.TempDir()
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return err
	}
	if st.Type != tmpfsMagic {
		return fmt.Errorf("the temporary folder %s is not on a tmpfs, as the goldens need: set TMPDIR to a folder on a tmpfs, such as /dev/shm", dir)
	}
	return nil
}
