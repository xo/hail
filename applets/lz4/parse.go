package lz4

import (
	"fmt"
	"io/fs"
	"math"
	"path"
	"slices"
	"strings"

	"github.com/xo/hail/vfs"
)

// This file reads the command line and the environment. lz4 reads its
// flags by hand, among the files, and so does the applet.

// The faults of a number.
const (
	overflowText = "error: numeric value overflows 32-bit unsigned int \n"
	numberText   = "error: only numeric values with optional suffixes K, KB, KiB, M, MB, MiB are allowed \n"
	memoryText   = "error: --memory requires a size, with optional suffixes K, KB, KiB, M, MB, MiB, G, GB, GiB \n"
)

// number reads the number at the start of s, with a suffix such as K, KB or
// KiB, and returns the rest of s. No number is 0. suffixes holds the
// letters that a suffix can start with. ok is false when the number is
// above limit.
func number(s, suffixes string, limit uint64) (v uint64, rest string, ok bool) {
	for s != "" && s[0] >= '0' && s[0] <= '9' {
		d := uint64(s[0] - '0')
		if v > (limit-d)/10 {
			return 0, s, false
		}
		v = v*10 + d
		s = s[1:]
	}
	if s == "" {
		return v, s, true
	}
	i := strings.IndexByte(suffixes, s[0])
	if i < 0 {
		return v, s, true
	}
	shift := 10 * (i + 1)
	if v > limit>>shift {
		return 0, s, false
	}
	s = s[1:]
	s = strings.TrimPrefix(s, "i")
	s = strings.TrimPrefix(s, "B")
	return v << shift, s, true
}

// environment reads the variables LZ4_CLEVEL and LZ4_NBWORKERS.
func (p *prog) environment() {
	for _, v := range []struct {
		name string
		set  *int
	}{{"LZ4_CLEVEL", &p.o.level}, {"LZ4_NBWORKERS", &p.o.threads}} {
		s, ok := p.inv.Env.Lookup(v.name)
		if !ok {
			continue
		}
		n, rest, ok := number(s, "KM", math.MaxUint32)
		if s == "" || rest != "" || !ok || s[0] < '0' || s[0] > '9' {
			fmt.Fprintf(p.inv.Stderr, "Ignore environment variable setting %s=%s: not a valid unsigned value \n", v.name, s)
			continue
		}
		*v.set = int(min(n, math.MaxInt32))
	}
}

// parse reads the arguments args.
func (p *prog) parse(args []string) error {
	flags := true
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "" && flags:
			// An empty word is an operand. It names no file.
			if err := p.operand(a); err != nil {
				return err
			}
		case !flags || a[0] != '-':
			if err := p.operand(a); err != nil {
				return err
			}
		case a == "-":
			// The first dash is the standard input, and then one is the
			// standard output.
			p.names = append(p.names, stdinName)
			switch {
			case p.o.multiple:
			case !p.hasInput:
				p.input, p.hasInput = stdinName, true
			default:
				p.output, p.hasOutput = stdoutName, true
			}
		case a == "--":
			flags = false
		case strings.HasPrefix(a, "--"):
			if err := p.long(a, args, &i); err != nil {
				return err
			}
		default:
			if err := p.short(a[1:], args, &i); err != nil {
				return err
			}
		}
	}
	return nil
}

// operand takes the operand a.
func (p *prog) operand(a string) error {
	switch {
	case p.o.multiple:
	case !p.hasInput:
		p.input, p.hasInput = a, true
	case !p.hasOutput:
		p.output, p.hasOutput = a, true
		if a == "null" {
			p.output = nullName
		}
	case p.o.many:
	case p.o.force:
		p.log(showErrors, "Warning : %s won't be used ! Do you want multiple input files (-m) ? \n", a)
		return nil
	default:
		p.log(showErrors, "Error : %s won't be used ! Do you want multiple input files (-m) ? \n", a)
		return &stop{1}
	}
	p.names = append(p.names, a)
	return nil
}

