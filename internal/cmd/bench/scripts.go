//go:build unix

package main

import (
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// testdata holds the scripts that compute and start processes. Each one
// prints a result, so that the answer of each shell can be compared with
// that of bash.
//
//go:embed testdata/*.sh
var testdata embed.FS

// benchmark is one script and how a shell runs it.
type benchmark struct {
	// name names the benchmark in the table, as group/name.
	name string
	// args are the arguments of the shell.
	args []string
}

// benchmarks returns the benchmarks, whose scripts are in the folder dir.
func benchmarks(dir string) []benchmark {
	script := func(name string) string { return filepath.Join(dir, name) }
	return []benchmark{
		{"startup/empty script", []string{script("empty.sh")}},
		{"startup/-c true", []string{"-c", "true"}},
		{"startup/source one large case", []string{"-c", ". " + script("case.bash")}},
		{"startup/source many functions", []string{"-c", ". " + script("functions.bash")}},
		{"parse/-n of a large script", []string{"-n", script("parse.bash")}},
		{"compute/arithmetic", []string{script("arith.sh")}},
		{"compute/strings", []string{script("strings.sh")}},
		{"compute/arrays", []string{script("arrays.sh")}},
		{"compute/functions", []string{script("functions.sh")}},
		{"compute/case and [[ ]]", []string{script("match.sh")}},
		{"compute/printf and read", []string{script("printf.sh")}},
		{"processes/pipelines", []string{script("pipelines.sh")}},
		{"processes/subshells", []string{script("subshells.sh")}},
		{"processes/files", []string{script("files.sh")}},
		{"realistic/build", []string{script("build.sh")}},
		{"realistic/words", []string{script("words.sh")}},
	}
}

// writeScripts writes the scripts of testdata, and the ones that it
// generates, to the folder dir.
func writeScripts(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("making %s: %w", dir, err)
	}
	entries, err := testdata.ReadDir("testdata")
	if err != nil {
		return fmt.Errorf("reading the scripts: %w", err)
	}
	files := map[string]string{
		"case.bash":      completionScript(10000),
		"functions.bash": manyFunctionsScript(450),
		"parse.bash":     mixedScript(1000),
	}
	for _, e := range entries {
		data, err := testdata.ReadFile("testdata/" + e.Name())
		if err != nil {
			return fmt.Errorf("reading %s: %w", e.Name(), err)
		}
		files[e.Name()] = string(data)
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			return fmt.Errorf("writing %s: %w", name, err)
		}
	}
	return nil
}

// completionScript returns a script of the shape that a generator of
// completions for bash writes, such as the one of clap: one function of
// about lines lines, with a case of many items inside a for, and an item
// of a second case for each subcommand, with a case inside it. Before W17,
// hail took time that grew with the square of the length of such a
// function to read it.
func completionScript(lines int) string {
	var b strings.Builder
	b.WriteString("_gen() {\n")
	b.WriteString("    local i cur prev opts cmd\n")
	b.WriteString("    COMPREPLY=()\n")
	b.WriteString("    cur=\"${COMP_WORDS[COMP_CWORD]}\"\n")
	b.WriteString("    for i in \"${COMP_WORDS[@]:0:COMP_CWORD}\"\n")
	b.WriteString("    do\n")
	b.WriteString("        case \"${cmd},${i}\" in\n")
	b.WriteString("            \",$1\")\n                cmd=\"gen\"\n                ;;\n")
	n := lines / 20
	for i := range n {
		fmt.Fprintf(&b, "            gen,sub%d)\n                cmd=\"gen__sub%d\"\n                ;;\n", i, i)
	}
	b.WriteString("            *)\n                ;;\n        esac\n    done\n\n")
	b.WriteString("    case \"${cmd}\" in\n")
	for i := range n {
		fmt.Fprintf(&b, "        gen__sub%d)\n", i)
		b.WriteString("            opts=\"-h --help --verbose\"\n")
		b.WriteString("            if [[ ${cur} == -* || ${COMP_CWORD} -eq 2 ]] ; then\n")
		b.WriteString("                COMPREPLY=( $(compgen -W \"${opts}\" -- \"${cur}\") )\n")
		b.WriteString("                return 0\n            fi\n")
		b.WriteString("            case \"${prev}\" in\n                --verbose)\n")
		b.WriteString("                    COMPREPLY=($(compgen -f \"${cur}\"))\n                    return 0\n                    ;;\n")
		b.WriteString("                *)\n                    COMPREPLY=()\n                    ;;\n            esac\n")
		b.WriteString("            ;;\n")
	}
	b.WriteString("    esac\n}\n\n")
	b.WriteString("complete -F _gen -o bashdefault -o default gen\n")
	b.WriteString("declare -F _gen\n")
	return b.String()
}

// manyFunctionsScript returns a script of the shape of the completions
// that cobra writes, such as the one of rclone: n functions, each with
// appends to arrays.
func manyFunctionsScript(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "_cmd_sub%d()\n{\n    last_command=\"cmd_sub%d\"\n    flags=()\n", i, i)
		for j := range 20 {
			fmt.Fprintf(&b, "    flags+=(\"--flag%d=\")\n    two_word_flags+=(\"--flag%d\")\n", j, j)
		}
		b.WriteString("    noun_aliases=()\n}\n\n")
	}
	b.WriteString("declare -F | wc -l\n")
	return b.String()
}

// mixedScript returns a script of n blocks of the commands that a script
// for a build or a test holds: assignments, tests, loops, pipelines,
// substitutions, here-documents and expansions of parameters.
func mixedScript(n int) string {
	const block = `name=${1:-default} count=0
if [[ -n $name && $name != *.tmp ]]; then
  echo "building $name" >&2
elif [ -f "$name" ]; then
  : "${name%.*}"
fi
for f in src/*.c lib/*.c; do
  case $f in
    *_test.c) continue ;;
    *.c) count=$((count + 1)); objs+=("${f%.c}.o") ;;
  esac
done
while read -r line; do
  printf '%s\n' "${line//foo/bar}" | sed -e 's/a/b/' | sort -u
done < "$name.list"
out=$(grep -c "x" "$name" 2>/dev/null || true)
cat <<EOF > "$name.cfg"
name=$name
count=$count
EOF
f() { local -a args=("$@"); echo "${#args[@]}" "${args[0]:-none}"; }
f a b c && echo ok || echo fail
`
	return strings.Repeat(block, n)
}
