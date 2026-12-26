package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

const sample = `/* A comment. */
#include <sys/types.h>
#define SIZE \
	10 /* ten */

struct thing;
struct thing {
	int	 a; /* first */
};
enum { ONE, TWO };
TAILQ_HEAD(things, thing);
typedef void (*thing_cb)(struct thing *);

static int	 thing_find(const char *);
static const struct thing table[];
static const struct thing table[] = {
	{ 1 }, /* } */
};
static int	 count;

/* Find it. */
static int
thing_find(const char *s)
{
#ifdef A
	if (*s == '}') {
#else
	if (*s == '"') {
#endif
		return (1);
	}
	return (0);
}

static void printflike(1, 2)
thing_log(const char *fmt, ...)
{
}
`

func names(t *testing.T, path, src string) []string {
	t.Helper()
	parts, err := split(path, src)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	list := make([]string, 0, len(parts))
	for _, p := range parts {
		list = append(list, p.name)
	}
	return list
}

func TestSplit(t *testing.T) {
	t.Parallel()
	want := []string{
		"#define SIZE", "struct thing", "enum of ONE", "TAILQ_HEAD(things)", "typedef thing_cb", "table", "count",
		"thing_find()", "thing_log()", "(includes and conditions)",
	}
	if got := names(t, "a.c", sample); !slices.Equal(got, want) {
		t.Errorf("expected %q, got: %q", want, got)
	}
	grammar := "%{\nint x;\n%}\n%token A\n%%\nlines : A { f(';'); }\n\nline : A ':' ;\n%%\nint\nmain(void)\n{\n}\n"
	want = []string{"x", "(declarations of yacc)", "rule lines", "rule line", "main()"}
	if got := names(t, "a.y", grammar); !slices.Equal(got, want) {
		t.Errorf("expected %q, got: %q", want, got)
	}
	for _, src := range []string{"int f(void) {", "}", "int x"} {
		if _, err := split("a.c", src); err == nil {
			t.Errorf("expected an error for %q", src)
		}
	}
}

// TestHash checks that only a change of the code changes a hash.
func TestHash(t *testing.T) {
	t.Parallel()
	hash := func(src string) string {
		parts, err := split("a.c", src)
		if err != nil || len(parts) != 1 {
			t.Fatalf("%q: expected one part, got: %v, %v", src, parts, err)
		}
		return parts[0].hash
	}
	old := hash("int\nf(int a)\n{\n\treturn (a + 1);\n}\n")
	if got := hash("int f(int a) { /* new */ return (a+1); } // end\n"); got != old {
		t.Error("a comment or a space changes the hash")
	}
	if got := hash("int\nf(int a)\n{\n\treturn (a + 2);\n}\n"); got == old {
		t.Error("a change of the code does not change the hash")
	}
}

func TestCompare(t *testing.T) {
	t.Parallel()
	m := &table{
		files: map[string][]string{"a.c": {"a.go", "b.go"}},
		parts: map[key]row{{"a.c", "f()"}: {"1", "b.go"}, {"a.c", "g()"}: {"2", ""}, {"a.c", "h()"}: {"3", ""}},
		order: []key{{"a.c", "f()"}, {"a.c", "g()"}, {"a.c", "h()"}},
	}
	got := m.compare([]part{{"a.c", "f()", "9"}, {"a.c", "g()", "2"}, {"a.c", "new()", "4"}})
	if len(got) != 3 || got[0].kind != "changed" || got[0].port[0] != "b.go" || got[1].kind != "new" || len(got[1].port) != 2 || got[2].kind != "gone" {
		t.Errorf("expected a changed, a new and a gone part, got: %+v", got)
	}
}

// TestTables checks the tables of the repository. A difference at the commit
// that the port matches means that nobody looked at a change (D101).
func TestTables(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..", "..")
	m, err := load(root)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if len(m.order) == 0 {
		t.Fatal("the table has no part")
	}
	ports := make(map[string]bool)
	for _, k := range m.order {
		list := m.portOf(k)
		if len(list) == 0 {
			t.Errorf("%s: files.tsv names no Go file", k.path)
		}
		for _, p := range list {
			ports[p] = true
		}
	}
	for p := range ports {
		if p == "-" { // Go has it
			continue
		}
		if _, err := os.Stat(filepath.Join(root, p)); err != nil {
			t.Errorf("a table names a file that is not there: %v", err)
		}
	}
	if _, err := os.Stat(filepath.Join(m.checkout, ".git")); err != nil {
		t.Skip("no checkout of upstream, docs/TMUX-UPSTREAM.md says how to make it")
	}
	now, err := m.partsAt(m.matched)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	for _, d := range m.compare(now) {
		t.Errorf("%s %s: %s, look at %v", d.kind, d.path, d.name, d.port)
	}
}
