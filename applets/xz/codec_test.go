package xz

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestCodec checks the functions that the applet zstd uses: Encode, and
// DecodeOne, which reads one stream and leaves the data after it.
func TestCodec(t *testing.T) {
	for _, alone := range []bool{false, true} {
		for i, in := range applettest.Inputs(100_000) {
			var packed, out bytes.Buffer
			if err := Encode(t.Context(), &packed, bytes.NewReader(in), alone, 6); err != nil {
				t.Fatal(err)
			}
			data := packed.Bytes()
			r := bufio.NewReader(io.MultiReader(bytes.NewReader(data), bytes.NewReader([]byte("rest"))))
			if err := DecodeOne(&out, r, alone, 1<<27); err != nil || !bytes.Equal(out.Bytes(), in) {
				t.Errorf("input %d, alone %t: got %d bytes and %v, want %d", i, alone, out.Len(), err, len(in))
			}
			if rest, _ := io.ReadAll(r); string(rest) != "rest" {
				t.Errorf("input %d, alone %t: the rest is %q", i, alone, rest)
			}
			if len(in) < 1000 {
				continue
			}
			for _, test := range []struct {
				name  string
				data  []byte
				limit uint64
				code  int
			}{
				{"a low limit", data, 1 << 20, FaultMemory},
				{"a cut", data[:len(data)/2], 1 << 27, FaultEnd},
			} {
				var f *Fault
				err := DecodeOne(io.Discard, bufio.NewReader(bytes.NewReader(test.data)), alone, test.limit)
				if !errors.As(err, &f) || f.Code != test.code {
					t.Errorf("input %d, alone %t: %s gives %v, want the code %d", i, alone, test.name, err, test.code)
				}
				if f != nil && f.Code == FaultMemory && f.Need <= test.limit {
					t.Errorf("input %d, alone %t: the need %d is not above the limit", i, alone, f.Need)
				}
			}
		}
	}
}
