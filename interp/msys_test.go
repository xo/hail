package interp

// These tests check the conversion of the arguments and the environment of
// a program of Windows (msys.go, D36) against what Git Bash 5.3.15 in
// hail-win11 gave a program of Windows on 2026-11-29. They run on every
// system.

import (
	"slices"
	"testing"

	"github.com/xo/hail/vfs"
)

// gitMSYS has the root of Git Bash in hail-win11 and its mount of /tmp,
// whose answers the tests copy.
var gitMSYS = vfs.MSYS{
	Root:   `C:\Program Files\Git`,
	Mounts: []vfs.Mount{{Path: "/tmp", Native: `C:\Users\user\AppData\Local\Temp`}},
}

// TestMSYSArg checks each rule of the conversion of an argument.
func TestMSYSArg(t *testing.T) {
	c := msysConv{m: gitMSYS}
	for _, tt := range []struct{ in, want string }{
		// A path of the shell, with a drive or under the root.
		{"/c", "C:/"},
		{"/c/", "C:/"},
		{"/c/x/", "C:/x/"},
		{"/c/x/..", "C:/x/.."},
		{"/c/x/../y", "C:/x/../y"},
		{"/x/y", "X:/y"},
		{"/cc/y", "C:/Program Files/Git/cc/y"},
		{"/", "C:/Program Files/Git/"},
		{"/usr", "C:/Program Files/Git/usr"},
		{"/dev/null", "nul"},
		{"/dev/tty", "/dev/tty"},
		{"--in=/dev/tty", "--in=/dev/tty"},
		{"/dev/tty0", "C:/Program Files/Git/dev/tty0"},
		{"/dev/x", "C:/Program Files/Git/dev/x"},
		// /tmp names the temporary folder of the user.
		{"/tmp", "C:/Users/user/AppData/Local/Temp"},
		{"/tmp/", "C:/Users/user/AppData/Local/Temp/"},
		{"/tmp/x", "C:/Users/user/AppData/Local/Temp/x"},
		{"/tmp/hsub/../y", "C:/Users/user/AppData/Local/Temp/hsub/../y"},
		{"/tmpx", "C:/Program Files/Git/tmpx"},
		// "//" escapes a "/", and //server/share is UNC.
		{"//foo", "/foo"},
		{"//foo/bar", "//foo/bar"},
		{"///x", "//x"},
		{"//c/x", "//c/x"},
		{"/C:/x", "C:/x"},
		{`/C:\x`, "C:/x"},
		// A path of Windows, a relative path, and a word stay.
		{`C:\x/y`, `C:\x/y`},
		{"c:/x", "c:/x"},
		{"C:x", "C:x"},
		{"a/b", "a/b"},
		{"./a", "./a"},
		{"../a", "../a"},
		{".", "."},
		{`\c\x`, `\c\x`},
		{`a\b`, `a\b`},
		// After "=", after a flag, and after a "," of a flag.
		{"x=/c/y", "x=C:/y"},
		{"-I/c/inc", "-IC:/inc"},
		{"--pre=/usr/lib", "--pre=C:/Program Files/Git/usr/lib"},
		{"-x/y", "-xY:/"},
		{"-o/c/x,/y", "-o/c/x,Y:/"},
		{"-ffoo=/x", "-ffoo=X:/"},
		{"/c/x=/y", "C:/x=/y"},
		{"a=b=/c/x", "a=b=C:/x"},
		// Lists.
		{"/a:/b", "a:/b"},
		{"/c/x:/c/y", `C:\x;C:\y`},
		{"/a:b", "a:b"},
		{"/a;/b", "/a;/b"},
		{"--x=/a:/b", "--x=a:/b"},
		{"x:/c", "x:/c"},
		{"a:/b", "a:/b"},
		{"y,/c/x", "y,/c/x"},
		// URLs.
		{"http://x/y", "http://x/y"},
		{"file:///c/x", "file:///c/x"},
		// A blank before the first "/" keeps the argument, and one after
		// it does not.
		{"x y/z", "x y/z"},
		{"/c/x y", "C:/x y"},
		// Patterns, quotes, "~" and the like keep the argument.
		{"/c/*", "/c/*"},
		{"/c/x?", "/c/x?"},
		{"/c/[ab]", "/c/[ab]"},
		{"it's/x", "it's/x"},
		{"~/x", "~/x"},
		{":/x", ":/x"},
		{"/x@@", "/x@@"},
		{"@/c/x", "@C:/x"},
		{`"/c/x"`, `"C:/x"`},
		{"'/c/x'", "'/c/x'"},
		{"", ""},
		{"word", "word"},
	} {
		if got := c.msysArg(tt.in); got != tt.want {
			t.Errorf("msysArg(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// TestMSYSArgs checks argv[0], MSYS_NO_PATHCONV and MSYS2_ARG_CONV_EXCL,
// which Git Bash reads in the environment of the program.
func TestMSYSArgs(t *testing.T) {
	args := []string{"/c/bin/prog.exe", "/c/x", "/d/y", "--x=/c/z", "--y=/c/z"}
	for _, tt := range []struct {
		env  []string
		want []string
	}{
		{nil, []string{`C:\bin\prog.exe`, "C:/x", "D:/y", "--x=C:/z", "--y=C:/z"}},
		{[]string{"MSYS_NO_PATHCONV=1"}, []string{`C:\bin\prog.exe`, "/c/x", "/d/y", "--x=/c/z", "--y=/c/z"}},
		{[]string{"MSYS_NO_PATHCONV="}, []string{`C:\bin\prog.exe`, "/c/x", "/d/y", "--x=/c/z", "--y=/c/z"}},
		{[]string{"MSYS2_ARG_CONV_EXCL=/c;--x="}, []string{`C:\bin\prog.exe`, "/c/x", "D:/y", "--x=/c/z", "--y=C:/z"}},
		{[]string{"MSYS2_ARG_CONV_EXCL=*"}, []string{`C:\bin\prog.exe`, "/c/x", "/d/y", "--x=/c/z", "--y=/c/z"}},
		{[]string{"MSYS2_ARG_CONV_EXCL="}, []string{`C:\bin\prog.exe`, "C:/x", "D:/y", "--x=C:/z", "--y=C:/z"}},
	} {
		if got := msysArgs(gitMSYS, args, tt.env); !slices.Equal(got, tt.want) {
			t.Errorf("env %q: got %q, want %q", tt.env, got, tt.want)
		}
	}
	if got := msysArgs(gitMSYS, []string{"cmd", "/c", "//c"}, nil); !slices.Equal(got, []string{"cmd", "C:/", "/c"}) {
		t.Errorf("cmd /c //c: got %q", got)
	}
}

// TestMSYSEnviron checks the environment that a program of Windows and a
// program of MSYS2 get.
func TestMSYSEnviron(t *testing.T) {
	env := []string{
		"FOO=/c/x", "LST=/c/a:/c/b", `W=C:\z`, "Q=a=/c/q", "TMPDIR=/c/tdir",
		"HOME=/c/hh", "LD_LIBRARY_PATH=/c/a::/c/b:", "PATH=/c/WINDOWS/system32:/c/bin",
		"PWD=/c/Users/user", "TEMP=rel/t", "X1=/c/a::/c/b", "E=", "TMP=/tmp/hsub", "X=/tmp/q",
	}
	native := []string{
		"FOO=C:/x", `LST=C:\a;C:\b`, `W=C:\z`, "Q=a=C:/q", `TMPDIR=C:\tdir`,
		`HOME=C:\hh`, `LD_LIBRARY_PATH=C:\a;.;C:\b;.`, `PATH=C:\WINDOWS\system32;C:\bin`,
		"PWD=C:/Users/user", `TEMP=C:\Windows\rel\t`, "X1=/c/a::/c/b", "E=",
		`TMP=C:\Users\user\AppData\Local\Temp\hsub`, "X=C:/Users/user/AppData/Local/Temp/q",
	}
	if got := msysEnviron(gitMSYS, "/c/Windows", env, true); !slices.Equal(got, native) {
		t.Errorf("program of Windows:\ngot  %q\nwant %q", got, native)
	}
	// A program of MSYS2 converts the variables of the list back itself,
	// and reads the others in the form of the shell.
	msys := slices.Clone(native)
	for i, kv := range env {
		switch kv[:2] {
		case "FO", "LS", "Q=", "PW", "X=":
			msys[i] = kv
		}
	}
	if got := msysEnviron(gitMSYS, "/c/Windows", env, false); !slices.Equal(got, msys) {
		t.Errorf("program of MSYS2:\ngot  %q\nwant %q", got, msys)
	}
	off := msysEnviron(gitMSYS, "/c/Windows", []string{"MSYS_NO_PATHCONV=1", "FOO=/c/x", "HOME=/c/hh"}, true)
	if want := []string{"MSYS_NO_PATHCONV=1", "FOO=/c/x", `HOME=C:\hh`}; !slices.Equal(off, want) {
		t.Errorf("MSYS_NO_PATHCONV: got %q, want %q", off, want)
	}
	excl := msysEnviron(gitMSYS, "/c", []string{"MSYS2_ENV_CONV_EXCL=FOO", "FOO=/c/x", "BAR=/c/y"}, true)
	if want := []string{"MSYS2_ENV_CONV_EXCL=FOO", "FOO=/c/x", "BAR=C:/y"}; !slices.Equal(excl, want) {
		t.Errorf("MSYS2_ENV_CONV_EXCL: got %q, want %q", excl, want)
	}
}

// TestMSYSImport checks the variables that Git Bash converts as it starts,
// and the ones that it keeps.
func TestMSYSImport(t *testing.T) {
	for _, tt := range []struct{ name, in, want string }{
		{"PATH", `C:\WINDOWS\system32;C:\WINDOWS;`, "/c/WINDOWS/system32:/c/WINDOWS"},
		{"LD_LIBRARY_PATH", `C:\l1;;C:\l2;`, "/c/l1:/c/l2"},
		{"ORIGINAL_PATH", `C:\o1;C:\o2`, "/c/o1:/c/o2"},
		{"HOME", `C:\Users\user\`, "/c/Users/user/"},
		{"SHELL", `C:\users\user\pwsh.exe`, "/c/users/user/pwsh.exe"},
		{"TMPDIR", `C:\Windows\Temp`, "/c/Windows/Temp"},
		{"TMPDIR", `relative\tmp`, "/c/Users/user/relative/tmp"},
		{"HOME", ".", "/c/Users/user/"},
		{"TEMP", "a/b", "/c/Users/user/a/b"},
		{"TMP", `C:\Users\user\AppData\Local\Temp`, "/tmp"},
		{"TEMP", `c:\users\user\appdata\local\temp\sub`, "/tmp/sub"},
		{"TEMP", "/c/already", "/c/already"},
		{"FOO", `C:\foo`, `C:\foo`},
		{"USERPROFILE", `C:\Users\user`, `C:\Users\user`},
		{"PWD", `C:\Windows`, `C:\Windows`},
	} {
		if got := msysImport(gitMSYS, "/c/Users/user", tt.name, tt.in); got != tt.want {
			t.Errorf("%s=%q: got %q, want %q", tt.name, tt.in, got, tt.want)
		}
	}
}

// TestMSYSMountArgs checks that a program of MSYS2 gets a path under /tmp
// as it is when its environment mounts /tmp on the same folder, and as a
// path of Windows when it does not, as after exec -c.
func TestMSYSMountArgs(t *testing.T) {
	args := []string{"sh", "/tmp/x/s.sh", "/c/y", "/tmpx"}
	same := []string{`TMP=c:\users\user\appdata\local\temp\`}
	if got := msysMountArgs(gitMSYS, args, same); !slices.Equal(got, args) {
		t.Errorf("same folder: got %q", got)
	}
	want := []string{"sh", "C:/Users/user/AppData/Local/Temp/x/s.sh", "/c/y", "/tmpx"}
	for _, env := range [][]string{nil, {`TMP=C:\Windows\Temp`}, {`USERPROFILE=C:\Users\user`}} {
		if got := msysMountArgs(gitMSYS, args, env); !slices.Equal(got, want) {
			t.Errorf("env %q: got %q, want %q", env, got, want)
		}
	}
	if args[1] != "/tmp/x/s.sh" {
		t.Errorf("the arguments changed: %q", args)
	}
}

// TestMSYSName checks the names of Windows that the shell writes in upper case,
// as Git for Windows with bash 5.3.20 did on 2026-12-30.
func TestMSYSName(t *testing.T) {
	for in, want := range map[string]string{
		"Path":                    "PATH",
		"CommonProgramFiles":      "COMMONPROGRAMFILES",
		"ComSpec":                 "COMSPEC",
		"ProgramFiles":            "PROGRAMFILES",
		"SystemDrive":             "SYSTEMDRIVE",
		"SystemRoot":              "SYSTEMROOT",
		"windir":                  "WINDIR",
		"CommonProgramFiles(x86)": "CommonProgramFiles(x86)",
		"CommonProgramW6432":      "CommonProgramW6432",
		"OneDrive":                "OneDrive",
		"ProgramData":             "ProgramData",
		"PSModulePath":            "PSModulePath",
		"hailLower":               "hailLower",
	} {
		if got := msysName(in); got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
}

// TestMSYSProgram checks the name that a program of Windows gets, against the
// command line that cmd.exe of hail-win11 showed under Git Bash on 2026-12-30.
func TestMSYSProgram(t *testing.T) {
	for _, tt := range []struct{ file, name, want string }{
		{"/c/WINDOWS/system32/cmd.exe", "cmd", `C:\WINDOWS\system32\cmd.exe`},
		{"/c/WINDOWS/system32/cmd.exe", "CMD.EXE", `C:\WINDOWS\system32\cmd.exe`},
		{`C:\WINDOWS/System32/cmd.exe`, `C:\WINDOWS/System32/cmd.exe`, `C:\WINDOWS\System32\cmd.exe`},
		{"C:/WINDOWS/System32/cmd.exe", "C:/WINDOWS/System32/cmd", `C:\WINDOWS\System32\cmd.exe`},
		{"./mycmd.exe", "./mycmd", `C:\wt2\mycmd.exe`},
		{"d/mycmd.exe", "d/mycmd.exe", `C:\wt2\d\mycmd.exe`},
		{`d\mycmd.exe`, `d\mycmd.exe`, `C:\wt2\d\mycmd.exe`},
		{"../wt2/mycmd.exe", "../wt2/mycmd.exe", `C:\wt2\mycmd.exe`},
		{"./run.bat", "./run.bat", `C:\wt2\run.bat`},
		// Git Bash drops the name that exec -a gives. hail keeps it.
		{"/c/WINDOWS/system32/cmd.exe", "other", "other"},
		{"/c/hail/hail.exe", "sh", "sh"},
	} {
		if got := msysProgram(gitMSYS, "/c/wt2", tt.file, tt.name); got != tt.want {
			t.Errorf("%s as %s: got %s, want %s", tt.file, tt.name, got, tt.want)
		}
	}
	for dir, want := range map[string]string{
		`C:\wt2`:         `C:\wt2\a.exe`,
		"//server/share": `\\server\share\a.exe`,
	} {
		if got := msysProgram(gitMSYS, dir, "./a.exe", "./a"); got != want {
			t.Errorf("./a in %s: got %s, want %s", dir, got, want)
		}
	}
}
