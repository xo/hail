package sftp

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/mode"
	"github.com/xo/hail/vfs"
)

const (
	// maxHandles is the most files and directories that a client can hold
	// open. OpenSSH gives RLIMIT_NOFILE less 5, which is this number with
	// the usual limit of 1024.
	maxHandles = 1019
	// maxNames is the most names in one reply to a readdir.
	maxNames = 100
)

// Server serves files to one client.
type Server struct {
	// Files holds the files.
	Files Files
	// User is the user that the server runs as.
	User applet.User
	// Users is the database of users and groups, or nil.
	Users applet.Users
	// ReadOnly refuses each request that writes.
	ReadOnly bool
	// Allowed holds the names of the requests that the server allows. It
	// allows each one when Allowed is nil. Denied wins over it.
	Allowed, Denied []string
	// Peer is the address of the client, for the log.
	Peer string
	// Log gets the messages.
	Log *Log
	// Now gives the time and Zone is the time zone, for the long names.
	Now  func() time.Time
	Zone *time.Location
}

// request is a kind of request that a server answers.
type request struct {
	// name is the name for the flags -p and -P.
	name string
	// ext is the name of an extended request, and version its version.
	ext, version string
	// typ is the type of a request that is not extended.
	typ byte
	// writes is true for a request that a server that only reads refuses.
	writes bool
	// serve answers the request id.
	serve func(s *session, id uint32, r *parser)
}

// requests returns the requests in the order of sftp-server.
func requests() []request {
	return []request{
		{name: "open", typ: typeOpen, serve: (*session).open},
		{name: "close", typ: typeClose, serve: (*session).close},
		{name: "read", typ: typeRead, serve: (*session).read},
		{name: "write", typ: typeWrite, serve: (*session).write, writes: true},
		{name: "lstat", typ: typeLstat, serve: (*session).lstat},
		{name: "fstat", typ: typeFstat, serve: (*session).fstat},
		{name: "setstat", typ: typeSetstat, serve: (*session).setstat, writes: true},
		{name: "fsetstat", typ: typeFsetstat, serve: (*session).fsetstat, writes: true},
		{name: "opendir", typ: typeOpendir, serve: (*session).opendir},
		{name: "readdir", typ: typeReaddir, serve: (*session).readdir},
		{name: "remove", typ: typeRemove, serve: (*session).remove, writes: true},
		{name: "mkdir", typ: typeMkdir, serve: (*session).mkdir, writes: true},
		{name: "rmdir", typ: typeRmdir, serve: (*session).rmdir, writes: true},
		{name: "realpath", typ: typeRealpath, serve: (*session).realpath},
		{name: "stat", typ: typeStat, serve: (*session).stat},
		{name: "rename", typ: typeRename, serve: (*session).rename, writes: true},
		{name: "readlink", typ: typeReadlink, serve: (*session).readlink},
		{name: "symlink", typ: typeSymlink, serve: (*session).symlink, writes: true},
		{name: "posix-rename", ext: extPosixRename, version: "1", serve: (*session).posixRename, writes: true},
		{name: "statvfs", ext: extStatvfs, version: "2", serve: (*session).statvfs},
		{name: "fstatvfs", ext: extFstatvfs, version: "2", serve: (*session).fstatvfs},
		{name: "hardlink", ext: extHardlink, version: "1", serve: (*session).hardlink, writes: true},
		{name: "fsync", ext: extFsync, version: "1", serve: (*session).fsync, writes: true},
		{name: "lsetstat", ext: extLsetstat, version: "1", serve: (*session).lsetstat, writes: true},
		{name: "limits", ext: extLimits, version: "1", serve: (*session).limits},
		{name: "expand-path", ext: extExpandPath, version: "1", serve: (*session).expandPath},
		{name: "copy-data", ext: extCopyData, version: "1", serve: (*session).copyData, writes: true},
		{name: "home-directory", ext: extHome, version: "1", serve: (*session).home},
		{name: "users-groups-by-id", ext: extUsersGroups, version: "1", serve: (*session).usersGroups},
	}
}

// The names of the extensions.
const (
	extPosixRename = "posix-rename@openssh.com"
	extStatvfs     = "statvfs@openssh.com"
	extFstatvfs    = "fstatvfs@openssh.com"
	extHardlink    = "hardlink@openssh.com"
	extFsync       = "fsync@openssh.com"
	extLsetstat    = "lsetstat@openssh.com"
	extLimits      = "limits@openssh.com"
	extExpandPath  = "expand-path@openssh.com"
	extCopyData    = "copy-data"
	extHome        = "home-directory"
	extUsersGroups = "users-groups-by-id@openssh.com"
)

// Requests returns the names of the requests that a [Server] answers, as
// sftp-server -Q requests prints them.
func Requests() []string {
	var names []string
	for _, q := range requests() {
		names = append(names, q.name)
	}
	return names
}