// long reads the long flag a. i is the index of a in args, and moves when
// the flag takes the next argument.
func (p *prog) long(a string, args []string, i *int) error {
	switch a {
	case "--compress":
		p.o.mode = modeCompress
	case "--decompress", "--uncompress":
		p.o.mode = modeDecompress
	case "--test":
		p.o.mode, p.o.many = modeTest, true
	case "--list":
		p.o.mode, p.o.multiple = modeList, true
	case "--multiple":
		p.o.multiple = true
	case "--force":
		p.o.force = true
	case "--stdout", "--to-stdout":
		p.o.stdout = true
	case "--frame-crc":
		p.o.noFrameSum = false
	case "--no-frame-crc":
		p.o.noFrameSum = true
	case "--no-crc":
		p.o.noFrameSum, p.o.noBlockSum = true, true
	case "--content-size":
		p.o.contentSize = true
	case "--no-content-size":
		p.o.contentSize = false
	case "--sparse", "--no-sparse", "--favor-decSpeed", "--mmap", "--no-mmap":
		// The applet writes each byte, reads with no map, and has one way
		// to choose a match.
	case "--single-thread":
		p.o.threads = 1
	case "--verbose":
		p.show++
	case "--quiet":
		p.show = max(p.show-1, 0)
	case "--keep":
		p.o.remove = false
	case "--rm":
		p.o.remove = true
	case "--best":
		p.o.level = 12
	case "--version":
		return p.version()
	case "--help":
		return p.fullHelp()
	case "--fast":
		p.o.level = -1
	default:
		return p.value(a, args, i)
	}
	return nil
}

// value reads the long flag a, when it takes a value.
func (p *prog) value(a string, args []string, i *int) error {
	name, v, attached := strings.Cut(a, "=")
	switch {
	case name == "--fast" && attached:
		n, rest, ok := number(v, "KM", math.MaxUint32)
		if !ok {
			return p.message(overflowText)
		}
		if n == 0 || rest != "" {
			return p.badUsage()
		}
		p.o.level = -int(min(n, math.MaxInt32))
		return nil
	case name != "--threads" && (name != "--memory" || !attached):
		return p.badUsage()
	case !attached:
		*i++
		if *i >= len(args) {
			return p.message("error: missing command argument \n")
		}
		v = args[*i]
		if strings.HasPrefix(v, "-") {
			return p.message("error: command cannot be separated from its argument by another command \n")
		}
	}
	if name == "--memory" {
		// The bound of lz4 is for its threads. The applet has one.
		_, rest, ok := number(v, "KMG", math.MaxUint64)
		switch {
		case !ok:
			return p.message("error: --memory value overflows 64-bit unsigned int \n")
		case v == "" || v[0] < '0' || v[0] > '9' || rest != "":
			return p.message(memoryText)
		}
		return nil
	}
	n, rest, ok := number(v, "KM", math.MaxUint32)
	if !ok {
		return p.message(overflowText)
	}
	if rest != "" {
		return p.message(numberText)
	}
	p.o.threads = int(min(n, math.MaxInt32))
	return nil
}

// message writes text, and ends the run with the status 1.
func (p *prog) message(text string) error {
	p.log(showErrors, "%s", text)
	return &stop{1}
}

// version writes the version, and ends the run.
func (p *prog) version() error {
	p.inv.WriteVersion()
	return &stop{0}
}

// fullHelp writes the version line and the help, and ends the run.
func (p *prog) fullHelp() error {
	if p.inv.Direct {
		fmt.Fprintln(p.inv.Stdout, banner())
	}
	p.help(p.inv.Stdout)
	return &stop{0}
}

