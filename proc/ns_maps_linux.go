//go:build linux && !wasip2

package proc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// giveMaps writes the maps of attr.Namespaces for the process pid, which
// waits in its new user namespace, as [OuterMaps] says.
func giveMaps(pid int, attr *Attr) error {
	ns := attr.Namespaces
	o := ns.Outer
	fail := func(err error) error {
		return &NSError{Step: NSMaps, Err: err}
	}
	select {
	case <-o.Cancel:
		return fail(ErrMapsCanceled)
	default:
	}
	dir := fmt.Sprintf("/proc/%d/", pid)
	switch {
	case o.UIDHelper != "":
		if err := runHelper(o.UIDHelper, pid, ns.UIDMap, attr); err != nil {
			return fail(err)
		}
	case len(ns.UIDMap) > 0:
		if err := writeProc(dir+"uid_map", mapText(ns.UIDMap)); err != nil {
			return fail(err)
		}
	}
	if o.DenySetgroups {
		if err := writeProc(dir+"setgroups", "deny"); err != nil {
			return fail(err)
		}
	}
	switch {
	case o.GIDHelper != "":
		if err := runHelper(o.GIDHelper, pid, ns.GIDMap, attr); err != nil {
			return fail(err)
		}
	case len(ns.GIDMap) > 0:
		if err := writeProc(dir+"gid_map", mapText(ns.GIDMap)); err != nil {
			return fail(err)
		}
	}
	if o.Mapped != nil {
		o.Mapped()
	}
	return nil
}

// runHelper runs the helper at path, which writes the map m of the process
// pid, and waits for it, or ends it when the wait is canceled.
func runHelper(path string, pid int, m []IDMap, attr *Attr) error {
	files := make([]*os.File, 3)
	copy(files, attr.Files)
	p, err := start(path, helperArgs(path, pid, m), &Attr{Dir: attr.Dir, Env: attr.Env, Files: files})
	if err != nil {
		return &HelperError{Path: path, Err: err}
	}
	type ended struct {
		st  Status
		err error
	}
	done := make(chan ended, 1)
	go func() {
		st, err := p.Wait()
		done <- ended{st, err}
	}()
	var e ended
	select {
	case e = <-done:
	case <-attr.Namespaces.Outer.Cancel:
		// The helper runs with the real user ID of hail, so hail can end
		// it, though the helper holds more rights.
		_ = syscall.Kill(p.Pid, syscall.SIGKILL)
		<-done
		return ErrMapsCanceled
	}
	if e.err != nil {
		return &HelperError{Path: path, Err: e.err}
	}
	if !e.st.Exited() || e.st.Code != 0 {
		return &HelperError{Path: path, Status: e.st}
	}
	return nil
}

// writeMaps writes the maps of the user namespace of ns for the child pid,
// and denies setgroups(2) first unless ns allows it.
func writeMaps(pid int, ns *Namespaces) error {
	dir := fmt.Sprintf("/proc/%d/", pid)
	if len(ns.UIDMap) > 0 {
		if err := writeProc(dir+"uid_map", mapText(ns.UIDMap)); err != nil {
			return err
		}
	}
	if len(ns.GIDMap) > 0 {
		if !ns.Setgroups {
			if err := writeProc(dir+"setgroups", "deny"); err != nil && !errors.Is(err, syscall.ENOENT) {
				return err
			}
		}
		if err := writeProc(dir+"gid_map", mapText(ns.GIDMap)); err != nil {
			return err
		}
	}
	return nil
}

// mapText writes the map m as uid_map takes it.
func mapText(m []IDMap) string {
	var s strings.Builder
	for _, r := range m {
		fmt.Fprintf(&s, "%d %d %d\n", uint32(r.Inner), uint32(r.Outer), uint32(r.Count))
	}
	return s.String()
}

// writeProc writes data to the file of /proc at path in one write. Its
// error is an [*fs.PathError] with the operation "open" or "write".
func writeProc(path, data string) error {
	fd, err := syscall.Open(path, syscall.O_WRONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return &fs.PathError{Op: "open", Path: path, Err: err}
	}
	_, err = syscall.Write(fd, []byte(data))
	if cerr := syscall.Close(fd); err == nil {
		err = cerr
	}
	if err != nil {
		return &fs.PathError{Op: "write", Path: path, Err: err}
	}
	return nil
}

// writeTimeOffsets writes the offsets of the clocks of the time namespace
// that the calling thread made with unshare(2). /proc has the file for a
// process and not for each of its threads, but it finds a thread by its ID.
func writeTimeOffsets(offs []TimeOffset) error {
	buf := make([]byte, 64)
	n, err := unix.Readlink("/proc/thread-self", buf)
	if err != nil {
		return err
	}
	link := string(buf[:n])
	return writeProc("/proc/"+link[strings.LastIndexByte(link, '/')+1:]+"/timens_offsets", string(timeOffsetsText(offs)))
}

// dropAmbient takes the ambient and the inheritable capabilities from the
// calling thread. The permitted and the effective ones stay.
func dropAmbient() error {
	if err := unix.Prctl(unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_CLEAR_ALL, 0, 0, 0); err != nil {
		return err
	}
	var c caps
	if err := c.get(); err != nil {
		return err
	}
	c.data[0].Inheritable, c.data[1].Inheritable = 0, 0
	return c.set()
}

// raiseAmbient makes each permitted capability of the calling thread
// ambient, so that the program of execve keeps it.
func raiseAmbient() error {
	var c caps
	if err := c.get(); err != nil {
		return err
	}
	c.data[0].Inheritable, c.data[1].Inheritable = c.data[0].Permitted, c.data[1].Permitted
	if err := c.set(); err != nil {
		return err
	}
	for n := range lastCap() + 1 {
		// The kernel refuses a capability that is not permitted.
		_ = unix.Prctl(unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_RAISE, uintptr(n), 0, 0)
	}
	return nil
}
