// Package proc reads the files of a process under /proc, through the part
// Procs of the host, for the applets that find, list or signal processes,
// such as kill, pgrep, pidof, killall, ps and top. The layout of the files
// is the one that proc(5) of Linux gives.
package proc

import (
	"bytes"
	"errors"
	"io/fs"
	"path"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
)

// Proc is one process.
type Proc struct {
	PID int
	// TID is the ID of the thread, for a Proc that ReadTask read, or 0
	// for a whole process.
	TID int
	// Comm is the name of the command, from the field 2 of stat, without
	// its parentheses.
	Comm string
	// stat holds the fields of stat from the field 3, the state, on.
	stat []string
	// status holds the lines of status, by name.
	status map[string]string
	// cmdline holds the arguments, or nil when they are not read yet.
	cmdline []string
	read    bool
	procs   applet.Procs
}

// Procs returns the part Procs of the host of inv, or an error that wraps
// errors.ErrUnsupported when it has none.
func Procs(inv *applet.Invocation) (applet.Procs, error) {
	if inv.Host.Procs == nil {
		return nil, errors.ErrUnsupported
	}
	return inv.Host.Procs, nil
}

// Read reads the file stat of the process pid. A process that does not
// exist fails with ESRCH.
func Read(procs applet.Procs, pid int) (*Proc, error) {
	return read(&Proc{PID: pid, procs: procs})
}

// ReadTask reads the file stat of the thread tid of the process pid, from
// the folder task of the process. The Proc that it returns reads status
// and the other files of the thread from that folder too, and the
// arguments from the process. A thread that does not exist fails with
// ESRCH.
func ReadTask(procs applet.Procs, pid, tid int) (*Proc, error) {
	return read(&Proc{PID: pid, TID: tid, procs: procs})
}

// read reads the file stat of p.
func read(p *Proc) (*Proc, error) {
	buf, err := p.procs.ReadFile(p.PID, p.Path("stat"))
	if err != nil {
		if isNotExist(err) {
			return nil, syscall.ESRCH
		}
		return nil, err
	}
	open := bytes.IndexByte(buf, '(')
	end := bytes.LastIndexByte(buf, ')')
	if open < 0 || end < open {
		return nil, syscall.ESRCH
	}
	p.Comm = string(buf[open+1 : end])
	p.stat = strings.Fields(string(buf[end+1:]))
	return p, nil
}

// All reads every process. A process that ends while All reads is left
// out.
func All(procs applet.Procs) ([]*Proc, error) {
	pids, err := procs.PIDs()
	if err != nil {
		return nil, err
	}
	var all []*Proc
	for _, pid := range pids {
		if p, err := Read(procs, pid); err == nil {
			all = append(all, p)
		}
	}
	return all, nil
}

// Path returns the name of the file name of p for ReadFile of Procs: name
// for a whole process, and task/TID/name for a thread.
func (p *Proc) Path(name string) string {
	if p.TID == 0 {
		return name
	}
	return "task/" + strconv.Itoa(p.TID) + "/" + name
}

// dirReader is a part Procs that lists a folder of a process, as
// applet.FileProcs does.
type dirReader interface {
	ReadDir(pid int, name string) ([]string, error)
}

// Tasks returns the IDs of the threads of the process pid, from its folder
// task. They come in the order of the folder, which is the order in which
// the threads started, as procps lists them, when procs can read a folder
// in its order. Otherwise they come in increasing order. Tasks returns nil
// when the folder cannot be read, or when procs cannot list a folder.
func Tasks(procs applet.Procs, pid int) []int {
	var names []string
	sorted := false
	if d, ok := procs.(orderedDirReader); ok {
		names, _ = d.ReadDirOrder(pid, "task")
	}
	if names == nil {
		d, ok := procs.(dirReader)
		if !ok {
			return nil
		}
		var err error
		if names, err = d.ReadDir(pid, "task"); err != nil {
			return nil
		}
		sorted = true
	}
	var tids []int
	for _, name := range names {
		if n, err := strconv.Atoi(name); err == nil && n > 0 {
			tids = append(tids, n)
		}
	}
	if sorted {
		slices.Sort(tids)
	}
	return tids
}

// orderedDirReader reads a folder of a process in the order of the
// folder, as [applet.FileProcs] does.
type orderedDirReader interface {
	ReadDirOrder(pid int, name string) ([]string, error)
}

// isNotExist reports whether err says that a file does not exist.
func isNotExist(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH)
}

// State returns the state of the process, such as 'R' or 'S'.
func (p *Proc) State() byte {
	if len(p.stat) == 0 || p.stat[0] == "" {
		return '?'
	}
	return p.stat[0][0]
}

// Field returns the field n of stat as a number, where n counts from 1 as
// proc(5) counts: 4 is the parent, 14 the user time. A field that is
// missing gives 0.
func (p *Proc) Field(n int) int64 {
	i := n - 3
	if i < 0 || i >= len(p.stat) {
		return 0
	}
	v, err := strconv.ParseInt(p.stat[i], 10, 64)
	if err != nil {
		u, _ := strconv.ParseUint(p.stat[i], 10, 64)
		return int64(u)
	}
	return v
}

// Hz is the number of clock ticks in a second, in which stat counts
// times, as sysconf(_SC_CLK_TCK) gives it on Linux.
const Hz = 100

