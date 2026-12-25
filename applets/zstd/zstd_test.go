package zstd

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of zstd, unzstd and zstdcat and compares the
// answers with zstd 1.6.0.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Zstd)
	applettest.Golden(t, Unzstd)
	applettest.Golden(t, Zstdcat)
}

// TestRoundTrip checks that zstd 1.6.0 decompresses what the applet
// compresses, and the other way, for each way to compress and each format
// (D63).
func TestRoundTrip(t *testing.T) {
	version, _, _ := applettest.Reference(t, nil, "zstd", "-vV")
	_, list, _ := strings.Cut(string(version), "supports: ")
	list, _, _ = strings.Cut(list, "\n")
	supported := strings.Fields(strings.ReplaceAll(list, ",", " "))
	for _, flags := range [][]string{
		{"-1"},
		{"-3", "--no-check"},
		{"-9", "--no-content-size"},
		{"-19"},
		{"--ultra", "-22"},
		{"--fast=5"},
		{"--long", "-T2"},
		{"--long=20", "-B1M"},
		{"--zstd=wlog=10"},
		{"--format=gzip"},
		{"--format=gzip", "-9"},
		{"--format=xz", "-6"},
		{"--format=lzma", "-6"},
		{"--format=lz4"},
		{"--format=lz4", "-9"},
	} {
		// The zstd of FreeBSD is built without the other formats, and the
		// zstd of Ubuntu without xz and lzma.
		if f, ok := strings.CutPrefix(flags[0], "--format="); ok && !slices.Contains(supported, f) {
			continue
		}
		pack := append([]string{"zstd", "-qc"}, flags...)
		applettest.RoundTrip(t, Zstd, applettest.Codec{
			Compress:      pack,
			Decompress:    []string{"zstd", "-qdc"},
			RefCompress:   pack,
			RefDecompress: []string{"zstd", "-qdc"},
		}, applettest.Inputs(300_000))
	}
}

// TestLargeRoundTrip does the round trip with more data than the window.
func TestLargeRoundTrip(t *testing.T) {
	if testing.Short() {
		t.Skip("it compresses 9 MB")
	}
	line := []byte("the quick brown fox jumps over the lazy dog\n")
	data := bytes.Repeat(line, 9<<20/len(line))
	for i := 0; i < len(data); i += 1 << 10 {
		binary.LittleEndian.PutUint32(data[i:], uint32(i)*2654435761)
	}
	for _, flag := range []string{"-1", "-3", "--zstd=wlog=17"} {
		applettest.RoundTrip(t, Zstd, applettest.Codec{
			Compress:      []string{"zstd", "-qc", flag},
			Decompress:    []string{"zstd", "-qdc"},
			RefCompress:   []string{"zstd", "-qc", flag},
			RefDecompress: []string{"zstd", "-qdc"},
		}, [][]byte{data})
	}
}

// mustRun runs the applet zstd, which must succeed, and returns its output.
func mustRun(t *testing.T, stdin []byte, files []applettest.File, args ...string) []byte {
	t.Helper()
	a, err := applettest.Run(Zstd, &applettest.Case{Name: "run", Args: args, Stdin: string(stdin), Files: files})
	if err != nil {
		t.Fatal(err)
	}
	if a.Status != 0 {
		t.Fatalf("%q gives the status %d and %q", args, a.Status, a.Stderr)
	}
	return []byte(a.Stdout)
}

// records returns n short texts that have much in common.
func records(n int) [][]byte {
	var out [][]byte
	for i := range n {
		x := uint32(i) * 2654435761
		out = append(out, fmt.Appendf(nil,
			`{"id": %d, "name": "user %d", "mail": "user%d@example.com", "groups": ["staff", "group %d"], "active": %t}`+"\n",
			i, x%977, x%977, x%13, x%2 == 0))
	}
	return out
}

