package app

import (
	"context"
	"fmt"
	"io/fs"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/head"
	"github.com/xo/hail/applets/hostid"
	"github.com/xo/hail/applets/hostname"
	"github.com/xo/hail/applets/id"
	"github.com/xo/hail/applets/od"
	"github.com/xo/hail/applets/stat"
	"github.com/xo/hail/applets/uname"
	"github.com/xo/hail/vfs"
	"github.com/xo/terminfo"
)

// TestHostedSystem checks the system that a hosted shell makes up: what
// uname, hostname and hostid print, and the name of the host in $HOSTNAME
// and in a prompt, in the shell and in a nested shell (W140).
func TestHostedSystem(t *testing.T) {
	withTestApplets(t, uname.Uname, uname.Arch, hostname.Hostname, hostname.Dnsdomainname, hostid.Hostid)
	// sh runs as a nested shell, as in the browser
	start := canStart
	t.Cleanup(func() { canStart = start })
	canStart = false
	script := strings.Join([]string{
		"uname -a; uname -snrm; arch",
		"hostname; hostname -f; hostname -i; hostname -y; dnsdomainname; echo dns=$?",
		"hostid",
		`echo "host=$HOSTNAME"; PS1='\u@\h:\$ '; echo "prompt=${PS1@P}"`,
		`sh -c 'echo "nested=$HOSTNAME"; uname -n'`,
	}, "\n")
	h := startHosted(t, "hail", "-c", script)
	if st := h.wait(); st != 0 {
		t.Errorf("status = %d, want 0: %q", st, h.scr.String())
	}
	release := strings.TrimPrefix(version(), "v")
	out := h.scr.String()
	for _, want := range []string{
		"Linux hail " + release + " #1 hail in a web page wasm32 GNU/Linux\r\n" +
			"Linux hail " + release + " wasm32\r\nwasm32\r\n",
		"hail\r\nhail\r\n127.0.1.1\r\n(none)\r\n\r\ndns=0\r\n",
		"007f0101\r\n",
		"host=hail\r\nprompt=user@hail:$ \r\n",
		"nested=hail\r\nhail\r\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("screen = %q, want it to hold %q", out, want)
		}
	}
}

// TestHostedDevices checks the files of /dev that a hosted shell gets in a
// file system in memory, and that each device gives what Linux gives
// (W139).
func TestHostedDevices(t *testing.T) {
	withTestApplets(t, head.Head, od.Od, stat.Stat)
	script := strings.Join([]string{
		"stat -c '%A %t,%T %U:%G %n' /dev/null /dev/zero /dev/full /dev/random /dev/urandom",
		"echo gone > /dev/null; head -c 10 /dev/null; echo null=$?",
		"head -c 4 /dev/zero | od -An -tx1",
		"head -c 4 /dev/full | od -An -tx1",
		"echo x > /dev/full || echo full=$?",
		`r=$(head -c 8 /dev/urandom | od -An -tx1); [ ${#r} = 24 ] && [ "$r" != " 00 00 00 00 00 00 00 00" ] && echo random`,
		"stat -c '%N' /dev/stdin /dev/stdout /dev/stderr /dev/fd",
		"echo out > /dev/stdout; head -c 2 /dev/stdin < /dev/zero | od -An -tx1",
	}, "\n")
	h := startHosted(t, "hail", "-c", script)
	if st := h.wait(); st != 0 {
		t.Errorf("status = %d, want 0: %q", st, h.scr.String())
	}
	out := h.scr.String()
	for _, want := range []string{
		"crw-rw-rw- 1,3 root:root /dev/null\r\n" +
			"crw-rw-rw- 1,5 root:root /dev/zero\r\n" +
			"crw-rw-rw- 1,7 root:root /dev/full\r\n" +
			"crw-rw-rw- 1,8 root:root /dev/random\r\n" +
			"crw-rw-rw- 1,9 root:root /dev/urandom\r\n",
		"null=0\r\n",
		" 00 00 00 00\r\n 00 00 00 00\r\n",
		"echo: write error: No space left on device\r\nfull=1\r\n",
		"random\r\n",
		"/dev/stdin -> /proc/self/fd/0\r\n/dev/stdout -> /proc/self/fd/1\r\n" +
			"/dev/stderr -> /proc/self/fd/2\r\n/dev/fd -> /proc/self/fd\r\n",
		"out\r\n 00 00\r\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("screen = %q, want it to hold %q", out, want)
		}
	}
}