// The fields of stat that the applets read.
const (
	FieldPPID      = 4
	FieldPGRP      = 5
	FieldSession   = 6
	FieldTTY       = 7
	FieldTPGID     = 8
	FieldFlags     = 9
	FieldMinFlt    = 10
	FieldMajFlt    = 12
	FieldUtime     = 14
	FieldStime     = 15
	FieldCutime    = 16
	FieldCstime    = 17
	FieldPriority  = 18
	FieldNice      = 19
	FieldThreads   = 20
	FieldStart     = 22
	FieldVSize     = 23
	FieldRSS       = 24
	FieldWchan     = 35
	FieldProcessor = 39
	FieldRTPrio    = 40
	FieldPolicy    = 41
)

// Status returns the value of the line name of the file status, such as
// "Uid" or "VmRSS", without the name and the white space after it.
func (p *Proc) Status(name string) (string, bool) {
	if p.status == nil {
		p.status = make(map[string]string)
		buf, err := p.procs.ReadFile(p.PID, p.Path("status"))
		if err == nil {
			for _, line := range strings.Split(string(buf), "\n") {
				if k, v, ok := strings.Cut(line, ":"); ok {
					p.status[k] = strings.TrimSpace(v)
				}
			}
		}
	}
	v, ok := p.status[name]
	return v, ok
}

// IDs returns the four IDs of the line name of status, "Uid" or "Gid":
// real, effective, saved and of the file system. Each that is missing is
// -1.
func (p *Proc) IDs(name string) [4]int {
	ids := [4]int{-1, -1, -1, -1}
	v, _ := p.Status(name)
	for i, f := range strings.Fields(v) {
		if i < 4 {
			if n, err := strconv.Atoi(f); err == nil {
				ids[i] = n
			}
		}
	}
	return ids
}

// Cmdline returns the arguments of the process. A kernel thread, or a
// zombie, has none.
func (p *Proc) Cmdline() []string {
	if !p.read {
		p.read = true
		buf, err := p.procs.ReadFile(p.PID, "cmdline")
		if err == nil && len(buf) > 0 {
			buf = bytes.TrimSuffix(buf, []byte{0})
			for _, a := range bytes.Split(buf, []byte{0}) {
				p.cmdline = append(p.cmdline, string(a))
			}
		}
	}
	return p.cmdline
}

// TTYName returns the name of the terminal of the number tty, the field 7
// of stat, as ps names it: "pts/3", "tty1" or "ttyS0". A tty of 0 is "?".
// A number that names no known kind of terminal gives its major and minor
// numbers.
func TTYName(tty int64) string {
	if tty == 0 {
		return "?"
	}
	major := (tty >> 8) & 0xfff
	minor := (tty & 0xff) | ((tty >> 12) & 0xfff00)
	switch {
	case major >= 136 && major <= 143:
		return "pts/" + strconv.FormatInt(minor+(major-136)*256, 10)
	case major == 4 && minor < 64:
		return "tty" + strconv.FormatInt(minor, 10)
	case major == 4:
		return "ttyS" + strconv.FormatInt(minor-64, 10)
	case major == 5 && minor == 1:
		return "console"
	}
	return strconv.FormatInt(major, 10) + "," + strconv.FormatInt(minor, 10)
}

// Terminal returns the name of the terminal of p, as ps names it, or "?"
// when it has none. The numbers of the terminals are not those of Linux on
// every system, so a part Procs that names them itself comes first.
func (p *Proc) Terminal() string {
	tty := p.Field(FieldTTY)
	n, ok := p.procs.(interface {
		TTYName(tty int64) (string, bool)
	})
	if !ok || tty == 0 {
		return TTYName(tty)
	}
	if s, ok := n.TTYName(tty); ok {
		return s
	}
	return "?"
}

// Account returns the name of the user of the process pid when that user has
// no number, as some services of Windows have none, or "?" when the system
// does not say who the user is.
func Account(procs applet.Procs, pid int) string {
	if n, ok := procs.(interface {
		UserName(pid int) (string, bool)
	}); ok {
		if s, ok := n.UserName(pid); ok {
			return s
		}
	}
	return "?"
}

// CommLen returns the most bytes of the name of a command that the system
// keeps: 15 on Linux. A name of that length can be the start of a longer
// one.
func CommLen(procs applet.Procs) int {
	if c, ok := procs.(interface{ CommLen() int }); ok {
		return c.CommLen()
	}
	return 15
}

// SameName reports whether the names or the paths of the programs a and b
// name one program: whether they are equal, or on Windows whether they are
// equal without case and without the suffix ".exe".
func SameName(a, b string) bool {
	return sameName(a, b, runtime.GOOS == "windows")
}

// sameName is SameName, for Windows when windows is true.
func sameName(a, b string, windows bool) bool {
	if a == b || !windows {
		return a == b
	}
	return strings.EqualFold(TrimExe(a), TrimExe(b))
}

// TrimExe returns the name s of a program of Windows without the suffix
// ".exe", in any case.
func TrimExe(s string) string {
	const suffix = ".exe"
	if n := len(s) - len(suffix); n > 0 && strings.EqualFold(s[n:], suffix) {
		return s[:n]
	}
	return s
}

// Base returns the last element of the path p, as path.Base does. On
// Windows, a backslash separates the elements too.
func Base(p string) string {
	return base(p, runtime.GOOS == "windows")
}

// base is Base, for Windows when windows is true.
func base(p string, windows bool) string {
	if windows {
		p = strings.ReplaceAll(p, `\`, "/")
	}
	return path.Base(p)
}

// Self returns the ID of the process that runs the applet of inv, and
// whether that process is the applet alone. An applet in the shell runs in
// the process of hail.
func Self(inv *applet.Invocation) (int, bool) {
	return inv.PID(), inv.Whole
}
