package applets

// These tests check that a signal removes the files that an applet did not
// finish, when the applet is a process of its own (W318).

import (
	"bytes"
	"io"
	"io/fs"
	"os"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/ar"
	"github.com/xo/hail/applets/brotli"
	"github.com/xo/hail/applets/bzip2"
	"github.com/xo/hail/applets/compress"
	"github.com/xo/hail/applets/csplit"
	"github.com/xo/hail/applets/dos2unix"
	"github.com/xo/hail/applets/gzip"
	"github.com/xo/hail/applets/hardlink"
	"github.com/xo/hail/applets/lz4"
	"github.com/xo/hail/applets/lzip"
	"github.com/xo/hail/applets/parallel"
	"github.com/xo/hail/applets/patch"
	"github.com/xo/hail/applets/rar"
	"github.com/xo/hail/applets/sdiff"
	"github.com/xo/hail/applets/sed"
	"github.com/xo/hail/applets/sevenzip"
	"github.com/xo/hail/applets/sort"
	"github.com/xo/hail/applets/split"
	"github.com/xo/hail/applets/sshkeygen"
	"github.com/xo/hail/applets/tic"
	"github.com/xo/hail/applets/vidir"
	"github.com/xo/hail/applets/vipe"
	"github.com/xo/hail/applets/xz"
	"github.com/xo/hail/applets/zip"
	"github.com/xo/hail/applets/zrun"
	"github.com/xo/hail/applets/zstd"
	"github.com/xo/hail/applets/zwrap"
	"github.com/xo/hail/vfs"
)

// TestMain runs an applet when a test of signals started the process, and
// runs the tests otherwise.
func TestMain(m *testing.M) {
	applettest.SignalChild(ar.Ar, brotli.Brotli, bzip2.Bzip2, compress.Compress, csplit.Csplit, dos2unix.Dos2unix,
		gzip.Gzip, hardlink.Hardlink, lz4.Lz4, lzip.Lzip, parallel.Parallel, patch.Patch, rar.Rar, sdiff.Sdiff, sed.Sed, sevenzip.SevenZip, sort.Sort,
		split.Split, sshkeygen.SSHKeygen, tic.Tic, vidir.Vidir, vipe.Vipe, xz.Xz, zip.Zip, zrun.Zrun, zstd.Zstd, zwrap.Zcmp)
	os.Exit(m.Run())
}

// text is a file that every compressor makes smaller.
var text = strings.Repeat("some lines of text\n", 200)

// output returns the standard output of the applet cmd for the standard input
// stdin.
func output(t *testing.T, cmd *applet.Command, stdin string, args ...string) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	res := cmd.Run(t.Context(), &applet.Invocation{
		Args: append([]string{cmd.Name}, args...), Applet: cmd.Name,
		Stdin: strings.NewReader(stdin), Stdout: &stdout, Stderr: &stderr,
		FS: vfs.OS(), Dir: "/", Env: applet.Environ{"LC_ALL=C"}, Umask: 0o22, Host: applet.SystemHost(),
	})
	if res.Status != 0 {
		t.Fatalf("%s %q = %d, %q", cmd.Name, args, res.Status, stderr.String())
	}
	return stdout.String()
}

// files returns a map of one file.
func files(name, data string) map[string]string {
	return map[string]string{name: data}
}

// interrupt is the signal of Ctrl-C alone.
var interrupt = []syscall.Signal{applet.SIGINT}

