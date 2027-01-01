package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// setIDPrefix returns the command that runs its arguments with the real user and
// group ID 1 and the effective IDs 0, as a program with the set-user-ID bit that
// calls system(3) runs its shell. Without root, it runs in a new user namespace.
// It returns nil when the system cannot do that.
func setIDPrefix(t *testing.T) []string {
	t.Helper()
	path := func(name string) string {
		for _, dir := range []string{"/usr/bin", "/bin", "/usr/sbin", "/sbin"} {
			if info, err := os.Stat(filepath.Join(dir, name)); err == nil && !info.IsDir() {
				return filepath.Join(dir, name)
			}
		}
		return ""
	}
	setpriv, unshare := path("setpriv"), path("unshare")
	if setpriv == "" {
		return nil
	}
	cmd := []string{setpriv, "--ruid=1", "--rgid=1", "--clear-groups", "--"}
	if os.Geteuid() != 0 {
		if unshare == "" {
			return nil
		}
		cmd = append([]string{unshare, "--user", "--map-root-user", "--map-auto", "--"}, cmd...)
	}
	if _, _, st := runProgram(t, 20*time.Second, cmd[0], os.Environ(), append(slices.Clone(cmd), "/bin/true")...); st.Code != 0 {
		return nil
	}
	return cmd
}

