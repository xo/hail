package main

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/xo/ox"
)

// TestParseArgsPlus reads command lines with "+" options, as bash takes
// them (W27), and checks the options in the order of the command line.
// args_unix_test.go runs the same forms through hail and through bash.
func TestParseArgsPlus(t *testing.T) {
	for _, tt := range []struct {
		argv []string
		// options lists each option as name=on or name=off, and a shopt
		// option as shopt:name=on.
		options []string
		args    []string
		// errexit is whether errexit is on at the end of the parse.
		errexit bool
	}{
		{[]string{"+e"}, []string{"errexit=off"}, nil, false},
		{[]string{"-e", "+e"}, []string{"errexit=on", "errexit=off"}, nil, false},
		{[]string{"+e", "-e"}, []string{"errexit=off", "errexit=on"}, nil, true},
		{[]string{"+ex"}, []string{"errexit=off", "xtrace=off"}, nil, false},
		{[]string{"-ex", "+x"}, []string{"errexit=on", "xtrace=on", "xtrace=off"}, nil, true},
		{[]string{"-o", "errexit", "+o", "errexit"}, []string{"errexit=on", "errexit=off"}, nil, false},
		{[]string{"+o", "errexit", "-o", "errexit"}, []string{"errexit=off", "errexit=on"}, nil, true},
		{[]string{"-e", "+o", "errexit"}, []string{"errexit=on", "errexit=off"}, nil, false},
		{[]string{"+o", "errexit", "-e"}, []string{"errexit=off", "errexit=on"}, nil, true},
		// A letter that takes a value takes the next word, wherever it is
		// in its cluster, and the letters after it are options, as in
		// bash (ox's D53).
		{[]string{"+eo", "nounset"}, []string{"errexit=off", "nounset=off"}, nil, false},
		{[]string{"-u", "+eo", "nounset"}, []string{"nounset=on", "errexit=off", "nounset=off"}, nil, false},
		{[]string{"-oe", "nounset"}, []string{"nounset=on", "errexit=on"}, nil, true},
		{[]string{"+oe", "nounset"}, []string{"nounset=off", "errexit=off"}, nil, false},
		{[]string{"-oo", "errexit", "nounset"}, []string{"errexit=on", "nounset=on"}, nil, true},
		{[]string{"-oO", "errexit", "extglob"}, []string{"errexit=on", "shopt:extglob=on"}, nil, true},
		{[]string{"+Oe", "extglob"}, []string{"shopt:extglob=off", "errexit=off"}, nil, false},
		{[]string{"-O", "extglob", "+O", "extglob"}, []string{"shopt:extglob=on", "shopt:extglob=off"}, nil, false},
		{[]string{"+O", "extglob", "-O", "extglob"}, []string{"shopt:extglob=off", "shopt:extglob=on"}, nil, false},
		// Every letter of set, with "-" and then with "+".
		{
			[]string{"-abefhkmnptuvxBCEHPT", "+abefhkmnptuvxBCEHPT"},
			[]string{
				"allexport=on", "notify=on", "errexit=on", "noglob=on", "hashall=on", "keyword=on",
				"monitor=on", "noexec=on", "privileged=on", "onecmd=on", "nounset=on", "verbose=on",
				"xtrace=on", "braceexpand=on", "noclobber=on", "errtrace=on", "histexpand=on",
				"physical=on", "functrace=on",
				"allexport=off", "notify=off", "errexit=off", "noglob=off", "hashall=off", "keyword=off",
				"monitor=off", "noexec=off", "privileged=off", "onecmd=off", "nounset=off", "verbose=off",
				"xtrace=off", "braceexpand=off", "noclobber=off", "errtrace=off", "histexpand=off",
				"physical=off", "functrace=off",
			},
			nil, false,
		},
		{[]string{"--posix", "+o", "posix"}, []string{"posix=on", "posix=off"}, nil, false},
		{[]string{"--verbose", "+v"}, []string{"verbose=on", "verbose=off"}, nil, false},
		// The options end at the first argument and at "--".
		{[]string{"-c", "echo", "+x"}, nil, []string{"echo", "+x"}, false},
		{[]string{"-e", "--", "+e"}, []string{"errexit=on"}, []string{"+e"}, true},
		{[]string{"-e", "-", "+e"}, []string{"errexit=on"}, []string{"+e"}, true},
		// A lone "+" holds no option, and bash skips it.
		{[]string{"+"}, nil, nil, false},
		{[]string{"+", "-e", "+", "x"}, []string{"errexit=on"}, []string{"x"}, true},
		{[]string{"-e", "--", "+"}, []string{"errexit=on"}, []string{"+"}, true},
		// A lone -o or -O at the end lists the options, and sets none.
		{[]string{"-e", "-o"}, []string{"errexit=on"}, nil, true},
		{[]string{"+O"}, nil, nil, false},
		{[]string{"-oe"}, []string{"errexit=on"}, nil, true},
	} {
		t.Run(strings.Join(tt.argv, " "), func(t *testing.T) {
			cl, _, args, err := parseArgs(append([]string{"hail"}, tt.argv...))
			if err != nil {
				t.Fatalf("parseArgs: %v", err)
			}
			if got := optionList(cl); !slices.Equal(got, tt.options) {
				t.Errorf("options = %q, want %q", got, tt.options)
			}
			if !slices.Equal(args, tt.args) {
				t.Errorf("args = %q, want %q", args, tt.args)
			}
			if cl.errexit != tt.errexit {
				t.Errorf("errexit = %t, want %t", cl.errexit, tt.errexit)
			}
		})
	}
}