// short reads the word s of short flags, without its dash. i is the index
// of the word in args, and moves when a flag takes the next argument.
func (p *prog) short(s string, args []string, i *int) error {
	for s != "" {
		c := s[0]
		if c >= '0' && c <= '9' {
			n, rest, ok := number(s, "KM", math.MaxUint32)
			if !ok {
				return p.message(overflowText)
			}
			p.o.level, s = int(min(n, math.MaxInt32)), rest
			continue
		}
		s = s[1:]
		switch c {
		case 'z':
			p.o.mode = modeCompress
		case 'd':
			p.o.mode = modeDecompress
		case 't':
			p.o.mode, p.o.many = modeTest, true
		case 'c':
			p.o.stdout = true
		case 'f':
			p.o.force = true
		case 'k':
			p.o.remove = false
		case 'm':
			p.o.multiple = true
		case 'r':
			p.o.multiple, p.o.recursive = true, true
		case 'l':
			p.o.legacy = true
		case 'q':
			p.show = max(p.show-1, 0)
		case 'v':
			p.show++
		case 'S':
		case 'p':
			p.o.pause = true
		case 'V':
			return p.version()
		case 'h', 'H':
			return p.fullHelp()
		case 'b':
			fmt.Fprintf(p.inv.Stderr, "%s: the benchmark (-b) is not supported\n", p.inv.ShortName())
			return &stop{1}
		case 'T', 'e', 'i':
			n, rest, ok := number(s, "KM", math.MaxUint32)
			if !ok {
				return p.message(overflowText)
			}
			if c == 'T' {
				p.o.threads = int(min(n, math.MaxInt32))
			}
			s = rest
		case 'D':
			p.o.dict, p.o.hasDict = s, true
			if s == "" {
				*i++
				if *i >= len(args) {
					return p.badUsage()
				}
				p.o.dict = args[*i]
			}
			return nil
		case 'B':
			rest, err := p.blocks(s)
			if err != nil {
				return err
			}
			s = rest
		default:
			return p.badUsage()
		}
	}
	return nil
}

// blocks reads the values s of the flag -B, and returns the flags after
// them.
func (p *prog) blocks(s string) (string, error) {
	for s != "" {
		switch c := s[0]; {
		case c == 'D':
			p.o.linked = true
		case c == 'I':
			p.o.linked = false
		case c == 'X':
			p.o.blockSum = true
		case c >= '0' && c <= '9':
			n, rest, ok := number(s, "KM", math.MaxUint32)
			if !ok {
				return "", p.message(overflowText)
			}
			if err := p.blockSize(n); err != nil {
				return "", err
			}
			s = rest
			continue
		default:
			return s, nil
		}
		s = s[1:]
	}
	return s, nil
}

// blockSize takes the size n of -B: an ID from 4 to 7, or a number of bytes
// from 32 on.
func (p *prog) blockSize(n uint64) error {
	p.blockSet = true
	switch {
	case n < 4 || n > 7 && n < 32:
		return p.badUsage()
	case n <= 7:
		p.o.blockID, p.o.blockBytes = int(n), 0
	default:
		size := int(min(n, 4<<20))
		p.o.blockID, p.o.blockBytes = blockID(size), size
	}
	return nil
}

// showBlockSize writes the size of the blocks.
func (p *prog) showBlockSize() {
	size := p.o.blockBytes
	if size == 0 {
		size = 1 << (8 + 2*p.o.blockID)
	}
	if size < 1024 {
		p.log(showNormal, "using blocks of size %d bytes \n", size)
	} else {
		p.log(showNormal, "using blocks of size %d KB \n", size>>10)
	}
}

// expand returns names with each directory replaced by the files in it, at
// any depth. The entries of a directory are in the order of their names.
func (p *prog) expand(names []string) []string {
	var out []string
	var parents []fs.FileInfo
	var add func(name string, entry bool)
	add = func(name string, entry bool) {
		if entry {
			// Only an operand can be a link.
			if info, err := p.inv.Lstat(name); err == nil && info.Mode()&fs.ModeSymlink != 0 {
				p.log(showErrors, "Warning : %s is a symbolic link, ignoring\n", name)
				return
			}
		}
		info, err := p.inv.Stat(name)
		if err != nil || !info.IsDir() {
			out = append(out, name)
			return
		}
		// A mount can lead back to a directory above it.
		if slices.ContainsFunc(parents, func(d fs.FileInfo) bool { return vfs.SameFile(d, info) }) || p.ctx.Err() != nil {
			return
		}
		fsys, rel, err := p.inv.Resolve(name)
		if err != nil {
			return
		}
		entries, err := fs.ReadDir(fsys, rel)
		if err != nil {
			p.log(showErrors, "Cannot open directory '%s': %v\n", name, errorText(err))
			return
		}
		parents = append(parents, info)
		for _, e := range entries {
			add(join(name, e.Name()), true)
		}
		parents = parents[:len(parents)-1]
	}
	for _, name := range names {
		add(name, false)
	}
	return out
}

// join returns the path of the entry name in the directory dir, as lz4
// writes it.
func join(dir, name string) string {
	if path.Clean(dir) == "/" || strings.HasSuffix(dir, "/") {
		return dir + name
	}
	return dir + "/" + name
}
