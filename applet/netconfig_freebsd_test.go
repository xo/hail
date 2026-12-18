package applet

import (
	"reflect"
	"testing"
)

// TestFreeBSDIfMsghdrSize checks freebsdIfMsghdr against the size of
// struct if_msghdr of FreeBSD 11 and later, 168 bytes on every
// architecture.
func TestFreeBSDIfMsghdrSize(t *testing.T) {
	if got := reflect.TypeFor[freebsdIfMsghdr]().Size(); got != 168 {
		t.Errorf("freebsdIfMsghdr has %d bytes, want 168", got)
	}
}
