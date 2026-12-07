//go:build !tinygo || noasm

package file

import (
	"encoding/base64"
	"testing"

	"github.com/xo/hail/vfs"
)

// TestZstd holds what file 5.48 printed for -z on zstd data. TinyGo
// builds the decoder only with the tag noasm, so the case is not a golden
// one.
func TestZstd(t *testing.T) {
	mem := vfs.NewMem()
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := base64.StdEncoding.DecodeString("KLUv/QRYMQAAaGVsbG8KU4i9kQ==")
	if err != nil {
		t.Fatal(err)
	}
	write(t, mem, "w/x.zst", string(data), 0o644)
	const want = "x.zst: ASCII text (Zstandard compressed data (v0.8+), Dictionary ID: None)\n"
	out, errOut, st := runIn(t, mem, nil, "-z", "x.zst")
	if out != want || errOut != "" || st != 0 {
		t.Errorf("got %q, %q, %d; want %q", out, errOut, st, want)
	}
}
