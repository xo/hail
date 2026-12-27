package pciids

import (
	"strings"
	"testing"
	"time"
)

// TestRead reads a name of each part that lspci uses.
func TestRead(t *testing.T) {
	l := Read()
	for keys, want := range map[string]string{
		"8086":                "Intel Corporation",
		"8086/1237":           "440FX - 82441FX PMC [Natoma]",
		"8086/1237/1af4 1100": "Qemu virtual machine",
		"C 02/00":             "Ethernet controller",
		"C 0c/03/30":          "XHCI",
	} {
		if got := l.Name(strings.Split(keys, "/")...); got != want {
			t.Errorf("%s: got %q, want %q", keys, got, want)
		}
	}
	if _, err := time.Parse(time.DateOnly, Updated); err != nil || Version != strings.ReplaceAll(Updated, "-", ".") {
		t.Errorf("the version is %q, and the date is %q", Version, Updated)
	}
}
