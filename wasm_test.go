//go:build unix && !tinygo

package main

// These tests build hail for WebAssembly and run the builds (W13, W19). CI
// does not test these builds (D17), so the tests run only when
// HAIL_WASM_TEST is set, and each one skips when the runtime that it needs
// is not on the path. CONTRIBUTING.md says how to run them.

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// wasmTest skips the test unless HAIL_WASM_TEST is set.
func wasmTest(t *testing.T) {
	t.Helper()
	if os.Getenv("HAIL_WASM_TEST") == "" {
		t.Skip("HAIL_WASM_TEST is not set")
	}
}

// buildWasm builds hail with the compiler, "go" or "tinygo", for the
// target, "wasip1" or "js", and returns the path of the build. It skips
// the test when the compiler is not on the path.
func buildWasm(t *testing.T, compiler, target string) string {
	t.Helper()
	if _, err := exec.LookPath(compiler); err != nil {
		t.Skipf("%s is not on the path", compiler)
	}
	out := filepath.Join(t.TempDir(), "hail.wasm")
	var cmd *exec.Cmd
	if compiler == "go" {
		cmd = exec.Command("go", "build", "-o", out, ".")
		cmd.Env = append(os.Environ(), "GOOS="+target, "GOARCH=wasm")
	} else {
		if target == "js" {
			target = "wasm"
		}
		// D28: every build of TinyGo names the size of the stack.
		cmd = exec.Command("tinygo", "build", "-stack-size=8MB", "-target", target, "-o", out, ".")
	}
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building for %s with %s: %v\n%s", target, compiler, err, b)
	}
	return out
}

// wasiRuntime returns the command line that runs a WASI module with the
// whole file system of the host, the environment env and the arguments
// args, or skips the test when no runtime is on the path.
func wasiRuntime(t *testing.T, env []string) func(wasm string, args ...string) []string {
	t.Helper()
	if _, err := exec.LookPath("wasmtime"); err == nil {
		return func(wasm string, args ...string) []string {
			argv := []string{"wasmtime", "run", "--dir=/", "-W", "max-wasm-stack=8388608"}
			for _, kv := range env {
				argv = append(argv, "--env", kv)
			}
			return append(append(argv, wasm), args...)
		}
	}
	if _, err := exec.LookPath("wazero"); err == nil {
		return func(wasm string, args ...string) []string {
			argv := []string{"wazero", "run", "-mount", "/:/"}
			for _, kv := range env {
				argv = append(argv, "-env", kv)
			}
			return append(append(argv, wasm), args...)
		}
	}
	t.Skip("no WASI runtime, wasmtime or wazero, is on the path")
	return nil
}