// TestHostedSystemFiles checks that a hosted shell finds a link in
// /usr/bin for each applet and shell, through /bin, and runs the applet of
// the link, by its name and by its path. It checks the terminfo entry too.
func TestHostedSystemFiles(t *testing.T) {
	greet := &applet.Command{
		Name: "greet",
		Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
			fmt.Fprintf(inv.Stdout, "greet as %s: %s\n", inv.Args[0], strings.Join(inv.Args[1:], " "))
			return applet.Exit(0)
		},
	}
	withTestApplets(t, greet, id.Id, id.Whoami, stat.Stat)
	start := canStart
	t.Cleanup(func() { canStart = start })
	canStart = false
	script := strings.Join([]string{
		"PATH=/bin",
		"type greet sh",
		"greet a b",
		"/usr/bin/greet c",
		"hash -t greet",
		"[ -L /usr/bin/greet ] && [ -L /bin ] && echo links",
		"[ -x /usr/bin/hail ] && echo binary",
		"echo /bin/*",
		"id; whoami",
		`echo "uid=$UID euid=$EUID groups=${GROUPS[*]}" home=~ root=~root "shell=$SHELL"`,
		`PS1='\u\$'; echo "prompt=${PS1@P}"`,
		"[ -O ~ ] && [ -G ~ ] && echo home is mine",
		"[ -O /usr/bin/hail ] || echo hail is not mine",
		"stat -c '%U:%G %a %n' /usr/bin/hail /etc/passwd /tmp /root ~",
		"echo made > ~/f; stat -c '%U:%G %n' ~/f",
		"echo no > /etc/f || echo etc is not mine",
		`sh -c 'greet nested; id -un; echo "uid=$UID"'`,
	}, "\n")
	h := startHosted(t, "hail", "-c", script)
	if st := h.wait(); st != 0 {
		t.Errorf("status = %d, want 0: %q", st, h.scr.String())
	}
	out := h.scr.String()
	for _, want := range []string{
		"greet is /bin/greet\r\nsh is /bin/sh\r\n",
		"greet as greet: a b\r\n",
		"greet as /usr/bin/greet: c\r\n",
		"/bin/greet\r\n",
		"links\r\nbinary\r\n",
		"/bin/bash /bin/greet /bin/hail /bin/id /bin/rbash /bin/sh /bin/stat /bin/whoami\r\n",
		"uid=1000(user) gid=1000(user) groups=1000(user),29(audio),44(video),46(plugdev),100(users)\r\nuser\r\n",
		"uid=1000 euid=1000 groups=1000 29 44 46 100 home=/home/user root=/root shell=/bin/hail\r\n",
		"prompt=user$\r\n",
		"home is mine\r\nhail is not mine\r\n",
		"root:root 755 /usr/bin/hail\r\nroot:root 644 /etc/passwd\r\nroot:root 1777 /tmp\r\nroot:root 700 /root\r\nuser:user 755 /home/user\r\n",
		"user:user /home/user/f\r\n",
		"Permission denied\r\netc is not mine\r\n",
		"greet as greet: nested\r\nuser\r\nuid=1000\r\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("screen = %q, want it to hold %q", out, want)
		}
	}
	data, err := fs.ReadFile(h.files, "usr/share/terminfo/x/xterm-256color")
	if err != nil {
		t.Fatal(err)
	}
	ti, err := terminfo.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(ti.Strings[terminfo.ClearScreen]); got != "\x1b[H\x1b[2J" {
		t.Errorf("clear = %q", got)
	}
}

