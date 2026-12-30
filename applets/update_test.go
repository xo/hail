package applets

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/rar"
	"github.com/xo/hail/applets/sevenzip"
	"github.com/xo/hail/applets/zip"
	"github.com/xo/hail/vfs"
)

// TestUpdateArchive changes an archive that exists, in a folder of the
// system. The applet reads the old archive while it writes the new one over
// it, and Windows refuses that unless the old one is open for it. The golden
// cases run in memory and cannot see this.
func TestUpdateArchive(t *testing.T) {
	for _, c := range []struct {
		cmd         *applet.Command
		add, remove []string
		lister      *applet.Command
		list        []string
	}{
		{zip.Zip, []string{"-q", "a.zip"}, []string{"-q", "-d", "a.zip"}, zip.Unzip, []string{"-l", "a.zip"}},
		{sevenzip.SevenZip, []string{"a", "a.7z"}, []string{"d", "a.7z"}, sevenzip.SevenZip, []string{"l", "-ba", "a.7z"}},
		{rar.Rar, []string{"a", "-idq", "a.rar"}, []string{"d", "-idq", "a.rar"}, rar.Rar, []string{"lb", "a.rar"}},
	} {
		t.Run(c.cmd.Name, func(t *testing.T) {
			dir := t.TempDir()
			for _, name := range []string{"one", "two"} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			run := func(cmd *applet.Command, args ...string) string {
				t.Helper()
				var stdout, stderr bytes.Buffer
				res := cmd.Run(t.Context(), &applet.Invocation{
					Args: append([]string{cmd.Name}, args...), Applet: cmd.Name,
					Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
					FS: vfs.OS(), Dir: filepath.ToSlash(dir), Env: applet.Environ{"LC_ALL=C"}, Umask: 0o22, Host: applet.SystemHost(),
				})
				if res.Status != 0 {
					t.Fatalf("%s %q = %d, %q, %q", cmd.Name, args, res.Status, stdout.String(), stderr.String())
				}
				return stdout.String()
			}
			run(c.cmd, append(c.add[:len(c.add):len(c.add)], "one")...)
			run(c.cmd, append(c.add[:len(c.add):len(c.add)], "two")...)
			if s := run(c.lister, c.list...); !strings.Contains(s, "one") || !strings.Contains(s, "two") {
				t.Errorf("the archive after two adds lists %q", s)
			}
			run(c.cmd, append(c.remove[:len(c.remove):len(c.remove)], "one")...)
			if s := run(c.lister, c.list...); strings.Contains(s, "one") || !strings.Contains(s, "two") {
				t.Errorf("the archive after the removal lists %q", s)
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 3 {
				t.Errorf("the folder holds %v (%v), want three files", entries, err)
			}
		})
	}
}
