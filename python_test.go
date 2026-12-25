//go:build (!no_applets || (applet_python && applet_python3)) && !no_applet_python && !no_applet_python3 && unix && !tinygo

package main

import "testing"

// script is a program file of Python that the tests run with arguments.
const script = `import json, os, re, subprocess, sys
print(json.dumps(sys.argv[1:]))
print(os.path.basename(os.getcwd()) == os.path.basename(sys.path[0]))
print(re.sub("b+", "-", "abbbc"))
r = subprocess.run(["sh", "-c", "echo child; exit 3"], capture_output=True, text=True)
print(r.stdout.strip(), r.returncode)
print(subprocess.check_output(["echo", "out"], text=True).strip())
print(subprocess.run(["pwd"], cwd="/", capture_output=True, text=True).stdout.strip())
print(os.system("exit 2") >> 8)
`

// TestPython runs python3 and python as guests, and compares them with the
// python3 of the host where it is on PATH.
func TestPython(t *testing.T) {
	runCases(t, []guestCase{{
		name: "c",
		args: []string{"python3", "-c", `print("hi", 6 * 7)`},
		out:  "hi 42\n",
		host: true,
	}, {
		name: "argv",
		args: []string{"python3", "-c", `import sys; print(sys.argv)`, "a", "b c"},
		out:  "['-c', 'a', 'b c']\n",
		host: true,
	}, {
		name:  "script",
		args:  []string{"python3", "s.py", "x", "y z"},
		files: map[string]string{"s.py": script},
		out:   "[\"x\", \"y z\"]\nTrue\na-c\nchild 3\nout\n/\n2\n",
		host:  true,
	}, {
		name: "python",
		args: []string{"python", "-c", `import sys; print(sys.version_info[:2])`},
		out:  "(3, 14)\n",
	}, {
		name: "exit",
		args: []string{"python3", "-c", `import sys; sys.exit(3)`},
		code: 3,
		host: true,
	}, {
		name:   "exit message",
		args:   []string{"python3", "-c", `import sys; sys.exit("gone")`},
		code:   1,
		errHas: "gone\n",
		host:   true,
	}, {
		name:   "exception",
		args:   []string{"python3", "-c", `print("before"); 1/0`},
		out:    "before\n",
		code:   1,
		errHas: "ZeroDivisionError: division by zero\n",
		host:   true,
	}, {
		name:  "stdin",
		args:  []string{"python3", "-c", `import sys; print(sys.stdin.read().upper(), end="")`},
		stdin: "one\ntwo\n",
		out:   "ONE\nTWO\n",
		host:  true,
	}, {
		name:  "program on stdin",
		args:  []string{"python3", "-", "a"},
		stdin: "import sys\nprint(sys.argv)\n",
		out:   "['-', 'a']\n",
		host:  true,
	}, {
		name:  "module",
		args:  []string{"python3", "-m", "json.tool", "--compact"},
		stdin: `{"a": [1, 2]}`,
		out:   "{\"a\":[1,2]}\n",
		host:  true,
	}, {
		name:  "files",
		args:  []string{"python3", "-c", `open("out.txt", "w").write(open("in.txt").read() * 2)`},
		files: map[string]string{"in.txt": "ab"},
		after: map[string]string{"out.txt": "abab"},
		host:  true,
	}, {
		name:   "unknown option",
		args:   []string{"python3", "-z"},
		code:   2,
		errHas: "Unknown option: -z\n",
		host:   true,
	}, {
		name:   "no file",
		args:   []string{"python3", "nonexistent.py"},
		code:   2,
		errHas: "No such file or directory",
		host:   true,
	}, {
		name:   "no program",
		args:   []string{"python3", "-c", `import subprocess; subprocess.run(["nonexistent-program"])`},
		code:   1,
		errHas: "FileNotFoundError",
		host:   true,
	}})
}
