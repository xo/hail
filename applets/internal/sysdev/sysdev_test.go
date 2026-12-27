package sysdev_test

import (
	"bytes"
	"compress/gzip"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sysdev"
	"github.com/xo/hail/applets/internal/sysdev/sysdevtest"
	"github.com/xo/hail/vfs"
)

// invocation returns an invocation on the file system mem.
func invocation(mem *vfs.Mem) *applet.Invocation {
	return &applet.Invocation{Stdin: strings.NewReader(""), Stdout: &bytes.Buffer{}, FS: mem, Dir: "/"}
}

const list = `# a comment
1234  Vend A
	0001  Dev one
		1234 0002  Card two
	0002  Dev two
# another
	0003  Dev three
nonsense
1234  Vend twice
abcd  Vend B
C 02  Network
	00  Ethernet
		01  Form one
`

// TestList reads names of each level.
func TestList(t *testing.T) {
	l := sysdev.ParseList(list)
	for _, c := range []struct{ keys, want string }{
		{"1234", "Vend A"},
		{"1234/0001", "Dev one"},
		{"1234/0001/1234 0002", "Card two"},
		{"1234/0002/1234 0002", ""},
		{"1234/0003", "Dev three"},
		{"1234/0004", ""},
		{"abcd", "Vend B"},
		{"abcd/0001", ""},
		{"C 02/00/01", "Form one"},
		{"C 02/01/01", ""},
		{"02", ""},
		{"nonsense", ""},
	} {
		if got := l.Name(strings.Split(c.keys, "/")...); got != c.want {
			t.Errorf("%s: got %q, want %q", c.keys, got, c.want)
		}
	}
	if got := (*sysdev.List)(nil).Name("1234"); got != "" {
		t.Errorf("no list: got %q", got)
	}
}

// TestFindList finds a list that gzip packed, and passes one that is broken and
// one that is empty. The copy of hail counts only when the system has none.
func TestFindList(t *testing.T) {
	var z bytes.Buffer
	w := gzip.NewWriter(&z)
	_, _ = w.Write([]byte(list))
	_ = w.Close()
	mem := sysdevtest.Parse(t, "usr/share/hwdata/usb.ids: # nothing\nusr/share/hwdata/usb.ids.gz = 1f8b0000\nusr/share/misc/usb.ids.gz = "+hex.EncodeToString(z.Bytes()))
	carried := func() *sysdev.List { return sysdev.ParseList("abcd  Carried\n") }
	if got := sysdev.FindList(invocation(mem), "usb.ids", carried).Name("abcd"); got != "Vend B" {
		t.Errorf("got the name %q", got)
	}
	if got := sysdev.FindList(invocation(vfs.NewMem()), "usb.ids", carried).Name("abcd"); got != "Carried" {
		t.Errorf("a system without a list: got the name %q", got)
	}
	if l := sysdev.ReadPacked("no list"); l != nil {
		t.Errorf("a broken copy gives %v", l)
	}
}

// TestTree reads the files of a tree and follows its links.
func TestTree(t *testing.T) {
	tree := sysdev.Tree{Root: "/sys", Inv: invocation(sysdevtest.Parse(t, `
sys/devices/pci0/a/name: text
sys/devices/pci0/a/hex: 0x1F
sys/devices/pci0/a/bad: 12 apples
sys/bus/a -> ../devices/pci0/a
sys/bus/two -> a
sys/bus/loop -> loop
sys/bus/lost -> ../none
sys/devices/pci0/a/up -> ../../pci0
`))}
	if s, ok := tree.Text("/bus/two/name"); !ok || s != "text" {
		t.Errorf("Text: got %q, %t", s, ok)
	}
	if n, ok := tree.Uint("/bus/a/hex", 16); !ok || n != 0x1f {
		t.Errorf("Uint: got %d, %t", n, ok)
	}
	if _, ok := tree.Uint("/bus/a/bad", 10); ok {
		t.Error("Uint: a text is a number")
	}
	for name, want := range map[string]string{
		"/bus/two/up/a/name": "/sys/devices/pci0/a/name", "/bus/lost": "/sys/none", "/devices": "/sys/devices", "/bus/loop": "/sys/bus/loop",
	} {
		if got := tree.Real(name); got != want {
			t.Errorf("Real(%q): got %q, want %q", name, got, want)
		}
	}
	if got := tree.LinkName("/bus/two") + "," + tree.LinkName("/bus/lost") + "," + tree.LinkName("/devices"); got != "a,," {
		t.Errorf("LinkName: got %q", got)
	}
}

// TestClean keeps the control characters of a device from a terminal.
func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"plain\t1\n": "plain\t1\n", "a\x1b[31mb": "a?[31mb", "é\u009b2J": "é?2J", "\x9b\x7f": "\ufffd?",
	} {
		if got := sysdev.Clean(in, "\t\n"); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

// FuzzList gives the reader of a list random text.
func FuzzList(f *testing.F) {
	f.Add(list, "1234", "0001")
	f.Add("a  b\n\t\tc  d\n\te  f", "a", "e")
	f.Fuzz(func(t *testing.T, text, one, two string) {
		l := sysdev.ParseList(text)
		if s := l.Name(one, two, one); len(s) > len(text) || strings.Contains(s, "\n") {
			t.Errorf("got the name %q", s)
		}
	})
}