// TestTerminfoEntries checks that each entry decodes with each of its
// capabilities, so that a short name that terminfo does not know fails.
func TestTerminfoEntries(t *testing.T) {
	for _, e := range terminfoEntries {
		ti, err := terminfo.Decode(e.encode())
		if err != nil {
			t.Fatalf("%s: %v", e.name, err)
		}
		if got := strings.Join(ti.Names, "|"); got != e.names {
			t.Errorf("%s: names = %q, want %q", e.name, got, e.names)
		}
		for _, short := range e.bools {
			i := capIndex(terminfo.CapCountBool, terminfo.BoolCapNameShort, short)
			if i < 0 || !ti.Bools[i] {
				t.Errorf("%s: %s is not set", e.name, short)
			}
		}
		for short, v := range e.nums {
			i := capIndex(terminfo.CapCountNum, terminfo.NumCapNameShort, short)
			if i < 0 || ti.Nums[i] != v {
				t.Errorf("%s: %s = %d, want %d", e.name, short, ti.Nums[i], v)
			}
		}
		for short, v := range e.strs {
			i := capIndex(terminfo.CapCountString, terminfo.StringCapNameShort, short)
			if i < 0 || string(ti.Strings[i]) != v {
				t.Errorf("%s: %s = %q, want %q", e.name, short, ti.Strings[i], v)
			}
		}
		for short, v := range e.ext {
			found := false
			for i, n := range ti.ExtStringNames {
				if string(n) == short {
					found = string(ti.ExtStrings[i]) == v
				}
			}
			if !found {
				t.Errorf("%s: extended %s is not %q", e.name, short, v)
			}
		}
	}
}

// TestHostedNestedTerminal checks that test -t finds the console of a
// hosted shell, and that a shell that the hosted shell starts gives the
// console on to its own test -t and to its applets, as usql's \e needs
// for nano.
func TestHostedNestedTerminal(t *testing.T) {
	isterm := &applet.Command{
		Name: "isterm",
		Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
			fmt.Fprintf(inv.Stdout, "%s %t %t\n", inv.Args[1], inv.IsTerminal(0), inv.IsTerminal(1))
			return applet.Exit(0)
		},
	}
	withTestApplets(t, isterm)
	start := canStart
	t.Cleanup(func() { canStart = start })
	canStart = false
	script := strings.Join([]string{
		"PATH=/bin",
		"test -t 1 && echo top is a terminal",
		"isterm top",
		`sh -c 'test -t 1 && echo sh is a terminal; isterm sh'`,
		`sh -c "sh -c 'isterm deep'"`,
		`isterm pipe | { read -r l; echo "$l"; }`,
	}, "\n")
	h := startHosted(t, "hail", "-c", script)
	if st := h.wait(); st != 0 {
		t.Errorf("status = %d, want 0: %q", st, h.scr.String())
	}
	out := h.scr.String()
	for _, want := range []string{
		"top is a terminal\r\ntop true true\r\n",
		"sh is a terminal\r\nsh true true\r\n",
		"deep true true\r\n",
		"pipe true false\r\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("screen = %q, want it to hold %q", out, want)
		}
	}
}

// TestWritePageFile checks that a page can put a file in a directory of
// root, such as /bin, and that a new file and its new directories belong
// to the user of the page, while a file of the system keeps its owner.
func TestWritePageFile(t *testing.T) {
	ns, _, err := hostedFiles(vfs.NewMem(), []string{"greet"})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []struct{ path, data string }{
		{"/bin/prog", "\x7fELF"},
		{"/home/user/a/b/c.txt", "c\n"},
		{"/etc/passwd", passwdText},
		{"/home/user/welcome.txt", "hi\n"},
	} {
		if err := writePageFile(ns, f.path, []byte(f.data)); err != nil {
			t.Fatalf("writePageFile(%q) = %v", f.path, err)
		}
	}
	for _, tt := range []struct {
		path string
		uid  int
	}{
		{"/usr/bin/prog", pageIDs.UID},
		{"/usr/bin", 0},
		{"/home/user/a", pageIDs.UID},
		{"/home/user/a/b", pageIDs.UID},
		{"/home/user/a/b/c.txt", pageIDs.UID},
		{"/home/user/welcome.txt", pageIDs.UID},
		{"/etc/passwd", 0},
	} {
		fsys, name, err := ns.Resolve(tt.path)
		if err != nil {
			t.Fatal(err)
		}
		info, err := fs.Stat(fsys, name)
		if err != nil {
			t.Fatalf("stat %s: %v", tt.path, err)
		}
		if st, ok := vfs.StatOf(info); !ok || st.UID != tt.uid {
			t.Errorf("owner of %s = %+v, want %d", tt.path, st, tt.uid)
		}
	}
}
