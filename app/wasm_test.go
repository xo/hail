//go:build unix && !tinygo

package app

// These tests build hail for WebAssembly and run the builds (W13, W19,
// W31). The job wasm of CI runs them (D32). They run only when
// HAIL_WASM_TEST is set, and each one skips when the runtime that it needs
// is not on the path. CONTRIBUTING.md says how to run them.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
// target, "wasip1", "wasip2" or "js", and returns the path of the build.
// Only TinyGo builds "wasip2" (W31). It skips the test when the compiler is
// not on the path. The build has the tag no_applets, because the tests are
// about the shell, and TinyGo builds the shell alone three times faster. The
// build of js has the tags of ps and uptime, which the browser build lists
// and cannot run (W139), and those of curl and wget, which use fetch (D80).
func buildWasm(t *testing.T, compiler, target string) string {
	t.Helper()
	if _, err := exec.LookPath(compiler); err != nil {
		t.Skipf("%s is not on the path", compiler)
	}
	out := filepath.Join(t.TempDir(), "hail.wasm")
	tags := []string{"-tags", "no_applets"}
	if target == "js" {
		tags = []string{"-tags", "no_applets,applet_ps,applet_uptime,applet_curl,applet_wget"}
	}
	var cmd *exec.Cmd
	if compiler == "go" {
		// The command is the package main at the root of the module.
		cmd = exec.Command("go", slices.Concat([]string{"build"}, tags, []string{"-o", out, ".."})...)
		cmd.Env = append(os.Environ(), "GOOS="+target, "GOARCH=wasm")
	} else {
		if target == "js" {
			target = "wasm"
		}
		// D28: every build of TinyGo names the size of the stack.
		cmd = exec.Command("tinygo", slices.Concat([]string{"build", "-stack-size=8MB", "-target", target}, tags, []string{"-o", out, ".."})...)
	}
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building for %s with %s: %v\n%s", target, compiler, err, b)
	}
	return out
}

// wasiRunner runs a WASI module.
type wasiRunner struct {
	// argv returns the command line that runs the module wasm with the
	// arguments args.
	argv func(wasm string, args ...string) []string
	// status returns the exit status that the runtime gives when hail
	// exits with the status st.
	status func(st int) int
}

// wasiRuntime returns the runner of a WASI module for the target, "wasip1"
// or "wasip2", with the whole file system of the host and the environment
// env. A build for "wasip1" runs under wazero, or under wasmtime when
// wazero is not on the path. wazero cannot run a build for "wasip2", so
// that build runs under wasmtime, and its link needs wasm-tools. The test
// skips when a program that it needs is not on the path.
//
// wasmtime 52.0.1 refuses a status of 126 or more from a module for
// "wasip1", and exits with 1. The exit of WASI 0.2.0, which TinyGo uses
// for "wasip2", says only whether the module failed, so wasmtime exits
// with 0 or 1.
func wasiRuntime(t *testing.T, target string, env []string) wasiRunner {
	t.Helper()
	wasmtime := wasiRunner{
		argv: func(wasm string, args ...string) []string {
			argv := []string{"wasmtime", "run", "--dir=/", "-W", "max-wasm-stack=8388608"}
			for _, kv := range env {
				argv = append(argv, "--env", kv)
			}
			return append(append(argv, wasm), args...)
		},
		status: func(st int) int {
			if st >= 126 || target == "wasip2" && st != 0 {
				return 1
			}
			return st
		},
	}
	if target == "wasip2" {
		for _, name := range []string{"wasmtime", "wasm-tools"} {
			if _, err := exec.LookPath(name); err != nil {
				t.Skipf("%s is not on the path", name)
			}
		}
		return wasmtime
	}
	if _, err := exec.LookPath("wazero"); err == nil {
		return wasiRunner{
			argv: func(wasm string, args ...string) []string {
				argv := []string{"wazero", "run", "-mount", "/:/"}
				for _, kv := range env {
					argv = append(argv, "-env", kv)
				}
				return append(append(argv, wasm), args...)
			},
			status: func(st int) int { return st },
		}
	}
	if _, err := exec.LookPath("wasmtime"); err == nil {
		return wasmtime
	}
	t.Skip("no WASI runtime, wazero or wasmtime, is on the path")
	return wasiRunner{}
}

