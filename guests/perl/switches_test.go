//go:build !tinygo && !js && !wasip1 && !386 && !arm && !mips && !mipsle

package perl

import (
	"reflect"
	"testing"

	goperl "github.com/goccy/go-perl"
)

func TestParseSwitches(t *testing.T) {
	str := func(s string) *string { return &s }
	tests := []struct {
		args []string
		env  string
		want goperl.Program
	}{
		{
			args: []string{"-e", "print 1", "a"},
			want: goperl.Program{Code: []string{"print 1"}, Args: []string{"a"}},
		},
		{
			args: []string{"-lne", "print", "f"},
			want: goperl.Program{Code: []string{"print"}, Loop: goperl.LoopRead, LineEnd: str("\n"), Args: []string{"f"}},
		},
		{
			args: []string{"-pi.bak", "-e", "s/a/b/", "f"},
			want: goperl.Program{Code: []string{"s/a/b/"}, Loop: goperl.LoopPrint, InPlace: str(".bak"), Args: []string{"f"}},
		},
		{
			// -i takes the rest of its word, so -pie makes the suffix e.
			args: []string{"-pie", "s/a/b/"},
			want: goperl.Program{File: "s/a/b/", Loop: goperl.LoopPrint, InPlace: str("e"), Args: []string{}},
		},
		{
			args: []string{"-F:", "-lane", "print $F[0]"},
			want: goperl.Program{Code: []string{"print $F[0]"}, Loop: goperl.LoopRead, AutoSplit: true, SplitPattern: str(":"), LineEnd: str("\n"), Args: []string{}},
		},
		{
			args: []string{"-0777", "-ne", "print"},
			want: goperl.Program{Code: []string{"print"}, Loop: goperl.LoopRead, Slurp: true, Args: []string{}},
		},
		{
			args: []string{"-00", "-l", "-e", "1"},
			want: goperl.Program{Code: []string{"1"}, RecordSeparator: str(""), LineEnd: str("\n\n"), Args: []string{}},
		},
		{
			args: []string{"-l012", "-e", "1"},
			want: goperl.Program{Code: []string{"1"}, LineEnd: str("\n"), Args: []string{}},
		},
		{
			args: []string{"-Ilib", "-I", "t", "-MList::Util=sum,max", "-mPOSIX", "-M-strict", "s.pl"},
			want: goperl.Program{
				File: "s.pl", Inc: []string{"lib", "t"}, Args: []string{},
				Preamble: []string{"use List::Util split(/,/,q\x00sum,max\x00)", "use POSIX ()", "no strict"},
			},
		},
		{
			args: []string{"-w", "-x", "--", "-s.pl", "a"},
			want: goperl.Program{File: "-s.pl", Warnings: goperl.WarningsOn, Extract: true, Args: []string{"a"}},
		},
		{
			args: []string{"-s", "s.pl", "-v", "-n=3", "--", "-x"},
			want: goperl.Program{
				File: "s.pl", Args: []string{"-x"},
				Defines: []goperl.Define{{Name: "v"}, {Name: "n", Value: str("3")}},
			},
		},
		{
			args: []string{"-", "a"},
			want: goperl.Program{Stdin: true, Args: []string{"a"}},
		},
		{
			args: nil,
			env:  "-Mstrict -w",
			want: goperl.Program{Stdin: true, Warnings: goperl.WarningsOn, Preamble: []string{"use strict"}, Args: []string{}},
		},
	}
	for _, tt := range tests {
		c, err := parseSwitches(tt.args, func(key string) string {
			if key == "PERL5OPT" {
				return tt.env
			}
			return ""
		})
		if err != nil {
			t.Errorf("%q: %v", tt.args, err)
			continue
		}
		c.prog.CommandLine = nil
		if !reflect.DeepEqual(c.prog, tt.want) {
			t.Errorf("%q = %+v\nwant %+v", tt.args, c.prog, tt.want)
		}
	}
}

func TestParseSwitchesErrors(t *testing.T) {
	tests := []struct {
		args []string
		env  string
		want string
	}{
		{[]string{"-q"}, "", "Unrecognized switch: -q  (-h will show valid options)"},
		{[]string{"-lq"}, "", "Unrecognized switch: -q  (-h will show valid options)"},
		{[]string{"--foo"}, "", "Unrecognized switch: --foo  (-h will show valid options)"},
		{[]string{"-e"}, "", "No code specified for -e"},
		{[]string{"-M"}, "", "Missing argument to -M"},
		{[]string{"-I"}, "", "No directory specified for -I"},
		{[]string{"-M="}, "", "Module name required with -M option"},
		{[]string{"-MFoo:Bar"}, "", "Invalid module name Foo:Bar with -M option: contains single ':'"},
		{[]string{"-mFoo qw(a)"}, "", "Can't use ' ' after -mname"},
		{[]string{"-Cz"}, "", "Unknown Unicode option letter 'z'"},
		{[]string{"-e", "1"}, "-n", "Illegal switch in PERL5OPT: -n"},
	}
	for _, tt := range tests {
		_, err := parseSwitches(tt.args, func(string) string { return tt.env })
		if err == nil || err.Error() != tt.want {
			t.Errorf("%q = %v, want %q", tt.args, err, tt.want)
		}
	}
}

func TestParseSwitchesActions(t *testing.T) {
	for arg, want := range map[string]action{
		"-v": actionVersion, "--version": actionVersion, "-wv": actionVersion,
		"-h": actionHelp, "--help": actionHelp,
	} {
		c, err := parseSwitches([]string{arg}, func(string) string { return "" })
		if err != nil || c.action != want {
			t.Errorf("%s = %v, %v, want %v", arg, c, err, want)
		}
	}
}

func TestHostSignal(t *testing.T) {
	for n, name := range map[int]string{2: "INT", 9: "KILL", 15: "TERM"} {
		sig, ok := hostSignal(n)
		if !ok || sig.String() == "" {
			t.Errorf("hostSignal(%d) = %v, %v, want SIG%s", n, sig, ok, name)
		}
	}
	if _, ok := hostSignal(99); ok {
		t.Errorf("hostSignal(99) is a signal")
	}
}
