package ipc

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Ipcrm is the applet ipcrm.
var Ipcrm = &applet.Command{Name: "ipcrm", Run: runIpcrm}

// The folders of the POSIX objects that ipcrm removes.
const (
	shmDir   = "/dev/shm"
	queueDir = "/dev/mqueue"
)

// What each kind of object is called in the messages of -v.
var kindNames = [...]string{
	applet.IPCQueue:      "message queue",
	applet.IPCSemaphores: "semaphore",
	applet.IPCShared:     "shared memory segment",
}

// remover removes objects and counts the failures.
type remover struct {
	ctx     context.Context
	inv     *applet.Invocation
	out     *bufio.Writer
	verbose bool
	failed  bool
}

// runIpcrm runs ipcrm.
func runIpcrm(ctx context.Context, inv *applet.Invocation) applet.Result {
	r := &remover{ctx: ctx, inv: inv, out: bufio.NewWriter(inv.Stdout)}
	defer r.out.Flush()
	acted := false
	byID := func(kind applet.IPCKind) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			acted = true
			n, ok := parseNumber(inv, s, false)
			if !ok {
				return &applet.Stop{Status: 1}
			}
			r.removeID(kind, int(n), "id", strconv.FormatInt(n, 10))
			return nil
		}
	}
	byKey := func(kind applet.IPCKind) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			acted = true
			n, ok := parseNumber(inv, s, true)
			if !ok {
				return &applet.Stop{Status: 1}
			}
			if n == 0 || n > 0xffffffff || n < -0x80000000 {
				inv.Errorf("invalid key (%s)", s)
				r.failed = true
				return nil
			}
			r.removeKey(kind, uint32(n), s)
			return nil
		}
	}
	posix := func(what string, remove func(string) error) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			acted = true
			r.removeName(what, s, remove)
			return nil
		}
	}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "remove objects of System V IPC and of POSIX",
		Operands:     "[shm|msg|sem ID...]",
		HelpShort:    "h",
		VersionShort: "V",
		Flags: ox.Flags().
			Var("shmem-id", "remove the segment of shared memory ID", ox.HookT, ox.Short("m"), ox.Spec("ID"), ox.Default(byID(applet.IPCShared))).
			Var("shmem-key", "remove the segment of shared memory with the key KEY", ox.HookT, ox.Short("M"), ox.Spec("KEY"), ox.Default(byKey(applet.IPCShared))).
			Var("posix-shmem", "remove the POSIX shared memory NAME", ox.HookT, ox.Spec("NAME"), ox.Default(posix("POSIX shared memory", r.unlinkShm))).
			Var("queue-id", "remove the message queue ID", ox.HookT, ox.Short("q"), ox.Spec("ID"), ox.Default(byID(applet.IPCQueue))).
			Var("queue-key", "remove the message queue with the key KEY", ox.HookT, ox.Short("Q"), ox.Spec("KEY"), ox.Default(byKey(applet.IPCQueue))).
			Var("posix-mqueue", "remove the POSIX message queue NAME", ox.HookT, ox.Spec("NAME"), ox.Default(posix("POSIX message queue", r.unlinkQueue))).
			Var("semaphore-id", "remove the set of semaphores ID", ox.HookT, ox.Short("s"), ox.Spec("ID"), ox.Default(byID(applet.IPCSemaphores))).
			Var("semaphore-key", "remove the set of semaphores with the key KEY", ox.HookT, ox.Short("S"), ox.Spec("KEY"), ox.Default(byKey(applet.IPCSemaphores))).
			Var("posix-semaphore", "remove the POSIX semaphore NAME", ox.HookT, ox.Spec("NAME"), ox.Default(posix("POSIX semaphore", r.unlinkSem))).
			Hook("all", "remove every object, or every object of the kind KIND: shm, pshm, msg, pmsg, sem or psem", func(_ *ox.Context, s string) error {
				acted = true
				if s != "" && !slices.Contains([]string{"shm", "pshm", "msg", "pmsg", "sem", "psem"}, s) {
					inv.Errorf("unknown argument: %s", s)
					return &applet.Stop{Status: 1, Usage: true}
				}
				r.removeAll(s)
				return nil
			}, ox.Short("a"), ox.OptionalValue("KIND")).
			Bool("verbose", "write what ipcrm removes", ox.Short("v"), ox.Bind(&r.verbose)),
	})
	if !ok {
		r.out.Flush()
		return res
	}
	if len(operands) > 0 {
		kind, ok := map[string]applet.IPCKind{"shm": applet.IPCShared, "msg": applet.IPCQueue, "sem": applet.IPCSemaphores}[operands[0]]
		if !ok {
			r.out.Flush()
			return inv.Usage(1, "unknown argument: %s", operands[0])
		}
		if len(operands) < 2 {
			r.out.Flush()
			return inv.Usage(1, "not enough arguments")
		}
		for _, s := range operands[1:] {
			if ctx.Err() != nil {
				return applet.Canceled(ctx)
			}
			n, err := strconv.ParseInt(s, 10, 32)
			if err != nil {
				inv.Errorf("invalid id: %s", s)
				r.failed = true
				continue
			}
			r.removeID(kind, int(n), "id", s)
		}
	} else if !acted {
		r.out.Flush()
		return inv.Usage(1, "bad usage")
	}
	if err := r.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if r.failed {
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// parseNumber reads an ID, in base 10, or a key, in any base of strtoul,
// and writes the error of the reference for a bad one.
func parseNumber(inv *applet.Invocation, s string, key bool) (int64, bool) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	var n int64
	var err error
	if key {
		n, err = strconv.ParseInt(t, 0, 64)
		u := strings.ToLower(strings.TrimLeft(t, "+-"))
		if err == nil && (strings.ContainsRune(t, '_') || strings.HasPrefix(u, "0b") || strings.HasPrefix(u, "0o")) {
			err = strconv.ErrSyntax
		}
	} else {
		n, err = strconv.ParseInt(t, 10, 32)
	}
	switch {
	case err == nil:
		return n, true
	case errors.Is(err, strconv.ErrRange):
		inv.Errorf("failed to parse argument: %s: %s", inv.Quote(s), errRange)
	default:
		inv.Errorf("failed to parse argument: %s", inv.Quote(s))
	}
	return 0, false
}

