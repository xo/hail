package sftp

import (
	"math"
	"strconv"
	"strings"

	"github.com/xo/hail/applets/internal/sshrun"
)

// verb is a command of sftp.
type verb int

const (
	verbNone verb = iota
	verbBad
	verbCd
	verbChgrp
	verbChmod
	verbChown
	verbCopy
	verbDf
	verbGet
	verbHelp
	verbLcd
	verbLink
	verbLls
	verbLmkdir
	verbLpwd
	verbLs
	verbLumask
	verbMkdir
	verbPut
	verbPwd
	verbQuit
	verbReget
	verbRename
	verbReput
	verbRm
	verbRmdir
	verbShell
	verbSymlink
	verbVersion
	verbProgress
)

// verbs holds the names of the commands.
var verbs = map[string]verb{
	"bye": verbQuit, "cd": verbCd, "chdir": verbCd, "chgrp": verbChgrp,
	"chmod": verbChmod, "chown": verbChown, "copy": verbCopy, "cp": verbCopy,
	"df": verbDf, "dir": verbLs, "exit": verbQuit, "get": verbGet,
	"help": verbHelp, "lcd": verbLcd, "lchdir": verbLcd, "lls": verbLls,
	"lmkdir": verbLmkdir, "ln": verbLink, "lpwd": verbLpwd, "ls": verbLs,
	"lumask": verbLumask, "mkdir": verbMkdir, "mget": verbGet, "mput": verbPut,
	"progress": verbProgress, "put": verbPut, "pwd": verbPwd, "quit": verbQuit,
	"reget": verbReget, "rename": verbRename, "reput": verbReput, "rm": verbRm,
	"rmdir": verbRmdir, "symlink": verbSymlink, "version": verbVersion,
	"!": verbShell, "?": verbHelp,
}

// flagsOf returns the letters of the flags of the command v.
func flagsOf(v verb) string {
	switch v {
	case verbGet, verbReget, verbPut, verbReput:
		return "afPpRr"
	case verbLink:
		return "s"
	case verbRename:
		return "l"
	case verbMkdir, verbLmkdir:
		return "p"
	case verbDf:
		return "hi"
	case verbLs:
		return "1Safhlnrt"
	case verbLumask, verbChmod, verbChown, verbChgrp:
		return "h"
	}
	return ""
}

// command is a line that parse read.
type command struct {
	verb verb
	// ignore is true for a "-" before the command: an error then does not
	// end a batch. silent is true for a "@": sftp does not print the
	// command.
	ignore, silent bool
	// flags holds the letters of the flags in their order.
	flags string
	// number is the number of chmod, chown, chgrp and lumask.
	number uint32
	// path1 and path2 are the paths, or nil.
	path1, path2 *string
	// rest is the text of a command for the shell.
	rest string
}

// has reports whether the command has one of the flags in letters.
func (c *command) has(letters string) bool { return strings.ContainsAny(c.flags, letters) }

const (
	blanks = " \t\r\n"
	// maxArgs and maxArgLen bound the words of a command.
	maxArgs   = 128
	maxArgLen = 8192
)

// parse reads a command line. It writes a message and returns the verb
// verbBad for a wrong one.
func (s *client) parse(line string) command {
	var c command
	bad := func(format string, args ...any) command {
		s.log.Errorf(format, args...)
		return command{verb: verbBad, ignore: c.ignore, silent: c.silent}
	}
	line = strings.TrimLeft(line, blanks)
	for line != "" && (line[0] == '-' || line[0] == '@') {
		c.ignore = c.ignore || line[0] == '-'
		c.silent = c.silent || line[0] == '@'
		line = line[1:]
	}
	line = strings.TrimLeft(line, blanks)
	if line == "" || line[0] == '#' {
		return c
	}
	argv, problem := words(line)
	if problem != "" {
		return bad("%s", problem)
	}
	name := ""
	if len(argv) > 0 {
		name = strings.ToLower(argv[0])
		c.verb = verbs[name]
	}
	switch {
	case line[0] == '!':
		c.verb, c.rest = verbShell, line[1:]
		return c
	case c.verb == verbNone:
		return bad("Invalid command.")
	case c.verb == verbLls:
		c.rest = line[len(name):]
		return c
	case c.verb == verbShell:
		return c
	}
	args, err := sshrun.Getopt(argv[1:], flagsOf(c.verb), func(f byte, _ string) bool {
		c.flags += string(rune(f))
		return true
	})
	if fe := sshrun.AsFlagError(err); fe != nil {
		return bad("%s: Invalid flag -%c", name, fe.Flag)
	}
	path := func(i int, plain bool) *string {
		p := args[i]
		if plain {
			p = unescape(p)
		}
		return &p
	}
	switch c.verb {
	case verbGet, verbReget, verbPut, verbReput:
		if len(args) < 1 {
			return bad("You must specify at least one path after a %s command.", name)
		}
		c.path1 = path(0, false)
		if len(args) > 1 {
			c.path2 = path(1, true)
		}
	case verbLink, verbCopy, verbRename, verbSymlink:
		if len(args) < 2 {
			return bad("You must specify two paths after a %s command.", name)
		}
		c.path1, c.path2 = path(0, true), path(1, true)
	case verbMkdir, verbLmkdir, verbRm, verbRmdir, verbCd, verbLcd, verbDf, verbLs:
		if len(args) > 0 {
			c.path1 = path(0, c.verb != verbRm && c.verb != verbLs)
			break
		}
		switch c.verb {
		case verbMkdir, verbLmkdir, verbRm, verbRmdir:
			return bad("You must specify a path after a %s command.", name)
		}
	case verbLumask, verbChmod, verbChown, verbChgrp:
		base := 0
		if c.verb == verbLumask || c.verb == verbChmod {
			base = 8
		}
		n, ok := int64(0), len(args) > 0
		if ok {
			n, ok = integer(args[0], base)
		}
		if !ok || n < 0 || n > math.MaxUint32 {
			return bad("You must supply a numeric argument to the %s command.", name)
		}
		c.number = uint32(n)
		if c.verb == verbLumask {
			break
		}
		if len(args) < 2 {
			return bad("You must specify a path after a %s command.", name)
		}
		c.path1 = path(1, false)
	}
	return c
}

