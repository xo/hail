// Package hostid is the applet hostid, which follows hostid of GNU
// coreutils (D47, D51). The identifier comes from the part System of the
// host. On Linux it reads /etc/hostid and /etc/hosts. hail reads no module of
// NSS, so where neither file gives an identifier, hostid prints 00000000,
// as gethostid of glibc does for a host name without an address. On macOS and
// the BSD systems the identifier is kern.hostid, and on Windows it is the
// start of the identifier that Windows gives the machine.
package hostid

import (
	"context"
	"errors"
	"fmt"

	"github.com/xo/hail/applet"
)

// Hostid is the applet hostid.
var Hostid = &applet.Command{Name: "hostid", Run: run}

// run runs hostid.
func run(_ context.Context, inv *applet.Invocation) applet.Result {
	operands, res, ok := inv.Parse(applet.Spec{
		Usage: "print the identifier of the host in hexadecimal",
	})
	if !ok {
		return res
	}
	if len(operands) > 0 {
		return inv.Usage(1, "extra operand %s", inv.Quote(operands[0]))
	}
	var id uint32
	if inv.Host.System == nil {
		inv.Errorf("%s", applet.ErrorText(errors.ErrUnsupported))
		return applet.Exit(1)
	}
	id, err := inv.Host.System.HostID()
	if err != nil && !errors.Is(err, applet.ErrNotFound) {
		inv.Errorf("%s", applet.ErrorText(err))
		return applet.Exit(1)
	}
	if _, err := fmt.Fprintf(inv.Stdout, "%08x\n", id); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}
