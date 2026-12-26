//go:build !tinygo && !js && !wasip1

package git

import (
	"bytes"
	"compress/zlib"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/go-git/go-billy/v6/memfs"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/cache"
	"github.com/go-git/go-git/v6/plumbing/storer"
	"github.com/go-git/go-git/v6/storage/filesystem"
)

// The types of the objects of a pack.
const (
	packBlob = 3
	packOfs  = 6
	packRef  = 7
)

// packEntry is one object of a pack that a test writes.
type packEntry struct {
	kind int
	// base is the hash of the base of a delta, or its distance.
	base string
	back int
	data string
	// size is the size that the entry gives, or 0 for the real one.
	size int
}

// pack writes the entries as a pack.
func pack(list []packEntry) []byte {
	var b bytes.Buffer
	b.WriteString("PACK")
	b.Write(binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, 2), uint32(len(list))))
	starts := make([]int, len(list))
	for i, e := range list {
		starts[i] = b.Len()
		n := len(e.data)
		if e.size != 0 {
			n = e.size
		}
		c := byte(e.kind<<4) | byte(n&15)
		for n >>= 4; n > 0; n >>= 7 {
			b.WriteByte(c | 128)
			c = byte(n & 127)
		}
		b.WriteByte(c)
		switch e.kind {
		case packRef:
			h := plumbing.NewHash(e.base)
			b.Write(h.Bytes())
		case packOfs:
			d := starts[i] - starts[i-e.back]
			o := []byte{byte(d & 127)}
			for d >>= 7; d > 0; d >>= 7 {
				d--
				o = append([]byte{128 | byte(d&127)}, o...)
			}
			b.Write(o)
		}
		z := zlib.NewWriter(&b)
		if _, err := io.WriteString(z, e.data); err != nil {
			panic(err)
		}
		if err := z.Close(); err != nil {
			panic(err)
		}
	}
	sum := sha1.Sum(b.Bytes())
	return append(b.Bytes(), sum[:]...)
}

// blob returns the hash of a file with the content s.
func blob(s string) string {
	sum := sha1.Sum(fmt.Appendf(nil, "blob %d\x00%s", len(s), s))
	return hex.EncodeToString(sum[:])
}

// add returns a delta that appends the short text s to a base of n bytes.
func add(n int, s string) string {
	size := func(n int) []byte { return binary.AppendUvarint(nil, uint64(n)) }
	d := append(size(n), size(n+len(s))...)
	d = append(d, 0x80|0x10|0x20, byte(n), byte(n>>8), byte(len(s)))
	return string(d) + s
}

// TestPack gives the writer of packs the forms that Git makes seldom, and
// packs that are wrong.
func TestPack(t *testing.T) {
	base := strings.Repeat("base ", 10)
	n := len(base)
	chain, want := []packEntry{{kind: packBlob, data: base}}, []string{base}
	for i := range 4200 {
		chain = append(chain, packEntry{kind: packOfs, back: 1, data: add(n+i, "x")})
	}
	want = append(want, base+strings.Repeat("x", 4200))
	good := pack([]packEntry{{kind: packBlob, data: base}})
	bad := bytes.Clone(good)
	bad[len(bad)-1]++
	for _, test := range []struct {
		name string
		data []byte
		want []string
		fail string
	}{
		{"a base after its deltas", pack([]packEntry{{kind: packRef, base: blob(base + "1"), data: add(n+1, "2")}, {kind: packRef, base: blob(base), data: add(n, "1")}, {kind: packBlob, data: base}}), []string{base, base + "1", base + "12"}, ""},
		{"two deltas on one base", pack([]packEntry{{kind: packBlob, data: base}, {kind: packOfs, back: 1, data: add(n, "1")}, {kind: packOfs, back: 2, data: add(n, "2")}, {kind: packOfs, back: 1, data: add(n+1, "3")}}), []string{base + "1", base + "2", base + "23"}, ""},
		{"an object twice", pack([]packEntry{{kind: packBlob, data: base}, {kind: packBlob, data: base}, {kind: packRef, base: blob(base), data: add(n, "1")}}), []string{base, base + "1"}, ""},
		{"a long chain", pack(chain), want, ""},
		{"text after the pack", append(bytes.Clone(good), "more"...), []string{base}, ""},
		{"no such base", pack([]packEntry{{kind: packBlob, data: base}, {kind: packRef, base: blob("other"), data: add(5, "1")}}), nil, "does not hold"},
		{"a wrong checksum", bad, nil, "checksum"},
		{"half a pack", good[:len(good)-25], nil, "malformed"},
		{"a wrong size", pack([]packEntry{{kind: packBlob, data: base}, {kind: packOfs, back: 1, data: add(n, "1"), size: 3}}), nil, "size"},
		{"a delta for another size", pack([]packEntry{{kind: packBlob, data: base}, {kind: packOfs, back: 1, data: add(n+1, "1")}}), nil, "delta"},
		{"no delta", pack([]packEntry{{kind: packBlob, data: base}, {kind: packOfs, back: 1, data: "\xff\xff\xff\xff"}}), nil, "delta"},
	} {
		t.Run(test.name, func(t *testing.T) {
			files := memfs.New()
			s := &packStore{Storage: filesystem.NewStorage(files, cache.NewObjectLRUDefault()), ctx: t.Context()}
			w, err := s.PackfileWriter()
			if err != nil {
				t.Fatal(err)
			}
			r, ok := w.(storer.PackReader)
			if !ok {
				t.Fatal("no PackReader")
			}
			_, err = r.ReadPack(bytes.NewReader(test.data))
			if cerr := w.Close(); err == nil {
				err = cerr
			}
			if test.fail != "" {
				if err == nil || !strings.Contains(err.Error(), test.fail) {
					t.Errorf("the error %v, want one with %q", err, test.fail)
				}
				if left, _ := files.ReadDir(packDir); len(left) != 0 {
					t.Errorf("%d files are left", len(left))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range test.want {
				o, err := s.EncodedObject(plumbing.BlobObject, plumbing.NewHash(blob(want)))
				if err != nil {
					t.Errorf("%.60q: %v", want, err)
					continue
				}
				rc, err := o.Reader()
				if err != nil {
					t.Fatal(err)
				}
				got, err := io.ReadAll(rc)
				if err != nil || string(got) != want {
					t.Errorf("got %.60q, %v, want %.60q", got, err, want)
				}
			}
		})
	}
}
