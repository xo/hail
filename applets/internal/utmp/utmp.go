// Package utmp reads who is logged in, for the applets who, users, pinky,
// uptime, w and top. It reads two sources through the file system of the
// invocation: the files of records of the system, and the files of the
// sessions of systemd-logind under /run/systemd/sessions.
//
// Each system has its own files, and its own layout of a record, a [Form]:
//
//   - Linux: /var/run/utmp of glibc, [Linux384], or [Linux400] on ARM and
//     LoongArch of 64 bits.
//   - FreeBSD: /var/run/utx.active, [FreeBSD197].
//   - NetBSD: /var/run/utmpx, [NetBSD520] or [NetBSD516], and /var/run/utmp,
//     [NetBSD40], for a user whose terminal utmpx does not have.
//   - OpenBSD: /var/run/utmp, [OpenBSD], which has no IDs of processes.
//   - macOS: /var/run/utmpx, [MacOS].
//
// Read gives no records on another system, such as Windows. It reads the
// numbers of little-endian machines only, except in the files of FreeBSD,
// which are big-endian on each machine.
//
// The package also reads the logs of logins, such as wtmp, for the applet
// last. See [Log].
package utmp

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// The files that hold who is logged in.
const (
	// Path is the utmp file of Linux, OpenBSD, and older programs of
	// NetBSD.
	Path = "/var/run/utmp"
	// UtmpxPath is that file on NetBSD and macOS.
	UtmpxPath = "/var/run/utmpx"
	// UtxActivePath is that file on FreeBSD.
	UtxActivePath = "/var/run/utx.active"
)

// Size is the size of one record of [Linux384].
const Size = 384

// The sizes of the strings of a record.
const (
	LineSize = 32
	NameSize = 32
	HostSize = 256
)

// shortLine is the size of the name of a terminal in [NetBSD40].
const shortLine = 8

// The types of a record, as utmp(5) gives them.
const (
	Empty        = 0
	RunLevel     = 1
	BootTime     = 2
	NewTime      = 3
	OldTime      = 4
	InitProcess  = 5
	LoginProcess = 6
	UserProcess  = 7
	DeadProcess  = 8
	Accounting   = 9
)

// Record is one record of a utmp file.
type Record struct {
	Type int
	PID  int
	// Line is the name of the terminal, without /dev/.
	Line string
	// ID is the suffix of the name of the terminal, or the ID of a line
	// of inittab.
	ID   string
	User string
	Host string
	// Termination and Exit are the status of a DEAD_PROCESS.
	Termination int
	Exit        int
	Session     int
	// Sec and Usec are the time of the record.
	Sec  int64
	Usec int64
	// Addr is the address of the remote host: four 32-bit words in the
	// order of the network. An IPv4 address is the first word.
	Addr [16]byte
	// Key pairs a login with its logout, where the line does not do so, as
	// on FreeBSD. It is empty for the other forms.
	Key string
	// NoPID is true for a record of a form that has no ID of a process, so
	// that PID is 0.
	NoPID bool
}

// Time returns the time of r.
func (r *Record) Time() time.Time {
	return time.Unix(r.Sec, r.Usec*1000)
}

// IsUser reports whether r is a USER_PROCESS with a name, as
// IS_USER_PROCESS of gnulib tests.
func (r *Record) IsUser() bool {
	return r.Type == UserProcess && r.User != ""
}

// Parse reads the record in buf, which holds at least Size bytes.
func Parse(buf []byte) Record {
	le := binary.LittleEndian
	r := Record{
		Type:        int(int16(le.Uint16(buf[0:]))),
		PID:         int(int32(le.Uint32(buf[4:]))),
		Line:        cstring(buf[8 : 8+LineSize]),
		ID:          cstring(buf[40:44]),
		User:        cstring(buf[44 : 44+NameSize]),
		Host:        cstring(buf[76 : 76+HostSize]),
		Termination: int(int16(le.Uint16(buf[332:]))),
		Exit:        int(int16(le.Uint16(buf[334:]))),
		Session:     int(int32(le.Uint32(buf[336:]))),
		Sec:         int64(int32(le.Uint32(buf[340:]))),
		Usec:        int64(int32(le.Uint32(buf[344:]))),
	}
	copy(r.Addr[:], buf[348:364])
	return r
}

