package syntax

import (
	"strings"
	"testing"
)

// parseFunction parses src, which defines one function, and returns the
// definition.
func parseFunction(t *testing.T, src string) *FunctionDefinition {
	t.Helper()
	prog, err := NewParser(strings.NewReader(src), DefaultParserOptions()).ParseProgram()
	if err != nil {
		t.Fatalf("parsing %q: %v", src, err)
	}
	fn, ok := prog.CompleteCommands[0].Items[0].AndOrList.First.Seq[0].(*CommandFunction)
	if !ok {
		t.Fatalf("%q does not define a function", src)
	}
	return &fn.Definition
}

// TestFunctionTextMatchesBash compares the text of functions with the text
// that declare -f of bash 5.3 prints.
func TestFunctionTextMatchesBash(t *testing.T) {
	tests := []struct {
		name, src, want string
	}{
		{
			"lists",
			"f() { echo a | cat - > /dev/null; echo b; echo c &\n( exit 1 ); a && b || ! c | d; time -p x; }",
			"f () \n{ \n    echo a | cat - > /dev/null;\n    echo b;\n    echo c & ( exit 1 );\n    a && b || ! c | d;\n    time -p x\n}",
		},
		{
			"compound commands",
			"f() { while (( i < 3 )); do i=$(( i + 1 )); done; for n in $( echo 1 2 ); do :; done; if [[ -r x ]]; then a; elif (( 7 > 4 )); then b; else c; fi > /dev/null; { a; }; }",
			"f () \n{ \n    while (( i < 3 )); do\n        i=$(( i + 1 ));\n    done;\n    for n in $(echo 1 2);\n    do\n        :;\n    done;\n" +
				"    if [[ -r x ]]; then\n        a;\n    else\n        if (( 7 > 4 )); then\n            b;\n        else\n            c;\n        fi;\n    fi > /dev/null;\n    { \n        a\n    }\n}",
		},
		{
			"case",
			"f() { case $x in *a*) echo a ;; b|c) ;& esac; }",
			"f () \n{ \n    case $x in \n        *a*)\n            echo a\n        ;;\n        b | c)\n\n        ;&\n    esac\n}",
		},
		{
			"arithmetic for",
			"f() { for (( ; i < 3; i++ )); do (( i++ )); done; for ((;;)) { :; }; }",
			"f () \n{ \n    for ((1; i < 3; i++ ))\n    do\n        (( i++ ));\n    done;\n    for ((1; 1; 1))\n    do\n        :;\n    done\n}",
		},
		{
			"redirections",
			"f() { echo >&2 2>&1 <&3 3<&- 5<&6- >&$x 7>&$z- 3<>c <<<\"x\" &>z &>>w >|q 0<a 1>b; } > out 2>&1",
			"f () \n{ \n    echo 1>&2 2>&1 0<&3 3>&- 5<&6- >&$x 7>&$z- 3<> c <<< \"x\" &> z &>> w >| q < a > b\n} > out 2>&1",
		},
		{
			"here-documents",
			"f() { cat <<-\\EOF; cat <<\"E F\" | cat\n\ta\n\tEOF\nx\nE F\necho hi; }",
			"f () \n{ \n    cat <<-'EOF'\na\nEOF\n\n    cat <<'E F' |\nx\nE F\n  cat\n    echo hi\n}",
		},
		{
			"substitutions",
			"f() { cat <(  echo   hi;echo x ) \"$(  a  ;  b )\" `  c  ;d` ${ x;  } $( (sub) ) \"${x:-$( q )}\"; x=( 1   $( 2 ) ); }",
			"f () \n{ \n    cat <(echo hi; echo x) \"$(a; b)\" `  c  ;d` ${ x; } $( ( sub )) \"${x:-$(q)}\";\n    x=(1 $(2))\n}",
		},
		{
			"ANSI-C quotes",
			`f() { echo $'a\tb' "$'x'" $'it\'s' x$'\x41'y; }`,
			"f () \n{ \n    echo 'a\tb' \"$'x'\" 'it'\\''s' x'A'y\n}",
		},
		{
			"multi-line substitution",
			"f() { x=$(\na\nb;c\n); }",
			"f () \n{ \n    x=$(a\nb; c)\n}",
		},
		{
			"coprocesses and loops",
			"f() { coproc { y; }; coproc z; for x; do :; done; until false; do :; done; g() { :; }; }",
			"f () \n{ \n    coproc COPROC { \n        y\n    };\n    coproc z;\n    for x in \"$@\";\n    do\n        :;\n    done;\n    until false; do\n        :;\n    done;\n    function g () \n    { \n        :\n    }\n}",
		},
	}
	for _, tt := range tests {
		d := parseFunction(t, tt.src)
		if got := FunctionText(d.Name.Value, &d.Body, true, DefaultParserOptions()); got != tt.want {
			t.Errorf("%s: got\n%s\nwant\n%s", tt.name, got, tt.want)
		}
	}
}

// TestFunctionTextExport compares the value of an exported function with
// the value that bash 5.3 puts in the environment.
func TestFunctionTextExport(t *testing.T) {
	d := parseFunction(t, "m() { a & b; c; }")
	want := "() {  a & b;\n c\n}"
	if got := FunctionText("", &d.Body, false, DefaultParserOptions()); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
