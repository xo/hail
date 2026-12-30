package tput

import (
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/tinfo"
	"github.com/xo/hail/applets/internal/tinfo/tinfotest"
	"github.com/xo/hail/vfs"
)

// padding is a mark of padding, which some releases of tput write as it is.
var padding = regexp.MustCompile(`\$<[^>]*>`)

// termcapNames are the names of termcap for those of terminfo.
var termcapNames = map[string]string{
	"cols": "co", "lines": "li", "am": "am", "clear": "cl", "cup 5 10": "cm 5 10", "cuu1": "up", "el": "ce",
	"smso": "so", "rmso": "se", "kcuu1": "ku",
}

// TestSystemSource compares tput with that of FreeBSD and NetBSD, on terminals
// of the text file of the system. hail does not hold most of them itself.
func TestSystemSource(t *testing.T) {
	if runtime.GOOS != "freebsd" && runtime.GOOS != "netbsd" {
		t.Skip("only FreeBSD and NetBSD have a database that is one text file")
	}
	inv := &applet.Invocation{FS: vfs.OS(), Dir: "/"}
	sources := tinfo.Sources(inv)
	if len(sources) == 0 {
		t.Fatal("the system has no text file of terminals")
	}
	if dbs := tinfo.Databases(inv); len(dbs) != 0 {
		t.Skipf("this system has the compiled entries %q too", dbs)
	}
	system := func(term, args string) (string, bool) {
		argv := append([]string{"env", "TERM=" + term, "tput"}, strings.Fields(args)...)
		out, _, status := applettest.Reference(t, nil, argv...)
		return padding.ReplaceAllString(string(out), ""), status == 0
	}
	// tput of FreeBSD takes the names of termcap.
	move, _ := system("vt100", "cup 5 10")
	termcap := move != "\x1b[6;11H"
	for _, term := range []string{"wy60", "adm3a", "vt52", "vt420", "hp2626", "xterm", "xterm-256color", "vt100", "screen"} {
		_, place, err := tinfo.Find(inv, term)
		if err != nil || place != sources[0] {
			t.Errorf("%s: got the place %q, %v; want %q", term, place, err, sources[0])
			continue
		}
		for info, name := range termcapNames {
			asked := info
			if termcap {
				asked = name
			}
			want, ok := system(term, asked)
			for _, args := range []string{info, name} {
				res := tinfotest.Run(Tput, []string{"TERM=" + term}, "", strings.Fields(args)...)
				if runtime.GOOS == "netbsd" && info == "clear" {
					// tput of ncurses also erases the lines that scrolled away,
					// and that of NetBSD does not.
					res.Stdout = strings.TrimSuffix(res.Stdout, "\x1b[3J")
				}
				if got := padding.ReplaceAllString(res.Stdout, ""); got != want || (res.Status == 0) != ok {
					t.Errorf("%s: tput %s: got %s, want %q with success %t", term, args, res, want, ok)
				}
			}
		}
	}
}