// Bytes returns r as a record of [Linux384]. A string that is too long is
// cut.
func (r *Record) Bytes() []byte {
	buf := make([]byte, Size)
	le := binary.LittleEndian
	le.PutUint16(buf[0:], uint16(int16(r.Type)))
	le.PutUint32(buf[4:], uint32(int32(r.PID)))
	copy(buf[8:8+LineSize], r.Line)
	copy(buf[40:44], r.ID)
	copy(buf[44:44+NameSize], r.User)
	copy(buf[76:76+HostSize], r.Host)
	le.PutUint16(buf[332:], uint16(int16(r.Termination)))
	le.PutUint16(buf[334:], uint16(int16(r.Exit)))
	le.PutUint32(buf[336:], uint32(int32(r.Session)))
	le.PutUint32(buf[340:], uint32(int32(r.Sec)))
	le.PutUint32(buf[344:], uint32(int32(r.Usec)))
	copy(buf[348:364], r.Addr[:])
	return buf
}

// Bytes400 returns r as a record of [Linux400].
func (r *Record) Bytes400() []byte {
	b := make([]byte, 400)
	copy(b, r.Bytes()[:336])
	le := binary.LittleEndian
	le.PutUint64(b[336:], uint64(r.Session))
	le.PutUint64(b[344:], uint64(r.Sec))
	le.PutUint64(b[352:], uint64(r.Usec))
	copy(b[360:], r.Addr[:])
	return b
}

// cstring returns the bytes of b up to the first NUL.
func cstring(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}

// The options of Read, as the options of read_utmp of gnulib.
const (
	// UserOnly keeps only the records of USER_PROCESS with a name.
	UserOnly = 1 << iota
	// CheckPIDs leaves out a record of USER_PROCESS whose process does
	// not exist.
	CheckPIDs
)

// File is a file that holds who is logged in on a system.
type File struct {
	Path string
	Form *Form
	// others are the forms that the file has on other machines.
	others []*Form
}

// Files returns the files that hold who is logged in on the system goos, as
// runtime.GOOS names it. A user in a file is left out when a file before it
// has a user on the same terminal, as who of NetBSD does. Files returns nil
// for a system that has no such file.
func Files(goos string) []File {
	switch goos {
	case "linux":
		return []File{{Path, Linux384, []*Form{Linux400}}}
	case "freebsd":
		return []File{{UtxActivePath, FreeBSD197, nil}}
	case "netbsd":
		return []File{{UtmpxPath, NetBSD520, []*Form{NetBSD516}}, {Path, NetBSD40, nil}}
	case "openbsd":
		return []File{{Path, OpenBSD, nil}}
	case "darwin":
		return []File{{UtmpxPath, MacOS, nil}}
	}
	return nil
}

// Read reads the records of the utmp file name, as read_utmp of gnulib
// reads them. A file that cannot be opened or read gives no records and no
// error, as getutent of glibc gives none. A part of a record at the end is
// left out. Linux reads the file as glibc does, and another system finds the
// form of the file from its records. On Linux, the file [Path] gives what
// [ReadSystem] gives, because gnulib knows the file of the system by its
// name. Read fails only when ctx ends.
func Read(ctx context.Context, inv *applet.Invocation, name string, opts int) ([]Record, error) {
	return readFile(ctx, inv, runtime.GOOS, name, opts)
}

// readFile is Read on the system goos.
func readFile(ctx context.Context, inv *applet.Invocation, goos, name string, opts int) ([]Record, error) {
	file := File{name, Linux384, forms}
	files := Files(goos)
	switch {
	case goos == "linux" && name == Path:
		return readSystem(ctx, inv, goos, opts)
	case goos == "linux":
		file.others = files[0].others
	case len(files) > 0:
		file.Form = files[0].Form
	}
	recs, _, err := readFiles(ctx, inv, []File{file}, opts)
	return recs, err
}

// ReadSystem reads the records of the files that the system has, as Read
// reads a file. It adds a record of BOOT_TIME at the end when they have none,
// as gnulib does, from the time of a file that the boot of the system writes.
// Linux and OpenBSD have such a file.
func ReadSystem(ctx context.Context, inv *applet.Invocation, opts int) ([]Record, error) {
	return readSystem(ctx, inv, runtime.GOOS, opts)
}

// readSystem is ReadSystem on the system goos.
func readSystem(ctx context.Context, inv *applet.Invocation, goos string, opts int) ([]Record, error) {
	recs, runlevel, err := readFiles(ctx, inv, Files(goos), opts)
	if err != nil || opts&UserOnly != 0 {
		return recs, err
	}
	for i := range recs {
		if recs[i].Type != BootTime {
			continue
		}
		// Raspbian writes the boot before the clock is set, and the
		// runlevel after.
		if goos == "linux" && recs[i].Sec <= 60 && runlevel != 0 {
			recs[i].Sec, recs[i].Usec = runlevel, 0
		}
		return recs, nil
	}
	if t, ok := bootFile(inv, goos); ok {
		recs = append(recs, Record{Type: BootTime, User: "reboot", Line: "~", Sec: t.Unix(), Usec: int64(t.Nanosecond() / 1000)})
	}
	return recs, nil
}