// TestParseArgsPlusModes checks the letters that bash takes with "+" and
// gives the meaning that they have with "-", and -i, which "+" turns off.
func TestParseArgsPlusModes(t *testing.T) {
	for _, tt := range []struct {
		argv                               []string
		command, stdin, login, interactive bool
		restricted                         bool
		dump                               string
	}{
		{argv: []string{"+c", "echo"}, command: true},
		{argv: []string{"-c", "+c", "echo"}, command: true},
		{argv: []string{"+s"}, stdin: true},
		{argv: []string{"+l"}, login: true},
		{argv: []string{"-l", "+l"}, login: true},
		{argv: []string{"-i"}, interactive: true},
		{argv: []string{"+i"}},
		{argv: []string{"-i", "+i"}},
		{argv: []string{"+i", "-i"}, interactive: true},
		{argv: []string{"+r"}},
		{argv: []string{"+r", "-r"}, restricted: true},
		{argv: []string{"+D"}, dump: "+D"},
		{argv: []string{"-D", "+D"}, dump: "-D"},
		{argv: []string{"+cslD", "echo"}, command: true, stdin: true, login: true, dump: "+D"},
	} {
		t.Run(strings.Join(tt.argv, " "), func(t *testing.T) {
			cl, _, _, err := parseArgs(append([]string{"hail"}, tt.argv...))
			if err != nil {
				t.Fatalf("parseArgs: %v", err)
			}
			got := []any{cl.command, cl.stdin, cl.login, cl.interactive, cl.restricted, cl.dump}
			want := []any{tt.command, tt.stdin, tt.login, tt.interactive, tt.restricted, tt.dump}
			if !slices.Equal(got, want) {
				t.Errorf("command, stdin, login, interactive, restricted, dump = %v, want %v", got, want)
			}
		})
	}
}

// TestParseArgsPlusErrors checks the command lines with "+" that ox or a
// hook refuses, and what errexit is when the parse stops.
func TestParseArgsPlusErrors(t *testing.T) {
	var nameErr *optionNameError
	for _, tt := range []struct {
		argv []string
		// is is the error that the parse returns, or nil when as says.
		is error
		// as is a pointer to the type of the error, when is is nil.
		as any
		// flag is the option that the error names, before its colon.
		flag    string
		errexit bool
	}{
		{argv: []string{"+ez"}, is: ox.ErrUnknownFlag, flag: "+z"},
		{argv: []string{"-e", "+ez"}, is: ox.ErrUnknownFlag, flag: "+z"},
		{argv: []string{"-e", "-z"}, is: ox.ErrUnknownFlag, flag: "-z", errexit: true},
		// Every word that starts with "+" holds options, as in bash.
		{argv: []string{"+z"}, is: ox.ErrUnknownFlag, flag: "+z"},
		{argv: []string{"+%Y"}, is: ox.ErrUnknownFlag, flag: "+%"},
		// An "=" is a letter, which no option has. bash applies the letters
		// before it.
		{argv: []string{"+e=1"}, is: ox.ErrUnknownFlag, flag: "+="},
		{argv: []string{"-e=1"}, is: ox.ErrUnknownFlag, flag: "-=", errexit: true},
		{argv: []string{"-e="}, is: ox.ErrUnknownFlag, flag: "-=", errexit: true},
		{argv: []string{"-ex=1"}, is: ox.ErrUnknownFlag, flag: "-=", errexit: true},
		{argv: []string{"-e", "+e="}, is: ox.ErrUnknownFlag, flag: "+="},
		// -O takes its name from the next word, and the letters of
		// nullglob are options, up to g, which is none.
		{argv: []string{"-Onullglob", "-c", "shopt nullglob"}, is: ox.ErrUnknownFlag, flag: "-g"},
		// A long option takes no value after "=", and comes only before
		// the first short option or plus form, as in bash (ox's D54).
		{argv: []string{"--verbose=1"}, is: ox.ErrInvalidValue, flag: "--verbose"},
		{argv: []string{"--noediting=1"}, is: ox.ErrInvalidValue, flag: "--noediting"},
		{argv: []string{"--norc=1"}, is: ox.ErrInvalidValue, flag: "--norc"},
		{argv: []string{"--rcfile=x"}, is: ox.ErrInvalidValue, flag: "--rcfile"},
		{argv: []string{"--norc", "--noprofile="}, is: ox.ErrInvalidValue, flag: "--noprofile"},
		{argv: []string{"-e", "--noediting"}, is: ox.ErrUnknownFlag, flag: "--noediting", errexit: true},
		{argv: []string{"+e", "--norc"}, is: ox.ErrUnknownFlag, flag: "--norc"},
		{argv: []string{"-O", "extglob", "--norc"}, is: ox.ErrUnknownFlag, flag: "--norc"},
		{argv: []string{"--rcfile"}, is: ox.ErrMissingArgument, flag: "--rcfile"},
		{argv: []string{"-r", "+r"}, is: errUnrestrict, flag: "+r"},
		{argv: []string{"-e", "-r", "+r"}, is: errUnrestrict, flag: "+r", errexit: true},
		{argv: []string{"+o", "nosuch"}, as: &nameErr, flag: "+o"},
		{argv: []string{"-o", "-c", "echo hi"}, as: &nameErr, flag: "-o"},
		{argv: []string{"-oc", "--", "echo"}, as: &nameErr, flag: "-o"},
	} {
		t.Run(strings.Join(tt.argv, " "), func(t *testing.T) {
			cl, _, _, err := parseArgs(append([]string{"hail"}, tt.argv...))
			switch {
			case err == nil:
				t.Fatalf("parseArgs gave no error")
			case tt.is != nil && !errors.Is(err, tt.is):
				t.Errorf("error = %v, want %v", err, tt.is)
			case tt.as != nil && !errors.As(err, tt.as):
				t.Errorf("error = %v (%T), want %T", err, err, tt.as)
			}
			if flag, _, _ := strings.Cut(err.Error(), ":"); flag != tt.flag {
				t.Errorf("the error %q names %q, want %q", err, flag, tt.flag)
			}
			if cl.errexit != tt.errexit {
				t.Errorf("errexit = %t, want %t", cl.errexit, tt.errexit)
			}
		})
	}
}