func TestWASI(t *testing.T) {
	wasmTest(t)
	for _, compiler := range []string{"go", "tinygo"} {
		t.Run(compiler, func(t *testing.T) {
			dir := t.TempDir()
			bin := filepath.Join(dir, "bin")
			if err := os.Mkdir(bin, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bin, "prog"), []byte("\x7fELF"), 0o755); err != nil {
				t.Fatal(err)
			}
			runtime := wasiRuntime(t, []string{"PATH=" + bin, "PWD=" + dir, "HOME=" + dir})
			wasm := buildWasm(t, compiler, "wasip1")
			tests := []struct {
				name, script, stdout, stderr string
				status                       int
			}{
				{"builtins", `echo hi $((6*7)); printf '%s\n' "$PWD"`, "hi 42\n" + dir + "\n", "", 0},
				{"functions in a pipeline", `f() { echo "f:$1"; }; f a | while read l; do echo "<$l>"; done`, "<f:a>\n", "", 0},
				{"redirections", `echo one > f; echo two >> f; while read l; do echo "[$l]"; done < f`, "[one]\n[two]\n", "", 0},
				{"command substitution", `x=$(echo sub); echo "$x"`, "sub\n", "", 0},
				{"an external command", `prog`, "", "prog: cannot execute: this build of hail cannot start a process", 126},
				{"a command not found", `nosuch`, "", "nosuch: command not found", 127},
				{"the text of an error", `cd /nonexistent`, "", "cd: /nonexistent: No such file or directory", 1},
				{"a refused subshell", `f() { (f); }; f`, "", "fork: Resource temporarily unavailable", 1},
				{"arithmetic recursion", `a=b; b=a; echo $((a))`, "", "expression recursion level exceeded", 1},
			}
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					argv := runtime(wasm, "-c", tt.script)
					cmd := exec.Command(argv[0], argv[1:]...)
					cmd.Dir = dir
					var stdout, stderr strings.Builder
					cmd.Stdout, cmd.Stderr = &stdout, &stderr
					err := cmd.Run()
					status := 0
					if ee, ok := err.(*exec.ExitError); ok {
						status = ee.ExitCode()
					} else if err != nil {
						t.Fatal(err)
					}
					if stdout.String() != tt.stdout || !strings.Contains(stderr.String(), tt.stderr) || status != tt.status {
						t.Errorf("hail = %q, %q, %d, want %q, a stderr that holds %q, %d", stdout.String(), stderr.String(), status, tt.stdout, tt.stderr, tt.status)
					}
				})
			}
		})
	}
}

func TestBrowser(t *testing.T) {
	wasmTest(t)
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not on the path")
	}
	for _, compiler := range []string{"go", "tinygo"} {
		t.Run(compiler, func(t *testing.T) {
			wasm := buildWasm(t, compiler, "js")
			var execJs string
			if compiler == "go" {
				out, err := exec.Command("go", "env", "GOROOT").Output()
				if err != nil {
					t.Fatal(err)
				}
				execJs = filepath.Join(strings.TrimSpace(string(out)), "lib", "wasm", "wasm_exec.js")
			} else {
				out, err := exec.Command("tinygo", "env", "TINYGOROOT").Output()
				if err != nil {
					t.Fatal(err)
				}
				execJs = filepath.Join(strings.TrimSpace(string(out)), "targets", "wasm_exec.js")
			}
			inputs := []string{
				"echo \"hello $((6*7))\"\r",
				"f() { echo \"f:$1\"; }; f a | while read l; do echo \"<$l>\"; done\r",
				"echo text > /tmp/t; read v < /tmp/t; echo \"v=$v\"\r",
				". ~/hello.sh\r",
				"prog; echo \"st=$?\"\r",
				"read x; echo \"got $x\"\r", "typed\r",
				"while :; do :; done; echo after\r", "^C",
				"echo \"int=$?\"; echo $COLUMNS\r",
				"exit 7\r",
			}
			out, err := exec.Command("node", append([]string{"testdata/wasm/host.cjs", execJs, wasm}, inputs...)...).Output()
			if err != nil {
				t.Fatalf("node: %v\n%s", err, out)
			}
			lines := strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)
			var screen string
			if err := json.Unmarshal([]byte(lines[0]), &screen); err != nil || len(lines) < 2 {
				t.Fatalf("node printed %q", out)
			}
			if st, _ := strconv.Atoi(lines[1]); st != 7 {
				t.Errorf("status = %s, want 7", lines[1])
			}
			for _, want := range []string{
				"hello 42\r\n", "<f:a>\r\n", "v=text\r\n", "hi from a file\r\n",
				"prog: cannot execute: this build of hail cannot start a process\r\nst=126\r\n",
				"typed\r\ngot typed\r\n", "^C", "int=130\r\n100\r\n",
			} {
				if !strings.Contains(screen, want) {
					t.Errorf("the screen does not hold %q: %q", want, screen)
				}
			}
			if strings.Contains(screen, "\nafter\r\n") {
				t.Errorf("the list went on after Ctrl-C: %q", screen)
			}
		})
	}
}
