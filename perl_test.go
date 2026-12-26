//go:build (!no_applets || applet_perl) && !no_applet_perl && unix && !tinygo && !386 && !arm && !mips && !mipsle

package main

import (
	"runtime"
	"testing"
)

// TestPerl runs perl as a guest, and compares it with the perl of the host
// where it is on PATH.
func TestPerl(t *testing.T) {
	const lines = "a b\nc d\n"
	runCases(t, []guestCase{{
		name: "e",
		args: []string{"perl", "-e", `print "hi ", 6 * 7, "\n"`},
		out:  "hi 42\n",
		host: true,
	}, {
		name: "version",
		args: []string{"perl", "-e", `printf "%vd\n", $^V`},
		out:  "5.44.0\n",
	}, {
		name:  "ne",
		args:  []string{"perl", "-ne", `print uc`, "in.txt"},
		files: map[string]string{"in.txt": lines},
		out:   "A B\nC D\n",
		host:  true,
	}, {
		name:  "lane",
		args:  []string{"perl", "-lane", `print $F[1]`},
		stdin: lines,
		out:   "b\nd\n",
		host:  true,
	}, {
		name:  "F",
		args:  []string{"perl", "-F:", "-lane", `print $F[1]`},
		stdin: "x:y\n",
		out:   "y\n",
		host:  true,
	}, {
		name:  "pi",
		args:  []string{"perl", "-pi", "-e", `s/a/A/`, "in.txt"},
		files: map[string]string{"in.txt": lines},
		after: map[string]string{"in.txt": "A b\nc d\n"},
		host:  true,
	}, {
		name:  "pi backup",
		args:  []string{"perl", "-pi.bak", "-e", `s/c/C/`, "in.txt"},
		files: map[string]string{"in.txt": lines},
		after: map[string]string{"in.txt": "a b\nC d\n", "in.txt.bak": lines},
		host:  true,
	}, {
		name: "le argv",
		args: []string{"perl", "-le", `print for @ARGV`, "x", "y z"},
		out:  "x\ny z\n",
		host: true,
	}, {
		name:  "0777",
		args:  []string{"perl", "-0777", "-ne", `print length`},
		stdin: lines,
		out:   "8",
		host:  true,
	}, {
		name: "M",
		args: []string{"perl", "-MList::Util=sum", "-le", `print sum(1..10)`},
		out:  "55\n",
		host: true,
	}, {
		name:  "script",
		args:  []string{"perl", "s.pl", "one", "two"},
		files: map[string]string{"s.pl": "use strict; use warnings;\nuse Cwd;\nprint scalar(@ARGV), \" $ARGV[1]\\n\";\nprint -d getcwd() ? \"dir\\n\" : \"none\\n\";\n"},
		out:   "2 two\ndir\n",
		host:  true,
	}, {
		name: "system",
		args: []string{"perl", "-e", `$| = 1; my $r = system("sh", "-c", "echo child; exit 3"); print $r >> 8, "\n"; print qx(echo back)`},
		out:  "child\n3\nback\n",
		host: true,
	}, {
		name: "exit",
		args: []string{"perl", "-e", `exit 7`},
		code: 7,
		host: true,
	}, {
		name:   "die",
		args:   []string{"perl", "-e", `die "boom\n"`},
		code:   255,
		errHas: "boom\n",
		host:   true,
	}, {
		name: "signal",
		args: []string{"perl", "-e", `kill "TERM", $$; sleep 5`},
		code: 128 + 15,
		host: true,
	}, {
		name:   "no file",
		args:   []string{"perl", "nonexistent.pl"},
		code:   perlNoFile(),
		errHas: `Can't open perl script "nonexistent.pl"`,
		host:   perlNoFile() == 2,
	}, {
		name:   "unknown switch",
		args:   []string{"perl", "-q"},
		code:   255,
		errHas: "Unrecognized switch: -q  (-h will show valid options).\n",
	}})
}

// perlNoFile returns the status of perl for a program that does not exist, which
// is the number of the error. go-perl knows the numbers of Linux and macOS, and
// gives those of WASI on the BSD systems (W298).
func perlNoFile() int {
	switch runtime.GOOS {
	case "freebsd", "netbsd", "openbsd":
		return 44
	}
	return 2
}
