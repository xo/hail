package applet

import (
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

// TestIfMediaReqSize checks ifMediaReq against the size that the number
// of the request SIOCGIFMEDIA holds.
func TestIfMediaReqSize(t *testing.T) {
	if got, want := unsafe.Sizeof(ifMediaReq{}), uintptr(unix.SIOCGIFMEDIA>>16&0x1fff); got != want {
		t.Errorf("ifMediaReq has %d bytes, SIOCGIFMEDIA %d", got, want)
	}
}
