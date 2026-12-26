package pgp_test

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/applets/internal/pgp"
	"github.com/xo/hail/applets/internal/pgp/pgptest"
)

// maxParts bounds the loops of the tests, which must end also when a reader
// never does.
const maxParts = 1 << 20

// packets reads all packets of r, and returns how many there are and how many
// bytes they hold. It parses each signature and each key.
func packets(t testing.TB, r *pgp.Reader) (n, size int, err error) {
	t.Helper()
	for range maxParts {
		p, err := r.Next()
		if err != nil {
			return n, size, err
		}
		b, err := p.Bytes(pgp.MaxSignature)
		if err != nil {
			return n, size, err
		}
		n, size = n+1, size+len(b)
		switch p.Tag {
		case pgp.TagSignature:
			if s, err := pgp.ParseSignature(b); err == nil {
				s.Issuer()
				s.Embedded()
				s.ID()
			}
		case pgp.TagPublicKey, pgp.TagPublicSubkey:
			if k, err := pgp.ParseKey(b); err == nil {
				k.Name()
				k.CanSign()
			}
		}
	}
	t.Fatal("the reader of packets does not end")
	return 0, 0, nil
}

// ring reads all blocks of r.
func ring(t testing.TB, r *pgp.Ring) (n int, err error) {
	t.Helper()
	for range maxParts {
		if _, err := r.Next(); err != nil {
			return n, err
		}
		n++
	}
	t.Fatal("the reader of a keyring does not end")
	return 0, nil
}

// read returns the file name of the test data of the applet gpgv.
func read(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "gpgv", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestLengths reads a packet with each form of a length.
func TestLengths(t *testing.T) {
	body := bytes.Repeat([]byte("x"), 1000)
	for _, tt := range []struct {
		name string
		head []byte
		n    int
	}{
		{"new, one byte", []byte{0xcb, 100}, 100},
		{"new, two bytes", []byte{0xcb, 192, 8}, 200},
		{"new, five bytes", []byte{0xcb, 255, 0, 0, 3, 0xe8}, 1000},
		{"old, one byte", []byte{0xac, 100}, 100},
		{"old, two bytes", []byte{0xad, 3, 0xe8}, 1000},
		{"old, four bytes", []byte{0xae, 0, 0, 3, 0xe8}, 1000},
		{"old, up to the end", []byte{0xaf}, 1000},
	} {
		in := append(bytes.Clone(tt.head), body[:tt.n]...)
		p, err := pgp.NewReader(bytes.NewReader(in)).Next()
		if err != nil {
			t.Errorf("%s: %v", tt.name, err)
			continue
		}
		if b, err := p.Bytes(1 << 20); err != nil || p.Tag != pgp.TagLiteral || len(b) != tt.n {
			t.Errorf("%s: tag %d, %d bytes, %v", tt.name, p.Tag, len(b), err)
		}
		if tt.name == "old, up to the end" {
			continue
		}
		// A packet that is cut is an error, and never a shorter packet.
		p, err = pgp.NewReader(bytes.NewReader(in[:len(in)-1])).Next()
		if err != nil {
			t.Errorf("%s: %v", tt.name, err)
			continue
		}
		if _, err := p.Bytes(1 << 20); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("%s, cut: %v", tt.name, err)
		}
	}
}

// TestMemory reads short files that claim to be large. A reader must not
// reserve memory for a length before it has the bytes.
func TestMemory(t *testing.T) {
	const most = 8 << 20
	keybox := bytes.Clone(read(t, "ring.kbx"))
	first := binary.BigEndian.Uint32(keybox)
	binary.BigEndian.PutUint32(keybox[first:], 0xfffffff0)
	key := pgptest.NewKey("key", pgptest.T0)
	subpacket := append(key.Body4(pgptest.Sig{Created: pgptest.T0})[:4], 0xff, 0xff)
	for _, tt := range []struct {
		name string
		run  func() error
	}{
		{"packet", func() error {
			_, _, err := packets(t, pgp.NewReader(bytes.NewReader([]byte{0xc2, 255, 0xff, 0xff, 0xff, 0xff, 4})))
			return err
		}},
		{"partial packet", func() error {
			_, _, err := packets(t, pgp.NewReader(bytes.NewReader([]byte{0xc2, 0xfe, 4})))
			return err
		}},
		{"subpackets", func() error { _, err := pgp.ParseSignature(subpacket); return err }},
		{"keyring", func() error {
			_, err := ring(t, pgp.NewRing(bytes.NewReader([]byte{0xc6, 255, 0xff, 0xff, 0xff, 0xff, 4})))
			return err
		}},
		{"keybox", func() error {
			k := pgp.NewKeybox(bytes.NewReader(keybox))
			for range maxParts {
				if _, err := k.Next(); err != nil {
					return err
				}
			}
			return nil
		}},
		{"armor", func() error {
			in := io.MultiReader(strings.NewReader("-----BEGIN PGP SIGNATURE-----\n\n"), io.LimitReader(letters{}, 64<<20))
			s, err := pgp.Open(in)
			if err != nil {
				return err
			}
			_, _, err = s.Next()
			return err
		}},
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		err := tt.run()
		runtime.ReadMemStats(&after)
		if err == nil || err == io.EOF {
			t.Errorf("%s: no error: %v", tt.name, err)
		}
		if n := after.TotalAlloc - before.TotalAlloc; n > most {
			t.Errorf("%s: the reader took %d bytes", tt.name, n)
		}
	}
}

// letters is an endless line of the letter A.
type letters struct{}