// TestDictionary does the round trip with a dictionary of plain content and
// with one that zstd trains, which has an ID and tables.
func TestDictionary(t *testing.T) {
	dir := t.TempDir()
	samples := records(2000)
	train := []string{"zstd", "-q", "--train", "-o", filepath.Join(dir, "trained"), "--maxdict=4096"}
	for i, s := range samples {
		p := filepath.Join(dir, fmt.Sprintf("s%d", i))
		if err := os.WriteFile(p, s, 0o600); err != nil {
			t.Fatal(err)
		}
		train = append(train, p)
	}
	if _, text, status := applettest.Reference(t, nil, train...); status != 0 {
		t.Fatalf("zstd --train gives the status %d and %q", status, text)
	}
	if err := os.WriteFile(filepath.Join(dir, "plain"), bytes.Join(samples[:40], nil), 0o600); err != nil {
		t.Fatal(err)
	}
	in := records(2003)[2002]
	for _, name := range []string{"plain", "trained"} {
		path := filepath.Join(dir, name)
		dict, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		files := []applettest.File{{Path: "dict", Data: string(dict)}}
		without := len(mustRun(t, in, nil, "zstd", "-qc"))
		for _, level := range []string{"-1", "-3", "-9", "-19"} {
			packed := mustRun(t, in, files, "zstd", "-qc", level, "-D", "dict")
			if len(packed) >= without {
				t.Errorf("%s %s: the applet gives %d bytes, and %d without the dictionary", name, level, len(packed), without)
			}
			if got, text, status := applettest.Reference(t, packed, "zstd", "-qdc", "-D", path); status != 0 || !bytes.Equal(got, in) {
				t.Errorf("%s %s: zstd gives %q, the status %d and %q", name, level, got, status, text)
			}
			packed, _, _ = applettest.Reference(t, in, "zstd", "-qc", level, "-D", path)
			if got := mustRun(t, packed, files, "zstd", "-qdc", "-D", "dict"); !bytes.Equal(got, in) {
				t.Errorf("%s %s: the applet gives %q", name, level, got)
			}
		}
	}
}

// TestPatch does the round trip of --patch-from, with files that are larger
// than the window of the level.
func TestPatch(t *testing.T) {
	old := applettest.Inputs(3_000_000)[3]
	in := slices.Concat(old[1_000_000:], []byte("new"), old[:1_000_000])
	dir := t.TempDir()
	for name, data := range map[string][]byte{"old": old, "new": in} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	files := []applettest.File{{Path: "old", Data: string(old)}, {Path: "new", Data: string(in)}}
	from := "--patch-from=" + filepath.Join(dir, "old")
	packed := mustRun(t, nil, files, "zstd", "-qc", "--patch-from=old", "new")
	if len(packed) > len(in)/20 {
		t.Errorf("the patch has %d bytes, so it does not use the old file", len(packed))
	}
	if got, text, status := applettest.Reference(t, packed, "zstd", "-qdc", from); status != 0 || !bytes.Equal(got, in) {
		t.Errorf("zstd gives %d bytes, the status %d and %q", len(got), status, text)
	}
	packed, _, _ = applettest.Reference(t, nil, "zstd", "-qc", from, filepath.Join(dir, "new"))
	if got := mustRun(t, packed, files[:1], "zstd", "-qdc", "--patch-from=old"); !bytes.Equal(got, in) {
		t.Errorf("the applet gives %d bytes, want %d", len(got), len(in))
	}
}

// TestDamaged checks that each cut and each changed byte of a frame gives a
// message and the status 1, or the right data.
func TestDamaged(t *testing.T) {
	in := bytes.Join(records(30), nil)
	for _, format := range []string{"zstd", "gzip", "xz", "lzma", "lz4"} {
		packed := mustRun(t, in, nil, "zstd", "-qc", "--format="+format)
		check := func(what string, data []byte) {
			t.Helper()
			a, err := applettest.Run(Zstd, &applettest.Case{Name: what, Args: []string{"zstd", "-qdc"}, Stdin: string(data)})
			if err != nil {
				t.Fatalf("%s: %s: %v", format, what, err)
			}
			good := a.Status == 0 && a.Stdout == string(in)
			bad := a.Status == 1 && a.Stderr != ""
			if !good && !bad {
				t.Errorf("%s: %s gives the status %d, %d bytes and %q", format, what, a.Status, len(a.Stdout), a.Stderr)
			}
		}
		for i := 0; i < len(packed); i += 1 + len(packed)/200 {
			check(fmt.Sprintf("a cut at %d", i), packed[:i])
			// The format lzma has no checksum of the data.
			if format != "lzma" {
				data := bytes.Clone(packed)
				data[i] ^= 0x55
				check(fmt.Sprintf("a changed byte at %d", i), data)
			}
		}
	}
}

// TestCutLarge checks that the applet writes the blocks before a cut, as
// zstd does.
func TestCutLarge(t *testing.T) {
	in := bytes.Join(records(20_000), nil)
	packed := mustRun(t, in, nil, "zstd", "-qc")
	data := packed[:len(packed)/2]
	want, _, status := applettest.Reference(t, data, "zstd", "-qdc")
	a, err := applettest.Run(Zstd, &applettest.Case{Name: "cut", Args: []string{"zstd", "-qdc"}, Stdin: string(data)})
	if err != nil {
		t.Fatal(err)
	}
	if a.Status != status || a.Stdout != string(want) {
		t.Errorf("the applet gives %d bytes and the status %d, want %d bytes and %d", len(a.Stdout), a.Status, len(want), status)
	}
}

