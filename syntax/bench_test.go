package syntax

import (
	"errors"
	"io"
	"strings"
	"testing"
)

// The benchmarks in this file measure the tokenizer, the parser and the
// Reader on scripts of the shapes that slowed them down, so that a change
// can be measured with go test -bench. CONTRIBUTING.md says how to compare
// two runs.

// benchScripts are the scripts that the benchmarks read.
var benchScripts = []struct {
	name string
	text string
}{
	{"case", completionScript(10000)},
	{"functions", manyFunctionsScript(200)},
	{"mixed", mixedScript(200)},
}

// mixedScript returns a script of n blocks of the commands that a script
// for a build or a test holds: assignments, tests, loops, pipelines,
// substitutions, here-documents and expansions of parameters.
func mixedScript(n int) string {
	block := `name=${1:-default} count=0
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

// BenchmarkTokenize measures the tokenizer alone.
func BenchmarkTokenize(b *testing.B) {
	for _, s := range benchScripts {
		b.Run(s.name, func(b *testing.B) {
			b.SetBytes(int64(len(s.text)))
			for b.Loop() {
				if _, err := TokenizeStr(s.text); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkParse measures the tokenizer and the parser on a whole
// program, as brush-parser reads it.
func BenchmarkParse(b *testing.B) {
	for _, s := range benchScripts {
		b.Run(s.name, func(b *testing.B) {
			b.SetBytes(int64(len(s.text)))
			for b.Loop() {
				if _, err := NewParser(strings.NewReader(s.text), DefaultParserOptions()).ParseProgram(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkRead measures Reader, which reads one command at a time, as a
// shell reads a script.
func BenchmarkRead(b *testing.B) {
	for _, s := range benchScripts {
		b.Run(s.name, func(b *testing.B) {
			b.SetBytes(int64(len(s.text)))
			for b.Loop() {
				rd := NewReader(strings.NewReader(s.text))
				for {
					_, err := rd.ReadCommand(DefaultParserOptions())
					if errors.Is(err, io.EOF) {
						break
					}
					if err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}

// BenchmarkParseWord measures the parser of words, which runs each time
// the shell expands a word.
func BenchmarkParseWord(b *testing.B) {
	words := []string{
		"plain",
		`"$name"`,
		`"${line//foo/bar}"`,
		`${1:-default}`,
		`"$(grep -c x "$name")"`,
		`{a,b,c}.txt`,
		`$((count + 1))`,
		`"${args[0]:-none}"`,
	}
	options := DefaultParserOptions()
	for b.Loop() {
		for _, w := range words {
			if _, err := ParseWord(w, options); err != nil {
				b.Fatal(err)
			}
		}
	}
}
