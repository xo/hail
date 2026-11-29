package proc

import (
	"errors"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// windowsArgs are arguments that are hard to pass on Windows.
var windowsArgs = []string{
	"plain", "", " ", "two words", `a"b`, `"`, `""`, `\`, `\\`, `a\b`,
	`a\"b`, `a\\"b`, `trailing\`, `trailing\\`, `spaced \`, `spaced \\`,
	"tab\there", "new\nline", `C:\Program Files\x`, `%PATH%`, `&|<>^`,
	`!x!`, `"quoted"`, `\"`, `a b"c d`,
}

// TestCommandLine checks that each argument comes back whole from the
// command line, when the rules of the C runtime of Microsoft split it.
func TestCommandLine(t *testing.T) {
	for _, a := range windowsArgs {
		argv := []string{`C:\Program Files\prog.exe`, a, "next"}
		line, err := commandLine(argv)
		if err != nil {
			t.Fatalf("%q: %v", a, err)
		}
		if got := splitCommandLine(line); !slices.Equal(got, argv) {
			t.Errorf("%q: the line %s splits into %q", a, line, got)
		}
	}
}

// TestCommandLineExact checks the text of some command lines, as
// syscall.EscapeArg of Windows writes them, and the errors.
func TestCommandLineExact(t *testing.T) {
	for _, tt := range []struct {
		argv []string
		want string
	}{
		{[]string{"prog", "a", "b c"}, `prog a "b c"`},
		{[]string{"my prog", ""}, `"my prog" ""`},
		{[]string{"p", `a"b`}, `p a\"b`},
		{[]string{"p", `a\b`}, `p a\b`},
		{[]string{"p", `x y\`}, `p "x y\\"`},
		{[]string{"p", `\\"`}, `p \\\\\"`},
	} {
		got, err := commandLine(tt.argv)
		if err != nil || got != tt.want {
			t.Errorf("%q: got %s, %v, want %s", tt.argv, got, err, tt.want)
		}
	}
	if _, err := commandLine([]string{`a"b`, "x"}); err == nil {
		t.Error("a quote in the name of the program: no error")
	}
	if _, err := commandLine([]string{"p", "a\x00b"}); err == nil {
		t.Error("a null byte: no error")
	}
}

// TestBatchCommandLine checks the command line of cmd.exe for a batch
// file.
func TestBatchCommandLine(t *testing.T) {
	const cmd = `C:\Windows\system32\cmd.exe`
	prefix := `"` + cmd + `" /d /e:ON /v:OFF /c ""C:\x\run.bat"`
	for _, tt := range []struct {
		args []string
		want string
	}{
		{nil, ``},
		{[]string{"plain"}, ` plain`},
		{[]string{""}, ` ""`},
		{[]string{"two words"}, ` "two words"`},
		{[]string{"a&b"}, ` "a&b"`},
		{[]string{"a|b<c>d^e"}, ` "a|b<c>d^e"`},
		{[]string{`a"b`}, ` "a""b"`},
		{[]string{`a\"b`}, ` "a\\""b"`},
		{[]string{`dir\`}, ` dir\`},
		{[]string{`my dir\`}, ` "my dir\\"`},
		{[]string{"%PATH%"}, ` "%%cd:~,%PATH%%cd:~,%"`},
		{[]string{"!x!"}, ` "!x!"`},
		{[]string{`C:\a\b`}, ` C:\a\b`},
	} {
		got, err := batchCommandLine(cmd, `C:\x\run.bat`, tt.args)
		if want := prefix + tt.want + `"`; err != nil || got != want {
			t.Errorf("%q: got %s, %v\n want %s", tt.args, got, err, want)
		}
	}
	for _, a := range []string{"a\nb", "a\rb", "a\x00b"} {
		if _, err := batchCommandLine(cmd, `C:\x\run.bat`, []string{a}); !errors.Is(err, errBatchArg) {
			t.Errorf("%q: got %v, want %v", a, err, errBatchArg)
		}
	}
	for _, s := range []string{`C:\x"y.bat`, `C:\x\`} {
		if _, err := batchCommandLine(cmd, s, nil); err == nil {
			t.Errorf("script %q: no error", s)
		}
	}
}

// TestIsBatch checks which names cmd.exe runs.
func TestIsBatch(t *testing.T) {
	for name, want := range map[string]bool{
		`C:\a\b.bat`: true, `b.CMD`: true, `x.Bat`: true, `b.exe`: false,
		`bat`: false, `.bat`: false, `a.bat.exe`: false, `a.cmd `: false,
	} {
		if got := isBatch(name); got != want {
			t.Errorf("%q: got %v, want %v", name, got, want)
		}
	}
}

// splitCommandLine splits a command line as CommandLineToArgvW and the C
// runtime of Microsoft split it, for the tests: argv[0] by the rule for
// the name of a program, and each later argument by the rules of the C
// runtime of 2008 and later, where "" inside quotes is a quote.
func splitCommandLine(line string) []string {
	var argv []string
	i := 0
	// The name of the program.
	var name strings.Builder
	if i < len(line) && line[i] == '"' {
		i++
		for i < len(line) && line[i] != '"' {
			name.WriteByte(line[i])
			i++
		}
		i++
	} else {
		for i < len(line) && line[i] != ' ' && line[i] != '\t' {
			name.WriteByte(line[i])
			i++
		}
	}
	argv = append(argv, name.String())
	for {
		for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
		if i >= len(line) {
			return argv
		}
		var arg strings.Builder
		inQuotes := false
		for i < len(line) {
			c := line[i]
			if !inQuotes && (c == ' ' || c == '\t') {
				break
			}
			if c == '\\' {
				n := 0
				for i < len(line) && line[i] == '\\' {
					n++
					i++
				}
				if i < len(line) && line[i] == '"' {
					arg.WriteString(strings.Repeat(`\`, n/2))
					if n%2 == 1 {
						arg.WriteByte('"')
						i++
					}
					continue
				}
				arg.WriteString(strings.Repeat(`\`, n))
				continue
			}
			if c == '"' {
				if inQuotes && i+1 < len(line) && line[i+1] == '"' {
					arg.WriteByte('"')
					i += 2
					continue
				}
				inQuotes = !inQuotes
				i++
				continue
			}
			arg.WriteByte(c)
			i++
		}
		argv = append(argv, arg.String())
	}
}

// TestWindowsStatus checks how an exit code of Windows reads.
func TestWindowsStatus(t *testing.T) {
	for _, tt := range []struct {
		code   uint32
		killed syscall.Signal
		want   Status
	}{
		{0, 0, Status{Code: 0}},
		{3, 0, Status{Code: 3}},
		{300, 0, Status{Code: 44}},
		{statusControlCExit, 0, Status{Code: -1, Signal: syscall.SIGINT}},
		{15 << 8, 0, Status{Code: -1, Signal: syscall.Signal(15)}},
		{2 << 8, 0, Status{Code: -1, Signal: syscall.Signal(2)}},
		{65 << 8, 0, Status{Code: 0}},
		{1, syscall.Signal(9), Status{Code: -1, Signal: syscall.Signal(9)}},
		{0xC0000005, 0, Status{Code: 5}},
	} {
		if got := windowsStatus(tt.code, tt.killed); got != tt.want {
			t.Errorf("%#x, %d: got %+v, want %+v", tt.code, tt.killed, got, tt.want)
		}
	}
}