// TestPrivilegedAsBash compares hail with bash 5.3 in a shell that starts with
// other effective IDs than real ones, with and without -p (D56, W110). The user
// controls the environment, so none of it may run.
func TestPrivilegedAsBash(t *testing.T) {
	bash := findBash53(t)
	if bash == "" {
		t.Skip("bash 5.3 is not on the path")
	}
	self, err := os.Executable()
	if err != nil {
		t.Skipf("finding the test binary: %v", err)
	}
	prefix := setIDPrefix(t)
	if prefix == nil {
		t.Skip("the system gives no process with other effective IDs")
	}
	// The user with the ID 1 must reach the folder and the binary.
	dir, err := os.MkdirTemp("", "hail-setid")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	link := func(shell, target string) {
		if err := os.MkdirAll(filepath.Join(dir, shell), 0o755); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"bash", "sh"} {
			if err := os.Symlink(target, filepath.Join(dir, shell, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	link("gnu", bash)
	link("hail", self)
	for name, text := range map[string]string{
		"envfile":  "echo \"envfile ran as $EUID\"\n",
		".bashrc":  "echo \"bashrc ran as $EUID\"\n",
		".profile": "echo \"profile ran as $EUID\"\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const noshebang = "id -u; f; echo \"$-\"; echo \"$SHELLOPTS\"; echo \"$0\" \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "noshebang"), []byte(noshebang), 0o755); err != nil {
		t.Fatal(err)
	}
	// The user can enter held, and not the folder that holds it.
	held := filepath.Join(dir, "closed", "held")
	if err := os.MkdirAll(held, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(held, "file"), []byte("data\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Dir(held), 0o700); err != nil {
		t.Fatal(err)
	}
	env := []string{
		"HOME=" + dir, "PATH=/usr/bin:/bin", "LC_ALL=C",
		"BASH_ENV=" + dir + "/envfile", "ENV=" + dir + "/envfile",
		"SHELLOPTS=noglob:xtrace", "BASHOPTS=nullglob", "PS4=$(echo PS4 ran >&2)+ ",
		"CDPATH=/usr", "GLOBIGNORE=/*", "BASH_FUNC_f%%=() { echo f ran; }", "BASH_FUNC_id%%=() { echo id ran; }",
	}
	const script = `echo "$- $UID $EUID"; echo "$SHELLOPTS"; shopt nullglob; f 2>/dev/null; echo $?; id -u; id -ru; id -g; echo /et[c]; cd /; cd bin >/dev/null; pwd; env | grep -c '^BASH_FUNC_'`
	for _, tt := range []struct {
		name string
		args []string
	}{
		{"bash", []string{"bash", "-c", script}},
		{"sh", []string{"sh", "-c", script}},
		{"bash with -p", []string{"bash", "-p", "-c", script}},
		{"sh with -p", []string{"sh", "-p", "-c", script}},
		{"bash with -p and +p", []string{"bash", "-p", "+p", "-c", script}},
		{"bash with -o privileged", []string{"bash", "-o", "privileged", "-c", script}},
		{"interactive bash", []string{"bash", "-i", "-c", `id -u; echo "$-"`}},
		{"interactive sh", []string{"sh", "-i", "-c", `id -u; echo "$-"`}},
		{"interactive bash with -p", []string{"bash", "-p", "-i", "-c", `id -u; echo "$-"`}},
		{"interactive sh with -p", []string{"sh", "-p", "-i", "-c", `id -u; echo "$-"`}},
		{"-p with equal IDs", []string{"bash", "-p", "-c", "set -p; " + script}},
		{"interactive bash with -p and equal IDs", []string{"bash", "-p", "-i", "-c", `id -u; echo "$-"`}},
		{"login bash with -p and equal IDs", []string{"bash", "-p", "-l", "-c", `id -u; echo "$-"`}},
		{"interactive sh with -p and equal IDs", []string{"sh", "-p", "-i", "-c", `id -u; echo "$-"`}},
		{"GLOBIGNORE that the script sets", []string{"bash", "-c", "cd /; echo et[c]; GLOBIGNORE=etc; echo et[c]"}},
		{"GLOBIGNORE that a privileged script sets", []string{"bash", "-p", "-c", "cd /; echo et[c]; GLOBIGNORE=etc; echo et[c]; set +p; echo et[c]; GLOBIGNORE=etc; echo et[c]; set -p; echo et[c]"}},
		{"CDPATH that the script sets", []string{"bash", "-c", "CDPATH=/usr; cd bin; pwd"}},
		{"script without #! in a privileged shell", []string{"bash", "-p", "-c", dir + "/noshebang a b; id -u"}},
		{"no trace: script without #! with equal IDs", []string{"bash", "-c", dir + "/noshebang a b"}},
		{"script without #! with -p and equal IDs", []string{"bash", "-p", "-c", dir + "/noshebang a b"}},
		{"no trace: GLOBIGNORE of the environment with equal IDs", []string{"bash", "+f", "-c", "set +f; cd /; echo et[c]; GLOBIGNORE=$GLOBIGNORE:etc; echo et[c]"}},
		{"held folder", []string{"bash", "-c", "pwd; cat file; cat <file; echo *; test -e file; echo $?; ls; cd .; echo $?; cd .. 2>/dev/null; echo $?"}},
		{"held folder after set +p", []string{"bash", "-p", "-c", "set +p; cat file; cat <file; echo *"}},
		{"login bash", []string{"bash", "-l", "-c", "id -u"}},
		{"set +p", []string{"bash", "-p", "-c", `id -u; set +p; id -u; id -g; echo "$-"; set -p; id -u`}},
		{"xtrace of root", []string{"bash", "-p", "-c", "set -x; echo one"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			run := func(shell string, env []string) (string, string, int) {
				prefix := prefix
				if strings.Contains(tt.name, "equal IDs") {
					prefix = nil
				}
				if strings.HasPrefix(tt.name, "held folder") {
					prefix = append(slices.Clone(prefix), "/usr/bin/env", "-C", held)
				}
				if strings.HasPrefix(tt.name, "no trace") {
					// The marks of set -x differ in a file of BASH_ENV, and in a
					// script without #! (W346).
					prefix = append(slices.Clone(prefix), "/usr/bin/env", "SHELLOPTS=noglob")
				}
				argv := slices.Concat(prefix, []string{filepath.Join(dir, shell, tt.args[0])}, tt.args[1:])
				out, errs, st := runProgram(t, 30*time.Second, argv[0], env, argv...)
				return out, strings.ReplaceAll(errs, filepath.Join(dir, shell), ""), st.Code
			}
			want, wantErr, wantCode := run("gnu", env)
			got, gotErr, gotCode := run("hail", append(slices.Clone(env), asHail+"=1", systemProfileVar+"=/nonexistent"))
			if got != want || gotErr != wantErr || gotCode != wantCode {
				t.Errorf("hail gives:\n%s%s%d\nbash gives:\n%s%s%d", got, gotErr, gotCode, want, wantErr, wantCode)
			}
		})
	}
}
