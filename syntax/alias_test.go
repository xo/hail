package syntax

import (
	"strings"
	"testing"
)

// aliasOptions returns the default options, with the aliases of defs.
func aliasOptions(defs map[string]string) ParserOptions {
	opts := DefaultParserOptions()
	opts.Aliases = func(name string) (string, bool) {
		v, ok := defs[name]
		return v, ok
	}
	return opts
}

// TestAliasExpansion checks that the Reader expands aliases while it reads,
// as bash does with shopt expand_aliases on (W24). brush expands an alias
// when it runs a simple command, and only in the place of the name of the
// command. Each case shows the text that each command reads as, which is
// what bash 5.3 runs.
func TestAliasExpansion(t *testing.T) {
	defs := map[string]string{
		"e":          "echo",
		"ll":         "ls -l",
		"ls":         "ls -F",
		"a":          "b",
		"b":          "a",
		"self":       "self x",
		"begin":      "if true; then",
		"myalias":    "if",
		"cmd":        "echo ",
		"other":      "replaced ",
		"otherother": "also-replaced",
		"nl":         "echo a\n",
		"h":          "cat <<EOF",
		"q":          "echo 'a",
		"two":        "echo one; echo two",
		"2":          "echo",
		"p":          "(",
		"sp":         "echo ",
		"cd2":        "c d",
		"c":          "CEE",
		"a1":         "echo ",
		"a2":         "a1",
		"foo":        "bar",
		"fb":         "bar ",
		"lt":         "< ",
		"file":       "/dev/null ;",
	}
	tests := []struct {
		name  string
		input string
		want  []string
	}{
		{"name of a command", "e hi\n", []string{"echo hi\n"}},
		{"argument", "echo e\n", []string{"echo e\n"}},
		{"after an operator", "true && e a; false || e b | e c & e d\n", []string{"true && echo a; false || echo b | echo c & echo d\n"}},
		{"text of an alias is read again", "ll /\n", []string{"ls -F -l /\n"}},
		{"no expansion inside its own text", "ls /\n", []string{"ls -F /\n"}},
		{"self", "self\n", []string{"self x\n"}},
		{"two aliases that name each other", "a\n", []string{"a\n"}},
		{"start of a construct", "begin echo yes; fi\n", []string{"if true; then echo yes; fi\n"}},
		{"reserved word", "myalias true; then echo t; fi\n", []string{"if true; then echo t; fi\n"}},
		{"trailing blank", "cmd other otherother\n", []string{"echo  replaced  also-replaced\n"}},
		{"trailing blank reaches into the next text", "sp cd2\n", []string{"echo  CEE d\n"}},
		{"trailing blank again and again", "sp sp sp\n", []string{"echo  echo  echo \n"}},
		// bash: the blank at the end of the text of a1 counts after the
		// text of a2, which names it, ends too.
		{"trailing blank through another alias", "a2 foo\n", []string{"echo  bar\n"}},
		// bash: after the blank, the target of a redirection is an alias.
		{"trailing blank before a target", "a2 fb lt file e x\n", []string{"echo  bar  <  /dev/null ; echo x\n"}},
		{"operator ends a trailing blank", "sp >ll ll\n", []string{"echo  >ll ll\n"}},
		{"quoting stops expansion", "\\e a; \"e\" b; e'' c; e d\n", []string{"\\e a; \"e\" b; e'' c; echo d\n"}},
		{"several commands", "two\n", []string{"echo one; echo two\n"}},
		{"new line in the text ends the command", "nl b\nnext\n", []string{"echo a\n", " b\n", "next\n"}},
		{"here-document in the text", "h\nbody\nEOF\ne x\n", []string{"cat <<EOF\nbody\nEOF\n", "echo x\n"}},
		{"open quote in the text", "q b'\n", []string{"echo 'a b'\n"}},
		{"after an assignment", "x=1 e a\n", []string{"x=1 echo a\n"}},
		{"after a redirection first", "2>/dev/null e a; 2>/dev/null x=1 e b\n", []string{"2>/dev/null echo a; 2>/dev/null x=1 echo b\n"}},
		{"not after an assignment and a redirection", "x=1 2>/dev/null e a\n", []string{"x=1 2>/dev/null e a\n"}},
		{"descriptor", "2>/dev/null; 2 x\n", []string{"2>/dev/null; echo x\n"}},
		{"case patterns", "case e in e) e m;; (e|x) e n;; esac\n", []string{"case e in e) echo m;; (e|x) echo n;; esac\n"}},
		{"for", "for e in e; do e $e; done\n", []string{"for e in e; do echo $e; done\n"}},
		{"name of a function", "function e { e x; }\n", []string{"function e { echo x; }\n"}},
		{"name before parentheses", "e() { :; }\n", []string{"echo() { :; }\n"}},
		{"[[ ]]", "[[ e && e ]] && e x\n", []string{"[[ e && e ]] && echo x\n"}},
		{"arithmetic", "((e+1)) && e x\n", []string{"((e+1)) && echo x\n"}},
		{"array", "a=(e e) e x\n", []string{"a=(e e) echo x\n"}},
		{"process substitution", "cat <(e x) e\n", []string{"cat <(echo x) e\n"}},
		{"subshell and group", "( e a ); { e b; }\n", []string{"( echo a ); { echo b; }\n"}},
		{"time and !", "time -p e a; ! e b\n", []string{"time -p echo a; ! echo b\n"}},
		{"open parenthesis", "p echo x )\n", []string{"( echo x )\n"}},
		{"here-document tag", "cat <<e\ne\ne\n", []string{"cat <<e\ne\n", "echo\n"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// withDeadline fails the test if the reading does not end.
			withDeadline(t, tt.input, func() {
				units, errs := readUnits(t, tt.input, aliasOptions(defs))
				var got []string
				for i, u := range units {
					if errs[i] != nil {
						t.Errorf("unit %d (%q): %v", i, u.Expanded, errs[i])
					}
					got = append(got, u.Expanded)
				}
				if strings.Join(got, "|") != strings.Join(tt.want, "|") {
					t.Errorf("read %q, want %q", got, tt.want)
				}
			})
		})
	}
}

