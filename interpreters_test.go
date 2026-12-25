//go:build !no_applets && !no_applet_perl && !no_applet_python3 && unix && !tinygo && !386 && !arm && !mips && !mipsle

package main

import (
	"os"
	"testing"
)

// TestShell runs the guests through the shell of hail, from a
// link on PATH, as a user runs them.
func TestShell(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	for _, name := range []string{"perl", "python3"} {
		if err := os.Symlink(self, dir+"/"+name); err != nil {
			t.Fatal(err)
		}
	}
	script := `PATH=` + dir + `:$PATH
perl -e 'print "perl $$\n"' | sed 's/[0-9][0-9]*/N/'
python3 -c 'import os; print("python", os.getcwd() == "` + dir + `")'
perl -e 'exit 4'; echo "status $?"
x=$(python3 -c 'print(6 * 7)'); echo "$x"
type perl`
	r := runGuest(t, dir, "", "hail", "-c", script)
	want := "perl N\npython True\nstatus 4\n42\nperl is hashed (" + dir + "/perl)\n"
	if r.stdout != want || r.code() != 0 {
		t.Errorf("hail = %q, %d, %q, want %q", r.stdout, r.code(), r.stderr, want)
	}
}
