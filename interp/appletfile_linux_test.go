package interp

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/env"
)

// fakeHail makes a stand-in for the binary of hail in dir: a copy of the
// program true, which prints nothing and ends with status 0 when it runs
// as a program. bin gets the links appletprobe, env and other to it, and a
// copy of it named copy, and one named lacking. The test binary is not the stand-in, so that no
// file that runs as a program starts the tests again.
func fakeHail(t *testing.T) (dir, bin, hail string) {
	t.Helper()
	dir = t.TempDir()
	bin = filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	var data []byte
	for _, p := range []string{"/usr/bin/true", "/bin/true"} {
		if b, err := os.ReadFile(p); err == nil {
			data = b
			break
		}
	}
	if data == nil {
		t.Skip("no program true")
	}
	hail = filepath.Join(dir, "hail")
	if err := os.WriteFile(hail, data, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"appletprobe", "env", "other"} {
		if err := os.Symlink(hail, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"copy", "lacking"} {
		if err := os.WriteFile(filepath.Join(bin, name), data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir, bin, hail
}

// runDispatch runs script in a shell whose binary is the file hail, with
// PATH set to bin, and the applets appletprobe, copy, env and lacking, which
// the build cannot run. copy is the name of a file that is not hail. With copies, every applet runs as a
// copy of hail, as in a shell of root.
func runDispatch(t *testing.T, dir, bin, hail, script string, copies bool) result {
	t.Helper()
	f, err := os.Open(hail)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var stdout, stderr bytes.Buffer
	sh := New(Config{
		Name:   "bash",
		Env:    []string{"PATH=" + bin, "HOME=" + dir},
		Dir:    dir,
		Stdin:  strings.NewReader(""),
		Stdout: &stdout,
		Stderr: &stderr,
		Umask:  0o022,
		Path:   hail,
		Self:   self,
		Binary: f,
		Applets: func(name string) *applet.Command {
			switch name {
			case "appletprobe", "copy":
				return appletProbe
			case "env":
				return env.Env
			case "lacking":
				return &applet.Command{Name: name, Run: appletProbe.Run, Lacking: true}
			}
			return nil
		},
	})
	sh.appletCopies = copies
	status := sh.RunString(script)
	sh.close()
	return result{stdout: stdout.String(), stderr: stderr.String(), status: status}
}

// probeLine is what appletProbe writes in the directory of fakeHail.
const probeLine = "umask=0022 dir=%s x= y= term=false fd3=false\n"

// TestAppletDispatch runs a file that is the binary of hail under the
// name of an applet in the process of the shell, and any other file as a
// program (D48).
func TestAppletDispatch(t *testing.T) {
	dir, bin, hail := fakeHail(t)
	probe := strings.ReplaceAll(probeLine, "%s", filepath.Base(dir))
	tests := []struct {
		name, script   string
		stdout, stderr string
		copies         bool
	}{
		// The link that the search finds, and a path to it, run the
		// applet, which ends with status 3.
		{"search", "appletprobe; echo $?", "3\n", probe, false},
		{"path", "bin/appletprobe; echo $?; " + bin + "/appletprobe; echo $?", "3\n3\n", probe + probe, false},
		// The binary of hail under another name runs as a program, and so
		// does a copy of it, which is another file.
		{"other name", "other; echo $?", "0\n", "", false},
		{"other file", "copy; echo $?", "0\n", "", false},
		// type, command -v and hash name the file, as for any program.
		{"type", "type appletprobe; command -v appletprobe; appletprobe 2>/dev/null; hash", "appletprobe is " + bin + "/appletprobe\n" + bin + "/appletprobe\nhits\tcommand\n   1\t" + bin + "/appletprobe\n", "", false},
		// command -p searches the default PATH, which does not hold bin.
		{"command -p", "command -p appletprobe; echo $?", "127\n", "bash: line 1: appletprobe: command not found\n", false},
		// applet_process runs a copy of hail: the file as a program.
		{"applet_process", "shopt -s applet_process; appletprobe; echo $?", "0\n", "", false},
		// A shell of root or a confined shell runs a copy.
		{"copies", "appletprobe; echo $?", "0\n", "", true},
		// A wrapper finds its program as a file on PATH, never as a
		// function, and runs the applet when that file is hail.
		{"env", "appletprobe() { echo function; }; env appletprobe; echo $?; env other; echo $?", "3\n0\n", probe, false},
		// A name that no file has is not found, unless applet_fallback is
		// on.
		{"fallback off", "PATH=/nonexistent; appletprobe; echo $?", "127\n", "bash: line 1: appletprobe: command not found\n", false},
		{"fallback on", "PATH=/nonexistent; shopt -s applet_fallback; appletprobe; echo $?", "3\n", probe, false},
		// type and command -v name an applet that runs without a file (W226).
		{"fallback, type", "PATH=/nonexistent; shopt -s applet_fallback; type copy; type -t copy; type -p copy; echo $?; type -P copy; echo $?; command -v copy; command -V copy; type -a copy",
			"copy is an applet of hail\napplet\n0\n1\ncopy\ncopy is an applet of hail\ncopy is an applet of hail\n", "", false},
		{"fallback, type with a file", "shopt -s applet_fallback; command -v copy; type -a copy", bin + "/copy\ncopy is " + bin + "/copy\n", "", false},
		{"fallback, type off", "PATH=/nonexistent; command -v copy; echo $?", "1\n", "", false},
		{"fallback, type restricted", "PATH=/nonexistent; shopt -s applet_fallback; set -r; command -v copy; echo $?", "1\n", "", false},
		{"fallback, type of a function", "copy() { :; }; PATH=/nonexistent; shopt -s applet_fallback; command -v copy; type -t copy", "copy\nfunction\n", "", false},
		{"fallback, type lacking", "PATH=/nonexistent; shopt -s applet_fallback; command -v lacking; echo $?", "1\n", "", false},
		// With hailapplets, the applet copy runs in place of the program
		// copy (D118), and a path, a function and shopt -u still give what
		// they name. A name without an applet runs its program.
		{"first", "copy; echo $?; shopt -s hailapplets; copy; echo $?; other; echo $?; bin/copy; echo $?; shopt -u hailapplets; copy; echo $?", "0\n3\n0\n0\n0\n", probe, false},
		{"first, after hash", "hash copy; shopt -s hailapplets; copy; echo $?", "3\n", probe, false},
		{"first, command -p", "shopt -s hailapplets; command -p copy; echo $?", "3\n", probe, false},
		{"first, function", "copy() { echo function; }; shopt -s hailapplets; copy; command copy; echo $?", "function\n3\n", probe, false},
		{"first, wrapper", "shopt -s hailapplets; env copy; echo $?; env other; echo $?", "3\n0\n", probe, false},
		{"first, restricted", "shopt -s hailapplets; set -r; copy; echo $?", "0\n", "", false},
		{"first, lacking", "shopt -s hailapplets; lacking; echo $?", "0\n", "", false},
		{"first, type", "shopt -s hailapplets; type copy; type -t copy; type -p copy; type -P copy; command -v copy; command -V copy; type -a copy",
			"copy is an applet of hail\napplet\n" + bin + "/copy\ncopy\ncopy is an applet of hail\ncopy is an applet of hail\ncopy is " + bin + "/copy\n", "", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			r := runDispatch(t, dir, bin, hail, test.script, test.copies)
			if r.stdout != test.stdout || r.stderr != test.stderr {
				t.Errorf("got %q and %q, want %q and %q", r.stdout, r.stderr, test.stdout, test.stderr)
			}
		})
	}
}

// TestAppletDispatchRights runs the file as a program when the kernel
// would run it with other rights: with a set-user-ID or set-group-ID bit,
// or when the user cannot run it (D56).
func TestAppletDispatchRights(t *testing.T) {
	dir, bin, hail := fakeHail(t)
	for _, mode := range []os.FileMode{0o755 | os.ModeSetuid, 0o755 | os.ModeSetgid} {
		if err := os.Chmod(hail, mode); err != nil {
			t.Fatal(err)
		}
		r := runDispatch(t, dir, bin, hail, "appletprobe; echo $?", false)
		if r.stdout != "0\n" || r.stderr != "" {
			t.Errorf("mode %v: got %q and %q, want the program", mode, r.stdout, r.stderr)
		}
	}
	if os.Geteuid() == 0 {
		return
	}
	if err := os.Chmod(hail, 0o644); err != nil {
		t.Fatal(err)
	}
	r := runDispatch(t, dir, bin, hail, "bin/appletprobe; echo $?", false)
	if want := "bash: line 1: bin/appletprobe: Permission denied\n"; r.stdout != "126\n" || r.stderr != want {
		t.Errorf("mode 0644: got %q and %q, want %q and %q", r.stdout, r.stderr, "126\n", want)
	}
}

// TestAppletDispatchHash checks the remembered file of a command with one
// stat before each run: a file that replaced the link runs as a program.
func TestAppletDispatchHash(t *testing.T) {
	dir, bin, hail := fakeHail(t)
	link := filepath.Join(bin, "appletprobe")
	// The shell runs the link, a copy of true replaces it, and the shell
	// runs the remembered path again.
	f, err := os.Open(hail)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var stdout, stderr bytes.Buffer
	sh := New(Config{
		Name: "bash", Env: []string{"PATH=" + bin, "HOME=" + dir}, Dir: dir,
		Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Umask: 0o022,
		Path: hail, Self: self, Binary: f,
		Applets: func(name string) *applet.Command {
			if name == "appletprobe" {
				return appletProbe
			}
			return nil
		},
	})
	defer sh.close()
	sh.RunString("appletprobe; echo $?")
	if err := os.Rename(filepath.Join(bin, "copy"), link); err != nil {
		t.Fatal(err)
	}
	sh.RunString("hash; appletprobe; echo $?")
	want := "3\nhits\tcommand\n   1\t" + link + "\n0\n"
	if stdout.String() != want {
		t.Errorf("got %q and %q, want %q", stdout.String(), stderr.String(), want)
	}
}

// TestAppletShopt checks that the options of the applets exist only in a
// shell with applets, with their defaults (D48).
func TestAppletShopt(t *testing.T) {
	dir, bin, hail := fakeHail(t)
	r := runDispatch(t, dir, bin, hail, "shopt applet_fallback applet_process; shopt -p applet_fallback applet_process", false)
	want := "applet_fallback     \toff\napplet_process      \toff\nshopt -u applet_fallback\nshopt -u applet_process\n"
	if r.stdout != want {
		t.Errorf("with applets: got %q and %q, want %q", r.stdout, r.stderr, want)
	}
	r = run(t, dir, "shopt applet_fallback; echo $?", "")
	if wantErr := "bash: line 1: shopt: applet_fallback: invalid shell option name\n"; r.stdout != "1\n" || r.stderr != wantErr {
		t.Errorf("without applets: got %q and %q, want %q and %q", r.stdout, r.stderr, "1\n", wantErr)
	}
	sh := New(Config{Name: "bash", Dir: dir, Applets: func(string) *applet.Command { return nil }})
	defer sh.close()
	sh.SetInteractive(true)
	if !sh.opts.shopt["applet_process"] || sh.opts.shopt["applet_fallback"] {
		t.Errorf("an interactive shell has applet_process %v and applet_fallback %v, want on and off",
			sh.opts.shopt["applet_process"], sh.opts.shopt["applet_fallback"])
	}
}

// TestConfinedLabel reads the labels of the security modules.
func TestConfinedLabel(t *testing.T) {
	for label, want := range map[string]bool{
		"unconfined": true,
		"unconfined_u:unconfined_r:unconfined_t:s0-s0:c0.c1023": true,
		"system_u:system_r:httpd_t:s0":                          false,
		"/usr/bin/hail (enforce)":                               false,
		"_":                                                     false,
	} {
		if got := unconfinedLabel(label); got != want {
			t.Errorf("unconfinedLabel(%q) = %v, want %v", label, got, want)
		}
	}
}

// TestAppletFallbackDefault checks that Config.AsHail starts a shell
// with applet_fallback on, and that a restricted shell runs no applet that
// PATH does not find, whatever the option says (D76).
func TestAppletFallbackDefault(t *testing.T) {
	probe := &applet.Command{Name: "appletprobe", Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
		_, _ = io.WriteString(inv.Stdout, "applet\n")
		return applet.Exit(0)
	}}
	for _, tt := range []struct {
		name, script string
		fallback     bool
		stdout       string
	}{
		{"on", "appletprobe", true, "applet\n"},
		{"off", "appletprobe; echo $?", false, "127\n"},
		{"turned off", "shopt -u applet_fallback; appletprobe; echo $?", true, "127\n"},
		{"restricted", "set -r; appletprobe; echo $?", true, "127\n"},
		{"restricted with the option", "set -r; shopt -s applet_fallback; appletprobe; echo $?", false, "127\n"},
		{"restricted exec", "set -r; exec appletprobe", true, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			sh := New(Config{
				Name: "bash", Dir: t.TempDir(), Env: []string{"PATH=/nonexistent"},
				Stdout: &stdout, Stderr: &stderr, AsHail: tt.fallback,
				Applets: func(name string) *applet.Command {
					if name == probe.Name {
						return probe
					}
					return nil
				},
			})
			defer sh.close()
			_ = sh.RunString(tt.script)
			if stdout.String() != tt.stdout {
				t.Errorf("got %q and %q, want %q", stdout.String(), stderr.String(), tt.stdout)
			}
		})
	}
}
