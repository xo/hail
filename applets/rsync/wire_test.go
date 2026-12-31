package rsync

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/internal/numeric"
)

// memSession returns a session that reads data and writes to w.
func memSession(data []byte, w io.Writer) *session {
	o := newOptions(func() numeric.Locale { return numeric.Locale{} })
	inv := &applet.Invocation{Host: applet.SystemHost()}
	s := &session{o: o, inv: inv, version: 32, conn: newConn(bytes.NewReader(data), w)}
	s.rep = &reporter{out: io.Discard, err: io.Discard, o: o, now: inv.Now, zone: time.UTC}
	s.conn.message = s.messages
	s.users, s.groups = newIDMap(inv, false, true), newIDMap(inv, true, true)
	s.lists = newLists(false)
	s.rules = &filters{}
	s.transferSum = &sumAlgo{name: "md5", size: 16}
	s.fileSum = s.transferSum
	return s
}

// TestNumbers writes numbers and reads them again.
func TestNumbers(t *testing.T) {
	var out bytes.Buffer
	c := newConn(nil, &out)
	var small []int32
	var large []int64
	for shift := range 63 {
		for _, d := range []int64{-1, 0, 1} {
			n := int64(1)<<shift + d
			large = append(large, n)
			if n <= math.MaxInt32 {
				small = append(small, int32(n), int32(-n))
			}
		}
	}
	index := []int32{0, 1, 2, 300, 301, 40000, 39999, 1 << 20, ndxDone, 5, ndxDelStats, -7, -400, -101, 6}
	for _, n := range small {
		c.writeVarint(n)
	}
	for _, n := range large {
		c.writeVarlong(n, 3)
		c.writeVarlong(n, 4)
	}
	for _, n := range index {
		c.writeNdx(n)
	}
	c.flush()
	in := newConn(&out, nil)
	err := guard(func() {
		for _, n := range small {
			if got := in.readVarint(); got != n {
				t.Errorf("the varint %d comes back as %d", n, got)
			}
		}
		for _, n := range large {
			if a, b := in.readVarlong(3), in.readVarlong(4); a != n || b != n {
				t.Errorf("the varlong %d comes back as %d and %d", n, a, b)
			}
		}
		for _, n := range index {
			if got := in.readNdx(); got != n {
				t.Errorf("the index %d comes back as %d", n, got)
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
}

// zips holds the ways to send tokens.
var zips = []string{"", "zlib", "zlibx", "lz4", "zstd"}

// TestTokens sends data and blocks with every compression.
func TestTokens(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	noise := make([]byte, 200000)
	for i := range noise {
		noise[i] = byte(r.Uint32())
	}
	words := []byte(strings.Repeat("some words that come again\n", 9000))
	type token struct {
		data  []byte
		block int32
	}
	files := [][]token{
		{}, {{data: []byte("a")}}, {{data: noise}}, {{data: words}, {block: 1}, {block: 2}, {block: 3}, {data: noise[:70000]}},
		{{block: 0}, {data: words[:10]}, {block: 70000}, {block: 70001}, {block: 5}}, {{data: words[:33000]}, {data: noise[:1]}},
	}
	for _, zip := range zips {
		var out bytes.Buffer
		s := memSession(nil, &out)
		s.zip = zip
		w := s.tokenWriter()
		block := words[100:800]
		for _, f := range files {
			for _, k := range f {
				if k.data != nil {
					w.literal(k.data)
				} else {
					w.block(k.block, block)
				}
			}
			w.end()
		}
		s.conn.flush()
		s = memSession(out.Bytes(), nil)
		s.zip = zip
		in := s.tokenReader()
		for i, f := range files {
			var want, got []byte
			var wantN, gotN []int32
			for _, k := range f {
				if want = append(want, k.data...); k.data == nil {
					wantN = append(wantN, k.block)
				}
			}
			err := guard(func() {
				in.begin()
				for {
					p, n, done := in.next()
					if done {
						return
					}
					if p == nil {
						gotN = append(gotN, n)
						in.matched(block)
					}
					got = append(got, p...)
				}
			})
			if err != nil || !bytes.Equal(want, got) || len(wantN) != len(gotN) {
				t.Fatalf("%q: file %d gives %d bytes and the blocks %v, and must give %d bytes and %v: %v", zip, i, len(got), gotN, len(want), wantN, err)
			}
			for i := range wantN {
				if wantN[i] != gotN[i] {
					t.Fatalf("%q: file %d gives the blocks %v, and must give %v", zip, i, gotN, wantN)
				}
			}
		}
		in.close()
	}
}

// TestList writes a list and reads it again, with every version of the flags.
func TestList(t *testing.T) {
	for i, can := range []int{0, canVarintFlags | canSafeList, 0} {
		late := stamp{sec: 1 << 33, nsec: 9}
		if i == 2 {
			late = stamp{sec: -1}
		}
		var out bytes.Buffer
		s := memSession(nil, &out)
		old := i == 2
		s.conn.old = old
		s.can, s.o.links, s.o.owner, s.o.group, s.o.perms, s.o.times = can, true, true, true, true, true
		want := []*entry{
			{name: ".", mode: typeDir | 0o755, group: -1, size: 100},
			{name: "a", mode: typeFile | 0o644, group: -1, size: 1 << 40, uid: 1000, gid: 7, mtime: late},
			{name: "a" + strings.Repeat("b", 300), mode: typeFile | 0o644, group: -1, uid: 1000, gid: 8, mtime: stamp{sec: late.sec}},
			{name: "l", mode: typeLink | 0o777, link: "to/ü", size: 5, group: -1, mtime: stamp{sec: 5}},
			{dir: "d", name: "x", mode: typeFile | 0o600, group: -1, mtime: stamp{sec: 5}},
		}
		w := newListCodec(s)
		w.begin(0)
		for _, e := range want {
			w.write(e, [2]uint64{}, 1)
		}
		w.finish(3)
		s.conn.flush()
		r := memSession(out.Bytes(), nil)
		r.can, *r.o, r.conn.old = can, *s.o, old
		var got []*entry
		var code int32
		if err := guard(func() { got, code = newListCodec(r).readList("", true) }); err != nil {
			t.Fatal(err)
		}
		if len(got) != len(want) || can != 0 && code != 3 {
			t.Fatalf("%d entries come back, with the error %d", len(got), code)
		}
		for i, w := range want {
			g := got[i]
			if g.path() != w.path() || g.mode != w.mode || g.size != w.size || g.uid != w.uid || g.gid != w.gid || g.mtime != w.mtime || g.link != w.link {
				t.Errorf("%+v comes back as %+v", w, g)
			}
		}
	}
}

// oldSession returns a session of the version version, which is before 30.
func oldSession(version int, data []byte, w io.Writer) *session {
	s := memSession(data, w)
	s.version, s.conn.old = version, true
	s.conn.oldest = version < versionItems
	return s
}

// TestOldList writes a list and reads it again with the versions before 30.
// The owner of a device and of a hard link differs from the one before.
func TestOldList(t *testing.T) {
	for _, version := range []int{27, 28, 29} {
		var out bytes.Buffer
		s := oldSession(version, nil, &out)
		o := s.o
		for _, p := range []*bool{&o.links, &o.owner, &o.group, &o.devices, &o.specials, &o.perms, &o.times, &o.hardLinks, &o.checksum} {
			*p = true
		}
		sum := strings.Repeat("s", s.fileSum.size)
		late := stamp{sec: math.MaxUint32}
		if version > 28 {
			late = stamp{sec: -5}
		}
		want := []*entry{
			{name: ".", mode: typeDir | 0o755, group: -1, size: 100},
			{name: "a", mode: typeFile | 0o644, group: -1, size: 1 << 40, uid: 1000, gid: 7, mtime: stamp{sec: math.MaxInt32}, sum: sum},
			{name: "a" + strings.Repeat("b", 300), mode: typeFile | 0o644, group: -1, uid: 1000, gid: 8, mtime: late, sum: sum},
			{name: "c", mode: typeChar | 0o600, group: -1, gid: 9, major: 8, minor: 3},
			{name: "e", mode: typeChar | 0o600, group: -1, major: 8, minor: 3},
			{name: "f", mode: typeBlock | 0o600, group: -1, major: 200, minor: 65648},
			{name: "l", mode: typeLink | 0o777, link: "to/ü", size: 5, group: -1, mtime: stamp{sec: 5}},
			{name: "p", mode: typeFifo | 0o644, group: -1, mtime: stamp{sec: 5}},
			{dir: "q", name: "x", mode: typeFile | 0o600, group: -1, uid: 5, gid: 5, mtime: stamp{sec: 5}, sum: sum},
			{dir: "q", name: "y", mode: typeDir | 0o700, group: -1, mtime: stamp{sec: 5}},
		}
		w := newListCodec(s)
		w.begin(0)
		for i, e := range want {
			w.write(e, [2]uint64{1 << 33, uint64(i)}, 2)
		}
		w.finish(0)
		s.conn.flush()
		r := oldSession(version, out.Bytes(), nil)
		*r.o = *o
		var got []*entry
		if err := guard(func() { got, _ = newListCodec(r).readList("", true) }); err != nil {
			t.Fatalf("version %d: %v", version, err)
		}
		if len(got) != len(want) || r.conn.taken() != int64(out.Len()) {
			t.Fatalf("version %d: %d entries come back out of %d bytes of %d", version, len(got), r.conn.taken(), out.Len())
		}
		for i, w := range want {
			g := got[i]
			if g.path() != w.path() || g.mode != w.mode || g.size != w.size || g.uid != w.uid || g.gid != w.gid || g.mtime != w.mtime || g.link != w.link || g.major != w.major || g.minor != w.minor || g.sum != w.sum {
				t.Errorf("version %d: %+v comes back as %+v", version, w, g)
			}
		}
	}
}

// TestNoNumber writes a list of files whose numbers the system does not tell.
// They must not come back as names of one file.
func TestNoNumber(t *testing.T) {
	for _, version := range []int{27, 28, 29} {
		var out bytes.Buffer
		s := oldSession(version, nil, &out)
		s.o.hardLinks = true
		w := newListCodec(s)
		w.begin(0)
		for _, name := range []string{"a", "b", "c"} {
			w.write(&entry{name: name, mode: typeFile | 0o644, group: -1}, [2]uint64{7, 0}, 0)
		}
		w.finish(0)
		s.conn.flush()
		r := oldSession(version, out.Bytes(), nil)
		*r.o = *s.o
		var got []*entry
		if err := guard(func() { got, _ = newListCodec(r).readList("", true) }); err != nil {
			t.Fatalf("version %d: %v", version, err)
		}
		dropSingles(got)
		for _, e := range got {
			if len(got) != 3 || e.group >= 0 {
				t.Errorf("version %d: %s of %d files is in the set %d", version, e.name, len(got), e.group)
			}
		}
	}
}

// TestOldOrder sorts a list as the versions before 29 do. A directory stays
// when a file has the same name.
func TestOldOrder(t *testing.T) {
	l := &flist{plain: true}
	for _, name := range []string{"b", "a/x", "a.c", "a", "b", "a-b", "."} {
		dir, base := splitEntry(name)
		l.files = append(l.files, &entry{dir: dir, name: base, mode: typeFile | 0o644})
	}
	l.files = append(l.files, &entry{name: "a", mode: typeDir | 0o755})
	l.arrange()
	var got []string
	for _, e := range l.files {
		if !e.dup {
			got = append(got, e.path())
		}
		if e.path() == "a" && e.dup == e.isDir() {
			t.Error("the file takes the place of the directory")
		}
	}
	if want := ". a a-b a.c a/x b"; strings.Join(got, " ") != want {
		t.Errorf("the order is %q, and must be %q", got, want)
	}
}

// TestOldMessages makes sure that no message is larger than what openrsync can
// read, and that a frame without data says that the side is alive.
func TestOldMessages(t *testing.T) {
	var out bytes.Buffer
	c := newConn(nil, &out)
	c.old, c.oldest, c.most, c.muxOut = true, true, maxOldMessage, true
	text := strings.Repeat("0123456789", 256)
	c.post(msgInfo, []byte(text))
	c.alive()
	var got strings.Builder
	last := -1
	for b := out.Bytes(); len(b) > 0; {
		head := binary.LittleEndian.Uint32(b)
		if last = int(head & 0xffffff); last > maxOldMessage {
			t.Fatalf("a message has %d bytes", last)
		}
		if tag := int(head>>24) - msgBase; tag != msgInfo && (tag != msgData || last != 0) {
			t.Errorf("the message has the tag %d", tag)
		}
		got.Write(b[4 : 4+last])
		b = b[4+last:]
	}
	if got.String() != text || last != 0 {
		t.Errorf("the messages hold %q, and the last one has %d bytes", got.String(), last)
	}
}

// TestSkipDone reads the second end of a turn only when it is there as a frame
// of its own.
func TestSkipDone(t *testing.T) {
	end := []byte{4, 0, 0, msgBase, 0xff, 0xff, 0xff, 0xff}
	for _, tt := range []struct {
		name string
		next []byte
		want bool
	}{
		{"a second end", end, true},
		{"nothing", nil, false},
		{"a part of an end", end[:7], false},
		{"an index", []byte{4, 0, 0, msgBase, 1, 0, 0, 0}, false},
		{"more in the frame", append([]byte{8, 0, 0, msgBase}, "\xff\xff\xff\xffmore"...), false},
	} {
		s := oldSession(27, append(slices.Clone(end), tt.next...), nil)
		s.conn.muxIn = true
		s.ready.Store(true)
		if err := guard(func() {
			if got := s.conn.readNdx(); got != ndxDone {
				t.Errorf("%s: the first index is %d", tt.name, got)
			}
			if got := s.conn.skipDone(); got != tt.want {
				t.Errorf("%s: the result is %t", tt.name, got)
			}
		}); err != nil {
			t.Errorf("%s: %v", tt.name, err)
		}
	}
}

// FuzzConn reads numbers and heads of blocks from any data.
func FuzzConn(f *testing.F) {
	f.Add(false, []byte{1, 2, 3, 4, 5, 6, 7, 8, 0xff, 0xff, 0xff, 0xff, 0xff})
	f.Add(true, []byte{5, 0, 0, 7, 1, 2, 3, 4, 5, 3, 0, 0, 9, 'a', 'b', '\n', 4, 0, 0, 93, 1, 0, 0, 0})
	f.Add(true, []byte{1, 0, 0, 7, 0, 4, 0, 0, 108, 0, 0, 0, 0})
	f.Add(true, []byte{4, 0, 0, 7, 0xff, 0xff, 0xff, 0xff, 4, 0, 0, 7, 0xff, 0xff, 0xff, 0xff})
	f.Fuzz(func(_ *testing.T, mux bool, data []byte) {
		s := memSession(data, io.Discard)
		s.conn.muxIn = mux
		s.ready.Store(true)
		_ = guard(func() {
			for i := 0; ; i++ {
				switch i % 9 {
				case 0:
					s.conn.readVarint()
				case 1:
					s.conn.readVarlong(3)
				case 2:
					s.conn.readNdx()
				case 3:
					s.conn.readVstring(100)
				case 4:
					h := readSumHead(s.conn)
					h.read(s.conn, 16)
				case 5:
					s.conn.readLine()
				case 6:
					s.conn.readCount("", 1000)
				case 7:
					s.conn.skipDone()
				case 8:
					s.conn.ended()
				}
			}
		})
	})
}

// FuzzList reads a list of files from any data. No name leads out of the
// target.
func FuzzList(f *testing.F) {
	f.Add(uint16(0), []byte{0x19, 1, 'a', 5, 0, 0, 0, 1, 2, 3, 4, 0xa4, 0x81, 0, 0, 0})
	f.Add(uint16(0xffff), []byte{0x19, 1, 'a', 5, 0, 0, 0, 1, 2, 3, 4, 0xa4, 0x81, 0, 0, 1, 2, 0, 0})
	f.Add(uint16(0x1f), []byte{0x18, 6, '.', '.', '/', 'e', 't', 'c', 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	f.Add(uint16(0xdfff), []byte{0x10, 1, 'a', 5, 0, 0, 0, 1, 2, 3, 4, 0xa4, 0x81, 0, 0, 0})
	f.Add(uint16(0xffff), []byte{0x14, 1, 'c', 5, 0, 0, 0, 1, 2, 3, 4, 0xa4, 0x21, 0, 0, 3, 8, 0, 0, 0})
	f.Fuzz(func(t *testing.T, bits uint16, data []byte) {
		s := memSession(data, io.Discard)
		o := s.o
		for i, p := range []*bool{&o.links, &o.owner, &o.group, &o.devices, &o.specials, &o.hardLinks, &o.acls, &o.xattrs, &o.checksum, &o.atimes, &o.perms, &o.times} {
			*p = bits>>i&1 != 0
		}
		if bits>>12&1 != 0 {
			s.can = canVarintFlags | canSafeList | canID0Names
		}
		s.steps = bits>>13&1 != 0
		if s.conn.old = bits>>14&1 != 0; s.conn.old && bits>>15&1 != 0 {
			// The version is 27 or 28.
			s.version = 28 - int(bits>>13&1)
			s.conn.oldest = true
		}
		_ = guard(func() {
			c := newListCodec(s)
			for first := true; ; first = false {
				c.begin(0)
				list, _ := c.readList("d", first)
				l := &flist{files: list, plain: s.version < versionItems}
				l.arrange()
				for _, e := range list {
					p := "/" + e.path() + "/"
					if strings.Contains(p, "/../") || strings.HasPrefix(e.path(), "/") {
						t.Fatalf("the list holds the name %q", e.path())
					}
					if e.xattr >= 0 {
						s.wanted(e.xattr, nil)
					}
					if e.acl >= 0 {
						s.wantACL(e.acl, false, e.mode)
					}
				}
			}
		})
	})
}

// FuzzTokens reads tokens from any data. A bomb of a compressor comes in
// parts.
func FuzzTokens(f *testing.F) {
	for i, zip := range zips {
		var out bytes.Buffer
		s := memSession(nil, &out)
		s.zip = zip
		w := s.tokenWriter()
		w.literal([]byte(strings.Repeat("abcd", 100)))
		w.block(3, []byte("abcd"))
		w.literal([]byte("xyz"))
		w.end()
		s.conn.flush()
		f.Add(byte(i), out.Bytes())
	}
	f.Fuzz(func(t *testing.T, kind byte, data []byte) {
		s := memSession(data, io.Discard)
		s.zip = zips[int(kind)%len(zips)]
		in := s.tokenReader()
		defer in.close()
		_ = guard(func() {
			for range 100 {
				in.begin()
				for range 1000 {
					p, _, done := in.next()
					if done {
						break
					}
					if len(p) > 1<<20 {
						t.Fatalf("a token has %d bytes", len(p))
					}
					if p == nil {
						in.matched([]byte("block"))
					}
				}
			}
		})
	})
}

// FuzzFilter adds a rule and looks at a name.
func FuzzFilter(f *testing.F) {
	for _, rule := range []string{"- *.o", "+ /a/**/b", "merge x", ":n- .rules", "P [a-c]*", "-p,x user.*", "!", "- a/***", "S,s [[:alpha:]", "hide,! **"} {
		f.Add(rule, "a/x/b.o")
	}
	f.Fuzz(func(_ *testing.T, rule, name string) {
		if len(rule) > 1000 || len(name) > 1000 {
			return
		}
		s := &filters{read: func(string) (string, error) { return "- x\n", nil }, cvsText: func() string { return "" }}
		if s.add(rule, mergeMode{}) != nil {
			return
		}
		s.excluded(name, true)
		s.check(name, false, true)
		s.xattrExcluded(name)
		for _, r := range s.rules {
			r.wire(0, false)
		}
	})
}

// FuzzACL reads the form of an access control list of Linux.
func FuzzACL(f *testing.F) {
	a := acl{user: 6, group: 4, mask: 4, other: 0, names: []aclEntry{{user: true, id: 5, perm: 7}, {id: 9, perm: 1}}}
	f.Add(a.encode())
	f.Fuzz(func(t *testing.T, data []byte) {
		a, ok := decodeACL(data)
		if !ok {
			return
		}
		b, ok := decodeACL(a.encode())
		if !ok || !a.equal(b) {
			t.Fatalf("%+v comes back as %+v", a, b)
		}
	})
}

// TestGlobEnds matches a pattern that makes a simple search try every way.
func TestGlobEnds(t *testing.T) {
	name := strings.Repeat("a", 2000)
	for _, pattern := range []string{strings.Repeat("a*", 200) + "b", strings.Repeat("**a", 200) + "b", strings.Repeat("a*/**", 100) + "b"} {
		if compile(pattern).match(name) {
			t.Errorf("%.20q matches", pattern)
		}
	}
}

// TestGlob matches patterns against names.
func TestGlob(t *testing.T) {
	for _, c := range []struct {
		pattern, name string
		want          bool
	}{
		{"*.o", "a.o", true}, {"*.o", "a/b.o", false}, {"**.o", "a/b.o", true}, {"a?c", "abc", true}, {"a?c", "a/c", false},
		{"[a-c]x", "bx", true}, {"[!a-c]x", "bx", false}, {"[^a-c]x", "dx", true}, {"[[:digit:]]", "7", true}, {"[]x]", "]", true},
		{`\*`, "*", true}, {`\*`, "a", false}, {"a**b", "a/x/b", true}, {"", "", true}, {"*", "", true}, {"[", "[", false},
		{"[a-", "a", false}, {`a\`, `a\`, false}, {"[[:upper:]a]", "a", true}, {`[\]]`, "]", true},
	} {
		if got := compile(c.pattern).match(c.name); got != c.want {
			t.Errorf("%q against %q is %v", c.pattern, c.name, got)
		}
	}
}

// TestEarlyEnd writes to a side that ended before it sent a byte, and to one that
// sent something. Without the first byte, the status is that of a read that sees
// the end.
func TestEarlyEnd(t *testing.T) {
	for _, tt := range []struct {
		got  string
		code int
	}{{"", exitStream}, {"x", exitSocket}} {
		r, w := io.Pipe()
		_ = r.Close()
		c := newConn(strings.NewReader(tt.got), w)
		if tt.got != "" {
			c.readByte()
		}
		err := guard(func() { c.raw([]byte("hello")) })
		if err == nil || asExit(err).code != tt.code {
			t.Errorf("after %q, a write gives %v, want the status %d", tt.got, err, tt.code)
		}
	}
}
