//go:build !tinygo && !js && !wasip1

package rsync

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
)

// attack is what a hostile side does. It runs in the program evil, which
// takes the place of ssh.
type attack struct {
	name string
	// args is the command line of the client. OTHER is the other side.
	args []string
	// list holds the files that a hostile sender names.
	list []*entry
	// play runs in place of the answers of the sender or of the receiver.
	play func(s *session)
	// status is the wanted exit status of the client, and text is a part of
	// what it prints.
	status int
	text   string
	// openrsync makes the sender behave as the openrsync of OpenBSD. It speaks
	// version 27, ends each turn twice, sends no numbers at the end, and fails
	// when the end of the run comes too early.
	openrsync bool
}

func dirEntry(name string) *entry {
	return fakeEntry(name, typeDir|0o755)
}

func fakeEntry(name string, mode uint32) *entry {
	dir, base := splitEntry(name)
	return &entry{dir: dir, name: base, mode: mode, group: -1, acl: -1, defaultACL: -1, xattr: -1, size: 4, mtime: stamp{sec: 1_500_000_000}}
}

func linkEntry(name, to string) *entry {
	e := fakeEntry(name, typeLink|0o777)
	e.link, e.size = to, int64(len(to))
	return e
}

func fileEntry(name string) *entry { return fakeEntry(name, typeFile|0o644) }

var pull = []string{"-rl", "OTHER:src/", "dst"}

var attacks = []attack{
	{name: "name with dots", args: pull, list: []*entry{dirEntry("."), fileEntry("../out")}, status: exitUnsupported, text: "unsafe pathname"},
	{name: "name with dots inside", args: pull, list: []*entry{dirEntry("."), dirEntry("a"), fileEntry("a/../../out")}, status: exitUnsupported, text: "unsafe pathname"},
	{name: "absolute name", args: pull, list: []*entry{dirEntry("."), fileEntry("/out")}, status: exitUnsupported, text: "unsafe pathname"},
	{name: "file below a link", args: pull, list: []*entry{dirEntry("."), linkEntry("l", "../outside"), fileEntry("l/out")}, status: exitPartial},
	{name: "file below a link with -K", args: append([]string{"-K"}, pull...), list: []*entry{dirEntry("."), linkEntry("l", "../outside"), fileEntry("l/out")}, status: exitPartial},
	{name: "directory over a link", args: pull, list: []*entry{dirEntry("."), dirEntry("there"), fileEntry("there/out")}, status: 0},
	{name: "a file that nobody asked for", args: []string{"-l", "OTHER:one", "dst"}, list: []*entry{fileEntry("one"), fileEntry(".bashrc")}, status: exitUnsupported, text: "unrequested"},
	{name: "a directory that nobody asked for", args: []string{"-r", "OTHER:one", "dst"}, list: []*entry{dirEntry("one"), dirEntry("two"), fileEntry("two/x")}, status: exitUnsupported, text: "unrequested"},
	{name: "an excluded file", args: append([]string{"--exclude=secret"}, pull...), list: []*entry{dirEntry("."), fileEntry("secret")}, status: exitUnsupported, text: "excluded"},
	{name: "long name", args: pull, play: func(s *session) {
		s.conn.writeByte(flagLongName | flagTop)
		s.conn.writeVarint(math.MaxInt32)
	}, status: exitStream},
	{name: "negative length of a name", args: pull, play: func(s *session) {
		s.conn.writeByte(flagLongName | flagTop)
		s.conn.writeVarint(-1)
	}, status: exitStream},
	{name: "data of a file that nobody asked for", args: pull, list: []*entry{dirEntry("."), fileEntry("have")}, play: func(s *session) {
		writeItem(s, 1, itemTransfer)
		(&blockSums{}).writeHead(s.conn)
	}, status: exitProtocol},
	{name: "index out of the lists", args: pull, list: []*entry{dirEntry("."), fileEntry("one")}, play: func(s *session) {
		writeItem(s, 4000, itemTransfer)
	}, status: exitProtocol},
	{name: "literal without end", args: pull, list: []*entry{dirEntry("."), fileEntry("one")}, play: func(s *session) {
		writeItem(s, wanted(s), itemTransfer)
		(&blockSums{}).writeHead(s.conn)
		s.conn.writeInt(math.MaxInt32)
	}, status: exitStream},
	{name: "block that is not there", args: pull, list: []*entry{dirEntry("."), fileEntry("one")}, play: func(s *session) {
		writeItem(s, wanted(s), itemTransfer)
		(&blockSums{}).writeHead(s.conn)
		s.conn.writeInt(-77)
	}, status: exitProtocol},
	{name: "blocks of another size", args: pull, list: []*entry{dirEntry("."), fileEntry("one")}, play: func(s *session) {
		writeItem(s, wanted(s), itemTransfer)
		(&blockSums{count: math.MaxInt32, block: math.MaxInt32, strong: 16}).writeHead(s.conn)
	}, status: exitProtocol},
	{name: "wrong sum", args: pull, list: []*entry{dirEntry("."), fileEntry("one")}, play: func(s *session) {
		for range 2 {
			ndx := wanted(s)
			writeItem(s, ndx, itemTransfer)
			(&blockSums{}).writeHead(s.conn)
			s.conn.writeInt(4)
			s.conn.writeString("evil")
			s.conn.writeInt(0)
			s.conn.writeString(strings.Repeat("\x00", s.transferSum.size))
			s.conn.flush()
		}
	}, status: exitStream, text: "failed verification"},
	{name: "control characters in a message", args: pull, list: []*entry{dirEntry(".")}, play: func(s *session) {
		s.conn.post(msgInfo, []byte("a\x1b[31mb\x07\n"))
		s.conn.flush()
	}, status: exitStream, text: `a\#033[31mb\#007`},
	{name: "too much block length", args: []string{"-r", "src/", "OTHER:dst"}, play: func(s *session) {
		writeItem(s, 1, itemTransfer)
		(&blockSums{count: 1, block: math.MaxInt32, strong: 2}).writeHead(s.conn)
	}, status: exitProtocol},
	{name: "too much length of a sum", args: []string{"-r", "src/", "OTHER:dst"}, play: func(s *session) {
		writeItem(s, 1, itemTransfer)
		(&blockSums{count: 1, block: 700, strong: 1 << 20}).writeHead(s.conn)
	}, status: exitProtocol},
	{name: "negative number of blocks", args: []string{"-r", "src/", "OTHER:dst"}, play: func(s *session) {
		writeItem(s, 1, itemTransfer)
		(&blockSums{count: -1, block: 700, strong: 2}).writeHead(s.conn)
	}, status: exitProtocol},
	{name: "request for a file outside the lists", args: []string{"-r", "src/", "OTHER:dst"}, play: func(s *session) {
		writeItem(s, 500, itemTransfer)
	}, status: exitProtocol},
	{name: "request for a directory", args: []string{"-r", "src/", "OTHER:dst"}, play: func(s *session) {
		writeItem(s, 0, itemTransfer)
	}, status: exitProtocol},
	{name: "an openrsync", args: append([]string{"-v"}, pull...), list: []*entry{dirEntry("."), fileEntry("one")}, text: "one", openrsync: true},
	{name: "an openrsync without the file", args: []string{"-rlz", "OTHER:src/", "dst"}, list: []*entry{dirEntry("."), fileEntry("one")}, status: exitUnsupported, text: "Leave out -z", openrsync: true},
	{name: "removal of a source", args: []string{"-r", "src/", "OTHER:dst"}, play: func(s *session) {
		s.conn.post(msgSuccess, []byte{1, 0, 0, 0})
		s.conn.flush()
	}, status: exitStream},
}