// handle is a file or a directory that the client holds open.
type handle struct {
	file vfs.File
	// dir lists the directory, or is nil for a file.
	dir fs.ReadDirFile
	// dots is the number of the entries "." and ".." that the client got.
	dots int
	name string
	// app is true for a file that opened to append.
	app             bool
	nread, nwritten uint64
}

// session is the state of a run of a [Server].
type session struct {
	*Server
	ctx      context.Context
	w        io.Writer
	requests []request
	init     bool
	version  uint32
	// handles holds the open files, with nil in each free place. free
	// holds the free places, and the last one is used first.
	handles []*handle
	free    []int
	buf     []byte
	// failed is the status that ends the session, or 0.
	failed int
	werr   error
}

// Serve answers the requests that it reads from r, and writes the replies
// to w. It returns the status of sftp-server when r ends or a packet breaks
// the protocol. It closes every file.
func (s *Server) Serve(ctx context.Context, r io.Reader, w io.Writer) int {
	e := &session{Server: s, ctx: ctx, w: w, requests: requests()}
	s.Log.Printf(LevelInfo, "session opened for local user %s from [%s]", s.User.Name, s.Peer)
	defer func() {
		for i, h := range e.handles {
			if h != nil {
				e.logClose(i, "forced ")
				_ = h.file.Close()
			}
		}
		s.Log.Printf(LevelInfo, "session closed for local user %s from [%s]", s.User.Name, s.Peer)
	}()
	var buf []byte
	for ctx.Err() == nil {
		p, err := readPacket(r, buf)
		var long tooLongError
		switch {
		case errors.As(err, &long):
			s.Log.Errorf("bad message from %s local user %s", s.Peer, s.User.Name)
			return 11
		case err == io.EOF, errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.ErrClosedPipe):
			s.Log.Debugf("read eof")
			return 0
		case err != nil:
			s.Log.Errorf("read: %s", applet.ErrorText(err))
			return 1
		}
		buf = p[:0]
		e.process(&parser{b: p})
		if e.werr != nil {
			if applet.IsPipe(e.werr) || errors.Is(e.werr, io.ErrClosedPipe) {
				s.Log.Debugf("write eof")
				return 0
			}
			return 1
		}
		if e.failed != 0 {
			return e.failed
		}
	}
	return 0
}

// fatal ends the session after a request that breaks the protocol.
func (s *session) fatal(format string, args ...any) {
	s.Log.Printf(LevelFatal, format, args...)
	s.failed = 255
}

// bad ends the session when a field of the request in r cannot be read.
func (s *session) bad(r *parser, what string) bool {
	if r.err != nil {
		s.fatal("%s: parse: %s", what, r.err)
		return true
	}
	return false
}

// process answers the packet in r.
func (s *session) process(r *parser) {
	typ := r.u8()
	switch {
	case s.bad(r, "process"):
		return
	case typ == typeInit:
		s.start(r)
		return
	case !s.init && typ == typeExtended:
		s.fatal("Received extended request before init")
		return
	case !s.init:
		s.fatal("Received %d request before init", typ)
		return
	}
	id := r.u32()
	if s.bad(r, "process") {
		return
	}
	ext := ""
	if typ == typeExtended {
		if ext = r.str(); s.bad(r, "process_extended") {
			return
		}
	}
	for _, q := range s.requests {
		if typ == typeExtended && (q.ext == "" || q.ext != ext) || typ != typeExtended && q.typ != typ {
			continue
		}
		if !s.permitted(&q) {
			s.status(id, StatusPermissionDenied)
			return
		}
		q.serve(s, id, r)
		s.bad(r, "process_"+strings.ReplaceAll(q.name, "-", "_"))
		return
	}
	if typ == typeExtended {
		s.Log.Errorf("Unknown extended request \"%s\"", clip(ext, 100))
		s.status(id, StatusUnsupported)
		return
	}
	s.Log.Errorf("Unknown message %d", typ)
}

// permitted reports whether the server answers the request q.
func (s *session) permitted(q *request) bool {
	in := func(list []string) bool {
		for _, name := range list {
			if name == q.name {
				return true
			}
		}
		return false
	}
	switch {
	case s.ReadOnly && q.writes:
		s.Log.Printf(LevelVerbose, "Refusing %s request in read-only mode", q.name)
		return false
	case in(s.Denied):
		s.Log.Printf(LevelVerbose, "Refusing denylisted %s request", q.name)
		return false
	case s.Allowed != nil && !in(s.Allowed):
		s.Log.Printf(LevelVerbose, "Refusing non-allowlisted %s request", q.name)
		return false
	}
	return true
}

