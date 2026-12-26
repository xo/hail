package applet

import (
	"bytes"
	"runtime"
	"slices"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// nmountMessage is the size of the buffer that nmount(2) writes the text of
// an error into.
const nmountMessage = 255

// mountUpdate is MNT_UPDATE, which changes a file system that is mounted.
const mountUpdate = unix.MNT_UPDATE

// Mount calls nmount(2), which takes the names and the values of the options,
// for a new file system and for the change of one. A bind mount is the type
// nullfs, which the applet mount asks for by its name.
func (systemMounter) Mount(r MountRequest) error {
	flags := 0
	switch {
	case r.Op == MountRemount:
		flags = mountUpdate
	case r.Op != MountNew, r.Beneath, r.Exclusive, len(r.Propagation) != 0, r.Clear|r.ClearAll != 0:
		return &MountError{Step: StepMount, Err: unsupported}
	}
	for _, e := range [...]struct {
		attr MountAttr
		flag int
	}{
		{AttrReadOnly, unix.MNT_RDONLY},
		{AttrNoSUID, unix.MNT_NOSUID},
		{AttrNoExec, unix.MNT_NOEXEC},
		{AttrNoAtime, unix.MNT_NOATIME},
		{AttrNoSymFollow, unix.MNT_NOSYMFOLLOW},
	} {
		if (r.Set|r.SetAll)&e.attr != 0 {
			flags |= e.flag
		}
	}
	message := make([]byte, nmountMessage)
	var list [][]byte
	add := func(name string, value []byte) {
		list = append(list, append([]byte(name), 0), value)
	}
	text := func(s string) []byte { return append([]byte(s), 0) }
	add("fstype", text(r.Type))
	add("fspath", text(r.Target))
	if r.Source != "" {
		add("from", text(r.Source))
	}
	add("errmsg", message)
	for _, o := range r.Options {
		name, value, ok := strings.Cut(o, "=")
		switch {
		case ok:
			add(name, text(value))
		case o == "sync":
			flags |= unix.MNT_SYNCHRONOUS
		case o == "async":
			flags |= unix.MNT_ASYNC
		case o != "ro" && o != "rw":
			add(name, nil)
		}
	}
	vecs := make([]unix.Iovec, len(list))
	for i, b := range list {
		if len(b) > 0 {
			vecs[i].Base = unsafe.SliceData(b)
		}
		vecs[i].SetLen(len(b))
	}
	_, _, errno := unix.Syscall(unix.SYS_NMOUNT, uintptr(unsafe.Pointer(unsafe.SliceData(vecs))), uintptr(len(vecs)), uintptr(flags))
	runtime.KeepAlive(list)
	if errno == 0 {
		return nil
	}
	e := &MountError{Step: StepMount, Err: errno}
	if i := bytes.IndexByte(message, 0); i > 0 && !slices.Contains([]unix.Errno{unix.EPERM, unix.EACCES}, errno) {
		e.Messages = []string{string(message[:i])}
	}
	return e
}