// removeID removes the object id of the kind kind. by and arg name it in a
// message: by "id" or "key", and arg as the user wrote it.
func (r *remover) removeID(kind applet.IPCKind, id int, by, arg string) {
	if r.verbose {
		fmt.Fprintf(r.out, "removing %s id `%d'\n", kindNames[kind], id)
	}
	// A system without System V IPC has no object id.
	var err error = syscall.EINVAL
	if ipc := r.inv.Host.IPC; ipc != nil {
		err = ipc.Remove(kind, id)
	}
	if errors.Is(err, errors.ErrUnsupported) {
		err = syscall.EINVAL
	}
	if err != nil {
		r.report(err, by, arg)
	}
}

// report writes the error err of a removal.
func (r *remover) report(err error, by, arg string) {
	r.failed = true
	switch {
	case errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM):
		r.inv.Errorf("permission denied for %s (%s)", by, arg)
	case errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOENT):
		r.inv.Errorf("invalid %s (%s)", by, arg)
	case errors.Is(err, syscall.EIDRM):
		r.inv.Errorf("already removed %s (%s)", by, arg)
	default:
		r.inv.Errorf("%s failed: %s", by, applet.ErrorText(err))
	}
}

// removeKey removes the object of the kind kind with the key key. arg is
// the key as the user wrote it.
func (r *remover) removeKey(kind applet.IPCKind, key uint32, arg string) {
	objs, _ := readObjects(r.inv.Host.Procs, kind)
	for _, o := range objs {
		if o.key() == key {
			r.removeID(kind, int(id(o, kind)), "key", arg)
			return
		}
	}
	r.report(syscall.ENOENT, "key", arg)
}