// send writes the packet p.
func (s *session) send(p packet) {
	if s.werr == nil {
		_, s.werr = s.w.Write(p.finish())
	}
}

// status replies with the status st.
func (s *session) status(id uint32, st Status) { s.statusText(id, st, st.message()) }

// statusText replies with the status st and the text text.
func (s *session) statusText(id uint32, st Status, text string) {
	if s.Log.Enabled(LevelDebug1) || st != StatusOK && st != StatusEOF {
		s.Log.Printf(LevelInfo, "sent status %s", st.message())
	}
	p := newPacket(typeStatus, 64)
	p.u32(id)
	p.u32(uint32(st))
	if s.version >= 3 {
		p.str(text)
		p.str("")
	}
	s.send(p)
}

// statusOf returns the status for the error err, as errno_to_portable of
// OpenSSH maps the error number.
func statusOf(err error) Status {
	err = cause(err)
	switch {
	case err == nil:
		return StatusOK
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR),
		errors.Is(err, syscall.EBADF), errors.Is(err, syscall.ELOOP):
		return StatusNoSuchFile
	case errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.EFAULT):
		return StatusPermissionDenied
	case errors.Is(err, syscall.ENAMETOOLONG), errors.Is(err, syscall.EINVAL), errors.Is(err, fs.ErrInvalid):
		return StatusBadMessage
	case errors.Is(err, syscall.EOPNOTSUPP), errors.Is(err, syscall.ENOTSUP):
		return StatusFailure
	case errors.Is(err, errors.ErrUnsupported):
		return StatusUnsupported
	}
	return StatusFailure
}

// result replies with the status for the error err.
func (s *session) result(id uint32, err error) { s.status(id, statusOf(err)) }

// names replies with one name.
func (s *session) name(id uint32, name string) {
	p := newPacket(typeName, 32+2*len(name))
	p.u32(id)
	p.u32(1)
	p.str(name)
	p.str(name)
	p.attr(Attr{})
	s.send(p)
}

// attrs replies with the attributes of fi.
func (s *session) attrs(id uint32, fi fs.FileInfo, err error) {
	if err != nil {
		s.result(id, err)
		return
	}
	p := newPacket(typeAttrs, 64)
	p.u32(id)
	p.attr(AttrOf(fi))
	s.send(p)
}

// start answers the first packet with the version and the extensions.
func (s *session) start(r *parser) {
	s.version = r.u32()
	if s.bad(r, "process_init") {
		return
	}
	s.Log.Printf(LevelVerbose, "received client version %d", s.version)
	p := newPacket(typeVersion, 512)
	p.u32(protocolVersion)
	for _, q := range s.requests {
		if q.ext != "" && s.permitted(&q) {
			p.str(q.ext)
			p.str(q.version)
		}
	}
	s.init = true
	s.send(p)
}

// add replies with a new handle for h. The caller keeps h only when add
// returns false.
func (s *session) add(id uint32, h *handle) bool {
	var i int
	switch n := len(s.free); {
	case n > 0:
		i = s.free[n-1]
		s.free = s.free[:n-1]
		s.handles[i] = h
	case len(s.handles) >= maxHandles:
		return false
	default:
		i = len(s.handles)
		s.handles = append(s.handles, h)
	}
	p := newPacket(typeHandle, 16)
	p.u32(id)
	p.u32(4)
	p.u32(uint32(i))
	s.send(p)
	return true
}

// handle reads a handle from r. It returns nil and -1 for a handle that is
// not open.
func (s *session) handle(r *parser) (*handle, int) {
	b := r.bytes()
	if len(b) != 4 {
		return nil, -1
	}
	i := binary.BigEndian.Uint32(b)
	if uint64(i) >= uint64(len(s.handles)) || s.handles[i] == nil {
		return nil, -1
	}
	return s.handles[i], int(i)
}

// fileHandle is handle for a file, and returns nil for a directory.
func (s *session) fileHandle(r *parser) *handle {
	h, _ := s.handle(r)
	if h == nil || h.dir != nil {
		return nil
	}
	return h
}

// logClose writes the message for the end of the handle i.
func (s *session) logClose(i int, prefix string) {
	switch {
	case i < 0:
		s.Log.Printf(LevelInfo, "%sclosedir \"(null)\"", prefix)
	case s.handles[i].dir != nil:
		s.Log.Printf(LevelInfo, "%sclosedir \"%s\"", prefix, s.handles[i].name)
	default:
		h := s.handles[i]
		s.Log.Printf(LevelInfo, "%sclose \"%s\" bytes read %d written %d", prefix, h.name, h.nread, h.nwritten)
	}
}

// openText returns the flags flags of an open as text.
func openText(flags uint32) string {
	var names []string
	for i, name := range []string{"READ", "WRITE", "APPEND", "CREATE", "TRUNCATE", "EXCL"} {
		if flags&(1<<i) != 0 {
			names = append(names, name)
		}
	}
	return strings.Join(names, ",")
}