// TestAliasReservedWord checks that a reserved word can be an alias, as in
// bash, except in POSIX mode.
func TestAliasReservedWord(t *testing.T) {
	opts := aliasOptions(map[string]string{"if": "echo"})
	units, errs := readUnits(t, "if x\n", opts)
	if len(units) != 1 || errs[0] != nil || units[0].Expanded != "echo x\n" {
		t.Errorf("read %v, %v", units, errs)
	}
	opts.PosixMode = true
	units, errs = readUnits(t, "if true; then echo t; fi\n", opts)
	if len(units) != 1 || errs[0] != nil || units[0].Expanded != "if true; then echo t; fi\n" {
		t.Errorf("read %v, %v in POSIX mode", units, errs)
	}
}

// TestAliasDefinedLater checks that the Reader asks for an alias when it
// reads a word, so that a definition takes effect from the next command
// that it reads, and not in the command that defines it.
func TestAliasDefinedLater(t *testing.T) {
	defs := map[string]string{}
	opts := aliasOptions(defs)
	rd := NewReader(strings.NewReader("alias e=echo; e a\ne b\n"))
	u, err := rd.ReadCommand(opts)
	if err != nil || u.Expanded != "alias e=echo; e a\n" {
		t.Fatalf("first command = %q, %v", u.Expanded, err)
	}
	// The shell runs the command, which defines the alias.
	defs["e"] = "echo"
	u, err = rd.ReadCommand(opts)
	if err != nil || u.Expanded != "echo b\n" {
		t.Errorf("second command = %q, %v", u.Expanded, err)
	}
}

// TestAliasOffsets checks that the offsets of the tree count the text of
// the command with the aliases expanded, and its lines count the input.
func TestAliasOffsets(t *testing.T) {
	units, errs := readUnits(t, "ll /tmp\nnl b\n", aliasOptions(map[string]string{"ll": "ls -l", "nl": "echo a\n"}))
	if len(units) != 3 || errs[0] != nil {
		t.Fatalf("read %d units, %v", len(units), errs)
	}
	u := units[0]
	c := u.Program.CompleteCommands[0].Items[0].AndOrList.First.Seq[0].(*CommandSimple)
	loc, ok := c.Command.Location()
	if !ok || u.Expanded[loc.Start.Offset:loc.End.Offset] != "ls -l /tmp" {
		t.Errorf("command at %v in %q", loc, u.Expanded)
	}
	// The new line in the text of nl ends a command, and the rest of the
	// line of the input is the next one, on the same line.
	if units[1].Line != 2 || units[2].Line != 2 || units[2].Expanded != " b\n" {
		t.Errorf("units %+v and %+v", units[1], units[2])
	}
}

// TestCheckInputAliases checks that CheckInput expands aliases too, so that
// the prompt asks for more after an alias that opens a construct.
func TestCheckInputAliases(t *testing.T) {
	opts := aliasOptions(map[string]string{"begin": "if true; then"})
	if got := CheckInput("begin echo a\n", opts); got != InputIncomplete {
		t.Errorf("CheckInput(begin) = %v, want incomplete", got)
	}
	if got := CheckInput("begin echo a; fi\n", opts); got != InputComplete {
		t.Errorf("CheckInput(begin ... fi) = %v, want complete", got)
	}
	if got := CheckInput("begin echo a\n", DefaultParserOptions()); got != InputComplete {
		t.Errorf("CheckInput(begin) without aliases = %v, want complete", got)
	}
}
