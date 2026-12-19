package bzip2

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of bzip2, bunzip2 and bzcat and compares the
// answers with bzip2 1.0.8.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Bzip2)
	applettest.Golden(t, Bunzip2)
	applettest.Golden(t, Bzcat)
}

// TestRoundTrip checks that bzip2 1.0.8 decompresses what the applet
// compresses, and the other way, at the smallest and the largest block
// size (D63). The input of 300 KB takes three blocks of -1.
func TestRoundTrip(t *testing.T) {
	for _, level := range []string{"-1", "-9"} {
		applettest.RoundTrip(t, Bzip2, applettest.Codec{
			Compress:      []string{"bzip2", "-c", level},
			Decompress:    []string{"bzip2", "-dc"},
			RefCompress:   []string{"bzip2", "-c", level},
			RefDecompress: []string{"bzip2", "-dc"},
		}, applettest.Inputs(300_000))
	}
}