// removeName removes the POSIX object name with remove. what names its
// kind in the message of -v.
func (r *remover) removeName(what, name string, remove func(string) error) {
	if r.verbose {
		fmt.Fprintf(r.out, "removing %s `%s'\n", what, name)
	}
	if err := remove(name); err != nil {
		r.failed = true
		switch {
		case errors.Is(err, fs.ErrNotExist):
			r.inv.Errorf("name `%s' not found", name)
		case errors.Is(err, fs.ErrPermission):
			r.inv.Errorf("permission denied for name `%s'", name)
		default:
			r.inv.Errorf("name failed: %s", applet.ErrorText(err))
		}
	}
}

// unlinkFile removes the file name of the folder dir, as shm_unlink of
// glibc does: without the slashes at the start of name, and with no other
// slash in it.
func (r *remover) unlinkFile(dir, prefix, name string) error {
	name = strings.TrimLeft(name, "/")
	if name == "" || strings.Contains(name, "/") || name == "." || name == ".." {
		return syscall.EINVAL
	}
	fsys, rel, err := r.inv.Resolve(path.Join(dir, prefix+name))
	if err != nil {
		return err
	}
	return vfs.Remove(fsys, rel)
}

// unlinkShm removes the POSIX shared memory name.
func (r *remover) unlinkShm(name string) error {
	return r.unlinkFile(shmDir, "", name)
}

// unlinkSem removes the POSIX semaphore name.
func (r *remover) unlinkSem(name string) error {
	return r.unlinkFile(shmDir, "sem.", name)
}

// unlinkQueue removes the POSIX message queue name.
func (r *remover) unlinkQueue(name string) error {
	// A system without POSIX message queues has no queue name.
	err := error(errors.ErrUnsupported)
	if ipc := r.inv.Host.IPC; ipc != nil {
		err = ipc.UnlinkQueue(name)
	}
	if errors.Is(err, errors.ErrUnsupported) {
		if !strings.HasPrefix(name, "/") {
			return syscall.EINVAL
		}
		return fs.ErrNotExist
	}
	return err
}

// removeAll removes every object of the kind kind, or of every kind when
// kind is "".
func (r *remover) removeAll(kind string) {
	for _, k := range []struct {
		name string
		kind applet.IPCKind
	}{{"shm", applet.IPCShared}, {"msg", applet.IPCQueue}, {"sem", applet.IPCSemaphores}} {
		if kind != "" && kind != k.name {
			continue
		}
		objs, _ := readObjects(r.inv.Host.Procs, k.kind)
		for _, o := range objs {
			if r.ctx.Err() != nil {
				return
			}
			n := id(o, k.kind)
			r.removeID(k.kind, int(n), "id", strconv.FormatInt(n, 10))
		}
	}
	for _, p := range []struct {
		name, dir, what string
		sem             bool
	}{{"pshm", shmDir, "POSIX shared memory", false}, {"pmsg", queueDir, "POSIX message queue", false}, {"psem", shmDir, "POSIX semaphore", true}} {
		if kind != "" && kind != p.name {
			continue
		}
		fsys, rel, err := r.inv.Resolve(p.dir)
		if err != nil {
			continue
		}
		entries, err := fs.ReadDir(fsys, rel)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if r.ctx.Err() != nil {
				return
			}
			name := e.Name()
			isSem := strings.HasPrefix(name, "sem.")
			switch {
			case e.IsDir() || p.name == "pshm" && isSem || p.name == "psem" && !isSem:
				continue
			case p.sem:
				r.removeName(p.what, strings.TrimPrefix(name, "sem."), r.unlinkSem)
			case p.name == "pmsg":
				r.removeName(p.what, "/"+name, r.unlinkQueue)
			default:
				r.removeName(p.what, name, r.unlinkShm)
			}
		}
	}
}
