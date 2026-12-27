package winprio

import "testing"

func TestClass(t *testing.T) {
	for nice, want := range map[int]uint32{-60: 0x80, -20: 0x80, -19: 0x80, -11: 0x80, -10: 0x8000, -1: 0x8000, 0: 0x20, 1: 0x4000, 14: 0x4000, 15: 0x40, 19: 0x40, 59: 0x40} {
		if got := Class(nice); got != want {
			t.Errorf("nice %d: got the class %#x, want %#x", nice, got, want)
		}
	}
}

func TestOf(t *testing.T) {
	// Another program can have the class of real time.
	for number, want := range map[uint32]int{0x100: -20, 0x80: -15, 0x8000: -5, 0x20: 0, 0x4000: 10, 0x40: 19, 0: 0} {
		if got := OfClass(number); got != want {
			t.Errorf("class %#x: got %d, want %d", number, got, want)
		}
	}
	for priority, want := range map[int]int{24: -20, 13: -15, 11: -5, 8: 0, 9: 0, 6: 10, 4: 19, 0: 19} {
		if got := OfBase(priority); got != want {
			t.Errorf("base priority %d: got %d, want %d", priority, got, want)
		}
	}
}