func (s *session) open(id uint32, r *parser) {
	name, pflags, a := r.str(), r.u32(), r.attr()
	if r.err != nil {
		return
	}
	perm := uint32(0o666)
	if a.Flags&AttrPerm != 0 {
		perm = a.Perm
	}
	s.Log.Printf(LevelInfo, "open \"%s\" flags %s mode 0%o", name, openText(pflags), perm)
	if s.ReadOnly && pflags&(openWrite|openCreate|openTrunc) != 0 {
		s.Log.Printf(LevelVerbose, "Refusing open request in read-only mode")
		s.status(id, StatusPermissionDenied)
		return
	}
	flag := vfs.O_RDONLY
	switch pflags & (openRead | openWrite) {
	case openRead | openWrite:
		flag = vfs.O_RDWR
	case openWrite:
		flag = vfs.O_WRONLY
	}
	for bit, f := range map[uint32]int{openAppend: vfs.O_APPEND, openCreate: vfs.O_CREATE, openTrunc: vfs.O_TRUNC, openExcl: vfs.O_EXCL} {
		if pflags&bit != 0 {
			flag |= f
		}
	}
	file, err := s.Files.OpenFile(name, flag, mode.ToFileMode(perm))
	if err != nil {
		s.result(id, err)
		return
	}
	if !s.add(id, &handle{file: file, name: name, app: pflags&openAppend != 0}) {
		_ = file.Close()
		s.status(id, StatusFailure)
	}
}

func (s *session) close(id uint32, r *parser) {
	h, i := s.handle(r)
	if r.err != nil {
		return
	}
	s.logClose(i, "")
	if h == nil {
		s.status(id, StatusNoSuchFile)
		return
	}
	s.handles[i] = nil
	s.free = append(s.free, i)
	s.result(id, h.file.Close())
}

func (s *session) read(id uint32, r *parser) {
	h, off, n := s.fileHandle(r), r.u64(), r.u32()
	if r.err != nil {
		return
	}
	if h == nil {
		s.status(id, StatusFailure)
		return
	}
	n = min(n, MaxData)
	if err := seek(h.file, off); err != nil {
		s.Log.Errorf("process_read: seek \"%s\": %s", clip(h.name, 100), applet.ErrorText(err))
		s.result(id, err)
		return
	}
	// The data goes straight into the packet, which holds the type, the
	// id and the length first.
	const head = 13
	if uint32(cap(s.buf)) < head+n {
		s.buf = make([]byte, head+n)
	}
	p := packet(s.buf[:head+n])
	got := 0
	if n > 0 {
		var err error
		if got, err = h.file.Read(p[head:]); got <= 0 {
			if err == nil || err == io.EOF {
				s.status(id, StatusEOF)
				return
			}
			s.Log.Errorf("process_read: read \"%s\": %s", clip(h.name, 100), applet.ErrorText(err))
			s.result(id, err)
			return
		}
	}
	p[4] = typeData
	binary.BigEndian.PutUint32(p[5:], id)
	binary.BigEndian.PutUint32(p[9:], uint32(got))
	h.nread += uint64(got)
	s.send(p[:head+got])
}

func (s *session) write(id uint32, r *parser) {
	h, off, data := s.fileHandle(r), r.u64(), r.bytes()
	if r.err != nil {
		return
	}
	if h == nil {
		s.status(id, StatusFailure)
		return
	}
	if !h.app {
		if err := seek(h.file, off); err != nil {
			s.Log.Errorf("process_write: seek \"%s\": %s", clip(h.name, 100), applet.ErrorText(err))
			s.result(id, err)
			return
		}
	}
	if _, err := h.file.Write(data); err != nil {
		s.Log.Errorf("process_write: write \"%s\": %s", clip(h.name, 100), applet.ErrorText(err))
		s.result(id, err)
		return
	}
	h.nwritten += uint64(len(data))
	s.status(id, StatusOK)
}

func (s *session) lstat(id uint32, r *parser) {
	name := r.str()
	if r.err != nil {
		return
	}
	s.Log.Printf(LevelVerbose, "lstat name \"%s\"", name)
	fi, err := s.Files.Lstat(name)
	s.attrs(id, fi, err)
}

func (s *session) stat(id uint32, r *parser) {
	name := r.str()
	if r.err != nil {
		return
	}
	s.Log.Printf(LevelVerbose, "stat name \"%s\"", name)
	fi, err := s.Files.Stat(name)
	s.attrs(id, fi, err)
}

func (s *session) fstat(id uint32, r *parser) {
	h := s.fileHandle(r)
	if r.err != nil {
		return
	}
	if h == nil {
		s.status(id, StatusFailure)
		return
	}
	fi, err := h.file.Stat()
	s.attrs(id, fi, err)
}

