package vfs

import "testing"

// gitRoot is the root of the tests: the folder where Git for Windows puts
// its bash in hail-win11, whose answers the tests copy.
var gitRoot = MSYS{Root: `C:\Program Files\Git`}

// TestMSYSNative checks the paths of Windows of the paths of the shell, as
// Git Bash 5.3.15 in hail-win11 gave them to a program of Windows on
// 2026-11-29.
func TestMSYSNative(t *testing.T) {
	for in, want := range map[string]string{
		"/c":           "C:/",
		"/c/":          "C:/",
		"/c/x/":        "C:/x/",
		"/c/x/..":      "C:/x/..",
		"/C/Windows":   "C:/Windows",
		"/x/y":         "X:/y",
		"/cc/y":        "C:/Program Files/Git/cc/y",
		"/":            "C:/Program Files/Git/",
		"/usr/lib":     "C:/Program Files/Git/usr/lib",
		"/dev/x":       "C:/Program Files/Git/dev/x",
		"//foo/bar":    "//foo/bar",
		`C:\x`:         `C:\x`,
		"C:/x":         "C:/x",
		"relative/x":   "relative/x",
		"":             "",
		`\\.\NUL`:      `\\.\NUL`,
		"/c/x y/z":     "C:/x y/z",
		"/c/hail/a.sh": "C:/hail/a.sh",
	} {
		if got := gitRoot.Native(in); got != want {
			t.Errorf("Native(%q) = %q, want %q", in, got, want)
		}
	}
	if got := gitRoot.NativeBackslash("/c/hh"); got != `C:\hh` {
		t.Errorf(`NativeBackslash("/c/hh") = %q, want C:\hh`, got)
	}
	if got := (MSYS{Root: `C:\hail\`}).Native("/tmp"); got != "C:/hail/tmp" {
		t.Errorf("Native under a root with a separator at its end = %q", got)
	}
}

// TestInstallRoot checks that the root "/" of the shell on Windows is
// C:\hail, as the maintainer decided on 2026-12-06 (D36).
func TestInstallRoot(t *testing.T) {
	t.Parallel()
	if got := InstallRoot(); got != `C:\hail` {
		t.Errorf("InstallRoot() = %q, want C:\\hail", got)
	}
	if got := (MSYS{Root: InstallRoot()}).Native("/etc/x"); got != "C:/hail/etc/x" {
		t.Errorf(`Native("/etc/x") = %q, want C:/hail/etc/x`, got)
	}
	if got := (MSYS{Root: InstallRoot()}).Native("/"); got != "C:/hail" && got != "C:/hail/" {
		t.Errorf(`Native("/") = %q, want C:/hail`, got)
	}
}

// TestMSYSShell checks the paths of the shell of the paths of Windows, as
// Git Bash shows them in $PWD, in HOME and after cd.
func TestMSYSShell(t *testing.T) {
	for in, want := range map[string]string{
		`C:\Users\user`:          "/c/Users/user",
		`C:\Users\user\`:         "/c/Users/user/",
		"c:/hail":                "/c/hail",
		`C:\`:                    "/c",
		"C:":                     "/c",
		"C:/":                    "/c",
		`c:\users\user\pwsh.exe`: "/c/users/user/pwsh.exe",
		`D:\a/b`:                 "/d/a/b",
		`\\srv\share\x`:          "//srv/share/x",
		`\\?\C:\x`:               "/c/x",
		`\\?\UNC\srv\share\x`:    "//srv/share/x",
		"/c/already":             "/c/already",
		"/tmp":                   "/tmp",
		`rel\x`:                  "rel/x",
		"":                       "",
	} {
		if got := gitRoot.Shell(in); got != want {
			t.Errorf("Shell(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestMSYSLists checks PATH and the other lists, as Git Bash reads them as
// it starts and gives them to a program of Windows.
func TestMSYSLists(t *testing.T) {
	for in, want := range map[string]string{
		`C:\l1;;C:\l2;`:          "/c/l1:/c/l2",
		`C:\WINDOWS\system32`:    "/c/WINDOWS/system32",
		`C:\a;D:\b`:              "/c/a:/d/b",
		"/usr/bin:/bin":          "/usr/bin:/bin",
		"":                       "",
		`C:\Program Files\x;C:\`: "/c/Program Files/x:/c",
	} {
		if got := gitRoot.ShellList(in); got != want {
			t.Errorf("ShellList(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"/c/a::/c/b:":  `C:\a;.;C:\b;.`,
		"/c/l1:/c/l2":  `C:\l1;C:\l2`,
		"/usr/bin":     `C:\Program Files\Git\usr\bin`,
		`C:\a;C:\b`:    `C:\a;C:\b`,
		`C:\only`:      `C:\only`,
		"":             "",
		"rel:/c/x y/z": `rel;C:\x y\z`,
	} {
		if got := gitRoot.NativeList(in); got != want {
			t.Errorf("NativeList(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestShellDrive checks which paths of the shell name a drive.
func TestShellDrive(t *testing.T) {
	for in, want := range map[string]byte{
		"/c": 'c', "/C/x": 'c', `/d\x`: 'd', "/cc": 0, "/": 0, "//c/x": 0, "c/x": 0, "": 0,
	} {
		if got := ShellDrive(in); got != want {
			t.Errorf("ShellDrive(%q) = %q, want %q", in, got, want)
		}
	}
}

// gitTemp has the root of Git Bash in hail-win11 and its mount of /tmp.
var gitTemp = MSYS{Root: `C:\Program Files\Git`, Mounts: []Mount{{Path: "/tmp", Native: `C:\Users\user\AppData\Local\Temp\`}}}

// TestMSYSMount checks the mount of /tmp on the temporary folder of the
// user, as Git Bash 5.3.15 in hail-win11 showed it on 2026-11-29.
func TestMSYSMount(t *testing.T) {
	for in, want := range map[string]string{
		"/tmp":           "C:/Users/user/AppData/Local/Temp",
		"/tmp/":          "C:/Users/user/AppData/Local/Temp/",
		"/tmp/x":         "C:/Users/user/AppData/Local/Temp/x",
		"/tmp/hsub/../y": "C:/Users/user/AppData/Local/Temp/hsub/../y",
		"/tmpx":          "C:/Program Files/Git/tmpx",
		"/TMP/x":         "C:/Program Files/Git/TMP/x",
		"/c/tmp":         "C:/tmp",
	} {
		if got := gitTemp.Native(in); got != want {
			t.Errorf("Native(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		`C:\Users\user\AppData\Local\Temp`:           "/tmp",
		`C:\Users\user\AppData\Local\Temp\`:          "/tmp/",
		`C:\Users\user\AppData\Local\Temp\hsub`:      "/tmp/hsub",
		"c:/users/user/appdata/local/temp/hsub/deep": "/tmp/hsub/deep",
		`C:\Users\user\AppData\Local\TempX`:          "/c/Users/user/AppData/Local/TempX",
		`C:\Users\user\AppData\Local`:                "/c/Users/user/AppData/Local",
		`\\?\C:\Users\user\AppData\Local\Temp\a`:     "/tmp/a",
	} {
		if got := gitTemp.Shell(in); got != want {
			t.Errorf("Shell(%q) = %q, want %q", in, got, want)
		}
	}
	if got := gitTemp.ShellList(`C:\Users\user\AppData\Local\Temp;C:\x`); got != "/tmp:/c/x" {
		t.Errorf("ShellList = %q", got)
	}
	if got := gitTemp.NativeList("/tmp/hsub"); got != `C:\Users\user\AppData\Local\Temp\hsub` {
		t.Errorf("NativeList = %q", got)
	}
}

// TestUserTemp checks the order in which Windows finds the temporary
// folder of the user, and that a mount with no folder is left out.
func TestUserTemp(t *testing.T) {
	for _, tt := range []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"TMP": `C:\a`, "TEMP": `C:\b`, "USERPROFILE": `C:\c`}, `C:\a`},
		{map[string]string{"TEMP": `C:\b`, "USERPROFILE": `C:\c`}, `C:\b`},
		{map[string]string{"USERPROFILE": `C:\c`, "SystemRoot": `C:\WINDOWS`}, `C:\c`},
		{map[string]string{"SystemRoot": `C:\WINDOWS`}, `C:\WINDOWS`},
		{nil, ""},
	} {
		getenv := func(name string) string { return tt.env[name] }
		if got := UserTemp(getenv); got != tt.want {
			t.Errorf("%v: got %q, want %q", tt.env, got, tt.want)
		}
		mounts := MountsFor(getenv)
		if tt.want == "" && len(mounts) != 0 || tt.want != "" && (len(mounts) != 1 || mounts[0] != Mount{Path: "/tmp", Native: tt.want}) {
			t.Errorf("%v: mounts %v", tt.env, mounts)
		}
	}
}

// TestVolumeNames tests the source and the folder that df shows for a
// volume of Windows.
func TestVolumeNames(t *testing.T) {
	m := MSYS{Root: `C:\hail`, Mounts: []Mount{{Path: "/tmp", Native: `D:\`}}}
	for _, tt := range []struct{ root, source, target string }{
		{`C:\`, "C:", "/c"},
		{`D:\`, "D:", "/d"},
		{`C:\mnt\data\`, "C:/mnt/data", "/c/mnt/data"},
		{`\\server\share\`, "//server/share", "//server/share"},
	} {
		if s, d := volumeNames(m, tt.root); s != tt.source || d != tt.target {
			t.Errorf("volumeNames(%q) = %q, %q, want %q, %q", tt.root, s, d, tt.source, tt.target)
		}
	}
}