// allocated returns the number of bytes that f allocates in all.
func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// TestMemory checks that damaged and hostile input does not make the applet
// allocate more than the limit of the window, and a fixed amount.
func TestMemory(t *testing.T) {
	const window = 1 << 20
	frame := func(descriptor string, blocks string) string {
		return "\x28\xb5\x2f\xfd" + descriptor + blocks
	}
	// 0x50 is a window of 1 MiB, and \x01 starts an empty last block.
	small := frame("\x00\x50", "\x01\x00\x00")
	for _, test := range []struct {
		name, data string
		status     int
		stderr     string
	}{
		{"a window of 2 GB", frame("\x00\xa8", "\x01\x00\x00"), 1, "Window size larger than maximum : 2147483648 > 1048576"},
		{"a size of 1 TB as the window", frame("\xe0\x00\x00\x00\x00\x00\x01\x00\x00", "\x01\x00\x00"), 1, "Window log larger than"},
		{"a size of 1 TB that is wrong", frame("\xc0\x50\x00\x00\x00\x00\x00\x01\x00\x00", "\x01\x00\x00"), 1, "Data corruption detected"},
		{"a skippable frame of 4 GB", "\x50\x2a\x4d\x18\xff\xff\xff\xff", 1, "premature end"},
		{"many frames", strings.Repeat(small, 2000), 0, ""},
		{"xz with a large dictionary", "\xfd7zXZ\x00\x00\x01\x69\x22\xde\x36\x02\x00\x21\x01\x28\x00\x00\x00\xe6\xa0\x11\xb3", 1, "Memory needed by xz/lzma"},
		{"lzma with a large dictionary", "\x5d\x00\x00\x00\xf0\xff\xff\xff\xff\xff\xff\xff\xff\x00\x00\x00\x00\x00", 1, "Memory needed by xz/lzma"},
	} {
		var a *applettest.Answer
		n := allocated(func() {
			var err error
			a, err = applettest.Run(Zstd, &applettest.Case{Name: test.name, Args: []string{"zstd", "-qdc", "--memory=1MiB"}, Stdin: test.data})
			if err != nil {
				t.Fatal(err)
			}
		})
		if a.Status != test.status || !strings.Contains(a.Stderr, test.stderr) {
			t.Errorf("%s gives the status %d and %q, want %d and %q", test.name, a.Status, a.Stderr, test.status, test.stderr)
		}
		if limit := uint64(8*window + 1000*len(test.data)); n > limit {
			t.Errorf("%s makes the applet allocate %d bytes, want at most %d", test.name, n, limit)
		}
	}
}