// Read fills p.
func (letters) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'A'
	}
	return len(p), nil
}

// TestClone checks that each hash that hail has can be copied, and that the
// copy does not change the first one.
func TestClone(t *testing.T) {
	for id := range byte(20) {
		h, ok := pgp.NewHash(id)
		if !ok {
			continue
		}
		h.Write(bytes.Repeat([]byte("a"), 100))
		c := pgp.Clone(h)
		if !bytes.Equal(h.Sum(nil), c.Sum(nil)) {
			t.Errorf("%s: the copy gives another sum", pgp.HashName(id))
		}
		want := h.Sum(nil)
		c.Write([]byte("b"))
		if bytes.Equal(c.Sum(nil), want) || !bytes.Equal(h.Sum(nil), want) {
			t.Errorf("%s: the copy is not a hash of its own", pgp.HashName(id))
		}
	}
}

// TestKeyboxChecksum changes each byte of a keybox. The checksum of each blob
// finds every change, and a change outside of the blobs gives no other key.
func TestKeyboxChecksum(t *testing.T) {
	in := read(t, "ring.kbx")
	keys := func(b []byte) ([]string, error) {
		var out []string
		k := pgp.NewKeybox(bytes.NewReader(b))
		for range maxParts {
			blob, err := k.Next()
			if err != nil {
				return out, err
			}
			out = append(out, string(blob.Packets))
		}
		t.Fatal("the reader of a keybox does not end")
		return nil, nil
	}
	want, err := keys(in)
	if err != io.EOF || len(want) < 10 {
		t.Fatal(err)
	}
	for i := range in {
		b := bytes.Clone(in)
		b[i] ^= 0x10
		got, _ := keys(b)
		for _, k := range got {
			if !slices.Contains(want, k) {
				t.Errorf("byte %d changed: the keybox has another key", i)
			}
		}
	}
}

// addSeeds adds the files of the applet and the cases of pgptest to f.
func addSeeds(f *testing.F, part func(pgptest.Case) []byte, names ...string) {
	f.Helper()
	for _, n := range names {
		f.Add(read(f, n))
	}
	for _, c := range pgptest.Cases() {
		if b := part(c); len(b) < 4096 {
			f.Add(b)
		}
	}
}

// FuzzPackets reads packets, and the signatures and the keys in them.
func FuzzPackets(f *testing.F) {
	addSeeds(f, func(c pgptest.Case) []byte { return c.Sig }, "ring.gpg", "two.sig", "two.gpg")
	f.Fuzz(func(t *testing.T, in []byte) {
		n, size, err := packets(t, pgp.NewReader(bytes.NewReader(in)))
		if err == nil || n > len(in) || size > len(in) {
			t.Errorf("%d packets with %d bytes in %d bytes, %v", n, size, len(in), err)
		}
	})
}

// FuzzArmor reads a file in armor or as packets.
func FuzzArmor(f *testing.F) {
	addSeeds(f, func(c pgptest.Case) []byte { return c.Sig }, "ed.asc", "two.clr", "rsa.clr")
	f.Fuzz(func(t *testing.T, in []byte) {
		s, err := pgp.Open(bytes.NewReader(in))
		if err != nil {
			return
		}
		size := 0
		for range maxParts {
			p, c, err := s.Next()
			var b []byte
			switch {
			case err != nil:
				_ = s.Check()
				return
			case c != nil:
				b, err = io.ReadAll(c)
			default:
				b, err = p.Bytes(1 << 20)
			}
			// Each end of a line in the text has at most one byte more.
			if size += len(b); size > 2*len(in) {
				t.Fatalf("%d bytes from %d", size, len(in))
			}
			if err != nil {
				return
			}
		}
		t.Fatal("the reader of armor does not end")
	})
}

// FuzzRing reads a keyring.
func FuzzRing(f *testing.F) {
	addSeeds(f, func(c pgptest.Case) []byte { return c.Ring }, "ring.gpg", "revsub.gpg")
	f.Fuzz(func(t *testing.T, in []byte) {
		if n, err := ring(t, pgp.NewRing(bytes.NewReader(in))); err == nil || n > len(in) {
			t.Errorf("%d keys in %d bytes, %v", n, len(in), err)
		}
	})
}

// FuzzKeybox reads a keybox. The fuzzer cannot make a checksum, so a second
// run repairs those of the file first.
func FuzzKeybox(f *testing.F) {
	f.Add(read(f, "ring.kbx"))
	f.Fuzz(func(t *testing.T, in []byte) {
		for _, b := range [][]byte{in, repair(in)} {
			k := pgp.NewKeybox(bytes.NewReader(b))
			size := 0
			for n := range maxParts {
				blob, err := k.Next()
				if err != nil {
					break
				}
				if size += len(blob.Packets); size > len(b) || n == maxParts-1 {
					t.Fatalf("%d bytes of packets in %d bytes", size, len(b))
				}
				blob.Lists(make([]byte, 20))
				_, _ = ring(t, pgp.NewRing(bytes.NewReader(blob.Packets)))
			}
		}
	})
}

// repair returns the keybox in with a right checksum in each blob.
func repair(in []byte) []byte {
	in = bytes.Clone(in)
	for b := in; len(b) >= 4; {
		n := int(binary.BigEndian.Uint32(b))
		if n < 32 || n > len(b) {
			break
		}
		sum := sha1.Sum(b[:n-sha1.Size])
		copy(b[n-sha1.Size:], sum[:])
		b = b[n:]
	}
	return in
}