// set changes the attributes a of the file name, and returns the status of
// the last change that failed. The functions say how to change each one.
func (s *session) set(name string, a *Attr, size func() error, perm func() error, times func() error, owner func() error) Status {
	st := StatusOK
	do := func(flag uint32, f func() error, format string, args ...any) {
		if a.Flags&flag == 0 {
			return
		}
		s.Log.Printf(LevelInfo, "set \"%s\" "+format, append([]any{name}, args...)...)
		if err := f(); err != nil {
			st = statusOf(err)
		}
	}
	_, mtime := a.times()
	do(AttrSize, size, "size %d", a.Size)
	do(AttrPerm, perm, "mode %04o", a.Perm)
	do(AttrTimes, times, "modtime %s", mtime.In(s.Zone).Format("20060102-15:04:05"))
	do(AttrIDs, owner, "owner %d group %d", a.UID, a.GID)
	return st
}

func (s *session) setstat(id uint32, r *parser) {
	name, a := r.str(), r.attr()
	if r.err != nil {
		return
	}
	atime, mtime := a.times()
	s.status(id, s.set(name, &a, func() error {
		if a.Size > 1<<63-1 {
			return syscall.EINVAL
		}
		return s.Files.on(name, func(fsys fs.FS, name string) error {
			return vfs.Truncate(fsys, name, int64(a.Size))
		})
	}, func() error {
		return s.Files.Chmod(name, a.Perm)
	}, func() error {
		return s.Files.Chtimes(name, atime, mtime, true)
	}, func() error {
		return s.Files.chown(name, &a, true)
	}))
}

func (s *session) fsetstat(id uint32, r *parser) {
	h, a := s.fileHandle(r), r.attr()
	if r.err != nil {
		return
	}
	if h == nil {
		s.status(id, StatusFailure)
		return
	}
	atime, mtime := a.times()
	s.status(id, s.set(h.name, &a, func() error {
		return Truncate(h.file, a.Size)
	}, func() error {
		// A file of the system changes its own mode, even after its name
		// went to another file.
		if c, ok := h.file.(interface{ Chmod(mode fs.FileMode) error }); ok {
			return c.Chmod(mode.ToFileMode(a.Perm))
		}
		return s.Files.Chmod(h.name, a.Perm)
	}, func() error {
		return s.Files.Chtimes(h.name, atime, mtime, true)
	}, func() error {
		return s.Files.chown(h.name, &a, true)
	}))
}

func (s *session) lsetstat(id uint32, r *parser) {
	name, a := r.str(), r.attr()
	if r.err != nil {
		return
	}
	if a.Flags&AttrSize != 0 {
		// a link has no size to set
		s.status(id, StatusBadMessage)
		return
	}
	atime, mtime := a.times()
	s.status(id, s.set(name, &a, nil, func() error {
		fi, err := s.Files.Lstat(name)
		if err != nil {
			return err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return syscall.EOPNOTSUPP
		}
		return s.Files.Chmod(name, a.Perm)
	}, func() error {
		return s.Files.Chtimes(name, atime, mtime, false)
	}, func() error {
		return s.Files.chown(name, &a, false)
	}))
}

func (s *session) opendir(id uint32, r *parser) {
	name := r.str()
	if r.err != nil {
		return
	}
	s.Log.Printf(LevelInfo, "opendir \"%s\"", name)
	h := &handle{name: name}
	err := s.Files.on(name, func(fsys fs.FS, base string) error {
		fi, err := fs.Stat(fsys, base)
		if err != nil {
			return err
		}
		if !fi.IsDir() {
			return syscall.ENOTDIR
		}
		f, err := fsys.Open(base)
		if err != nil {
			return err
		}
		d, ok := f.(fs.ReadDirFile)
		if !ok {
			_ = f.Close()
			return errors.ErrUnsupported
		}
		h.file, h.dir = dirHandle{d}, d
		return nil
	})
	if err != nil {
		s.result(id, err)
		return
	}
	if !s.add(id, h) {
		_ = h.file.Close()
		s.status(id, StatusFailure)
	}
}

// dirHandle is a directory as the [vfs.File] of a handle.
type dirHandle struct{ fs.ReadDirFile }

// Write fails, because nobody writes to a directory.
func (dirHandle) Write([]byte) (int, error) { return 0, syscall.EBADF }