// TestSignalRemoves stops each applet after the first write to a file that it
// did not finish, and sends each signal. The file is gone then, and the files
// of the user are as they were.
func TestSignalRemoves(t *testing.T) {
	diff := "--- f\n+++ f\n@@ -1,1 +1,1 @@\n-a\n+b\n"
	host := "example.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhscHR4f\n"
	gz := output(t, gzip.Gzip, text, "-c")
	packed := func(cmd *applet.Command, args ...string) map[string]string {
		return files("f."+args[0], output(t, cmd, text, args[1:]...))
	}
	for _, c := range []struct {
		name string
		applettest.SignalCase
	}{
		{"sort", applettest.SignalCase{Cmd: sort.Sort, Args: []string{"-S", "1k", "-T", ".", "f"}, Files: files("f", strings.Repeat(text, 100))}},
		{"sort -o", applettest.SignalCase{Cmd: sort.Sort, Args: []string{"-S", "1k", "-T", ".", "-o", "f", "f"}, Files: files("f", strings.Repeat(text, 100))}},
		{"sed", applettest.SignalCase{Cmd: sed.Sed, Args: []string{"-i", "s/some/no/", "f"}, Files: files("f", text)}},
		{"sed with a backup", applettest.SignalCase{Cmd: sed.Sed, Args: []string{"-i.bak", "s/some/no/", "f"}, Files: files("f", text)}},
		{"7z", applettest.SignalCase{Cmd: sevenzip.SevenZip, Args: []string{"a", "a.7z", "f"}, Files: files("f", text)}},
		{"rar", applettest.SignalCase{Cmd: rar.Rar, Args: []string{"a", "-idq", "a.rar", "f"}, Files: files("f", text)}},
		{"zip", applettest.SignalCase{Cmd: zip.Zip, Args: []string{"-q", "a.zip", "f"}, Files: files("f", text)}},
		{"bzip2", applettest.SignalCase{Cmd: bzip2.Bzip2, Args: []string{"f"}, Files: files("f", text)}},
		{"bzip2 -d", applettest.SignalCase{Cmd: bzip2.Bzip2, Args: []string{"-d", "f.bz2"}, Files: packed(bzip2.Bzip2, "bz2", "-c")}},
		{"xz", applettest.SignalCase{Cmd: xz.Xz, Args: []string{"f"}, Files: files("f", text)}},
		{"xz -d", applettest.SignalCase{Cmd: xz.Xz, Args: []string{"-d", "f.xz"}, Files: packed(xz.Xz, "xz", "-c")}},
		{"lzip", applettest.SignalCase{Cmd: lzip.Lzip, Args: []string{"f"}, Files: files("f", text)}},
		{"lzip -d", applettest.SignalCase{Cmd: lzip.Lzip, Args: []string{"-d", "f.lz"}, Files: packed(lzip.Lzip, "lz", "-c")}},
		{"lzip -o", applettest.SignalCase{Cmd: lzip.Lzip, Args: []string{"-o", "out"}, Stdin: text}},
		{"compress", applettest.SignalCase{Cmd: compress.Compress, Args: []string{"f"}, Files: files("f", text)}},
		{"compress -d", applettest.SignalCase{Cmd: compress.Compress, Args: []string{"-d", "f.Z"}, Files: packed(compress.Compress, "Z", "-c")}},
		{"gzip", applettest.SignalCase{Cmd: gzip.Gzip, Args: []string{"f"}, Files: files("f", text)}},
		{"gzip -d", applettest.SignalCase{Cmd: gzip.Gzip, Args: []string{"-d", "f.gz"}, Files: packed(gzip.Gzip, "gz", "-c")}},
		{"ar", applettest.SignalCase{Cmd: ar.Ar, Args: []string{"rc", "a.a", "f"}, Files: files("f", text)}},
		{"dos2unix", applettest.SignalCase{Cmd: dos2unix.Dos2unix, Args: []string{"-q", "f"}, Files: files("f", "a\r\nb\r\n")}},
		{"dos2unix -n", applettest.SignalCase{Cmd: dos2unix.Dos2unix, Args: []string{"-q", "-n", "f", "g"}, Files: files("f", "a\r\nb\r\n")}},
		{"patch", applettest.SignalCase{Cmd: patch.Patch, Args: []string{"-s"}, Stdin: diff, Files: files("f", "a\n")}},
		{"csplit", applettest.SignalCase{Cmd: csplit.Csplit, Args: []string{"-s", "f", "3", "5"}, Pattern: "xx01", Files: files("f", text)}},
		{"split -n", applettest.SignalCase{Cmd: split.Split, Args: []string{"-n", "2"}, Env: []string{"TMPDIR=."}, Stdin: strings.Repeat("a", 9<<20)}},
		{"sdiff", applettest.SignalCase{
			Cmd: sdiff.Sdiff, Args: []string{"-s", "-o", "out", "f", "g"}, Env: []string{"TMPDIR=.", "EDITOR=ed"}, Stdin: "eb\n",
			Pattern: "sdiff*", Files: map[string]string{"f": "a\n", "g": "b\n", "out": ""},
		}},
		{"ssh-keygen -R", applettest.SignalCase{
			Cmd: sshkeygen.SSHKeygen, Args: []string{"-R", "example.com", "-f", "f"}, Files: files("f", "other"+host+host),
		}},
		// The folder of the terminal stays.
		{"tic", applettest.SignalCase{Cmd: tic.Tic, Args: []string{"-o", ".", "f"}, Pattern: ".tic-*", Files: files("f", "a|b c, am,\n"), Left: []string{"[a6]*"}}},
		// zcmp makes the file for another program that compares.
		{"zcmp", applettest.SignalCase{
			Cmd: zwrap.Zcmp, Args: []string{"f.gz", "g.gz"}, Env: []string{"TMPDIR=$DIR", "CMP=cmp"},
			Files: map[string]string{"f.gz": gz, "g.gz": gz},
		}},
		// The programs of moreutils give their files to another program.
		{"vidir", applettest.SignalCase{Cmd: vidir.Vidir, Args: []string{"f"}, Env: []string{"TMPDIR=$DIR", "EDITOR=true"}, Files: files("f", text)}},
		{"vipe", applettest.SignalCase{Cmd: vipe.Vipe, Env: []string{"TMPDIR=$DIR", "EDITOR=true"}, Stdin: text, Open: true}},
		{"zrun", applettest.SignalCase{Cmd: zrun.Zrun, Args: []string{"cat", "f.gz"}, Env: []string{"TMPDIR=$DIR"}, Files: map[string]string{"f.gz": gz}}},
		// parallel waits for its jobs after SIGHUP, and catches the others.
		{"parallel", applettest.SignalCase{
			Cmd: parallel.Parallel, Args: []string{"--pipe", "--cat", "cat", "{}"}, Env: []string{"TMPDIR=$DIR", "HOME=$DIR"}, Stdin: text,
			Signals: []syscall.Signal{applet.SIGINT, syscall.SIGTERM}, Status: 255,
		}},
		// zstd removes its output after SIGINT only.
		{"zstd", applettest.SignalCase{Cmd: zstd.Zstd, Args: []string{"-q", "f"}, Signals: interrupt, Files: files("f", text)}},
		{"zstd -d", applettest.SignalCase{Cmd: zstd.Zstd, Args: []string{"-q", "-d", "f.zst"}, Signals: interrupt, Files: packed(zstd.Zstd, "zst", "-c")}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if slices.Contains([]string{"vidir", "vipe", "zcmp", "zrun"}, c.name) && runtime.GOOS == "windows" {
				t.Skip("the applet needs a TMPDIR that starts with a slash")
			}
			c.Step = applettest.AfterWrite
			c.Run(t)
		})
	}
}