// readFiles reads the records of files. runlevel is the time of the last
// change of the run level, or 0.
func readFiles(ctx context.Context, inv *applet.Invocation, files []File, opts int) (recs []Record, runlevel int64, err error) {
	// lines holds the terminals with a user, also those of the users whom
	// opts leaves out. Another file can cut the names of the terminals.
	lines := make(map[string]bool)
	for i, f := range files {
		err := f.each(ctx, inv, func(r *Record) {
			if len(files) > 1 {
				line := r.Line[:min(len(r.Line), shortLine)]
				if i > 0 && (!r.IsUser() || lines[line]) {
					return
				}
				if r.IsUser() {
					lines[line] = true
				}
			}
			if r.User == "runlevel" && r.Line == "~" {
				runlevel = r.Sec
			}
			if keep(inv, r, opts) {
				recs = append(recs, *r)
			}
		})
		if err != nil {
			return nil, 0, err
		}
	}
	return recs, runlevel, nil
}

// each calls yield for each record of the file. Outside the forms of Linux,
// it leaves out the empty records, such as the one that names the version of
// the file, and those of a shutdown, which Linux has no type for. It fails
// only when ctx ends.
func (f *File) each(ctx context.Context, inv *applet.Invocation, yield func(*Record)) error {
	file, err := inv.Open(f.Path)
	if err != nil {
		return nil
	}
	defer file.Close()
	d := &Reader{native: f.Form, others: f.others}
	d.Start(file, sizeOf(file))
	linux := d.form == Linux384 || d.form == Linux400
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		r, err := d.Next()
		if err != nil {
			return nil
		}
		if !linux && (r.Type == Empty || r.Type == RunLevel && r.User == "shutdown") {
			continue
		}
		yield(&r)
	}
}

// next reads the next record from br. A record that is too long for a form
// whose records differ in size is an error.
func (f *Form) next(br *bufio.Reader) ([]byte, error) {
	n := f.size
	if n == 0 {
		var size [2]byte
		if _, err := io.ReadFull(br, size[:]); err != nil {
			return nil, err
		}
		n = int(binary.BigEndian.Uint16(size[:]))
		if n > maxFreeBSD {
			return nil, io.ErrUnexpectedEOF
		}
	}
	buf := make([]byte, n)
	_, err := io.ReadFull(br, buf)
	return buf, err
}

// sizeOf returns the size of the file f, or 0 when it has none.
func sizeOf(f fs.File) int64 {
	fi, err := f.Stat()
	if err != nil {
		return 0
	}
	return fi.Size()
}

// keep reports whether the record r passes the options opts.
func keep(inv *applet.Invocation, r *Record, opts int) bool {
	if opts&UserOnly != 0 && !r.IsUser() {
		return false
	}
	if opts&CheckPIDs != 0 && r.IsUser() && r.PID > 0 && inv.Host.Signals != nil {
		if err := inv.Host.Signals.Kill(r.PID, 0); errors.Is(err, syscall.ESRCH) {
			return false
		}
	}
	return true
}

// bootFiles returns the files that the boot of the system goos writes, in the
// order in which gnulib asks for their times when the utmp file has no record
// of BOOT_TIME.
func bootFiles(goos string) []string {
	switch goos {
	case "linux":
		return []string{
			"/var/lib/systemd/random-seed",
			"/var/lib/urandom/random-seed",
			"/var/lib/random-seed",
			Path,
		}
	case "openbsd":
		return []string{"/var/db/host.random"}
	}
	return nil
}

// bootFile returns the time of the boot from the time of the first file of
// bootFiles that exists, when it is after 2005-07-25, as gnulib takes it.
func bootFile(inv *applet.Invocation, goos string) (time.Time, bool) {
	for _, p := range bootFiles(goos) {
		fi, err := inv.Stat(p)
		if err != nil {
			continue
		}
		if t := fi.ModTime(); t.Unix() >= 1122334455 {
			return t, true
		}
	}
	return time.Time{}, false
}

// SessionDir is the folder of the files of the sessions of systemd-logind.
const SessionDir = "/run/systemd/sessions"