// writeItem writes the item of the file ndx, and readItem reads one after its
// index. Before version 29, an item is only the index.
func writeItem(s *session, ndx int32, item int) {
	s.conn.writeNdx(ndx)
	if s.version >= versionItems {
		s.conn.writeShort(item)
	}
}

func readItem(s *session) int {
	if s.version < versionItems {
		return itemTransfer
	}
	return s.conn.readShort()
}

// wanted waits until the receiver asks for a file, and returns its index.
func wanted(s *session) int32 {
	for {
		ndx := s.conn.readNdx()
		if ndx == ndxDone {
			s.conn.writeNdx(ndxDone)
			s.conn.flush()
			continue
		}
		if readItem(s)&itemTransfer != 0 {
			readSumHead(s.conn).read(s.conn, s.transferSum.size)
			return ndx
		}
	}
}

// evil plays the attack that the name of the host tells.
func evil(ctx context.Context, inv *applet.Invocation) applet.Result {
	args := inv.Args[1:]
	var at *attack
	for i := range attacks {
		if strings.ReplaceAll(attacks[i].name, " ", "-") == args[0] {
			at = &attacks[i]
		}
	}
	if at == nil {
		return applet.Exit(99)
	}
	a := &app{ctx: ctx, inv: inv, o: newOptions(inv.Numbers), begun: inv.Now()}
	a.rep = &reporter{out: io.Discard, err: inv.Stderr, o: a.o, now: inv.Now, zone: inv.Zone()}
	p := &parser{o: a.o, now: a.begun}
	if err := p.parse(args[2:]); err != nil {
		return applet.Exit(98)
	}
	if err := a.o.settle(); err != nil {
		return applet.Exit(98)
	}
	// Without the letters of the client, there is one list for all.
	a.o.client = ""
	if at.openrsync {
		a.o.protocol = protocolLeast
	}
	s := a.session(a.o, inv.Stdin, inv.Stdout, a.o.sender)
	err := guardAll(func() error {
		s.handshake(true)
		if err := s.readRulesOf(); err != nil {
			return err
		}
		if !s.sender {
			for s.codec.begin(0); ; {
				flags := s.codec.readFlags()
				if flags == 0 {
					break
				}
				s.codec.read(flags)
			}
		} else {
			s.codec.begin(0)
			for _, e := range at.list {
				s.codec.write(e, [2]uint64{}, 1)
			}
			if at.list != nil {
				s.codec.finish(0)
				if s.conn.old {
					s.conn.writeInt(0)
				}
			}
		}
		s.conn.flush()
		if at.play != nil {
			at.play(s)
			s.conn.flush()
			// The client has some time to write before it finds the end.
			go func() { _, _ = io.Copy(io.Discard, inv.Stdin) }()
			time.Sleep(300 * time.Millisecond)
			return nil
		}
		turns := 0
		done := func() {
			s.conn.writeNdx(ndxDone)
			if at.openrsync {
				s.conn.mu.Lock()
				s.conn.closeFrame()
				s.conn.mu.Unlock()
				s.conn.writeNdx(ndxDone)
			}
		}
		for {
			ndx := s.conn.readNdx()
			if ndx == ndxDone {
				if turns++; turns == s.turns()+1 {
					break
				}
				done()
				s.conn.flush()
				continue
			}
			item := readItem(s)
			writeItem(s, ndx, item)
			if item&itemTransfer != 0 {
				h := readSumHead(s.conn)
				h.read(s.conn, s.transferSum.size)
				h.writeHead(s.conn)
				s.conn.writeInt(4)
				s.conn.writeString("evil")
				s.conn.writeInt(0)
				sum := s.newSum()
				_, _ = io.WriteString(sum, "evil")
				s.conn.write(sum.Sum(nil))
			}
			s.conn.flush()
		}
		done()
		if at.openrsync {
			s.conn.flush()
			begun := time.Now()
			if n := s.conn.readNdx(); n != ndxDone || time.Since(begun) < 20*time.Millisecond {
				return fmt.Errorf("the end %d comes after %s", n, time.Since(begun))
			}
			return nil
		}
		numbers := 5
		if s.version < versionItems {
			numbers = 3
		}
		for range numbers {
			s.conn.writeVarlong(1, 3)
		}
		s.conn.flush()
		for s.version >= 31 && s.conn.readNdx() != ndxDone {
		}
		s.conn.writeNdx(ndxDone)
		s.conn.flush()
		s.conn.readNdx()
		return nil
	})
	if err != nil {
		fmt.Fprintln(inv.Stderr, "evil:", err)
		return applet.Exit(97)
	}
	return applet.Exit(0)
}

