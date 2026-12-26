//go:build unix && (!tinygo || linux)

package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestRestrictedAsBash runs a restricted shell, by -r and under the name
// rbash, and compares it with bash 5.3 (D39). The restrictions start after
// the startup files, so ~/.bashrc of an interactive rbash may cd. A script
// with no #! line runs without them. The test skips when bash 5.3 is not
// on the path.
func TestRestrictedAsBash(t *testing.T) {
	bash := findBash53(t)
	if bash == "" {
		t.Skip("bash 5.3 is not on the path")
	}
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "noshebang"), []byte("echo \"in script $-\"; cd /; pwd\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".bash_profile"), []byte("cd /; echo \"profile $-\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const script = `echo "$-"; shopt restricted_shell; cd /; echo $?; f; noshebang; set +r; echo $?; echo x > out; command -p true; exec true; echo end`
	env := []string{"HOME=" + dir, "PATH=" + bin + ":" + os.Getenv("PATH"), "BASH_FUNC_f%%=() { echo f; }"}
	for _, argv := range [][]string{
		{"bash", "-r", "-c", script},
		{"rbash", "-c", script},
		{"-rbash", "-c", script},
	} {
		t.Run(strings.Join(argv[:len(argv)-1], " "), func(t *testing.T) {
			if argv[0] == "-rbash" {
				// The bash of FreeBSD, NetBSD and OpenBSD is built without
				// NON_INTERACTIVE_LOGIN_SHELLS.
				if out, _, _ := runProgram(t, 30*time.Second, bash, env, "-bash", "-c", ":"); out == "" {
					t.Skip("this bash reads no ~/.bash_profile for a login shell with -c")
				}
			}
			want, wantErr, wantSt := runProgram(t, 30*time.Second, bash, env, argv...)
			got, gotErr, gotSt := runProgram(t, 30*time.Second, self, append(env, asHail+"=1", systemProfileVar+"=/nonexistent"), argv...)
			if got != want || gotErr != wantErr || gotSt.Code != wantSt.Code {
				t.Errorf("hail gives %q, %q, %d, and bash %q, %q, %d", got, gotErr, gotSt.Code, want, wantErr, wantSt.Code)
			}
		})
	}
}
