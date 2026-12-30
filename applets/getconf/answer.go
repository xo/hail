package getconf

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

var (
	// errUndefined says that a variable has no value.
	errUndefined = errors.New("undefined")
	// errUnknown says that hail does not know the value on the system.
	errUnknown = errors.New("unknown")
	// errNoLibrary says that the system has no GNU C library.
	errNoLibrary = errors.New("no GNU C library")
)

// pathError is the error of the path of the command line.
type pathError struct{ err error }

func (e *pathError) Error() string { return e.err.Error() }

func (e *pathError) Unwrap() error { return e.err }

// getter finds the values of variables on the system goos with the
// architecture goarch.
type getter struct {
	ctx          context.Context
	inv          *applet.Invocation
	goos, goarch string
	// path is the path of the command line.
	path string
	// caches holds the caches after the first question.
	caches map[string]uint64
}

// value returns the value of v.
func (g *getter) value(v variable) (string, error) {
	if !v.known {
		return "", errUnknown
	}
	var fs vfs.Statfs
	if v.exists {
		fsys, name, err := g.inv.Resolve(g.path)
		if err != nil {
			return "", &pathError{err}
		}
		if _, err := g.inv.Stat(g.path); err != nil {
			return "", &pathError{err}
		}
		if v.source[0] == '@' {
			if fs, err = vfs.StatFilesystem(fsys, name); err != nil {
				return "", errUnknown
			}
		}
	}
	key, ok := strings.CutPrefix(v.source, "@")
	switch {
	case v.source == "-":
		return "", errUndefined
	case !ok:
		return v.source, nil
	case key == "compiler":
		return g.compiler(v.name)
	case key == "cache":
		return g.cache(v.name)
	case strings.HasPrefix(key, "kern."):
		return g.param(key)
	}
	switch key {
	case "links":
		return number(maxLinks(fs.Type)), nil
	case "symlinks":
		if fs.Type == magicFAT || fs.Type == magicExFAT {
			return "0", nil
		}
		return "1", nil
	case "name":
		return number(uint64(max(fs.Namelen, 0))), nil
	case "block":
		return number(uint64(max(fs.Frsize, 0))), nil
	case "transfer":
		return number(uint64(max(fs.Bsize, 0))), nil
	case "arg":
		return g.argMax()
	case "processes":
		return g.limit(applet.Processes)
	case "files":
		return g.limit(applet.OpenFiles)
	case "signals":
		return g.limit(applet.PendingSignals)
	case "page":
		return strconv.Itoa(os.Getpagesize()), nil
	case "cpus", "online":
		return g.processors(key == "online")
	case "memory":
		return g.memory("MemTotal")
	case "freememory":
		return g.memory("MemFree")
	case "charmax", "charmin":
		return g.charLimit(key == "charmax"), nil
	case "longbit":
		return strconv.Itoa(strconv.IntSize), nil
	case "ulongmax":
		return number(uint64(^uint(0))), nil
	case "threadstack":
		switch g.goarch {
		case "amd64", "386":
			return "16384", nil
		case "arm64":
			return "131072", nil
		}
	case "glibc":
		v, err := g.libc()
		return "glibc " + v, err
	case "nptl":
		v, err := g.libc()
		return "NPTL " + v, err
	}
	return "", errUnknown
}

// number returns n as a text.
func number(n uint64) string {
	return strconv.FormatUint(n, 10)
}

// The numbers of some kinds of file systems of Linux, from linux/magic.h, and
// their limits of links, from the source of the kernel. FAT and exFAT have no
// symbolic links.
const (
	magicExt   = 0xef53
	magicBtrfs = 0x9123683e
	magicXFS   = 0x58465342
	magicFAT   = 0x4d44
	magicExFAT = 0x2011bab0

	linksExt4  = 65000
	linksBtrfs = 65535
	linksXFS   = math.MaxInt32
	// linksOther is LINK_MAX of linux/limits.h, which every file system
	// allows.
	linksOther = 127
)

// maxLinks returns the most links that a file can have in a file system of the
// kind magic.
func maxLinks(magic int64) uint64 {
	switch magic {
	case magicExt:
		return linksExt4
	case magicBtrfs:
		return linksBtrfs
	case magicXFS:
		return linksXFS
	}
	return linksOther
}

// limit returns the soft limit of the resource r.
func (g *getter) limit(r applet.Resource) (string, error) {
	n, err := g.softLimit(r)
	switch {
	case err != nil:
		return "", err
	case n == applet.NoLimit:
		return "", errUndefined
	}
	return number(n), nil
}

// softLimit returns the soft limit of the resource r as a number.
func (g *getter) softLimit(r applet.Resource) (uint64, error) {
	if g.inv.Host.Limits == nil {
		return 0, errUnknown
	}
	n, err := g.inv.Host.Limits.Limit(r)
	if err != nil {
		return 0, errUnknown
	}
	return n, nil
}

// argMax returns the most bytes of the arguments and the environment of a
// program of Linux: a quarter of the limit of the stack, at least 128 KiB and
// at most 6 MiB, as execve(2) gives it.
func (g *getter) argMax() (string, error) {
	n, err := g.softLimit(applet.StackSize)
	if err != nil {
		return "", err
	}
	return number(min(max(n/4, 128<<10), 6<<20)), nil
}