// TestHostile runs hail against a side that attacks it. Nothing outside the
// target changes, and hail ends with an error.
func TestHostile(t *testing.T) {
	for _, version := range []string{"32", "28", "27"} {
		t.Run(version, func(t *testing.T) { hostile(t, version) })
	}
}

func hostile(t *testing.T, version string) {
	l := newLab(t)
	for _, at := range attacks {
		if at.openrsync && version != "32" {
			continue
		}
		t.Run(at.name, func(t *testing.T) {
			if runtime.GOOS == "windows" && strings.Contains(at.name, "link") {
				t.Skip("a user of Windows cannot make links")
			}
			l := *l
			l.t = t
			for _, d := range []string{"src", "dst", "outside", "out", ".bashrc"} {
				if err := os.RemoveAll(filepath.Join(l.dir, d)); err != nil {
					t.Fatal(err)
				}
			}
			for _, d := range []string{"src", "dst", "outside"} {
				if err := os.Mkdir(filepath.Join(l.dir, d), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			for _, f := range []string{"src/one", "dst/have", "outside/keep"} {
				if err := os.WriteFile(filepath.Join(l.dir, f), []byte("mine"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if runtime.GOOS != "windows" {
				if err := os.Symlink("../outside", filepath.Join(l.dir, "dst/there")); err != nil {
					t.Fatal(err)
				}
			}
			args := []string{"-t", "--protocol=" + version, "-e", l.evil}
			for _, arg := range at.args {
				args = append(args, strings.Replace(arg, "OTHER", strings.ReplaceAll(at.name, " ", "-"), 1))
			}
			a := l.run(l.hail, args...)
			if a.status != at.status || !strings.Contains(a.out+a.err, at.text) {
				t.Errorf("the status is %d, and must be %d with %q in\n%s%s", a.status, at.status, at.text, a.out, a.err)
			}
			if strings.ContainsAny(a.out+a.err, "\x1b\x07") {
				t.Errorf("a control character came through: %q", a.out+a.err)
			}
			all := l.snapshot(".")
			for p, s := range all {
				switch top, _, _ := strings.Cut(p, "/"); top {
				case "bin", "dst", "src", ".":
				default:
					if p != "outside" && (p != "outside/keep" || s.data != "mine") {
						t.Errorf("%s is outside the target", p)
					}
				}
			}
			if s := all["src/one"]; s.data != "mine" {
				t.Error("the source changed")
			}
		})
	}
}
