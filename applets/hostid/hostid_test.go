package hostid

import (
	"bytes"
	"context"
	"net/netip"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of hostid and compares the answers with GNU
// hostid. The identifier differs from host to host, so the cases cover the
// errors.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Hostid)
}

// TestID checks the format on a fixed host. GNU hostid printed a8c00501 on
// a host whose name has the address 192.168.1.5.
func TestID(t *testing.T) {
	id := applet.HostIDOf(netip.MustParseAddr("192.168.1.5"))
	var out bytes.Buffer
	inv := &applet.Invocation{
		Args: []string{"hostid"}, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
		Host: applet.Host{System: &applet.FixedSystem{ID: id}}, Applet: "hostid",
	}
	if res := Hostid.Run(context.Background(), inv); res.Status != 0 || out.String() != "a8c00501\n" {
		t.Errorf("got %q (%v)", out.String(), res)
	}
}
