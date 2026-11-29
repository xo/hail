package syntax

import (
	"strings"
	"testing"
)

// TestFdVarRedirect parses the redirections with {name} before the
// operator, as bash does. brush-parser reads {name} as a word.
func TestFdVarRedirect(t *testing.T) {
	tests := []struct {
		input string
		// want is the text of the program, with each redirection with
		// {name} written as the port writes it.
		want string
		// redirects is the number of redirections with {name}.
		redirects int
	}{
		{"exec {fd}>&-", "exec {fd}>& -", 1},
		{"exec {fd}>>file", "exec {fd}>> file", 1},
		{"{fd}</dev/null exec", "{fd}< /dev/null exec", 1},
		{"exec {a[1]}<&0", "exec {a[1]}<& 0", 1},
		{"cat {h}<<<x", "cat {h}<<< x", 1},
		// A word in braces with a blank before the operator, an invalid
		// name, or quotes, is a word.
		{"echo {fd} >x", "echo {fd} > x", 0},
		{"echo {1x}>x", "echo {1x} > x", 0},
		{"echo {'a'}>x", "echo {'a'} > x", 0},
		{"echo {a[]}>x", "echo {a[]} > x", 0},
	}
	for _, tt := range tests {
		program := parseForTest(t, tt.input)
		if got := oneLineText(program.String()); got != tt.want {
			t.Errorf("%q: got %q, want %q", tt.input, got, tt.want)
		}
		n := 0
		cmd := program.CompleteCommands[0].Items[0].AndOrList.First.Seq[0].(*CommandSimple)
		var items []CommandPrefixOrSuffixItem
		if cmd.Command.Suffix != nil {
			items = cmd.Command.Suffix.Items
		}
		if cmd.Command.Prefix != nil {
			items = append(items, cmd.Command.Prefix.Items...)
		}
		for _, item := range items {
			r, ok := item.(*CommandPrefixOrSuffixItemIoRedirect)
			if !ok {
				continue
			}
			switch r := r.Redirect.(type) {
			case *IoRedirectFile:
				if r.FdVar != "" {
					n++
				}
			case *IoRedirectHereString:
				if r.FdVar != "" {
					n++
				}
			}
		}
		if n != tt.redirects {
			t.Errorf("%q: %d redirections with a name, want %d", tt.input, n, tt.redirects)
		}
	}
	program := parseForTest(t, "exec {d}<<EOF\nbody\nEOF\n")
	cmd := program.CompleteCommands[0].Items[0].AndOrList.First.Seq[0].(*CommandSimple)
	r, ok := cmd.Command.Suffix.Items[0].(*CommandPrefixOrSuffixItemIoRedirect)
	if !ok {
		t.Fatalf("got %#v, want a redirection", cmd.Command.Suffix.Items[0])
	}
	if doc, ok := r.Redirect.(*IoRedirectHereDocument); !ok || doc.FdVar != "d" {
		t.Errorf("got %#v, want a here-document with {d}", r.Redirect)
	}
}

// TestTimeAnyOrder parses time and ! in any order and number, and -- after
// time or time -p, as bash does. brush-parser reads time only first, and
// -- as a command.
func TestTimeAnyOrder(t *testing.T) {
	tests := []struct {
		input string
		bang  bool
		posix bool
	}{
		{"! time true", true, false},
		{"time ! true", true, false},
		{"! time ! true", false, false},
		{"time time true", false, false},
		{"time time -p true", false, true},
		{"time -p time true", false, true},
		{"time -- true", false, true},
		{"time -p -- true", false, true},
	}
	for _, tt := range tests {
		program := parseForTest(t, tt.input)
		p := program.CompleteCommands[0].Items[0].AndOrList.First
		if p.Timed == nil || p.Bang != tt.bang || p.Timed.IsPosixOutput() != tt.posix {
			t.Errorf("%q: got timed %v, bang %v, want bang %v and posix %v", tt.input, p.Timed, p.Bang, tt.bang, tt.posix)
			continue
		}
		cmd, ok := p.Seq[0].(*CommandSimple)
		if !ok || cmd.Command.WordOrName == nil || cmd.Command.WordOrName.Value != "true" {
			t.Errorf("%q: got %v, want the command true", tt.input, p.Seq)
		}
	}
}

// oneLineText joins the lines of text with "; ", and trims it.
func oneLineText(text string) string {
	return strings.TrimSpace(strings.ReplaceAll(strings.TrimSpace(text), "\n", "; "))
}