// param returns the parameter name of the kernel of macOS or a BSD system.
func (g *getter) param(name string) (string, error) {
	if g.inv.Host.Params == nil {
		return "", errUnknown
	}
	p, err := g.inv.Host.Params.Param(name)
	if err != nil {
		return "", errUnknown
	}
	switch {
	case p.Kind == applet.ParamInt && p.Size == 4 && len(p.Data) >= 4:
		return strconv.Itoa(int(int32(binary.NativeEndian.Uint32(p.Data)))), nil
	case p.Kind == applet.ParamInt && p.Size == 8 && len(p.Data) >= 8:
		return strconv.FormatInt(int64(binary.NativeEndian.Uint64(p.Data)), 10), nil
	}
	return "", errUnknown
}

// processors returns the number of processors that the system can have, or of
// those that run.
func (g *getter) processors(online bool) (string, error) {
	if online {
		if b, err := g.read("/sys/devices/system/cpu/online", 4096); err == nil {
			if n := countList(strings.TrimSpace(string(b))); n > 0 {
				return strconv.Itoa(n), nil
			}
		}
	}
	if g.inv.Host.System == nil {
		return "", errUnknown
	}
	_, n, err := g.inv.Host.System.NumCPU()
	if err != nil {
		return "", errUnknown
	}
	return strconv.Itoa(n), nil
}

// countList counts the numbers of a list such as "0-3,8". It returns 0 for a
// list that is not valid.
func countList(s string) int {
	n := 0
	for part := range strings.SplitSeq(s, ",") {
		lo, hi, isRange := strings.Cut(part, "-")
		if !isRange {
			hi = lo
		}
		a, err1 := strconv.ParseUint(lo, 10, 31)
		b, err2 := strconv.ParseUint(hi, 10, 31)
		if err1 != nil || err2 != nil || b < a {
			return 0
		}
		n += int(b-a) + 1
	}
	return n
}

// memory returns the line name of /proc/meminfo in pages.
func (g *getter) memory(name string) (string, error) {
	if g.inv.Host.Procs == nil {
		return "", errUnknown
	}
	b, err := g.inv.Host.Procs.ReadFile(0, "meminfo")
	if err != nil {
		return "", errUnknown
	}
	for line := range strings.Lines(string(b)) {
		value, ok := strings.CutPrefix(line, name+":")
		if !ok {
			continue
		}
		f := strings.Fields(value)
		if len(f) == 0 {
			break
		}
		n, err := strconv.ParseUint(f[0], 10, 53)
		if err != nil {
			break
		}
		return number(n * 1024 / uint64(os.Getpagesize())), nil
	}
	return "", errUnknown
}

// charLimit returns the largest or the smallest char of C. The char of Linux
// and of the BSD systems has no sign on ARM, PowerPC, RISC-V and S/390.
func (g *getter) charLimit(largest bool) string {
	signed := g.goos == "darwin" || g.goos == "windows"
	switch g.goarch {
	case "386", "amd64", "loong64", "mips", "mipsle", "mips64", "mips64le":
		signed = true
	}
	switch {
	case signed && largest:
		return "127"
	case signed:
		return "-128"
	case largest:
		return "255"
	}
	return "0"
}

// largeFile holds the flags of a compiler for files of 64 bits on a system of
// 32 bits.
const largeFile = "-D_LARGEFILE_SOURCE -D_FILE_OFFSET_BITS=64"

// compiler returns a variable about the flags of a C compiler on Linux, such
// as POSIX_V7_LP64_OFF64_CFLAGS or LFS_CFLAGS.
func (g *getter) compiler(name string) (string, error) {
	wide := strconv.IntSize == 64
	if flag, ok := strings.CutPrefix(name, "LFS"); ok {
		flag, is64 := strings.CutPrefix(flag, "64")
		switch {
		case is64 && (flag == "_CFLAGS" || flag == "_LINTFLAGS"):
			return "-D_LARGEFILE64_SOURCE", nil
		case !is64 && !wide && flag == "_CFLAGS":
			return largeFile, nil
		}
		return "", nil
	}
	if !wide {
		return "", errUnknown
	}
	standard := strings.TrimPrefix(name, "_")
	for _, s := range []string{"XBS5", "POSIX_V6", "POSIX_V7"} {
		rest, ok := strings.CutPrefix(standard, s+"_")
		if !ok {
			continue
		}
		model, flag := rest, ""
		if i := strings.LastIndexByte(rest, '_'); i >= 0 && strings.HasSuffix(rest, "FLAGS") || strings.HasSuffix(rest, "_LIBS") {
			model, flag = rest[:i], rest[i+1:]
		}
		const own = "LP64_OFF64"
		switch {
		case rest == "WIDTH_RESTRICTED_ENVS":
			return s + "_" + own, nil
		case flag == "" && model == own:
			return "1", nil
		case flag == "":
			return "", errUndefined
		case model == own && g.goarch == "amd64" && (flag == "CFLAGS" || flag == "LDFLAGS"):
			return "-m64", nil
		}
		return "", nil
	}
	return "", errUnknown
}

// read reads at most limit bytes of the file p.
func (g *getter) read(p string, limit int) ([]byte, error) {
	f, err := g.inv.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b := make([]byte, limit)
	n := 0
	for n < limit {
		m, err := f.Read(b[n:])
		n += m
		if err != nil || m == 0 {
			break
		}
	}
	if n == 0 {
		return nil, syscall.EIO
	}
	return b[:n], nil
}
