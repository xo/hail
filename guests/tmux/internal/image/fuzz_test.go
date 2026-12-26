package image

import (
	"runtime"
	"testing"
)

// The limits of the options for a fuzz target. The memory that one input takes
// must stay near them.
const (
	fuzzSize = 1 << 20
	// fuzzMemory is for the pixels, a few copies of them, the grid and the
	// tables of an output.
	fuzzMemory = 48 << 20
)

// allocated fails the test when f takes more memory than size.
func allocated(t *testing.T, size uint64, f func()) {
	t.Helper()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	if n := after.TotalAlloc - before.TotalAlloc; n > size {
		t.Errorf("one input took %d bytes, more than %d", n, size)
	}
}

func FuzzPNG(f *testing.F) {
	for i := range uint64(30) {
		r := newSource(i)
		f.Add(r.png(1+r.IntN(9), 1+r.IntN(9), 20))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		allocated(t, fuzzMemory, func() {
			p, w, h := decodePNG(data, fuzzSize, false, 0)
			if p != nil && (uint64(len(p)) != uint64(w)*uint64(h)*4 || len(p) > fuzzSize) {
				t.Errorf("%d bytes for %d times %d pixels", len(p), w, h)
			}
		})
	})
}

// newFuzzDriver returns a driver with a small screen, a terminal for Kitty and
// one for SIXEL.
func newFuzzDriver() *driver {
	d := newDriver()
	for _, l := range []string{"new 20 8 10", "opt 1048576 20 4194304", "tty 0 1 256 4 8", "tty 1 2 256 4 8"} {
		d.run(l)
	}
	return d
}

// finish draws what is there, and checks that nothing stays behind.
func (d *driver) finish(t *testing.T) {
	t.Helper()
	d.out.Reset()
	if s := d.store; s.size > uint64(s.Limits.TotalSize) || int64(len(s.images)) > s.Limits.TotalCount {
		t.Errorf("%d images with %d bytes are over the limits", len(s.images), s.size)
	}
	for _, o := range d.outputs {
		o.Start(0, 0, 20, 8)
		for y := range 8 {
			o.DrawLine(d.grid, 0, d.grid.HSize+y, 20, 0, y)
		}
		o.Flush()
		o.Finish()
	}
	d.reset()
	if n := len(d.store.images); n != 0 || d.store.size != 0 {
		t.Errorf("%d images with %d bytes stay behind", n, d.store.size)
	}
}

func FuzzSIXEL(f *testing.F) {
	for i := range uint64(30) {
		r := newSource(i)
		f.Add(r.sixel(1+r.IntN(40), 1+r.IntN(40)), 0)
		f.Add(r.hostileSIXEL(), 1)
	}
	f.Fuzz(func(t *testing.T, data []byte, background int) {
		allocated(t, fuzzMemory, func() {
			d := newFuzzDriver()
			d.store.WriteSIXEL(d, data, background, CellSize{}, testBG)
			d.finish(t)
		})
	})
}

func FuzzKitty(f *testing.F) {
	for i := range uint64(30) {
		r := newSource(i)
		first := append([][]byte{r.hostileKitty()}, r.kittyUpload(1+r.IntN(20), 1+r.IntN(20), "a=T,i=1"+r.kittyPlace())...)
		f.Add(first[0], first[1], []byte("Ga=p,i=1"+r.kittyPlace()))
		f.Add(first[1], first[len(first)-1], r.hostileKitty())
	}
	f.Fuzz(func(t *testing.T, a, b, c []byte) {
		allocated(t, fuzzMemory, func() {
			d := newFuzzDriver()
			in := d.store.NewInput()
			for _, data := range [][]byte{a, b, c} {
				in.Parse(d, data, CellSize{}, testBG)
			}
			in.Close()
			d.finish(t)
		})
	})
}
