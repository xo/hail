package sshkey

import "strings"

// Getopt reads the flags of a program of OpenSSH, as BSDgetopt does: the
// flags end at the first operand and at "--".
type Getopt struct {
	// Spec holds the letters of the flags. A letter before ':' takes a
	// value.
	Spec string
	// Args holds the arguments that are left, without the name of the
	// program. After Next returns ok = false, they are the operands.
	Args []string
	// Log gets the message about a wrong flag.
	Log *Log
	// group holds the letters that are left of the argument "-abc".
	group string
}

// Next returns the next flag and its value. The flag is '?' after a
// message about a flag that Spec does not have, or that lacks its value.
// ok is false after the last flag.
func (g *Getopt) Next() (flag byte, value string, ok bool) {
	if g.group == "" {
		if len(g.Args) == 0 || len(g.Args[0]) < 2 || g.Args[0][0] != '-' {
			return 0, "", false
		}
		a := g.Args[0]
		g.Args = g.Args[1:]
		if a == "--" {
			return 0, "", false
		}
		g.group = a[1:]
	}
	flag, g.group = g.group[0], g.group[1:]
	i := strings.IndexByte(g.Spec, flag)
	if i < 0 || flag == ':' {
		g.Log.Errorf("unknown option -- %s", string([]byte{flag}))
		return '?', "", true
	}
	if i+1 == len(g.Spec) || g.Spec[i+1] != ':' {
		return flag, "", true
	}
	if value, g.group = g.group, ""; value != "" {
		return flag, value, true
	}
	if len(g.Args) == 0 {
		g.Log.Errorf("option requires an argument -- %s", string([]byte{flag}))
		return '?', "", true
	}
	value, g.Args = g.Args[0], g.Args[1:]
	return flag, value, true
}
