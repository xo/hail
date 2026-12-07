package stty

import (
	"bufio"
	"bytes"
	"context"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of stty and compares the answers with GNU stty.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Stty)
}

// fakeTerms is a terminal on the standard input, with the settings mode and
// the size size. A file that is not tty is not a terminal. drop holds
// bits of Cflag that the terminal does not take, to fail a change.
type fakeTerms struct {
	tty  any
	mode applet.Termios
	size applet.WinSize
	drop uint32
	sets int
}

func (f *fakeTerms) Name(any) (string, error) { return "/dev/pts/0", nil }

func (f *fakeTerms) Attr(t any) (applet.Termios, error) {
	if t != f.tty {
		return applet.Termios{}, syscall.ENOTTY
	}
	return f.mode, nil
}

func (f *fakeTerms) SetAttr(t any, _ int, m applet.Termios) error {
	if t != f.tty {
		return syscall.ENOTTY
	}
	m.Cflag &^= f.drop
	f.mode = m
	f.sets++
	return nil
}

func (f *fakeTerms) Size(t any) (applet.WinSize, error) {
	if t != f.tty {
		return applet.WinSize{}, syscall.ENOTTY
	}
	return f.size, nil
}

func (f *fakeTerms) SetSize(t any, ws applet.WinSize) error {
	if t != f.tty {
		return syscall.ENOTTY
	}
	f.size = ws
	return nil
}

// ptyMode is the settings of a new pseudo terminal of Linux.
func ptyMode() applet.Termios {
	return applet.Termios{
		Iflag: icrnl | ixon, Oflag: opost | onlcr, Cflag: b38400 | cs8 | cread,
		Lflag: isig | icanon | echo | echoe | echok | iexten | echoctl | echoke,
		Cc: [19]uint8{
			vintr: 3, vquit: 0x1c, verase: 0x7f, vkill: 0x15, veof: 4, vmin: 1,
			vstart: 0x11, vstop: 0x13, vsusp: 0x1a, vreprint: 0x12, vdiscard: 0xf,
			vwerase: 0x17, vlnext: 0x16,
		},
	}
}

// runFake runs stty on the fake terminal terms, with the environment env.
func runFake(terms *fakeTerms, env []string, args ...string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	stdin := strings.NewReader("")
	terms.tty = stdin
	inv := &applet.Invocation{
		Args: append([]string{"stty"}, args...), Stdin: stdin, Stdout: &stdout, Stderr: &stderr,
		FS: vfs.NewMem(), Dir: "/", Env: applet.Environ(env), Host: applet.Host{Terms: terms},
	}
	st := Stty.Run(context.Background(), inv).Status
	return stdout.String(), stderr.String(), st
}

