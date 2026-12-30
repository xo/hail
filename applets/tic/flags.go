package tic

import (
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/tinfo"
	"github.com/xo/ox"
)

// splitFlags gives each short flag of args a word of its own. The number after
// -v and -w is a part of the flag and can be missing, so a letter after it is
// the next flag.
func splitFlags(args []string) []string {
	list := args[:min(1, len(args)):min(1, len(args))]
	for i := len(list); i < len(args); i++ {
		s := args[i]
		if s == "--" {
			return append(list, args[i:]...)
		}
		if len(s) < 2 || s[0] != '-' || s[1] == '-' {
			list = append(list, s)
			continue
		}
		for s = s[1:]; s != ""; {
			end := 1
			switch s[0] {
			case 'R', 'e', 'o':
				end = len(s)
			case 'Q', 'v', 'w':
				end = len(s) - len(strings.TrimLeft(s[1:], "0123456789"))
			}
			list = append(list, "-"+s[:end])
			if end == 1 && strings.IndexByte("Reo", s[0]) >= 0 && i+1 < len(args) {
				i++
				list = append(list, args[i])
			}
			s = s[end:]
		}
	}
	return list
}

// spec returns the arguments of tic, which fill c.
func (c *compiler) spec() applet.Spec {
	set := func(f func()) func(*ox.Context) error {
		return func(*ox.Context) error {
			f()
			return nil
		}
	}
	missing := func(flag, need string) func(*ox.Context) error {
		return func(*ox.Context) error {
			c.inv.Errorf("hail does not support -%s, because it needs %s", flag, need)
			return &applet.Stop{Status: 1}
		}
	}
	value := func(f func(string) error) ox.Option {
		return ox.Default(func(_ *ox.Context, s string) error { return f(s) })
	}
	const raw = "a reader that does not complete an entry"
	fs := ox.Flags()
	for _, f := range []struct {
		short, usage string
		f            func(*ox.Context) error
	}{
		{"0", "print each entry on one line", nil},
		{"1", "print each capability on its own line", nil},
		{"C", "print the entries in the form of termcap", nil},
		{"D", "print the databases that tic can write", func(*ox.Context) error {
			return &applet.Stop{Status: c.showDatabases().Status}
		}},
		{"G", "write %{number} as %'char'", nil},
		{"I", "print the entries in the source form", nil},
		{"K", "with -C, print the form of termcap that 4.4BSD reads", nil},
		{"L", "print the entries with the names of the variables of C", nil},
		{"N", "not in hail: do not complete the entries", missing("N", raw)},
		{"T", "allow a long entry for termcap", nil},
		{"U", "not in hail: do not complete the entries", missing("U", raw)},
		{"W", "wrap a string that is longer than a line", nil},
		{"a", "not in hail: keep the capabilities that a source puts in comments", missing("a", "a reader that keeps these capabilities")},
		{"c", "check the file and write nothing", set(func() { c.check = true })},
		{"f", "split a string at its conditions", nil},
		{"g", "write %'char' as %{number}", nil},
		{"q", "leave out the comments of the file", set(func() { c.quiet = true })},
		{"r", "with -C, -I or -L, complete the entries with the ones that they use", set(func() { c.resolve = true })},
		{"s", "write how many entries there were", set(func() { c.summary = true })},
		{"t", "leave out the strings that termcap cannot express", nil},
		{"x", "keep the capabilities that terminfo does not define", set(func() { c.extended = true })},
	} {
		fs = fs.Hook("x"+f.short, f.usage, func(ctx *ox.Context) error {
			c.listing.Set(f.short[0])
			if f.f == nil {
				return nil
			}
			return f.f(ctx)
		}, ox.Short(f.short), ox.ShortOnly())
	}
	fs = fs.
		String("output", "write to the database DIR", ox.Short("o"), ox.ShortOnly(), ox.Spec("DIR"), ox.Bind(&c.dir)).
		Var("Q", "not in hail: print the compiled entries, which infocmp -Q does", ox.HookT, ox.Short("Q"), ox.ShortOnly(), ox.Spec("N"),
			ox.NoArg(true, ""), ox.OptionalValue("N"), value(func(string) error {
				c.inv.Errorf("hail does not support -Q, and infocmp -Q prints a compiled entry")
				return &applet.Stop{Status: 1}
			})).
		Var("R", "show only the capabilities of SVr1, Ultrix, HP, AIX or BSD", ox.HookT, ox.Short("R"), ox.ShortOnly(), ox.Spec("SUBSET"),
			value(func(s string) error {
				c.listing.SetVersion(s)
				return nil
			})).
		Var("entries", "take only the entries NAMES, with commas between them, or in a file whose name has a slash", ox.HookT, ox.Short("e"), ox.ShortOnly(),
			ox.Spec("NAMES"), value(c.selectNames)).
		Var("v", "say more about the work", ox.HookT, ox.Short("v"), ox.ShortOnly(), ox.Spec("LEVEL"), ox.NoArg(true, ""), ox.OptionalValue("LEVEL"),
			value(func(string) error {
				c.verbose = true
				return nil
			})).
		Var("w", "wrap lines at N columns, not at 60", ox.HookT, ox.Short("w"), ox.ShortOnly(), ox.Spec("N"), ox.NoArg(true, ""), ox.OptionalValue("N"),
			value(func(s string) error {
				n, _ := strconv.Atoi(s)
				c.listing.SetWidth(n)
				return nil
			}))
	return applet.Spec{
		Usage:        "compile the terminfo entries of a file, or print them",
		Operands:     "FILE",
		VersionShort: "V",
		Flags:        fs,
	}
}

// selectNames takes the entries with the names in list, for -e. A list with a
// slash is the name of a file that has one name on each line.
func (c *compiler) selectNames(list string) error {
	names := strings.Split(list, ",")
	if strings.Contains(list, "/") {
		buf, err := tinfo.ReadText(c.inv, list)
		if err != nil {
			c.inv.Errorf("cannot open '%s': %s", tinfo.Printable(list), applet.ErrorText(err))
			return &applet.Stop{Status: 1}
		}
		names = strings.Split(string(buf), "\n")
	}
	c.only = []string{}
	for _, name := range names {
		if name = strings.TrimSpace(name); name != "" {
			c.only = append(c.only, name)
		}
	}
	if !c.summary {
		return nil
	}
	var b strings.Builder
	b.WriteString("Entries that will be compiled:\n")
	for i, name := range c.only {
		b.WriteString(strconv.Itoa(i+1) + ":" + tinfo.Printable(name) + "\n")
	}
	_, _ = c.inv.Stderr.Write([]byte(b.String()))
	return nil
}
