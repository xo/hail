package sum

import (
	"testing"

	"github.com/xo/hail/applet"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of each checksum command and compares the
// answers with GNU coreutils.
func TestGolden(t *testing.T) {
	for _, cmd := range []*applet.Command{Md5sum, Sha1sum, Sha224sum, Sha256sum, Sha384sum, Sha512sum, B2sum, Sum, Cksum} {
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