// TestTerminal reads and changes a fake terminal. Each answer is what GNU
// stty 9.12 printed on a new pseudo terminal of Linux.
func TestTerminal(t *testing.T) {
	tests := []struct {
		name   string
		env    []string
		steps  [][]string
		stdout string
		stderr string
		status int
	}{
		{
			"all in 60 columns", []string{"COLUMNS=60"}, [][]string{{"-a"}},
			"speed 38400 baud; rows 0; columns 0; line = 0;\n" +
				"intr = ^C; quit = ^\\; erase = ^?; kill = ^U; eof = ^D;\n" +
				"eol = <undef>; eol2 = <undef>; swtch = <undef>; start = ^Q;\n" +
				"stop = ^S; susp = ^Z; rprnt = ^R; werase = ^W; lnext = ^V;\n" +
				"discard = ^O; min = 1; time = 0;\n" +
				"-parenb -parodd -cmspar cs8 -hupcl -cstopb cread -clocal\n" +
				"-crtscts\n" +
				"-ignbrk -brkint -ignpar -parmrk -inpck -istrip -inlcr -igncr\n" +
				"icrnl ixon -ixoff -iuclc -ixany -imaxbel -iutf8\n" +
				"opost -olcuc -ocrnl onlcr -onocr -onlret -ofill -ofdel nl0\n" +
				"cr0 tab0 bs0 vt0 ff0\n" +
				"isig icanon iexten echo echoe echok -echonl -noflsh -xcase\n" +
				"-tostop -echoprt echoctl echoke -flusho -extproc\n",
			"", 0,
		},
		{
			"save", nil, [][]string{{"-g"}},
			"500:5:f00bf:8a3b:3:1c:7f:15:4:0:1:0:11:13:1a:0:12:f:17:16:0:0:0:0:0:0:0:0:0:0:0:0:0:0:0:0\n",
			"", 0,
		},
		{
			"raw and the changes", nil, [][]string{{"raw", "-echo"}, {}},
			"speed 38400 baud; line = 0;\nmin = 1; time = 0;\n-brkint -icrnl -imaxbel\n-opost\n-isig -icanon -echo\n",
			"", 0,
		},
		{
			"a character, a speed and a size", nil,
			[][]string{{"raw", "-echo"}, {"intr", "^X", "9600", "rows", "24", "cols", "80"}, {"-g"}, {"size"}, {"speed"}},
			"0:4:d00bd:8a30:18:1c:7f:15:4:0:1:0:11:13:1a:0:12:f:17:16:0:0:0:0:0:0:0:0:0:0:0:0:0:0:0:0\n24 80\n9600\n",
			"", 0,
		},
		{
			"two speeds and a character past 127", nil,
			[][]string{{"raw", "-echo", "intr", "^X"}, {"ispeed", "300", "ospeed", "1200", "erase", "200"}, {}, {"-g"}},
			"ispeed 300 baud; ospeed 1200 baud; line = 0;\n" +
				"intr = ^X; erase = M-H; min = 1; time = 0;\n" +
				"-brkint -icrnl -imaxbel\n-opost\n-isig -icanon -echo\n" +
				"0:4:700b9:8a30:18:1c:c8:15:4:0:1:0:11:13:1a:0:12:f:17:16:0:0:0:0:0:0:0:0:0:0:0:0:0:0:0:0\n",
			"", 0,
		},
		{
			"read back what save wrote", nil,
			[][]string{{"0:4:d00bd:8a30:18:1c:7f:15:4:0:1:0:11:13:1a:0:12:f:17:16:0:0:0:0:0:0:0:0:0:0:0:0:0:0:0:0"}, {"-g"}},
			"0:4:d00bd:8a30:18:1c:7f:15:4:0:1:0:11:13:1a:0:12:f:17:16:0:0:0:0:0:0:0:0:0:0:0:0:0:0:0:0\n",
			"", 0,
		},
		{
			"sane", nil, [][]string{{"raw", "intr", "a", "min", "5"}, {"sane"}, {}},
			"speed 38400 baud; line = 0;\n", "", 0,
		},
		{
			"a bad number of rows on a terminal", nil, [][]string{{"rows", "x"}},
			"", "stty: invalid integer argument: 'x'\n", 1,
		},
		{
			"a bad input speed on a terminal", nil, [][]string{{"ispeed", "abc"}},
			"", "stty: invalid ispeed 'abc'\nTry 'stty --help' for more information.\n", 1,
		},
		{
			"a line discipline past 255", nil, [][]string{{"line", "300"}, {}},
			"speed 38400 baud; line = 44;\n-brkint -imaxbel\n",
			"stty: invalid line discipline '300': Value too large for defined data type\n" +
				"stty: invalid line discipline '300': Value too large for defined data type\n", 0,
		},
		{
			"size before and after rows", nil, [][]string{{"size", "rows", "5", "size"}},
			"0 0\n5 0\n", "", 0,
		},
		{
			"drain alone lists", nil, [][]string{{"-drain"}},
			"speed 38400 baud; line = 0;\n-brkint -imaxbel\n", "", 0,
		},
	}
	for _, test := range tests {
		terms := &fakeTerms{mode: ptyMode()}
		var stdout, stderr string
		status := 0
		for _, step := range test.steps {
			o, e, st := runFake(terms, test.env, step...)
			stdout, stderr, status = stdout+o, stderr+e, st
		}
		if stdout != test.stdout || stderr != test.stderr || status != test.status {
			t.Errorf("%s:\ngot  %q, %q, %d\nwant %q, %q, %d", test.name, stdout, stderr, status, test.stdout, test.stderr, test.status)
		}
	}
}

// TestUnable checks a change that the terminal does not take.
func TestUnable(t *testing.T) {
	terms := &fakeTerms{mode: ptyMode(), drop: parenb}
	_, stderr, st := runFake(terms, nil, "parenb", "-echo")
	if want := "stty: 'standard input': unable to perform all requested operations\n"; stderr != want || st != 1 {
		t.Errorf("got %q, %d; want %q, 1", stderr, st, want)
	}
	if terms.mode.Lflag&echo != 0 {
		t.Errorf("-echo was not set")
	}
}

// TestWidth checks that a listing wraps at the width of the terminal of the
// standard output, before COLUMNS.
func TestWidth(t *testing.T) {
	var stdout, stderr bytes.Buffer
	terms := &fakeTerms{mode: ptyMode(), size: applet.WinSize{Cols: 40}, tty: &stdout}
	inv := &applet.Invocation{
		Args: []string{"stty", "-F", "/dev/tty"}, Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		FS: vfs.NewMem(), Dir: "/", Env: applet.Environ{"COLUMNS=100"}, Host: applet.Host{Terms: terms},
	}
	// The device does not exist in memory.
	if st := Stty.Run(context.Background(), inv).Status; st != 1 || stderr.String() != "stty: /dev/tty: No such file or directory\n" {
		t.Errorf("got %q, %d", stderr.String(), st)
	}
	st := &state{inv: inv, terms: terms, out: bufio.NewWriter(&stdout)}
	stdout.Reset()
	st.f = &stdout
	st.display(ptyMode(), true)
	st.out.Flush()
	lines := strings.Split(stdout.String(), "\n")
	if lines[0] != "speed 38400 baud; rows 0; columns 40;" || lines[1] != "line = 0;" {
		t.Errorf("got %q", lines[:2])
	}
}