// TestSignalRemovesLink makes sure that a signal removes the second name that
// hardlink gave a file, and leaves both files.
func TestSignalRemovesLink(t *testing.T) {
	applettest.SignalCase{
		Cmd: hardlink.Hardlink, Args: []string{"-q", "-c", "f", "g"},
		Files: map[string]string{"f": text, "g": text}, Step: applettest.AfterLink,
	}.Run(t)
}

// TestSignalLeavesEdited makes sure that a signal leaves the file of vidir
// after the editor had it, because it can hold the only copy of what the
// user wrote.
func TestSignalLeavesEdited(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test needs the program true, and a TMPDIR that starts with a slash")
	}
	applettest.SignalCase{
		Cmd: vidir.Vidir, Args: []string{"f"}, Env: []string{"TMPDIR=$DIR", "EDITOR=true"},
		Files: files("f", text), Step: applettest.BeforeRemove, Pattern: "*dir*", Left: []string{"dir*"},
	}.Run(t)
}

// TestSignalRemovesExtracted checks the file that rar extracts, which RAR
// removes too.
func TestSignalRemovesExtracted(t *testing.T) {
	mem := vfs.NewMem()
	write, err := vfs.OpenFile(mem, "f", vfs.O_WRONLY|vfs.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := write.Write([]byte(text)); err != nil {
		t.Fatal(err)
	}
	if err := write.Close(); err != nil {
		t.Fatal(err)
	}
	res := rar.Rar.Run(t.Context(), &applet.Invocation{
		Args: []string{"rar", "a", "-idq", "a.rar", "f"}, Applet: "rar",
		Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard,
		FS: applettest.System(mem), Dir: "/", Umask: 0o22, Host: applet.SystemHost(),
	})
	archive, err := fs.ReadFile(mem, "a.rar")
	if res.Status != 0 || err != nil {
		t.Fatalf("rar a = %d, %v", res.Status, err)
	}
	applettest.SignalCase{
		Cmd: rar.Rar, Args: []string{"x", "-idq", "a.rar"}, Step: applettest.AfterWrite,
		Files: files("a.rar", string(archive)),
	}.Run(t)
}

// TestSignalLeaves checks the files that must stay after a signal: a file
// that is finished, one that the reference leaves, and the only whole copy of
// the data of the user.
func TestSignalLeaves(t *testing.T) {
	terms := []syscall.Signal{applet.SIGHUP, syscall.SIGTERM}
	diff := "--- f\n+++ f\n@@ -1,1 +1,1 @@\n-a\n+b\n"
	old := output(t, zip.Zip, text, "-q", "-", "-")
	for _, c := range []struct {
		name string
		applettest.SignalCase
	}{
		// The temporary file has its last name.
		{"sed", applettest.SignalCase{Cmd: sed.Sed, Args: []string{"-i", "s/some/no/", "f"}, Step: applettest.AfterRename, Files: files("f", text), Changed: []string{"f"}}},
		{"7z", applettest.SignalCase{Cmd: sevenzip.SevenZip, Args: []string{"a", "a.7z", "f"}, Step: applettest.AfterRename, Files: files("f", text), Left: []string{"a.7z"}}},
		{"rar", applettest.SignalCase{Cmd: rar.Rar, Args: []string{"a", "-idq", "a.rar", "f"}, Step: applettest.AfterRename, Files: files("f", text), Left: []string{"a.rar"}}},
		{"zip", applettest.SignalCase{
			Cmd: zip.Zip, Args: []string{"-q", "a.zip", "f"}, Step: applettest.AfterRename,
			Files: map[string]string{"f": text, "a.zip": old}, Changed: []string{"a.zip"},
		}},
		{"dos2unix", applettest.SignalCase{Cmd: dos2unix.Dos2unix, Args: []string{"-q", "f"}, Step: applettest.AfterRename, Files: files("f", "a\r\n"), Changed: []string{"f"}}},
		{"patch", applettest.SignalCase{Cmd: patch.Patch, Args: []string{"-s"}, Stdin: diff, Step: applettest.AfterRename, Files: files("f", "a\n"), Changed: []string{"f"}}},
		{"tic", applettest.SignalCase{Cmd: tic.Tic, Args: []string{"-o", ".", "f"}, Step: applettest.AfterRename, Files: files("f", "a|b c, am,\n"), Left: []string{"[a6]*", "a"}}},
		// The output is whole, and the input goes next.
		{"bzip2", applettest.SignalCase{Cmd: bzip2.Bzip2, Args: []string{"f"}, Step: applettest.BeforeRemove, Pattern: "f", Files: files("f", text), Left: []string{"f.bz2"}}},
		{"gzip", applettest.SignalCase{Cmd: gzip.Gzip, Args: []string{"f"}, Step: applettest.BeforeRemove, Pattern: "f", Files: files("f", text), Left: []string{"f.gz"}}},
		{"xz", applettest.SignalCase{Cmd: xz.Xz, Args: []string{"f"}, Step: applettest.BeforeRemove, Pattern: "f", Files: files("f", text), Left: []string{"f.xz"}}},
		{"lzip", applettest.SignalCase{Cmd: lzip.Lzip, Args: []string{"f"}, Step: applettest.BeforeRemove, Pattern: "f", Files: files("f", text), Left: []string{"f.lz"}}},
		{"compress", applettest.SignalCase{Cmd: compress.Compress, Args: []string{"f"}, Step: applettest.BeforeRemove, Pattern: "f", Files: files("f", text), Left: []string{"f.Z"}}},
		{"zstd --rm", applettest.SignalCase{Cmd: zstd.Zstd, Args: []string{"-q", "--rm", "f"}, Step: applettest.BeforeRemove, Pattern: "f", Files: files("f", text), Left: []string{"f.zst"}}},
		// ar copies the new archive over the old one, which is cut then.
		{"ar", applettest.SignalCase{
			Cmd: ar.Ar, Args: []string{"rc", "a.a", "f"}, Step: applettest.AfterWrite, Pattern: "a.a",
			Files: map[string]string{"f": text, "a.a": "!<arch>\n"}, Changed: []string{"a.a"}, Left: []string{"st*"},
		}},
		// The reference leaves these files.
		{"csplit -k", applettest.SignalCase{Cmd: csplit.Csplit, Args: []string{"-s", "-k", "f", "3"}, Step: applettest.AfterWrite, Files: files("f", text), Left: []string{"xx00"}}},
		{"zstd", applettest.SignalCase{Cmd: zstd.Zstd, Args: []string{"-q", "f"}, Step: applettest.AfterWrite, Signals: terms, Files: files("f", text), Left: []string{"f.zst"}}},
		{"lz4", applettest.SignalCase{Cmd: lz4.Lz4, Args: []string{"-q", "f", "f.lz4"}, Step: applettest.AfterWrite, Files: files("f", text), Left: []string{"f.lz4"}}},
		{"brotli", applettest.SignalCase{Cmd: brotli.Brotli, Args: []string{"f"}, Step: applettest.AfterWrite, Files: files("f", text), Left: []string{"f.br"}}},
	} {
		t.Run(c.name, c.Run)
	}
}

// TestBrokenPipeRemoves checks the temporary files of an applet that writes to
// a pipe with no reader. SIGPIPE ends the applet, and the files are gone.
func TestBrokenPipeRemoves(t *testing.T) {
	applettest.SignalCase{
		Cmd: sort.Sort, Args: []string{"-S", "1k", "-T", ".", "f"}, Step: applettest.Never, Broken: true,
		Files: files("f", strings.Repeat(text, 100)),
	}.Run(t)
}