func TestWASI(t *testing.T) {
	wasmTest(t)
	for _, build := range []struct{ name, compiler, target string }{
		{"go", "go", "wasip1"},
		{"tinygo", "tinygo", "wasip1"},
		{"tinygo-wasip2", "tinygo", "wasip2"},
	} {
		t.Run(build.name, func(t *testing.T) {
			dir := t.TempDir()
			bin := filepath.Join(dir, "bin")
			if err := os.Mkdir(bin, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bin, "prog"), []byte("\x7fELF"), 0o755); err != nil {
				t.Fatal(err)
			}
			runner := wasiRuntime(t, build.target, []string{"PATH=" + bin, "PWD=" + dir, "HOME=" + dir})
			wasm := buildWasm(t, build.compiler, build.target)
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
				{"the status of a command that cannot run", `prog; echo "st=$?"; nosuch; echo "st=$?"`, "st=126\nst=127\n", "", 0},
				{"the text of an error", `cd /nonexistent`, "", "cd: /nonexistent: No such file or directory", 1},
				{"a refused subshell", `f() { (f); }; f`, "", "fork: Resource temporarily unavailable", 1},
				{"arithmetic recursion", `a=b; b=a; echo $((a))`, "", "expression recursion level exceeded", 1},
			}
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					argv := runner.argv(wasm, "-c", tt.script)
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
					want := runner.status(tt.status)
					if stdout.String() != tt.stdout || !strings.Contains(stderr.String(), tt.stderr) || status != want {
						t.Errorf("hail = %q, %q, %d, want %q, a stderr that holds %q, %d", stdout.String(), stderr.String(), status, tt.stdout, tt.stderr, want)
					}
				})
			}
			// Without $PWD, the system gives no working directory, and hail
			// starts in "/".
			t.Run("no working directory", func(t *testing.T) {
				argv := wasiRuntime(t, build.target, []string{"PATH=" + bin}).argv(wasm, "-c", "pwd")
				out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput()
				if err != nil || string(out) != "/\n" {
					t.Errorf("hail = %q, %v, want %q", out, err, "/\n")
				}
			})
		})
	}
}

func TestBrowser(t *testing.T) {
	wasmTest(t)
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not on the path")
	}
	// The function fetch of node has no rules about other sites, and shows a
	// redirect. The test in test/ covers those of a browser.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/end", http.StatusFound)
			return
		}
		b, _ := io.ReadAll(r.Body)
		_, _ = fmt.Fprintf(w, "%s %s <%s>\n", r.Method, r.URL.Path, b)
	}))
	defer srv.Close()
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
				"ps aux; echo \"ps=$?\"; uptime; echo \"uptime=$?\"\r",
				"curl -sL -d a=1 " + srv.URL + "/post " + srv.URL + "/redirect\r",
				"wget -nv -O /tmp/w " + srv.URL + "/redirect; echo \"wget=$?\"; read v < /tmp/w; echo \"$v\"\r",
				"curl -sk " + srv.URL + "; echo \"curl=$?\"\r",
				"shopt -q hailz && echo \"z=$(type -t z)\"\r",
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
				"hail: ps: command not available in js/wasm build\r\nps=126\r\n",
				"hail: uptime: command not available in js/wasm build\r\nuptime=126\r\n",
				"\nPOST /post <a=1>\r\nGET /end <>\r\n",
				" URL:" + srv.URL + "/end [12/12] -> \"/tmp/w\" [1]\r\nwget=0\r\nGET /end <>\r\n",
				"curl: option -sk: does not work in a browser: it checks the certificate of a server itself\r\n",
				"curl=2\r\n",
				// The page writes a config.yaml that turns on z (W143).
				"z=builtin\r\n",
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
