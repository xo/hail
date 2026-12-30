package caps

import (
	"bytes"
	"testing"
)

func TestParse(t *testing.T) {
	const (
		chown = 1 << 0
		kill  = 1 << 5
	)
	all := All(41)
	for _, test := range []struct {
		text string
		want Caps
		// back is the text of the result, or "" for an error.
		back string
	}{
		{"", Caps{}, "="},
		{"=", Caps{}, "="},
		{"cap_chown=ep", Caps{Effective: chown, Permitted: chown}, "cap_chown=ep"},
		{"cap_chown,cap_kill=pi cap_kill-i+e", Caps{Effective: kill, Permitted: chown | kill, Inheritable: chown}, "cap_chown=ip cap_kill+ep"},
		{"CAP_CHOWN=+p\tcap_kill+p", Caps{Permitted: chown | kill}, "cap_chown,cap_kill=p"},
		{"cap_chown=p cap_chown=-e", Caps{}, "="},
		{"0b0,0x5=p", Caps{Permitted: chown | kill}, "cap_chown,cap_kill=p"},
		{"all=p", Caps{Permitted: all}, "=p"},
		{"=eip cap_chown-e", Caps{Effective: all &^ chown, Permitted: all, Inheritable: all}, "=eip cap_chown-e"},
		{"63=p", Caps{Permitted: 1 << 63}, "= 63+p"},
		{"63,all=p", Caps{Permitted: all}, "=p"},
		{"all,077=p", Caps{Permitted: all | 1<<63}, "=p 63+p"},
		{"cap_chown", Caps{}, ""},
		{"cap_chown=p=e", Caps{}, ""},
		{"cap_chown+", Caps{}, ""},
		{"cap_chown=+", Caps{}, ""},
		{"cap_chown,=p", Caps{}, ""},
		{"+p", Caps{}, ""},
		{"=+p", Caps{}, ""},
		{"=p+e", Caps{}, ""},
		{"64=p", Caps{}, ""},
		{"99999999999999999999=p", Caps{}, ""},
		{"0x=p", Caps{}, ""},
		{"08=p", Caps{}, ""},
		{"chown=p", Caps{}, ""},
		{"cap_chown_=p", Caps{}, ""},
		{"cap_chown = p", Caps{}, ""},
		{"cap_chown=px", Caps{}, ""},
	} {
		c, err := Parse(test.text, 41)
		if (err != nil) != (test.back == "") || c != test.want {
			t.Errorf("Parse(%q) = %+v, %v, want %+v", test.text, c, err, test.want)
			continue
		}
		if err == nil && c.Text(41) != test.back {
			t.Errorf("the text of %q = %q, want %q", test.text, c.Text(41), test.back)
		}
	}
}

func TestAttr(t *testing.T) {
	const net = 1<<12 | 1<<13
	for _, test := range []struct {
		b    []byte
		want Caps
	}{
		{[]byte{1, 0, 0, 1, 0, 0x30, 0, 0, 0, 0, 0, 0}, Caps{Effective: net, Permitted: net}},
		{[]byte{0, 0, 0, 2, 0, 0x30, 0, 0, 0, 0x30, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0}, Caps{Permitted: net | 1<<32, Inheritable: net | 1<<40}},
		{[]byte{1, 0, 0, 3, 0, 0x30, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xe8, 3, 0, 0}, Caps{Effective: net, Permitted: net, Root: 1000}},
	} {
		c, err := Unmarshal(test.b)
		if err != nil || c != test.want {
			t.Errorf("Unmarshal(%x) = %+v, %v, want %+v", test.b, c, err, test.want)
		}
		if b, ok := c.Marshal(); !ok || test.b[3] != 1 && !bytes.Equal(b, test.b) {
			t.Errorf("Marshal of %+v = %x, %v, want %x", c, b, ok, test.b)
		}
		for _, bad := range [][]byte{nil, test.b[:3], test.b[:len(test.b)-1], append(bytes.Clone(test.b), 0), append([]byte{0, 0, 0, 4}, test.b[4:]...)} {
			if c, err := Unmarshal(bad); err != ErrFormat {
				t.Errorf("Unmarshal(%x) = %+v, %v", bad, c, err)
			}
		}
	}
	if b, ok := (Caps{Effective: 1, Permitted: 3}).Marshal(); ok {
		t.Errorf("an effective set that is not all: %x", b)
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{"cap_chown,63=ep all-e", "=eip 0x1f-p+i", "ALL=+p 1-p"} {
		f.Add(s, 41)
	}
	f.Fuzz(func(t *testing.T, s string, known int) {
		if known < 1 || known > Max {
			return
		}
		c, err := Parse(s, known)
		if err != nil {
			return
		}
		// The text form of a set that the kernel does not know all of can
		// name no more than that of the reference does.
		if again, err := Parse(c.Text(known), known); err != nil || again != c {
			t.Errorf("%q gives %+v, and its text %q gives %+v, %v", s, c, c.Text(known), again, err)
		}
	})
}