// TestParseArgsListing reads a lone -o, +o, -O or +O, which lists the
// options as bash lists them while it reads its command line.
// args_unix_test.go compares the whole listing with bash.
func TestParseArgsListing(t *testing.T) {
	for _, tt := range []struct {
		argv []string
		// lines must each be a line of the listing, and lines the number of
		// lines.
		want []string
		n    int
	}{
		{[]string{"-o"}, []string{"allexport      \toff", "emacs          \ton", "history        \toff", "interactive-comments\ton"}, 27},
		{[]string{"+o"}, []string{"set +o allexport", "set -o braceexpand", "set -o emacs", "set +o vi"}, 27},
		{[]string{"-O"}, []string{"checkwinsize        \ton", "extglob             \toff"}, 59},
		{[]string{"+O"}, []string{"shopt -s checkwinsize", "shopt -u extglob"}, 59},
		// The options of set so far show, and those of -O do not, because
		// bash applies -O after its command line.
		{[]string{"-e", "-o", "vi", "-o"}, []string{"errexit        \ton", "emacs          \toff", "vi             \ton"}, 27},
		{[]string{"-O", "extglob", "-O"}, []string{"extglob             \toff"}, 59},
		{[]string{"-o", "vi", "+o", "vi", "+o"}, []string{"set +o emacs", "set +o vi"}, 27},
		{[]string{"-o", "vi", "+o", "emacs", "+o"}, []string{"set +o emacs", "set -o vi"}, 27},
		{[]string{"--noediting", "-o"}, []string{"emacs          \toff"}, 27},
		{[]string{"-m", "-o"}, []string{"monitor        \ton"}, 27},
		// -o takes no value at the end, and the listing comes before e.
		{[]string{"-oe"}, []string{"errexit        \toff"}, 27},
		{[]string{"-Oo"}, []string{"extglob             \toff", "errexit        \toff"}, 86},
	} {
		t.Run(strings.Join(tt.argv, " "), func(t *testing.T) {
			cl, _, _, err := parseArgs(append([]string{"hail"}, tt.argv...))
			if err != nil {
				t.Fatalf("parseArgs: %v", err)
			}
			lines := strings.Split(strings.TrimSuffix(cl.listing.String(), "\n"), "\n")
			if len(lines) != tt.n {
				t.Errorf("the listing has %d lines, want %d", len(lines), tt.n)
			}
			for _, want := range tt.want {
				if !slices.Contains(lines, want) {
					t.Errorf("the listing lacks the line %q:\n%s", want, cl.listing.String())
				}
			}
		})
	}
}

// optionList returns the options of cl as name=on or name=off, with
// "shopt:" before an option of shopt.
func optionList(cl *cmdline) []string {
	var v []string
	for _, o := range cl.options {
		s := o.name + "=off"
		if o.on {
			s = o.name + "=on"
		}
		if o.shopt {
			s = "shopt:" + s
		}
		v = append(v, s)
	}
	return v
}
