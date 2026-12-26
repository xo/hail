package gpgv

import (
	"bytes"
	"fmt"
	"os"
	"testing"

	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/pgp/pgptest"
)

// TestSubpackets adds each type of subpacket with a content of several
// lengths to a signature on data, to a self signature, to a signature on the
// key and to one by another key. Whenever hail trusts something then, the
// reference must trust it too.
func TestSubpackets(t *testing.T) {
	needReference(t)
	dir := t.TempDir()
	sizes := []int{0, 5}
	if os.Getenv("HAIL_GPGV_RUNS") != "" {
		sizes = []int{0, 1, 3, 5, 25}
	}
	for typ := range byte(41) {
		for _, size := range sizes {
			for place := range 16 {
				if place >= 8 && typ != pgptest.SubCreated && typ != pgptest.SubIssuer && typ != pgptest.SubFingerprint {
					break
				}
				c := subpacketCase(typ, size, place)
				args := caseArgs(t, dir, c)
				got := runHail(t, dir, nil, args...)
				if len(good(got)) == 0 && got.status != 0 {
					continue
				}
				out, errs, status := applettest.Reference(t, nil, append([]string{"gpgv"}, args...)...)
				if bad := unsafe(got, answer{string(out), errs, status}); len(bad) > 0 {
					t.Errorf("%s: hail says %q, and the reference does not:\n%s", c.Name, bad, errs)
				}
			}
		}
	}
}

// subpacketCase returns a good file with one more subpacket of the type typ
// in one of 8 places. From the place 8 on, it replaces the time or the names
// of the key that the signature has.
func subpacketCase(typ byte, size, place int) pgptest.Case {
	const (
		created = 1577836800
		day     = 86400
		uid     = "Test <test@example.test>"
	)
	var (
		k, other = pgptest.NewKey("primary", created), pgptest.NewKey("other", created)
		text     = []byte("hello\n")
		sub      = []pgptest.Sub{{Type: typ, Data: bytes.Repeat([]byte{4}, size)}}
		at       pgptest.Sig
	)
	hashed := place%2 == 0
	if hashed {
		at.Hashed = sub
	} else {
		at.Unhashed = sub
	}
	at.Created = created
	if place >= 8 {
		at.NoTime = typ == pgptest.SubCreated
		at.NoIssuer = !at.NoTime
	}
	on := func(flags ...pgptest.Sub) pgptest.Sig {
		s := at
		s.Hashed = append(flags, s.Hashed...)
		return s
	}
	data := pgptest.Sig{Created: created + 14*day}
	ring := k.Block(uid, 3)
	switch place % 8 / 2 {
	case 0:
		at.Created = data.Created
		data = at
	case 1:
		ring = append(k.Public(), k.User(uid, on(pgptest.Flags(3)))...)
	case 2:
		s := on(pgptest.Flags(3))
		s.Type = 0x1f
		ring = append(append(k.Public(), k.Sign(s, k.Hashed())...), ring[len(k.Public()):]...)
	case 3:
		ring = append(ring, other.Certify(k, uid, at)...)
	}
	return pgptest.Case{
		Name: fmt.Sprintf("type %d, %d bytes, place %d, hashed %t", typ, size, place, hashed),
		Ring: ring, Sig: k.Sign(data, text), Msg: text,
	}
}
