package usbids

import (
	"strings"
	"testing"
	"time"
)

// TestRead reads a name of each part that lsusb uses.
func TestRead(t *testing.T) {
	l := Read()
	for keys, want := range map[string]string{
		"1d6b":       "Linux Foundation",
		"1d6b/0002":  "2.0 root hub",
		"C 03/01/01": "Keyboard",
		"AT 0101":    "USB Streaming",
		"HID 22":     "Report",
		"HCC 33":     "US",
		"VT 0201":    "Camera Sensor",
	} {
		if got := l.Name(strings.Split(keys, "/")...); got != want {
			t.Errorf("%s: got %q, want %q", keys, got, want)
		}
	}
	if _, err := time.Parse(time.DateOnly, Updated); err != nil || Version != strings.ReplaceAll(Updated, "-", ".") {
		t.Errorf("the version is %q, and the date is %q", Version, Updated)
	}
}
