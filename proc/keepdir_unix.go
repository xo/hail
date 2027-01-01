//go:build unix && !wasip2

package proc

import (
	"errors"
	"strings"
	"syscall"
)

// keepDir returns attr with no Dir, when Dir is the working directory of the
// process and the process cannot enter it again. A shell that another user starts
// through sudo or su can be in such a directory. Its children inherit the
// directory, as those of bash do. In any other case, it returns attr.
func keepDir(attr *Attr) *Attr {
	if attr.Dir == "" {
		return attr
	}
	var st syscall.Stat_t
	if err := syscall.Stat(strings.TrimSuffix(attr.Dir, "/")+"/.", &st); !errors.Is(err, syscall.EACCES) {
		return attr
	}
	if wd, err := syscall.Getwd(); err != nil || wd != attr.Dir {
		return attr
	}
	kept := *attr
	kept.Dir = ""
	return &kept
}
