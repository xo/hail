//go:build !tinygo && !js && !wasip1

package rsync

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// files writes files with their names as their data.
func (l *lab) files(names ...string) {
	l.t.Helper()
	for _, name := range names {
		p := filepath.Join(l.dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			l.t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(name+"\n"), 0o644); err != nil {
			l.t.Fatal(err)
		}
	}
}

// clear removes the target.
func (l *lab) clear() {
	l.t.Helper()
	if err := os.RemoveAll(filepath.Join(l.dir, "dst")); err != nil {
		l.t.Fatal(err)
	}
}

// refusals holds options that an old version of the protocol cannot carry, and
// what hail says about them. The reference refuses each one, too.
var refusals = []struct {
	version, options, text string
	// way is the only way that fails, or "".
	way string
}{
	{"28", "-aA", "--acls requires protocol 30 or higher", ""},
	{"28", "-aX", "--xattrs requires protocol 30 or higher", ""},
	{"28", "-am", "--prune-empty-dirs requires protocol 29 or higher (negotiated 28).", ""},
	{"28", "-a --compare-dest=/one --compare-dest=/two", "requires protocol 29 or higher (negotiated 28).", ""},
	{"28", "-a --inplace --link-dest=/one", "requires protocol 29 or higher (negotiated 28).", ""},
	{"27", "-aU", "--atimes requires protocol 28 or higher (negotiated 27).", ""},
	{"28", "-a --filter=:C", "filter rules are too modern for remote rsync", "push"},
	{"28", "-a --filter=-/_f", "filter rules are too modern for remote rsync", "push"},
	{"28", "-a --filter=-!_f", "filter rules are too modern for remote rsync", "push"},
	{"28", "-aF", "filter rules are too modern for remote rsync", "push"},
	{"28", "-aFF", "filter rules are too modern for remote rsync", "push"},
	{"28", "-a --delete-excluded --filter=P_x", "filter rules are too modern for remote rsync", "push"},
}

// TestRefused makes sure that hail ends with a message when an old version of
// the protocol cannot carry an option, and that the target stays as it was.
func TestRefused(t *testing.T) {
	l := newLab(t)
	l.files("src/f")
	for _, r := range refusals {
		for _, p := range l.pairs() {
			if p.client != l.hail {
				continue
			}
			t.Run(p.name+", "+r.version+" "+strings.NewReplacer("/", "", ":", "", "*", "").Replace(r.options), func(t *testing.T) {
				l := *l
				l.t = t
				l.clear()
				l.files("dst/f")
				before := l.snapshot("dst")
				args := l.args(p, append([]string{"--protocol=" + r.version}, strings.Fields(r.options)...), "src/", "dst")
				a := l.run(p.client, args...)
				if r.way != "" && r.way != p.way {
					return
				}
				if strings.Contains(a.err, "not supported on this client") {
					t.Skip("the system does not have this")
				}
				if a.status != exitProtocol || !strings.Contains(a.err, r.text) {
					t.Errorf("the status is %d, with %q", a.status, a.err)
				}
				same(t, before, l.snapshot("dst"), trim)
			})
		}
	}
}

// trimSecond takes away what an old version cannot send.
func trimSecond(p string, s *shot) {
	trim(p, s)
	s.mtime = s.mtime.Truncate(time.Second)
}

// oldVersions holds the versions whose numbers have a fixed size, and the first
// one after them.
var oldVersions = []string{"27", "28", "29", "30"}

// TestUnreadable makes sure that a run with a file that the sender cannot read
// ends, and copies the other files. The versions before 30 have no word for
// such a file.
func TestUnreadable(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("every file can be read")
	}
	l := newLab(t)
	l.files("src/a", "src/b", "src/c", "src/d/e")
	if err := os.Link(filepath.Join(l.dir, "src/a"), filepath.Join(l.dir, "src/z")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"src/a", "src/d/e"} {
		if err := os.Chmod(filepath.Join(l.dir, name), 0); err != nil {
			t.Fatal(err)
		}
	}
	for _, version := range oldVersions {
		for _, p := range l.pairs() {
			for _, options := range []string{"-a", "-aH", "-aH --delay-updates"} {
				t.Run(version+", "+p.name+" "+options, func(t *testing.T) {
					l := *l
					l.t = t
					l.clear()
					a := l.run(p.client, l.args(p, append(strings.Fields(options), "--protocol="+version), "src/", "dst")...)
					if a.status != exitPartial || !strings.Contains(a.err, "ermission denied") {
						t.Errorf("the status is %d, with %q", a.status, a.err)
					}
					all := l.snapshot("dst")
					if all["b"].data == "" || all["c"].data == "" {
						t.Errorf("the target holds only %v", all)
					}
				})
			}
		}
	}
}

