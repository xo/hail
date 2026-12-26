package server

import (
	"math/rand/v2"
	"testing"
)

// TestDamage checks that the damage of a window has each cell that it was given,
// and that it stays a short list of areas in the window.
func TestDamage(t *testing.T) {
	t.Parallel()
	const width, height = 60, 25
	for seed := range uint64(300) {
		r := rand.New(rand.NewPCG(seed, 0)) //nolint:gosec // a test repeats its numbers
		w := &window{width: width, height: height}
		var want [height][width]bool
		text := false
		for range r.IntN(60) {
			a := area{r.IntN(80) - 10, r.IntN(40) - 8, r.IntN(12) - 1, r.IntN(5) - 1}
			scroll := r.IntN(3) > 0
			w.addDamage(a, scroll)
			for y := max(a.y, 0); y < min(a.y+a.height, height); y++ {
				for x := max(a.x, 0); x < min(a.x+a.width, width); x++ {
					want[y][x] = true
					text = text || !scroll
				}
			}
		}
		if n := len(w.redraw.damage); n > damageMax {
			t.Errorf("seed %d: %d areas", seed, n)
		}
		all := true
		for _, d := range w.redraw.damage {
			if d.x < 0 || d.y < 0 || d.x+d.width > width || d.y+d.height > height || d.isEmpty() {
				t.Fatalf("seed %d: the area %+v is not in the window", seed, d)
			}
			all = all && d.scroll
			for y := d.y; y < d.y+d.height; y++ {
				for x := d.x; x < d.x+d.width; x++ {
					want[y][x] = false
				}
			}
		}
		if text && all {
			t.Errorf("seed %d: the damage of text became one of images", seed)
		}
		for y := range want {
			for x := range want[y] {
				if want[y][x] {
					t.Fatalf("seed %d: the cell %d,%d is lost", seed, x, y)
				}
			}
		}
		if w.clearDamage(); w.hasDamage() {
			t.Fatal("the damage stays")
		}
	}
}
