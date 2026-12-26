//go:build !tinygo && !js && !wasip1

package dnsclient

import (
	"encoding/binary"
	"fmt"
	"net/netip"
)

// SubnetText returns the text of the option CLIENT-SUBNET b.
func SubnetText(b []byte) (string, bool) {
	if len(b) < 4 {
		return "", false
	}
	family, source, scope := binary.BigEndian.Uint16(b), int(b[2]), int(b[3])
	var a netip.Addr
	switch rest := b[4:]; {
	case family == 0 && source == 0 && len(rest) == 0:
		return fmt.Sprintf("0/%d/%d", source, scope), true
	case family == 1 && source <= 32 && scope <= 32 && len(rest) == (source+7)/8:
		var ip [4]byte
		copy(ip[:], rest)
		a = netip.AddrFrom4(ip)
	case family == 2 && source <= 128 && scope <= 128 && len(rest) == (source+7)/8:
		var ip [16]byte
		copy(ip[:], rest)
		a = netip.AddrFrom16(ip)
	default:
		return "", false
	}
	return fmt.Sprintf("%s/%d/%d", a, source, scope), true
}