func (s *session) readdir(id uint32, r *parser) {
	h, _ := s.handle(r)
	if r.err != nil {
		return
	}
	if h == nil || h.dir == nil {
		s.status(id, StatusFailure)
		return
	}
	p := newPacket(typeName, 16*1024)
	p.u32(id)
	p.u32(0)
	n := uint32(0)
	add := func(name string) {
		full := h.name + "/" + name
		if h.name == "/" {
			full = "/" + name
		}
		fi, err := s.Files.Lstat(full)
		if err != nil {
			return
		}
		a := AttrOf(fi)
		p.str(name)
		p.str(s.longName(name, &a, fi))
		p.attr(a)
		n++
	}
	for ; h.dots < 2; h.dots++ {
		add([]string{".", ".."}[h.dots])
	}
	// A directory of the system gives its entries in parts, so that a
	// large one does not fill the memory. A name takes at most a few
	// hundred bytes, so 100 of them fit in a packet.
	for n < maxNames && s.ctx.Err() == nil {
		ents, err := h.dir.ReadDir(int(maxNames - n))
		for _, e := range ents {
			add(e.Name())
		}
		if err != nil || len(ents) == 0 {
			break
		}
	}
	if n == 0 {
		s.status(id, StatusEOF)
		return
	}
	binary.BigEndian.PutUint32(p[9:], n)
	s.send(p)
}

// longName returns the line of ls -l for the file name.
func (s *session) longName(name string, a *Attr, fi fs.FileInfo) string {
	l := LongName{Links: "1", User: s.userName(a.UID), Group: s.groupName(a.GID), Now: s.Now(), Zone: s.Zone}
	if l.User == "" {
		l.User = strconv.FormatUint(uint64(a.UID), 10)
	}
	if l.Group == "" {
		l.Group = strconv.FormatUint(uint64(a.GID), 10)
	}
	if st, ok := vfs.StatOf(fi); ok {
		l.Links = strconv.FormatUint(st.Nlink, 10)
	}
	return l.Format(name, a)
}

// userName returns the name of the user uid, or "".
func (s *session) userName(uid uint32) string {
	if s.Users == nil {
		return ""
	}
	u, err := s.Users.LookupUser("", int(uid), true)
	if err != nil {
		return ""
	}
	return u.Name
}

// groupName returns the name of the group gid, or "".
func (s *session) groupName(gid uint32) string {
	if s.Users == nil {
		return ""
	}
	g, err := s.Users.LookupGroup("", int(gid), true)
	if err != nil {
		return ""
	}
	return g.Name
}

func (s *session) remove(id uint32, r *parser) {
	name := r.str()
	if r.err != nil {
		return
	}
	s.Log.Printf(LevelInfo, "remove name \"%s\"", name)
	s.result(id, s.Files.remove(name, false))
}

func (s *session) mkdir(id uint32, r *parser) {
	name, a := r.str(), r.attr()
	if r.err != nil {
		return
	}
	perm := uint32(0o777)
	if a.Flags&AttrPerm != 0 {
		perm = a.Perm & 0o7777
	}
	s.Log.Printf(LevelInfo, "mkdir name \"%s\" mode 0%o", name, perm)
	s.result(id, s.Files.Mkdir(name, mode.ToFileMode(perm)))
}

func (s *session) rmdir(id uint32, r *parser) {
	name := r.str()
	if r.err != nil {
		return
	}
	s.Log.Printf(LevelInfo, "rmdir name \"%s\"", name)
	s.result(id, s.Files.remove(name, true))
}

func (s *session) realpath(id uint32, r *parser) {
	name := r.str()
	if r.err != nil {
		return
	}
	if name == "" {
		name = "."
	}
	s.Log.Printf(LevelVerbose, "realpath \"%s\"", name)
	s.sendRealpath(id, name)
}

// sendRealpath replies with the real path of name.
func (s *session) sendRealpath(id uint32, name string) {
	p, err := s.Files.Realpath(name)
	if err != nil {
		s.result(id, err)
		return
	}
	s.name(id, p)
}

func (s *session) rename(id uint32, r *parser) {
	oldp, newp := r.str(), r.str()
	if r.err != nil {
		return
	}
	s.Log.Printf(LevelInfo, "rename old \"%s\" new \"%s\"", oldp, newp)
	s.status(id, s.renameNew(oldp, newp))
}

// renameNew renames oldp to newp, and never replaces a file. A link and a
// remove do so for a regular file without a race, as in OpenSSH.
func (s *session) renameNew(oldp, newp string) Status {
	fi, err := s.Files.Lstat(oldp)
	if err != nil {
		return statusOf(err)
	}
	if fi.Mode().IsRegular() {
		err := s.Files.two(oldp, newp, vfs.Link)
		switch {
		case err == nil:
			if err := s.Files.remove(oldp, false); err != nil {
				_ = s.Files.remove(newp, false)
				return statusOf(err)
			}
			return StatusOK
		case !errors.Is(err, errors.ErrUnsupported) && !errors.Is(err, syscall.EXDEV):
			return statusOf(err)
		}
	}
	if _, err := s.Files.Stat(newp); err == nil {
		return StatusFailure
	}
	return statusOf(s.Files.two(oldp, newp, vfs.Rename))
}

