package proc

import (
	"testing"

	"github.com/xo/hail/applet"
)

func TestSameName(t *testing.T) {
	for _, test := range []struct {
		a, b          string
		unix, windows bool
	}{
		{"sh", "sh", true, true},
		{"sh", "SH", false, true},
		{"notepad.exe", "notepad", false, true},
		{"Notepad.EXE", "notepad.exe", false, true},
		{"/c/Windows/notepad.exe", "/C/windows/Notepad", false, true},
		{".exe", "", false, false},
		{"a.exe.exe", "a", false, false},
		{"sh", "bash", false, false},
	} {
		if got := sameName(test.a, test.b, false); got != test.unix {
			t.Errorf("%q and %q on Unix: got %v", test.a, test.b, got)
		}
		if got := sameName(test.a, test.b, true); got != test.windows {
			t.Errorf("%q and %q on Windows: got %v", test.a, test.b, got)
		}
	}
}

func TestBase(t *testing.T) {
	for _, test := range []struct{ p, unix, windows string }{
		{"/bin/sh", "sh", "sh"},
		{`C:\Windows\notepad.exe`, `C:\Windows\notepad.exe`, "notepad.exe"},
		{`C:/a\b`, `a\b`, "b"},
	} {
		if got := base(test.p, false); got != test.unix {
			t.Errorf("%q on Unix: got %q", test.p, got)
		}
		if got := base(test.p, true); got != test.windows {
			t.Errorf("%q on Windows: got %q", test.p, got)
		}
	}
}

// otherProcs is a part Procs with its own names of terminals and its own
// length of a name.
type otherProcs struct{ applet.Procs }

func (otherProcs) TTYName(tty int64) (string, bool) { return "ttyp1", tty == 0x501 }
func (otherProcs) CommLen() int                     { return 19 }

func TestTerminal(t *testing.T) {
	for _, test := range []struct {
		procs applet.Procs
		tty   string
		want  string
	}{
		{&applet.FileProcs{}, "0", "?"},
		{&applet.FileProcs{}, "34819", "pts/3"},
		{otherProcs{}, "0", "?"},
		{otherProcs{}, "1281", "ttyp1"},
		{otherProcs{}, "1282", "?"},
	} {
		p := &Proc{procs: test.procs, stat: []string{"S", "1", "1", "1", test.tty}}
		if got := p.Terminal(); got != test.want {
			t.Errorf("terminal %s: got %q, want %q", test.tty, got, test.want)
		}
	}
	if n := CommLen(otherProcs{}); n != 19 {
		t.Errorf("length of a name: got %d, want 19", n)
	}
	if n := CommLen(nil); n != 15 {
		t.Errorf("length of a name on Linux: got %d, want 15", n)
	}
}

func (otherProcs) UserName(pid int) (string, bool) { return "DWM-1", pid == 4 }

func TestAccount(t *testing.T) {
	for _, test := range []struct {
		procs applet.Procs
		pid   int
		want  string
	}{{otherProcs{}, 4, "DWM-1"}, {otherProcs{}, 5, "?"}, {&applet.FileProcs{}, 4, "?"}, {nil, 4, "?"}} {
		if got := Account(test.procs, test.pid); got != test.want {
			t.Errorf("process %d: got %q, want %q", test.pid, got, test.want)
		}
	}
}