// Session is one session of systemd-logind: the variables of its file.
type Session struct {
	ID   string
	vars map[string]string
}

// Get returns the variable key of s, such as "CLASS", "USER", "TTY",
// "LEADER" or "REALTIME". A variable that is missing or empty gives false.
func (s *Session) Get(key string) (string, bool) {
	v, ok := s.vars[key]
	return v, ok && v != ""
}

// SessionIDs returns the names of the sessions of systemd-logind, as
// sd_get_sessions of libsystemd gives them: the regular files of
// SessionDir that are not hidden, in the order of the folder. It returns
// nil when the folder does not exist.
func SessionIDs(inv *applet.Invocation) []string {
	f, err := inv.Open(SessionDir)
	if err != nil {
		return nil
	}
	defer f.Close()
	d, ok := f.(fs.ReadDirFile)
	if !ok {
		return nil
	}
	entries, err := d.ReadDir(-1)
	if err != nil {
		return nil
	}
	var ids []string
	for _, e := range entries {
		name := e.Name()
		if hidden(name) || !e.Type().IsRegular() {
			continue
		}
		ids = append(ids, name)
	}
	return ids
}

// hidden reports whether systemd skips the file name as hidden or as a
// backup.
func hidden(name string) bool {
	if strings.HasPrefix(name, ".") || strings.HasSuffix(name, "~") {
		return true
	}
	for _, s := range []string{".rpmnew", ".rpmsave", ".rpmorig", ".dpkg-old", ".dpkg-new", ".dpkg-tmp", ".dpkg-dist", ".dpkg-bak", ".dpkg-backup", ".dpkg-remove", ".ucf-new", ".ucf-old", ".ucf-dist", ".swp", ".bak", ".old", ".new"} {
		if strings.HasSuffix(name, s) {
			return true
		}
	}
	return false
}

// sessionLimit bounds the file of a session that ReadSession reads.
const sessionLimit = 1 << 20

// ReadSession reads the file of the session id. A session that has no
// file fails with ENXIO, as sd-login fails.
func ReadSession(inv *applet.Invocation, id string) (*Session, error) {
	if id == "" || strings.Contains(id, "/") {
		return nil, syscall.ENXIO
	}
	f, err := inv.Open(SessionDir + "/" + id)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, syscall.ENXIO
		}
		return nil, err
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, sessionLimit))
	if err != nil {
		return nil, err
	}
	s := &Session{ID: id, vars: make(map[string]string)}
	for _, line := range strings.Split(string(buf), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.HasPrefix(k, "#") {
			continue
		}
		s.vars[strings.TrimSpace(k)] = unquote(strings.TrimSpace(v))
	}
	return s, nil
}

// unquote removes the quotes that systemd puts around a value with special
// characters, and the backslashes before the characters that it escapes.
func unquote(v string) string {
	if len(v) < 2 || v[0] != '"' && v[0] != '\'' || v[len(v)-1] != v[0] {
		return v
	}
	v = v[1 : len(v)-1]
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		if v[i] == '\\' && i+1 < len(v) {
			i++
		}
		b.WriteByte(v[i])
	}
	return b.String()
}

// IsUserClass reports whether the class of a session counts as a user, as
// procps-ng counts it: user, user-early and user-incomplete.
func IsUserClass(class string) bool {
	return strings.HasPrefix(class, "user")
}

// CountUsers returns the number of users logged in, as procps_users of
// procps-ng counts them: the sessions of systemd-logind whose class is a
// user, when systemd-logind has a session, and otherwise the records of
// USER_PROCESS with a name in the files of the system.
func CountUsers(ctx context.Context, inv *applet.Invocation) int {
	if ids := SessionIDs(inv); len(ids) > 0 {
		n := 0
		for _, id := range ids {
			s, err := ReadSession(inv, id)
			if err != nil {
				continue
			}
			if c, ok := s.Get("CLASS"); ok && IsUserClass(c) {
				n++
			}
		}
		return n
	}
	recs, _ := ReadSystem(ctx, inv, UserOnly)
	return len(recs)
}

// Device returns the number of the device of the terminal at the path p,
// as st_rdev gives it, and whether p is a character device.
func Device(inv *applet.Invocation, p string) (int64, bool) {
	fi, err := inv.Stat(p)
	if err != nil || fi.Mode()&fs.ModeCharDevice == 0 {
		return 0, false
	}
	st, ok := vfs.StatOf(fi)
	if !ok {
		return 0, false
	}
	return int64(st.Rdev), true
}