// integer reads s as strtoll(3) does. The base 0 takes the base from the
// prefix 0x or 0.
func integer(s string, base int) (int64, bool) {
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	sign := ""
	if s != "" && (s[0] == '-' || s[0] == '+') {
		sign, s = s[:1], s[1:]
	}
	low := strings.ToLower(s)
	switch {
	case strings.ContainsAny(low, "_+-"):
		return 0, false
	case base != 0:
	case strings.HasPrefix(low, "0x"):
		s, base = s[2:], 16
	case strings.HasPrefix(low, "0") && len(s) > 1:
		base = 8
	default:
		base = 10
	}
	n, err := strconv.ParseInt(sign+s, base, 64)
	return n, err == nil
}

// unescape takes the backslash away before each character that is special
// in a pattern, for a path that is not one.
func unescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			if strings.IndexByte(`?[*\`, s[i]) < 0 {
				b.WriteByte('\\')
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// words splits a command into words, as makeargv of OpenSSH does: with the
// quotes, the backslashes and the comments of sh, and with a backslash
// before each quoted character that is special in a pattern. It returns the
// text of a message for a wrong line.
func words(s string) (argv []string, problem string) {
	const long = "string too long"
	if len(s) > maxArgLen-1 {
		return nil, long
	}
	var w []byte
	// open is true inside a word, and quote is its quote or 0.
	open, quote := false, byte(0)
	size := 0
	end := func() {
		argv = append(argv, string(w))
		size += len(w) + 1
		w, open = nil, false
	}
	for i := 0; ; i++ {
		if len(argv) > maxArgs {
			return nil, "Too many arguments."
		}
		if size+len(w) >= maxArgLen-5 {
			return nil, long
		}
		if i >= len(s) {
			break
		}
		c := s[i]
		next := byte(0)
		if i+1 < len(s) {
			next = s[i+1]
		}
		wild := next != 0 && strings.IndexByte("?[*", next) >= 0
		switch {
		case strings.IndexByte(" \t\n\v\f\r", c) >= 0:
			if quote != 0 {
				w = append(w, c)
			} else if open {
				end()
			}
		case c == '"' || c == '\'':
			switch quote {
			case 0:
				open, quote = true, c
			case c:
				quote = 0
			default:
				w = append(w, c)
			}
		case c == '\\' && quote != 0:
			switch {
			case next == quote:
				w = append(w, quote)
			case wild:
				w = append(w, '\\', '\\', '\\', next)
			case next == 0:
				return nil, "Unterminated quoted argument"
			default:
				w = append(w, c, next)
			}
			i++
		case c == '\\':
			open = true
			switch {
			case next == 0:
				return nil, "Unterminated quoted argument"
			case wild || next == '\\':
				w = append(w, c, next)
			default:
				w = append(w, next)
			}
			i++
		case c == '#' && quote == 0:
			i = len(s)
		case quote != 0 && strings.IndexByte("?[*", c) >= 0:
			w = append(w, '\\', c)
		default:
			open = true
			w = append(w, c)
		}
	}
	if quote != 0 {
		return nil, "Unterminated quoted argument"
	}
	if open {
		end()
	}
	return argv, ""
}