func (s *session) posixRename(id uint32, r *parser) {
	oldp, newp := r.str(), r.str()
	if r.err != nil {
		return
	}
	s.Log.Printf(LevelInfo, "posix-rename old \"%s\" new \"%s\"", oldp, newp)
	s.result(id, s.Files.two(oldp, newp, vfs.Rename))
}

func (s *session) hardlink(id uint32, r *parser) {
	oldp, newp := r.str(), r.str()
	if r.err != nil {
		return
	}
	s.Log.Printf(LevelInfo, "hardlink old \"%s\" new \"%s\"", oldp, newp)
	s.result(id, s.Files.two(oldp, newp, vfs.Link))
}

func (s *session) readlink(id uint32, r *parser) {
	name := r.str()
	if r.err != nil {
		return
	}
	s.Log.Printf(LevelVerbose, "readlink \"%s\"", name)
	target, err := s.Files.readlink(name)
	if err != nil {
		s.result(id, err)
		return
	}
	s.name(id, target)
}

func (s *session) symlink(id uint32, r *parser) {
	target, newp := r.str(), r.str()
	if r.err != nil {
		return
	}
	s.Log.Printf(LevelInfo, "symlink old \"%s\" new \"%s\"", target, newp)
	if target == "" {
		s.result(id, syscall.ENOENT)
		return
	}
	s.result(id, s.Files.on(newp, func(fsys fs.FS, name string) error {
		return vfs.Symlink(fsys, target, name)
	}))
}

// sendStatvfs replies with the statistics of the file system that holds
// name.
func (s *session) sendStatvfs(id uint32, name string) {
	var st vfs.Statfs
	err := s.Files.on(name, func(fsys fs.FS, name string) error {
		var err error
		st, err = vfs.StatFilesystem(fsys, name)
		return err
	})
	if err != nil {
		s.result(id, err)
		return
	}
	p := newPacket(typeExtendedReply, 96)
	p.u32(id)
	for _, v := range []uint64{
		uint64(st.Bsize), uint64(st.Frsize), st.Blocks, st.Bfree, st.Bavail, st.Files, st.Ffree, st.Ffree,
		// f_fsid of statvfs(3) holds the first word in its low bits
		st.ID<<32 | st.ID>>32,
		// ST_RDONLY and ST_NOSUID have the values of the protocol
		st.Flags & 3,
		uint64(st.Namelen),
	} {
		p.u64(v)
	}
	s.send(p)
}

func (s *session) statvfs(id uint32, r *parser) {
	name := r.str()
	if r.err != nil {
		return
	}
	s.Log.Printf(LevelInfo, "statvfs \"%s\"", name)
	s.sendStatvfs(id, name)
}

func (s *session) fstatvfs(id uint32, r *parser) {
	h := s.fileHandle(r)
	if r.err != nil {
		return
	}
	if h == nil {
		s.status(id, StatusFailure)
		return
	}
	s.sendStatvfs(id, h.name)
}

func (s *session) fsync(id uint32, r *parser) {
	h := s.fileHandle(r)
	if r.err != nil {
		return
	}
	if h == nil {
		s.Log.Printf(LevelVerbose, "fsync \"(null)\"")
		s.status(id, StatusNoSuchFile)
		return
	}
	s.Log.Printf(LevelVerbose, "fsync \"%s\"", h.name)
	s.result(id, syncFile(h.file))
}

func (s *session) limits(id uint32, _ *parser) {
	p := newPacket(typeExtendedReply, 40)
	p.u32(id)
	p.u64(MaxPacket)
	p.u64(MaxData)
	p.u64(MaxData)
	p.u64(maxHandles)
	s.send(p)
}

func (s *session) expandPath(id uint32, r *parser) {
	name := r.str()
	if r.err != nil {
		return
	}
	switch {
	case name == "", name == "~":
		name = "."
	case strings.HasPrefix(name, "~/"):
		name = "./" + name[2:]
	case name[0] == '~':
		p, err := ExpandTilde(s.Users, s.User, name)
		if err != nil {
			s.Log.Errorf("tilde_expand: %s", err)
			s.statusText(id, StatusNoSuchFile, "no such user")
			return
		}
		name = p
	}
	s.Log.Printf(LevelVerbose, "expand \"%s\"", vfs.Abs(s.Files.Dir, name))
	s.sendRealpath(id, name)
}