// TestGroups copies a pipe and a hard link whose group is not that of the file
// before them. The bits that say so have two meanings before version 30.
func TestGroups(t *testing.T) {
	groups, err := os.Getgroups()
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("the system has no groups")
	}
	l := newLab(t)
	l.files("src/a", "src/c", "src/e")
	at := func(name string) string { return filepath.Join(l.dir, "src", name) }
	if err := exec.Command("mkfifo", at("b")).Run(); err != nil {
		t.Skip("the system has no pipes with names")
	}
	if err := os.Link(at("c"), at("d")); err != nil {
		t.Fatal(err)
	}
	other := false
	for _, g := range groups {
		if g != os.Getgid() && os.Chown(at("b"), -1, g) == nil && os.Chown(at("c"), -1, g) == nil {
			other = true
			break
		}
	}
	if !other {
		t.Skip("the user has only one group")
	}
	for _, version := range oldVersions {
		for _, p := range l.pairs() {
			t.Run(version+", "+p.name, func(t *testing.T) {
				l := *l
				l.t = t
				l.clear()
				l.copy(p, []string{"-aH", "--protocol=" + version}, "src/", "dst")
				same(t, l.snapshot("src"), l.snapshot("dst"), trimSecond)
			})
		}
	}
}

// openrsync returns the openrsync of the host, or "".
func openrsync() string {
	for _, name := range []string{"openrsync", "/usr/bin/openrsync", "/usr/bin/rsync"} {
		p, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		// The one of OpenBSD knows no --version, and names itself in its usage.
		if out, _ := exec.Command(p, "--version").CombinedOutput(); strings.Contains(string(out), "openrsync") {
			return p
		}
	}
	return ""
}

// TestOpenrsync copies with the openrsync of the host in the place of the
// reference: that of OpenBSD, or that of macOS.
func TestOpenrsync(t *testing.T) {
	open := openrsync()
	if open == "" {
		t.Skip("the host has no openrsync")
	}
	l := newLab(t)
	l.reference = open
	for _, p := range l.pairs() {
		if p.client != open && p.other != open {
			continue
		}
		for _, options := range []string{"-a", "-a --delete", "-av --delete", "-aI", "-rlt", "-a --timeout=20"} {
			t.Run(p.name+" "+options, func(t *testing.T) {
				l := *l
				l.t = t
				for _, name := range []string{"src", "dst"} {
					if err := os.RemoveAll(filepath.Join(l.dir, name)); err != nil {
						t.Fatal(err)
					}
				}
				l.files("src/a", "src/a.b", "src/a-b", "src/d/one", "src/d/e/two", "src/f")
				big := []byte(strings.Repeat("a line of a large file\n", 40000))
				if err := os.WriteFile(filepath.Join(l.dir, "src/big"), big, 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("d/one", filepath.Join(l.dir, "src/link")); err != nil {
					t.Fatal(err)
				}
				l.copy(p, strings.Fields(options), "src/", "dst")
				same(t, l.snapshot("src"), l.snapshot("dst"), trimSecond)
				// A part of the large file changes, and files come and go.
				copy(big[len(big)/2:], "another text")
				if err := os.WriteFile(filepath.Join(l.dir, "src/big"), append(big, "more\n"...), 0o600); err != nil {
					t.Fatal(err)
				}
				l.files("src/new/n", "src/f")
				if strings.Contains(options, "--delete") {
					l.files("dst/gone/g", "dst/lost")
				}
				l.copy(p, strings.Fields(options), "src/", "dst")
				same(t, l.snapshot("src"), l.snapshot("dst"), trimSecond)
			})
		}
	}
}
