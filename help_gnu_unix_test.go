//go:build gnubash && unix

package main

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"
)

// TestGNUHelpAsBash runs help and --help in a build with the tag gnubash,
// under the name bash, and compares the output with what bash 5.3 gives
// (D38). It skips when bash 5.3 is not on the path.
func TestGNUHelpAsBash(t *testing.T) {
	bash := findBash53(t)
	if bash == "" {
		t.Skip("bash 5.3 is not on the path")
	}
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	const script = `help -x
help -- | sed 1d
command help -s help
builtin help -d shift
shift --help
help -s builtin shift
help -s 'read*'
help -s rea
help :
help -m cd
help -d 'r*' 's*'
help variables | tail -3
help nosuch
enable -n echo; help | grep -c '\*'
COLUMNS=50 help | sed 1d
LANG=C.UTF-8 COLUMNS=60 help | sed 1d
cd --help | head -3
`
	dir := t.TempDir()
	file := filepath.Join(dir, "help.sh")
	if err := os.WriteFile(file, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	env := []string{"HOME=" + dir, "PATH=" + os.Getenv("PATH")}
	want, wantErr, wantSt := runProgram(t, 60*time.Second, bash, env, "bash", file)
	got, gotErr, gotSt := runProgram(t, 60*time.Second, self, append(env, asHail+"=1"), "bash", file)
	// The bash on the path can carry patches that hail does not follow.
	version := regexp.MustCompile(`GNU bash, version [^ ]+`)
	want = version.ReplaceAllString(want, "GNU bash, version X")
	got = version.ReplaceAllString(got, "GNU bash, version X")
	if got != want || gotErr != wantErr || gotSt.Code != wantSt.Code {
		t.Errorf("hail gives\n%s\n%s\nstatus %d\nand bash\n%s\n%s\nstatus %d", got, gotErr, gotSt.Code, want, wantErr, wantSt.Code)
	}
}