// ExpandTilde replaces a leading ~ of name with the home directory of user,
// and a leading ~NAME with the home directory of the user NAME, as
// tilde_expand of OpenSSH does.
func ExpandTilde(users applet.Users, user applet.User, name string) (string, error) {
	rest, ok := strings.CutPrefix(name, "~")
	if !ok {
		return name, nil
	}
	who, rest, _ := strings.Cut(rest, "/")
	if who != "" {
		err := errors.ErrUnsupported
		if users != nil {
			user, err = users.LookupUser(who, 0, false)
		}
		if err != nil {
			return "", fmt.Errorf("No such user %s", who) //nolint:staticcheck // the text of OpenSSH
		}
	}
	home := user.Home
	if !strings.HasSuffix(home, "/") {
		home += "/"
	}
	if home += strings.TrimLeft(rest, "/"); len(home) >= maxPath {
		return "", errors.New("Path too long") //nolint:staticcheck // the text of OpenSSH
	}
	return home, nil
}

func (s *session) copyData(id uint32, r *parser) {
	from, off, n := s.fileHandle(r), r.u64(), r.u64()
	to, toOff := s.fileHandle(r), r.u64()
	if r.err != nil {
		return
	}
	if from == nil || to == nil {
		s.Log.Errorf("process_extended_copy_data: bad read or write fd")
		s.status(id, StatusNoSuchFile)
		return
	}
	fi1, err1 := from.file.Stat()
	fi2, err2 := to.file.Stat()
	if err := errors.Join(err1, err2); err != nil {
		s.Log.Errorf("process_extended_copy_data: fstat failed: %s", applet.ErrorText(err))
		s.result(id, err)
		return
	}
	if from == to || from.name == to.name || vfs.SameFile(fi1, fi2) {
		s.Log.Errorf("process_extended_copy_data: refusing to read/write same file: read \"%s\", write \"%s\"", from.name, to.name)
		s.status(id, StatusFailure)
		return
	}
	if err := seek(from.file, off); err != nil {
		s.Log.Errorf("process_extended_copy_data: read_seek failed")
		s.result(id, err)
		return
	}
	if !to.app {
		if err := seek(to.file, toOff); err != nil {
			s.Log.Errorf("process_extended_copy_data: write_seek failed")
			s.result(id, err)
			return
		}
	}
	s.status(id, s.copyBytes(to, from, n))
}

// copyBytes copies n bytes, or each byte up to the end when n is 0.
func (s *session) copyBytes(to, from *handle, n uint64) Status {
	toEnd := n == 0
	buf := make([]byte, 64*1024)
	for toEnd || n > 0 {
		if s.ctx.Err() != nil {
			return StatusFailure
		}
		b := buf
		if !toEnd {
			b = b[:min(uint64(len(b)), n)]
		}
		got, err := io.ReadFull(from.file, b)
		from.nread += uint64(got)
		if got == 0 {
			switch {
			case err != io.EOF:
				s.Log.Errorf("process_extended_copy_data: read failed: %s", applet.ErrorText(err))
				return statusOf(err)
			case toEnd:
				return StatusOK
			}
			return StatusEOF
		}
		if _, err := to.file.Write(b[:got]); err != nil {
			s.Log.Errorf("process_extended_copy_data: write failed: %s", applet.ErrorText(err))
			return statusOf(err)
		}
		to.nwritten += uint64(got)
		n -= min(n, uint64(len(b)))
	}
	return StatusOK
}

func (s *session) home(id uint32, r *parser) {
	who := r.str()
	if r.err != nil {
		return
	}
	u := s.User
	if who != "" {
		err := errors.ErrUnsupported
		if s.Users != nil {
			u, err = s.Users.LookupUser(who, 0, false)
		}
		if err != nil {
			s.status(id, StatusFailure)
			return
		}
	}
	s.Log.Printf(LevelVerbose, "home-directory \"%s\"", u.Home)
	s.name(id, u.Home)
}

func (s *session) usersGroups(id uint32, r *parser) {
	uids, gids := r.bytes(), r.bytes()
	if r.err != nil {
		return
	}
	if len(uids)%4 != 0 || len(gids)%4 != 0 {
		r.err = errIncomplete
		return
	}
	// The names are looked up once for each number, because each lookup
	// can read a file.
	list := func(ids []byte, lookup func(uint32) string) []byte {
		known := make(map[uint32]string)
		var p packet
		for ; len(ids) > 0 && s.ctx.Err() == nil; ids = ids[4:] {
			n := binary.BigEndian.Uint32(ids)
			name, ok := known[n]
			if !ok {
				name = lookup(n)
				known[n] = name
			}
			p.str(name)
		}
		return p
	}
	users, groups := list(uids, s.userName), list(gids, s.groupName)
	s.Log.Printf(LevelVerbose, "users-groups-by-id: %d users, %d groups", len(uids)/4, len(gids)/4)
	p := newPacket(typeExtendedReply, 12+len(users)+len(groups))
	p.u32(id)
	p.bytes(users)
	p.bytes(groups)
	s.send(p)
}
