package cmdlang

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/xo/hail/guests/tmux/internal/oracletest"
)

// reference is a server of the reference.
type reference struct {
	t    *testing.T
	args []string
	env  []string
}

// startReference starts a server with a name and a folder of its own, inside
// the limits of contrib/contain.sh. The end of the test stops it.
func startReference(t *testing.T) *reference {
	t.Helper()
	bin := oracletest.Program(t)
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash on PATH")
	}
	name := "cmdlang-" + strconv.Itoa(os.Getpid())
	r := &reference{
		t:    t,
		args: []string{filepath.Join("..", "..", "..", "..", "contrib", "contain.sh"), bin, "-u", "-L", name, "-f", "/dev/null"},
		env: append(os.Environ(), "TMUX=", "TMUX_TMPDIR="+t.TempDir(), "HOME=/home/me", "X=value", "SHELL=/bin/sh",
			"TERM=screen", "LC_ALL=C.UTF-8"),
	}
	t.Cleanup(func() {
		if out, err := r.run("kill-server"); err != nil {
			t.Errorf("stopping the server: %v\n%s", err, out)
		}
	})
	if out, err := r.run("new-session", "-d", "cat"); err != nil {
		t.Fatalf("starting the server: %v\n%s", err, out)
	}
	return r
}

func (r *reference) run(args ...string) (string, error) {
	c := exec.Command("bash", append(r.args[:len(r.args):len(r.args)], args...)...)
	c.Env = r.env
	out, err := c.CombinedOutput()
	return string(out), err
}

// defaultAliases is the default of the option command-alias.
var defaultAliases = []string{
	"split-pane=split-window", "splitp=split-window", "server-info=show-messages -JT", "info=show-messages -JT",
	"choose-window=choose-tree -w", "choose-session=choose-tree -s", "help=list-commands -h",
}

// TestTheProgramOfTheReference compares with the output of tmux itself.
func TestTheProgramOfTheReference(t *testing.T) {
	t.Parallel()
	r := startReference(t)

	out, err := r.run("list-commands")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var want strings.Builder
	for e := range Entries() {
		want.WriteString(e.Name)
		if e.Alias != "" {
			want.WriteString(" (" + e.Alias + ")")
		}
		want.WriteString(" " + e.Usage + "\n")
	}
	if out != want.String() {
		t.Errorf("list-commands: expected:\n%s\ngot:\n%s", out, want.String())
	}

	// The keys of the server print as commands. They must parse, and print
	// in the same way again.
	keys := []string{
		`bind-key -T cmdlang a display-message "a'b" ; display-message 'c"d' ; display-message { }`,
		`bind-key -T cmdlang a display-message "a'b \$HOME ~" \; display-message 'c"d' \; display-message '' \; display-message \~ \; resize-pane -D`,
		`bind-key -T cmdlang b { if-shell -F 1 { split-window ; new-window -d } { display-message "a\nb" } }`,
		"bind-key -T cmdlang c {\ndisplay-message a\ndisplay-message é\\001 }",
		`bind-key -T cmdlang d set-hook -g pane-died { run-shell -C { kill-pane } }`,
		`bind-key -T cmdlang e display-menu -T t n k { two } '' m l 'display a'`,
	}
	for _, k := range keys {
		file := filepath.Join(t.TempDir(), "keys")
		if err := os.WriteFile(file, []byte(k), 0o600); err != nil {
			t.Fatal(err)
		}
		// Some of them are not valid, and then change nothing.
		out, err := r.run("source-file", file)
		_, mine := (&Parser{Environ: newHost(), Aliases: func() []string { return defaultAliases }}).File(&Input{File: file, Line: 1}, []byte(k))
		if (err != nil) != (mine != nil) || mine != nil && strings.TrimSpace(out) != mine.Error() {
			t.Errorf("%s: expected %v %s, got: %v", k, err, out, mine)
		}
	}
	if out, err = r.run("list-keys"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	n := 0
	for line := range strings.Lines(out) {
		n++
		line = strings.TrimSuffix(line, "\n")
		l, err := new(Parser).String(nil, line)
		if err != nil {
			t.Errorf("%s: %v", line, err)
			continue
		}
		if len(l.Commands()) != 1 {
			t.Errorf("%s: %d commands", line, len(l.Commands()))
			continue
		}
		again, err := new(Parser).String(nil, l.String())
		if err != nil || again.String() != l.String() {
			t.Errorf("%s: printed %s, and then %v %v", line, l, again, err)
		}
		// Make the binding from the vector, as bind-key does, and compare
		// its commands with the text of list-keys.
		values := l.Commands()[0].Args().Values()
		bound, err := new(Parser).Arguments(nil, values[1:])
		if len(values) == 2 && values[1].Kind == KindCommands {
			bound, err = values[1].List, nil
		}
		if err != nil {
			t.Errorf("%s: %v", line, err)
			continue
		}
		if !strings.HasSuffix(line, bound.Print(PrintEscaped)) && !strings.HasSuffix(line, "{ "+bound.String()+" }") {
			t.Errorf("%s: got: %s", line, bound.Print(PrintEscaped))
		}
	}
	if n < 100 {
		t.Errorf("expected more than 100 keys, got: %d", n)
	}
	t.Logf("%d keys", n)

	r.configurations()
}

// configurations compares the output of source-file -n -v.
func (r *reference) configurations() {
	files, err := filepath.Glob(filepath.Join(oracletest.Dir(r.t), "regress", "conf", "*.conf"))
	if err != nil {
		r.t.Fatal(err)
	}
	compared := 0
	for _, name := range files {
		b, err := os.ReadFile(name)
		if err != nil {
			r.t.Fatal(err)
		}
		if strings.Contains(string(b), "%if") {
			// The formats of a condition need a server.
			continue
		}
		var got strings.Builder
		host := &host{vars: make(map[string]string)}
		for _, v := range r.env {
			name, value, _ := strings.Cut(v, "=")
			host.vars[name] = value
		}
		p := &Parser{
			Environ: host,
			Aliases: func() []string { return defaultAliases },
			Print:   func(line string) { got.WriteString(line + "\n") },
		}
		if _, err := p.Buffer(&Input{File: name, Line: 1, Flags: ParseOnly | ParseVerbose}, b); err != nil {
			got.WriteString(err.Error() + "\n")
		}
		want, _ := r.run("source-file", "-n", "-v", name)
		if want != got.String() {
			r.t.Errorf("%s: expected:\n%s\ngot:\n%s", name, want, got.String())
		}
		compared += strings.Count(want, "\n")
	}
	r.t.Logf("%d lines of source-file -n -v", compared)
}
