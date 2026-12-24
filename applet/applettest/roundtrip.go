package applettest

import (
	"bytes"
	"context"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// Reference runs the program argv[0] of the system, which it finds on PATH,
// with stdin as its standard input, and returns its standard output, its
// standard error and its exit status. It skips t when the program is not
// on PATH, or when the system cannot start a program. Each run has a limit
// of one minute.
func Reference(t testing.TB, stdin []byte, argv ...string) ([]byte, string, int) {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	env := applet.Environ{"LC_ALL=C", "PATH=" + os.Getenv("PATH")}
	if runtime.GOOS == "windows" {
		// The OpenSSH of Windows ends with the status 255 without them.
		for _, name := range []string{"PROGRAMDATA", "SYSTEMROOT"} {
			env = append(env, name+"="+os.Getenv(name))
		}
	}
	inv := &applet.Invocation{
		Args: argv, Stdin: bytes.NewReader(stdin), Stdout: &stdout, Stderr: &stderr,
		FS: vfs.OS(), Dir: dir, Env: env,
		Umask: 0o22, Host: applet.SystemHost(), Runner: &applet.ProcessRunner{Umask: 0o22},
	}
	if _, err := inv.LookPath(argv[0]); err != nil {
		t.Skipf("%s is not on PATH: %v", argv[0], err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	res, err := inv.Runner.Run(ctx, inv, argv)
	if err != nil {
		t.Skipf("%q does not start: %v", argv, err)
	}
	return stdout.Bytes(), stderr.String(), res.Status
}

// Codec holds the command lines of a format of compression for
// [RoundTrip]. Each reads the standard input and writes the standard
// output.
type Codec struct {
	// Compress and Decompress run the applet, such as {"bzip2", "-c"}.
	Compress, Decompress []string
	// RefCompress and RefDecompress run the reference program, such as
	// {"bzip2", "-c"}. RefDecompress also reads the output of Compress.
	RefCompress, RefDecompress []string
}

// RoundTrip checks each direction of the round trip of D63 for each input
// of data. The reference decompresses what the applet cmd compresses, and
// the applet decompresses what the reference compresses, and each gives
// back the input. It skips t when the reference is not on PATH.
func RoundTrip(t *testing.T, cmd *applet.Command, c Codec, data [][]byte) {
	t.Helper()
	for i, in := range data {
		runApplet := func(args []string, stdin []byte) []byte {
			t.Helper()
			a, err := Run(cmd, &Case{Name: "round trip", Args: args, Stdin: string(stdin)})
			if err != nil {
				t.Fatal(err)
			}
			if a.Status != 0 || a.Stderr != "" {
				t.Fatalf("input %d: %q: status %d, %q", i, args, a.Status, a.Stderr)
			}
			return []byte(a.Stdout)
		}
		ref := func(args []string, stdin []byte) []byte {
			t.Helper()
			out, errText, status := Reference(t, stdin, args...)
			if status != 0 || errText != "" {
				t.Fatalf("input %d: %q: status %d, %q", i, args, status, errText)
			}
			return out
		}
		packed := runApplet(c.Compress, in)
		if got := ref(c.RefDecompress, packed); !bytes.Equal(got, in) {
			t.Errorf("input %d: %q of %q gives %d bytes, not the %d of the input", i, strings.Join(c.RefDecompress, " "), strings.Join(c.Compress, " "), len(got), len(in))
		}
		packed = ref(c.RefCompress, in)
		if got := runApplet(c.Decompress, packed); !bytes.Equal(got, in) {
			t.Errorf("input %d: %q of %q gives %d bytes, not the %d of the input", i, strings.Join(c.Decompress, " "), strings.Join(c.RefCompress, " "), len(got), len(in))
		}
	}
}

// Inputs returns inputs for [RoundTrip]: no data, a line, text that
// repeats, text that does not, and random bytes. size is the size of the
// three large ones. The bytes come from a fixed seed, so that each run
// tests the same data.
func Inputs(size int) [][]byte {
	rnd := make([]byte, size)
	x := uint32(2463534242)
	for i := range rnd {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		rnd[i] = byte(x)
	}
	const letters = "abcdefghijklmnopqrstuvwxyz \n"
	words := make([]byte, size)
	for i := range words {
		words[i] = letters[int(rnd[i])%len(letters)]
	}
	repeat := bytes.Repeat([]byte("the quick brown fox jumps over the lazy dog\n"), size/44+1)[:size]
	return [][]byte{nil, []byte("hello\n"), repeat, words, rnd}
}
