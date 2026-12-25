package sum

import (
	"bytes"
	"errors"
	"io/fs"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of each checksum command and compares the
// answers with GNU coreutils, and those of shasum with Digest::SHA.
func TestGolden(t *testing.T) {
	for _, cmd := range []*applet.Command{Md5sum, Sha1sum, Sha224sum, Sha256sum, Sha384sum, Sha512sum, B2sum, Sum, Cksum, Shasum} {
		t.Run(cmd.Name, func(t *testing.T) {
			applettest.Golden(t, cmd)
		})
	}
}

// TestEscape checks that a name with a carriage return escapes and comes
// back, which no case covers because YAML cannot hold such a name.
func TestEscape(t *testing.T) {
	for _, name := range []string{"plain", "b\\c", "n\nl", "r\rr", "\\\n\r"} {
		got, ok := unescape(escape(name))
		if !ok || got != name {
			t.Errorf("unescape(escape(%q)) = %q, %v", name, got, ok)
		}
	}
	if got := escape("r\rr"); got != `r\rr` {
		t.Errorf("escape = %q", got)
	}
	for _, bad := range []string{`a\`, `a\t`} {
		if _, ok := unescape(bad); ok {
			t.Errorf("unescape(%q) is ok", bad)
		}
	}
}

// TestCRC checks that the CRC of cksum, which takes 16 bytes at a time or
// goes through hash/crc32, gives the CRC of one byte at a time, for writes
// of every length.
func TestCRC(t *testing.T) {
	data := make([]byte, 100000)
	for i := range data {
		data[i] = byte(i*7 + i>>3)
	}
	table := newCRCTable()
	var want uint32
	for _, b := range data {
		want = want<<8 ^ table[0][byte(want>>24)^b]
	}
	for _, step := range []int{1, 2, 3, 7, 8, 15, 16, 17, 31, 63, 64, 65, 100, 1000, 32 << 10, 40000, len(data)} {
		h := &crcHash{table: table}
		for p := data; len(p) > 0; {
			k := min(step, len(p))
			h.Write(p[:k])
			p = p[k:]
		}
		if h.crc != want {
			t.Errorf("writes of %d bytes: CRC %08x, want %08x", step, h.crc, want)
		}
	}
}

// TestShasumHelp checks that -h and -v of shasum, which are texts of hail
// (D53), are the same as --help and --version.
func TestShasumHelp(t *testing.T) {
	for _, tt := range []struct {
		short, long, want string
	}{
		{"-h", "--help", "  -U, --UNIVERSAL "},
		{"-v", "--version", "6.04"},
	} {
		var out [2]string
		for i, arg := range []string{tt.short, tt.long} {
			a, err := applettest.Run(Shasum, &applettest.Case{Name: arg, Args: []string{"shasum", "-b", arg, "a"}})
			if err != nil {
				t.Fatal(err)
			}
			if a.Status != 0 || a.Stderr != "" {
				t.Errorf("%s: status %d, stderr %q", arg, a.Status, a.Stderr)
			}
			out[i] = a.Stdout
		}
		if out[0] != out[1] || !strings.Contains(out[0], tt.want) {
			t.Errorf("%s = %q\n%s = %q\nwant both with %q", tt.short, out[0], tt.long, out[1], tt.want)
		}
	}
}

// TestPerlStatus checks the status after an error on a file of checksums.
func TestPerlStatus(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want int
	}{
		{&fs.PathError{Op: "open", Path: "x", Err: fs.ErrNotExist}, 2},
		{&fs.PathError{Op: "open", Path: "x", Err: syscall.EACCES}, 13},
		{errors.New("other"), 255},
	} {
		if got := perlStatus(tt.err); got != tt.want {
			t.Errorf("perlStatus(%v) = %d, want %d", tt.err, got, tt.want)
		}
	}
}

// TestShasumWrites checks that the modes -U and -0 give the same digest for
// writes of every size.
func TestShasumWrites(t *testing.T) {
	var data []byte
	for i := range 3000 {
		data = append(data, "01\r\n\rab"[i*i%7])
	}
	for _, mode := range []byte{modeUniversal, modeBits} {
		for _, a := range perlAlgos() {
			d := digest{a: a, bits: a.size, mode: mode}
			whole := d.newHash()
			whole.Write(data)
			want := whole.Sum(nil)
			if len(want) != a.size/8 {
				t.Fatalf("%s: %d bytes", a.name, len(want))
			}
			for _, step := range []int{1, 2, 3, 7, 511, 512, 513} {
				h := d.newHash()
				for p := data; len(p) > 0; {
					n := min(step, len(p))
					h.Write(p[:n])
					p = p[n:]
				}
				if got := h.Sum(nil); !bytes.Equal(got, want) {
					t.Errorf("mode %c, %s, writes of %d bytes: %x, want %x", mode, a.name, step, got, want)
				}
			}
		}
	}
}

// TestPerlNumber checks a number with "_" in the word of its flag. Perl
// writes a warning with a path of its own there, so no case covers it.
func TestPerlNumber(t *testing.T) {
	for _, tt := range []struct {
		args []string
		want int64
	}{
		{[]string{"-a2_56"}, 2},
		{[]string{"-a256_"}, 256},
		{[]string{"-a", "2_56"}, 256},
	} {
		var got int64
		_, problems := parsePerlArgs(tt.args, false, []perlFlag{
			{names: []string{"algorithm", "a"}, number: true, set: func(n int64) { got = n }},
		})
		if got != tt.want || len(problems) > 0 {
			t.Errorf("%q: %d and %q, want %d", tt.args, got, problems, tt.want)
		}
	}
}