// TestOwnWords checks the answers that differ from those of zstd: the help,
// the version, a bad command line, and what the applet does not do.
func TestOwnWords(t *testing.T) {
	const line = "*** Zstandard CLI (64-bit) v1.6.0, by Yann Collet ***\n"
	for _, test := range []struct {
		args           string
		stdout, stderr string
		status         int
	}{
		{"zstd --help", "--decompress", "", 0},
		{"zstd --version", line, "", 0},
		{"unzstd -V", line, "", 0},
		{"zstd -y", "", "Incorrect parameter: -y \n", 1},
		{"zstd --bes", "", "Incorrect parameter: --bes \n", 1},
		{"zstd -b a", "", "zstd: the benchmark (-b) is not supported\n", 1},
		{"zstd --train a", "", "zstd: the training of a dictionary (--train) is not supported\n", 1},
		{"zstd --trace t a", "", "zstd: the flag --trace is not supported\n", 1},
		{"zstd --show-default-cparams a", "", "zstd: the flag --show-default-cparams is not supported\n", 1},
		{"zstd -vv a", "", "Decompression will require 7 B of memory\n", 0},
		{"zstd --max a", "", "a.zst) \n", 0},
	} {
		cmd := Zstd
		if strings.HasPrefix(test.args, "unzstd") {
			cmd = Unzstd
		}
		a, err := applettest.Run(cmd, &applettest.Case{
			Name: test.args, Args: strings.Fields(test.args), Files: []applettest.File{{Path: "a", Data: "a line\n"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if a.Status != test.status || !strings.Contains(a.Stdout, test.stdout) || !strings.Contains(a.Stderr, test.stderr) {
			t.Errorf("%s gives the status %d, %q and %q, want %d, %q and %q",
				test.args, a.Status, a.Stdout, a.Stderr, test.status, test.stdout, test.stderr)
		}
	}
}

// TestHeader checks that parseHeader reads what append writes.
func TestHeader(t *testing.T) {
	for _, h := range []header{
		{window: 1 << 10},
		{window: 1<<20 + 3<<17, sum: true, dictID: 200},
		{window: 1 << 31, size: 5, hasSize: true, dictID: 60_000},
		{window: 0, single: true, hasSize: true},
		{window: 255, size: 255, single: true, hasSize: true},
		{window: 256, size: 256, single: true, hasSize: true, dictID: 1 << 20},
		{window: 1<<16 + 256, size: 1<<16 + 256, single: true, hasSize: true},
		{window: 1 << 20, size: 1 << 40, hasSize: true},
	} {
		if h.window > 1<<maxWindowLog {
			continue
		}
		b := h.append(nil)
		h.length = len(b)
		got, err := parseHeader(b)
		if err != nil || got != h {
			t.Errorf("% x reads as %+v, %v, want %+v", b, got, err, h)
		}
		for i := range b {
			if _, err := parseHeader(b[:i]); !errors.Is(err, errEnd) {
				t.Errorf("% x gives %v, want %v", b[:i], err, errEnd)
			}
		}
	}
}

// FuzzHeader checks the reader of the header and of one frame. A header
// that it reads must read the same after append.
func FuzzHeader(f *testing.F) {
	f.Add([]byte("\x28\xb5\x2f\xfd\x24\x06\x31\x00\x00hello\nS\x88\xbd\x91"))
	f.Add([]byte("\x28\xb5\x2f\xfd\x00\x58\x31\x00\x00hello\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		h, err := parseHeader(data)
		if err != nil {
			return
		}
		b := h.append(nil)
		again, err := parseHeader(b)
		if err != nil {
			t.Fatalf("% x gives %v after append", data, err)
		}
		// append can choose a shorter form.
		again.length = h.length
		if again != h {
			t.Fatalf("% x reads as %+v and then as %+v", data, h, again)
		}
		var r frameReader
		if err := r.start(bufio.NewReader(bytes.NewReader(data)), h, 0); err != nil {
			t.Fatal(err)
		}
		n, err := io.Copy(io.Discard, &r)
		if n > int64(len(data)+maxHeader) {
			t.Fatalf("the frame has %d bytes, and the data %d", n, len(data))
		}
		if err != nil && r.err == nil {
			t.Fatalf("the reader lost the fault %v", err)
		}
	})
}

// FuzzFile decompresses and lists random bytes, after a frame or a magic
// number of each kind. The applet must end, and must not panic.
func FuzzFile(f *testing.F) {
	heads := []string{
		"", "\x28\xb5\x2f\xfd", "\x28\xb5\x2f\xfd\x24\x06\x31\x00\x00hello\nS\x88\xbd\x91",
		"\x50\x2a\x4d\x18", "\x1f\x8b\x08\x00", "\xfd7zXZ\x00", "\x5d\x00\x00\x10\x00", "\x04\x22\x4d\x18",
	}
	f.Add([]byte("\x24\x06\x31\x00\x00hello\nS\x88\xbd\x91"), uint8(1))
	f.Add([]byte("\x00\x50\x03\x40\x00x"), uint8(1))
	f.Add([]byte("\x03\x00\x00\x00abc"), uint8(3))
	for i, format := range []string{"zstd", "gzip", "xz", "lzma", "lz4"} {
		a, err := applettest.Run(Zstd, &applettest.Case{
			Name: format, Args: []string{"zstd", "-qc", "--format=" + format}, Stdin: string(bytes.Join(records(5), nil)),
		})
		if err != nil {
			f.Fatal(err)
		}
		head := []uint8{1, 4, 5, 6, 7}[i]
		f.Add([]byte(strings.TrimPrefix(a.Stdout, heads[head])), head)
	}
	f.Fuzz(func(t *testing.T, data []byte, head uint8) {
		// Four bytes can make a block of 128 KiB.
		if len(data) > 1<<12 {
			return
		}
		in := heads[int(head)%len(heads)] + string(data)
		for _, test := range []struct {
			cmd  *applet.Command
			args []string
		}{
			{Zstdcat, []string{"zstdcat", "--memory=8MiB"}},
			{Zstd, []string{"zstd", "-t", "--memory=8MiB", "c"}},
			{Zstd, []string{"zstd", "-lv", "c"}},
			{Zstd, []string{"zstd", "-l", "c"}},
		} {
			c := &applettest.Case{Name: "fuzz", Args: test.args, Stdin: in, Files: []applettest.File{{Path: "c", Data: in}}}
			if _, err := applettest.Run(test.cmd, c); err != nil {
				t.Error(err)
			}
		}
	})
}
