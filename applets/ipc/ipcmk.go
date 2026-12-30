package ipc

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/ulopt"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Ipcmk is the applet ipcmk.
var Ipcmk = &applet.Command{Name: "ipcmk", Run: runIpcmk}

// maker makes objects of IPC.
type maker struct {
	inv *applet.Invocation
	out *bufio.Writer
	// mode is the permissions, and name the name of the POSIX objects.
	mode    uint32
	name    string
	hasName bool
	// size is the size of a segment of System V, posixSize that of POSIX
	// shared memory, and sems the number of semaphores of a set.
	size, posixSize uint64
	sems            int64
	// The objects to make.
	shm, queue, sem                bool
	posixShm, posixQueue, posixSem bool
}

// runIpcmk runs ipcmk.
func runIpcmk(ctx context.Context, inv *applet.Invocation) applet.Result {
	m := &maker{inv: inv, out: bufio.NewWriter(inv.Stdout), mode: 0o644}
	_, res, ok := ulopt.Parse(inv, applet.Spec{
		Usage: "make objects of System V IPC and of POSIX",
		LongOptions: []string{
			"shmem", "posix-shmem", "semaphore", "posix-semaphore", "queue", "posix-mqueue", "mode", "name", "version", "help",
		},
		Flags: ox.Flags().
			Var("shmem", "make a segment of shared memory of SIZE bytes", ox.HookT, ox.Short("M"), ox.Spec("SIZE"), ox.Default(m.sizeFlag(&m.size, &m.shm))).
			Var("posix-shmem", "make POSIX shared memory of SIZE bytes", ox.HookT, ox.Short("m"), ox.Spec("SIZE"), ox.Default(m.sizeFlag(&m.posixSize, &m.posixShm))).
			Var("semaphore", "make a set of NUMBER semaphores", ox.HookT, ox.Short("S"), ox.Spec("NUMBER"), ox.Default(func(_ *ox.Context, s string) error {
				n, err := strconv.ParseInt(strings.TrimLeft(s, " \t\n\v\f\r"), 10, 32)
				if err != nil {
					return m.badNumber("elements", s, err)
				}
				m.sems, m.sem = n, true
				return nil
			})).
			Bool("posix-semaphore", "make a POSIX semaphore", ox.Short("s"), ox.Bind(&m.posixSem)).
			Bool("queue", "make a message queue", ox.Short("Q"), ox.Bind(&m.queue)).
			Bool("posix-mqueue", "make a POSIX message queue", ox.Short("q"), ox.Bind(&m.posixQueue)).
			Var("mode", "give each object the permissions MODE, which is 0644 without this flag", ox.HookT, ox.Short("p"), ox.Spec("MODE"), ox.Default(func(_ *ox.Context, s string) error {
				n, err := strconv.ParseUint(s, 8, 32)
				if err != nil {
					return m.badNumber("mode", s, err)
				}
				m.mode = uint32(n) & 0o777
				return nil
			})).
			String("name", "give the POSIX objects the name NAME", ox.Short("n"), ox.Spec("NAME"), ox.BindSet(&m.name, &m.hasName)),
	})
	if !ok {
		return res
	}
	switch {
	case !m.shm && !m.queue && !m.sem && !m.posixShm && !m.posixQueue && !m.posixSem:
		return ulopt.Usage(inv, "bad usage")
	case (m.posixShm || m.posixQueue || m.posixSem) && !m.hasName:
		return ulopt.Usage(inv, "name is required for POSIX IPC")
	}
	err := m.makeAll(ctx)
	// The objects before the one that failed are there, so their names are
	// written.
	if err := m.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case err != nil:
		inv.Errorf("%s", err)
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// sizeFlag returns the hook of a flag that sets size and turns on what.
func (m *maker) sizeFlag(size *uint64, what *bool) func(*ox.Context, string) error {
	return func(_ *ox.Context, s string) error {
		n, err := ulopt.Size(m.inv.Numbers().Swap(s))
		if err != nil {
			m.inv.Errorf("failed to parse size: '%s': %s", s, applet.ErrorText(err))
			return &applet.Stop{Status: 1}
		}
		*size, *what = n, true
		return nil
	}
}

// badNumber writes the message of the bad number s.
func (m *maker) badNumber(what, s string, err error) error {
	if errors.Is(err, strconv.ErrRange) {
		m.inv.Errorf("failed to parse %s: '%s': %s", what, s, errRange)
	} else {
		m.inv.Errorf("failed to parse %s: '%s'", what, s)
	}
	return &applet.Stop{Status: 1}
}

// makeAll makes the objects that the flags ask for, in the order of the
// reference.
func (m *maker) makeAll(ctx context.Context) error {
	for _, step := range []struct {
		on   bool
		what string
		make func() (string, error)
	}{
		{m.shm, "create share memory failed", func() (string, error) { return m.object(ctx, applet.IPCShared, m.size) }},
		{m.posixShm, "create POSIX shared memory failed", m.sharedMemory},
		{m.queue, "create message queue failed", func() (string, error) { return m.object(ctx, applet.IPCQueue, 0) }},
		{m.posixQueue, "create POSIX message queue failed", m.messageQueue},
		{m.sem, "create semaphore failed", func() (string, error) {
			if m.sems < 0 {
				return "", syscall.EINVAL
			}
			return m.object(ctx, applet.IPCSemaphores, uint64(m.sems))
		}},
		{m.posixSem, "create POSIX semaphore failed", m.semaphore},
	} {
		if !step.on {
			continue
		}
		line, err := step.make()
		switch {
		case errors.Is(err, errors.ErrUnsupported):
			return fmt.Errorf("%s: %s has no such objects that hail can make", step.what, runtime.GOOS)
		case err != nil:
			return fmt.Errorf("%s: %s", step.what, applet.ErrorText(err))
		}
		m.out.WriteString(line + "\n")
	}
	return nil
}

// maxKeys is how many keys object tries. A key that an object has already is
// one of 4 billion.
const maxKeys = 100

// object makes an object of System V with a key that no other one has, and
// returns the line that names it.
func (m *maker) object(ctx context.Context, kind applet.IPCKind, size uint64) (string, error) {
	mk, ok := m.inv.Host.IPC.(applet.ObjectMaker)
	if !ok {
		return "", errors.ErrUnsupported
	}
	title := [...]string{
		applet.IPCQueue: "Message queue id", applet.IPCSemaphores: "Semaphore id", applet.IPCShared: "Shared memory id",
	}[kind]
	for range maxKeys {
		var b [4]byte
		_, _ = rand.Read(b[:])
		key := int32(binary.NativeEndian.Uint32(b[:]))
		if key == 0 {
			// The key 0 is IPC_PRIVATE, which no other process finds.
			continue
		}
		id, err := mk.Make(kind, key, size, m.mode)
		switch {
		case err == nil:
			return fmt.Sprintf("%s: %d", title, id), nil
		case !errors.Is(err, syscall.EEXIST):
			return "", err
		case ctx.Err() != nil:
			return "", ctx.Err()
		}
	}
	return "", syscall.EEXIST
}

// posix returns the part that makes POSIX objects.
func (m *maker) posix() (applet.PosixIPC, error) {
	p, ok := m.inv.Host.IPC.(applet.PosixIPC)
	if !ok {
		return nil, errors.ErrUnsupported
	}
	return p, nil
}

// fileName returns the name of the file of the POSIX object of m in /dev/shm,
// after prefix, as shm_open and sem_open of glibc make it.
func (m *maker) fileName(prefix string) (string, error) {
	if _, err := m.posix(); err != nil {
		return "", err
	}
	name := strings.TrimLeft(m.name, "/")
	if name == "" || strings.ContainsAny(name, "/\x00") || prefix == "" && (name == "." || name == "..") {
		return "", syscall.EINVAL
	}
	return shmDir + "/" + prefix + name, nil
}

// sharedMemory makes POSIX shared memory, or gives the one that has the name
// the new size, as the reference does.
func (m *maker) sharedMemory() (string, error) {
	name, err := m.fileName("")
	if err != nil {
		return "", err
	}
	if m.posixSize > 1<<63-1 {
		return "", syscall.EINVAL
	}
	f, err := m.inv.OpenFile(name, vfs.O_RDWR|vfs.O_CREATE, fs.FileMode(m.mode))
	if err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	fsys, rel, err := m.inv.Resolve(name)
	if err != nil {
		return "", err
	}
	if err := vfs.Truncate(fsys, rel, int64(m.posixSize)); err != nil {
		return "", err
	}
	return "POSIX shared memory name: " + m.shown(), nil
}

// shown returns the name of m without a control character (D82).
func (m *maker) shown() string {
	return applet.SafeText(m.name)
}

// messageQueue makes a POSIX message queue.
func (m *maker) messageQueue() (string, error) {
	p, err := m.posix()
	if err != nil {
		return "", err
	}
	if err := p.MakeQueue(m.name, m.mode&^uint32(m.inv.Umask)); err != nil {
		return "", err
	}
	return "POSIX message queue name: " + m.shown(), nil
}

// semaphoreText returns the file of a POSIX semaphore of glibc with the value
// 0, for a system whose int has bits bits. The value takes a word of 64 bits
// or of 32 bits. The number 128 after it says that processes share the
// semaphore.
func semaphoreText(bits int) []byte {
	const shared = 128
	b := make([]byte, 32)
	at := 8
	if bits == 32 {
		b, at = b[:16], 4
	}
	binary.NativeEndian.PutUint32(b[at:], shared)
	return b
}

// semaphore makes a POSIX semaphore with the value 0. It writes a file with
// another name first and links it, as sem_open of glibc does, so that no
// process opens a semaphore that is not complete. A semaphore that has the
// name stays as it is.
func (m *maker) semaphore() (string, error) {
	name, err := m.fileName("sem.")
	if err != nil {
		return "", err
	}
	line := "POSIX semaphore name: " + m.shown()
	if f, err := m.inv.OpenFile(name, vfs.O_RDWR, 0); err == nil {
		return line, f.Close()
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	var b [8]byte
	_, _ = rand.Read(b[:])
	temp := fmt.Sprintf("%s/sem.%x", shmDir, b)
	f, done, err := m.inv.OpenUnfinished(temp, vfs.O_RDWR|vfs.O_CREATE|vfs.O_EXCL, fs.FileMode(m.mode))
	if err != nil {
		return "", err
	}
	defer done()
	_, err = f.Write(semaphoreText(strconv.IntSize))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	fsys, rel, rerr := m.inv.Resolve(temp)
	if rerr != nil {
		return "", rerr
	}
	_, to, rerr := m.inv.Resolve(name)
	if rerr != nil {
		return "", rerr
	}
	if err == nil {
		err = vfs.Link(fsys, rel, to)
	}
	if rerr := vfs.Remove(fsys, rel); err == nil {
		err = rerr
	}
	if err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	return line, nil
}
