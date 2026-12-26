package cmdlang

import (
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/xo/hail/guests/tmux/internal/oracletest"
)

// The tests in this file ask the object files of the reference the same
// questions as this package, through test/oracle/cmdlang.c.

// aliases are the aliases in test/oracle/cmdlang.c.
var aliases = []string{
	"split-pane=split-window",
	"info=show-messages -JT",
	"noequals",
	"two=set -g a b; set -g c",
	"self=self x",
	"empty=",
	"bad=set 'x' }",
	"badcommand=nothing here",
	"info=never",
	"assign=AL=1 display $X",
	"lines=display a\ndisplay",
	"ls=list-windows",
	"braces=if -F 1 { split-pane } ",
}

// host is a server for a test. It writes what the parser asks for to out, as
// the replacements in test/oracle/cmdlang.c do.
type host struct {
	out  strings.Builder
	vars map[string]string
}

func newHost() *host {
	return &host{vars: map[string]string{
		"HOME": "/home/me", "X": "value", "Y": "a b;'c", "EMPTY": "", "ZERO": "0",
	}}
}

func (h *host) Getenv(name string) (string, bool) {
	v, ok := h.vars[name]
	return v, ok
}

func (h *host) Setenv(name, value string, hidden bool) {
	n := 0
	if hidden {
		n = 1
	}
	fmt.Fprintf(&h.out, "set %s=%s %d\n", name, value, n)
	h.vars[name] = value
}

func (h *host) expand(format string) string {
	fmt.Fprintf(&h.out, "expand %s\n", format)
	name, ok := strings.CutPrefix(format, "#{")
	if !ok || len(format) < 3 || !strings.HasSuffix(name, "}") {
		return format
	}
	name = name[:len(name)-1]
	if v, ok := h.vars[name]; ok {
		return v
	}
	return name
}

func (h *host) parser() *Parser {
	return &Parser{
		Environ: h,
		Home: func(user string) (string, bool) {
			switch user {
			case "":
				return "/home/self", true
			case "alice":
				return "/home/alice", true
			}
			return "", false
		},
		Expand:  h.expand,
		Aliases: func() []string { return aliases },
		Print:   func(line string) { fmt.Fprintf(&h.out, "print %s\n", line) },
	}
}

func bit(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (h *host) value(v Value) {
	if v.Kind != KindCommands {
		fmt.Fprintf(&h.out, "string %s\n", v.Text)
		return
	}
	h.out.WriteString("commands\n")
	h.list(v.List)
	h.out.WriteString("end\n")
}

func (h *host) list(l *List) {
	for _, c := range l.Commands() {
		file, line := c.Source()
		fmt.Fprintf(&h.out, "command %s %s:%d %d %d\n", c.Entry().Name, file, line, c.ParseFlags(), bit(c.StartsSequence()))
		args := c.Args()
		for _, name := range args.Flags() {
			fmt.Fprintf(&h.out, "flag %c %d\n", name, args.Count(name))
			for _, v := range args.FlagValues(name) {
				h.value(v)
			}
		}
		for i, v := range args.Values() {
			h.value(v)
			text, _ := args.Text(i)
			fmt.Fprintf(&h.out, "text %s\n", text)
		}
	}
	for flags := range PrintFlags(4) {
		fmt.Fprintf(&h.out, "list %s\n", l.Print(flags))
	}
	for f := StartServer; f <= DeferGuard; f <<= 1 {
		fmt.Fprintf(&h.out, "%d%d ", bit(l.AllHave(f)), bit(l.AnyHave(f)))
	}
	h.out.WriteString("\n")
}

func (h *host) result(l *List, err error, in *Input) {
	if err != nil {
		fmt.Fprintf(&h.out, "error %v\n", err)
	} else {
		h.list(l)
	}
	if in != nil {
		fmt.Fprintf(&h.out, "line %d flags %d\n", in.Line, in.Flags)
	}
}

// question is a question for both sides.
type question struct {
	name   string
	fields []string
}

func (q question) line() string {
	s := q.name
	for _, f := range q.fields {
		s += " " + oracletest.Hex(f)
	}
	return s
}

func number(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

// answer returns the answer of this package.
func (q question) answer() string {
	h := newHost()
	f := q.fields
	switch q.name {
	case "parse":
		h.parse(f)
	case "prepare":
		h.prepare(f)
	case "number":
		h.numbers(f)
	case "copy":
		l, err := h.parser().String(nil, f[0])
		if err == nil {
			l = l.Copy(f[1:])
		}
		h.result(l, err, nil)
	case "find":
		e, err := Find(f[0])
		if err != nil {
			return err.Error()
		}
		return e.Name
	case "escape":
		return Escape(f[0])
	case "replace":
		return ReplaceTemplate(f[0], f[1], int(number(f[2])))
	case "join":
		return JoinVector(f)
	case "pack":
		size := int(number(f[0]))
		b, err := PackVector(f[1:], size)
		if err != nil {
			return "error"
		}
		return hex.EncodeToString(append(b, make([]byte, size-len(b))...))
	case "unpack":
		argv, err := UnpackVector([]byte(f[1]), int(number(f[0])))
		if err != nil {
			return "error"
		}
		for _, s := range argv {
			h.out.WriteString(s + "\n")
		}
	}
	return h.out.String()
}

func (h *host) parse(f []string) {
	in := &Input{Flags: ParseFlags(number(f[1])), File: f[2], Line: int(number(f[3]))}
	p := h.parser()
	var l *List
	var err error
	switch f[0] {
	case "file":
		l, err = p.File(in, []byte(f[4]))
	case "buffer":
		l, err = p.Buffer(in, []byte(f[4]))
	case "string":
		l, err = p.String(in, f[4])
	default:
		var values []Value
		for _, s := range f[4:] {
			if s[0] == 's' {
				values = append(values, StringValue(s[1:]))
				continue
			}
			l, err := p.String(nil, s[1:])
			if err != nil {
				h.result(nil, err, nil)
				return
			}
			values = append(values, CommandsValue(l))
		}
		l, err = p.Arguments(in, values)
	}
	h.result(l, err, in)
}

func (h *host) prepare(f []string) {
	p := h.parser()
	l, err := p.String(&Input{File: "f", Line: 7}, f[2])
	if err != nil || len(l.Commands()) == 0 {
		h.out.WriteString("none\n")
		return
	}
	var expand func(string) string
	if f[1] != "0" {
		expand = h.expand
	}
	prepared := l.Commands()[0].Prepare(int(number(f[0])), "display-message '%1 %%'", expand)
	fmt.Fprintf(&h.out, "name %s\n", prepared.Name())
	for range 2 {
		l, err := prepared.Commands(p, f[3:])
		h.result(l, err, nil)
	}
}

func (h *host) numbers(f []string) {
	args := new(Args)
	args.Set('x', StringValue(f[0]))
	args.Set('y', Value{})
	lowest, highest, current := number(f[1]), number(f[2]), number(f[3])
	add := func(n int64, err error) {
		s := ""
		if err != nil {
			s = err.Error()
		}
		fmt.Fprintf(&h.out, "%d %s\n", n, s)
	}
	for _, name := range []byte("xyz") {
		add(args.Number(name, lowest, highest, nil))
	}
	add(args.Number('x', lowest, highest, h.expand))
	for _, name := range []byte("xyz") {
		add(args.Percentage(name, lowest, highest, current, nil))
	}
	add(args.Percentage('x', lowest, highest, current, h.expand))
	add(ParsePercentage(f[0], lowest, highest, current, nil))
	add(ParsePercentage(f[0], lowest, highest, current, h.expand))
}

// referenceDir returns the folder of the reference, or skips the test.
func referenceDir(t testing.TB) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(filepath.Join("..", "..", "test", ".oracle", "current"))
	if err != nil {
		t.Skip("no reference. test/oracle/build.sh builds it")
	}
	if dir, err = filepath.Abs(dir); err != nil {
		t.Fatal(err)
	}
	return dir
}

// buildOracle links test/oracle/cmdlang.c with the reference.
func buildOracle(t testing.TB) string {
	t.Helper()
	dir := referenceDir(t)
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("no make on PATH")
	}
	ask := func(vars string) []string {
		out, err := exec.Command("make", "-s", "-C", dir, "--no-print-directory",
			"--eval=cmdlang-print: ; @printf '%s\\n' "+vars, "cmdlang-print").Output()
		if err != nil {
			t.Skipf("asking the Makefile of the reference: %v", err)
		}
		return strings.Split(strings.TrimSpace(string(out)), "\n")
	}
	args := append(ask("$(DEFS) $(CPPFLAGS) $(AM_CPPFLAGS)"), "-iquote", dir, "-w", "-Wl,-z,muldefs")
	for _, o := range ask("$(tmux_OBJECTS) $(tmux_LDADD) $(LDADD) $(LIBS)") {
		if strings.HasSuffix(o, ".o") {
			o = filepath.Join(dir, o)
		}
		args = append(args, o)
	}
	return oracletest.Build(t, "cmdlang", args...)
}

// compare asks both sides, and reports the first few differences.
func compare(t *testing.T, bin string, questions []question) {
	t.Helper()
	lines := make([]string, len(questions))
	for i, q := range questions {
		lines[i] = q.line()
	}
	failed, errs := 0, 0
	for i, line := range oracletest.Ask(t, bin, nil, lines) {
		b, err := hex.DecodeString(line)
		if err != nil {
			t.Fatal(err)
		}
		want, got := string(b), questions[i].answer()
		if strings.Contains("\n"+want, "\nerror ") {
			errs++
		}
		if got == want {
			continue
		}
		if failed++; failed <= 5 {
			t.Errorf("%s %q\nexpected:\n%s\ngot:\n%s", questions[i].name, clip(questions[i].fields), clip([]string{want}), clip([]string{got}))
		}
	}
	t.Logf("%d questions, %d with an error as the answer, %d differences", len(questions), errs, failed)
}

func clip(fields []string) []string {
	out := slices.Clone(fields)
	for i, f := range out {
		if len(f) > 2000 {
			out[i] = f[:2000] + "..."
		}
	}
	return out
}

func parseQuestion(mode string, flags ParseFlags, text ...string) question {
	return question{"parse", append([]string{mode, strconv.Itoa(int(flags)), "conf", "1"}, text...)}
}

// everyWay asks for a text as a file, a buffer and a string.
func everyWay(text string, flags ParseFlags) []question {
	return []question{
		parseQuestion("file", flags, text),
		parseQuestion("buffer", flags, text),
		parseQuestion("string", flags, text),
	}
}

// pieces are parts of commands for the random texts.
var pieces = []string{
	" ", " ", " ", " ", " ", "\n", "\n", ";", ";", " ; ", "\t", "\r\n", "\r", "\\\n", "\\\\\n", "\\\\\\\n", "\\",
	"{", "}", " { ", " } ", "{\n", "\n}", "'", "'", "\"", "\"", "#", "# note\n", "\n#\n", "\n  # x\n", "#{", "#{X}", "#{ZERO}", "#{a#{b}c}", "#,",
	"%if", "%if 1\n", "%if 0\n", "%if #{X}\n", "%if #{ZERO}\n", "%if 1 ", "%if 0 ", "%elif 1\n", "%elif 0\n", "%elif 1 ", "%elif 0 ", "%else\n", "%else ",
	"%endif\n", "%endif", " %endif ", "%hidden ", "%hidden H=1\n", "%1", "%%", "%", "%12x", "%bad",
	"A=1", "A=$X ", "B=\"c d\"", "=", "1=2", "_a=b", "$X", "$A", "${X}", "${Y}", "${", "${-}", "$", "$1", "$CLEARED", "$EMPTY",
	"~", "~/x", "~alice", "~alice/y", "~nobody", "a~", "\"~/z\"", "\"~", "'~'",
	"\\n", "\\t", "\\e", "\\s", "\\;", "\\$", "\\~", "\\101", "\\400", "\\18", "\\000", "\\u00e9", "\\u12", "\\uzzzz", "\\ud800", "\\U0001f600", "\\U00110000", "\\Uffffffff", "\\u0000",
	"é", "世", "\xff", "\xc3", "\x00", "\x01", "\x7f",
	"set", "set -g", "display", "display -p", "if -F 1", "if", "if -b", "run -C", "run", "bind x", "bind -n C-a", "new", "neww -d", "splitw", "menu a b", "set-hook -B",
	"lscm", "kill-server", "l", "last", "s", "", "nothing", "confirm", "resizep -D", "resizep -D 5", "-L", "--", "-", "-?", "-t", "-x5", "-é", "-9",
	"info", "two", "self", "empty", "bad", "badcommand", "assign", "lines", "ls", "braces",
	"a", "b", "xyz", "0", "1", "10%",
}

func randomText(r *rand.Rand) string {
	var b strings.Builder
	for range 1 + r.IntN(14) {
		b.WriteString(pieces[r.IntN(len(pieces))])
		if r.IntN(3) == 0 {
			b.WriteByte(' ')
		}
	}
	return b.String()
}

// generator makes texts that are mostly valid.
type generator struct {
	*rand.Rand
}

func (g generator) pick(s ...string) string {
	return s[g.IntN(len(s))]
}

func (g generator) argument(depth int) string {
	if depth > 0 && g.IntN(6) == 0 {
		return "{" + g.pick("", " ", "\n") + g.lines(depth-1) + "}"
	}
	return g.pick("a", "'b c'", "\"d $X\"", "$Y", "${X}y", "x\\;", "~/f", "\"~alice\"", "%1", "A=b", "#{q}", "\\u00e9", "\"a\n   # note\n b\"", "-g", "''", "\"'\"", "'\"'", "\\\\", "\"#{?a,b,c}\"", "'\\t\"'", "\"\\001$ $a \\$a\"", "\\$", "\\101\\012")
}

func (g generator) command(depth int) string {
	assignment := ""
	if g.IntN(8) == 0 {
		if assignment = g.pick("A=1", "X=$X$X", "Q='a b'"); g.IntN(2) == 0 {
			return assignment
		}
		assignment += " "
	}
	body := ""
	if depth > 0 {
		body = " {" + g.pick(" ", "\n") + g.lines(depth-1) + g.pick(" ", "\n") + "}"
	}
	switch g.IntN(9) {
	case 0:
		return assignment + "if -F 1" + g.pick(body, " 'display a'") + body
	case 1:
		return assignment + "bind" + g.pick(" -n", " -r", " -T t", "") + " x" + g.pick(body, " display ok", " display a \\; display b", "")
	case 2:
		return assignment + "run -C" + body
	case 3:
		return assignment + "set-hook -g pane-died" + body
	case 4:
		return assignment + "menu -T t n k" + body + " '' m l" + body
	case 5:
		return assignment + g.pick("info", "two", "assign", "lines", "braces", "split-pane", "empty") + " " + g.argument(depth)
	}
	s := assignment + g.pick("display", "display -p", "set -g x", "set", "new -d", "neww -n", "send", "resizep -D", "resizep -LL", "setenv", "source")
	for range g.IntN(4) {
		s += " " + g.argument(depth)
	}
	return s
}

func (g generator) sequence(depth int) string {
	s := g.command(depth)
	for g.IntN(3) == 0 {
		s += g.pick(";", " ; ", " ;") + g.command(depth)
	}
	return s + g.pick("", "", "", ";", " # note")
}

func (g generator) statement(depth int) string {
	format := g.pick("0", "1", "#{X}", "#{ZERO}", "\"#{X}\"", "#{==:a,b}")
	switch n := g.IntN(12); {
	case n == 0:
		return ""
	case n == 1:
		return "# note"
	case n == 2:
		return "%hidden H=" + g.pick("1", "$X", "\"a b\"")
	case n == 3 && depth > 0:
		s := "%if " + format + "\n" + g.lines(depth-1)
		for range g.IntN(3) {
			s += "%elif " + g.pick("0", "1") + "\n" + g.lines(depth-1)
		}
		if g.IntN(2) == 0 {
			s += "%else\n" + g.lines(depth-1)
		}
		return s + "%endif"
	case n == 4 && depth > 0:
		s := "%if " + format + " " + g.command(depth-1)
		for range g.IntN(3) {
			s += " %elif " + g.pick("0", "1") + " " + g.command(depth-1)
		}
		if g.IntN(2) == 0 {
			s += " %else " + g.command(depth-1)
		}
		return s + " %endif" + g.pick("", " ; "+g.command(0))
	}
	return g.sequence(depth)
}

func (g generator) lines(depth int) string {
	s := ""
	for range 1 + g.IntN(3) {
		s += g.statement(depth) + "\n"
	}
	return s
}

// mutate changes a text at a few places.
func (g generator) mutate(s string) string {
	b := []byte(s)
	for range 1 + g.IntN(3) {
		if len(b) == 0 {
			break
		}
		i := g.IntN(len(b))
		switch g.IntN(3) {
		case 0:
			b = slices.Delete(b, i, min(len(b), i+1+g.IntN(4)))
		case 1:
			b = slices.Insert(b, i, []byte(pieces[g.IntN(len(pieces))])...)
		case 2:
			b[i] = byte(g.IntN(256))
		}
	}
	return string(b)
}

func TestTheParserAgreesWithTheReference(t *testing.T) {
	t.Parallel()
	bin := buildOracle(t)
	g := generator{rand.New(rand.NewPCG(1, 2))}
	flags := func() ParseFlags {
		if g.IntN(2) == 0 {
			return ParseVerbose
		}
		return ParseFlags(g.IntN(32))
	}

	for _, corpus := range []struct {
		name string
		text func() string
	}{
		{"Soup", func() string { return randomText(g.Rand) }},
		{"Valid", func() string { return g.lines(3) }},
		{"Mutated", func() string { return g.mutate(g.lines(2)) }},
	} {
		questions := make([]question, 0, 3*3000)
		for range 3000 {
			questions = append(questions, everyWay(corpus.text(), flags())...)
		}
		t.Run(corpus.name, func(t *testing.T) { compare(t, bin, questions) })
	}

	// These are the inputs of the scripts cmd-parse-*.sh.
	questions := make([]question, 0, 5000)
	for _, s := range []string{
		"set -ag @trace a; set -ag @trace b; PARSE_ASSIGN=1", "set -ag @trace a; PARSE_ASSIGN=1; set -ag @trace b",
		"PARSE_ASSIGN=1; set -ag @trace a; set -ag @trace b", "set -ag @trace a; PARSE_ASSIGN=1;", "PARSE_ASSIGN=1",
		"if-shell -F 1 { set -ag @trace a; set -ag @trace b; PARSE_ASSIGN=1 }",
		"%if 1 set -ag @trace a; set -ag @trace b; PARSE_ASSIGN=1 %endif",
		"%if 0 set -ag @trace a; set -ag @trace b; PARSE_ASSIGN=1 %endif",
		"set -ag @trace a; nonexistent-command; PARSE_ASSIGN=1",
	} {
		questions = append(questions, everyWay(s, ParseVerbose)...)
	}
	for _, s := range []string{
		`\u00e9`, `\u20ac`, `\U0001f600`, `\u200d`, `a\U0001F600b`, `\ud7ff`, `\ue000`, `\U0010ffff`,
		`\U00110000`, `\U7fffffff`, `\ud800`, `\udfff`, `\u0000`,
	} {
		questions = append(questions, everyWay(`set -g @x "`+s+`"`, 0)...)
	}
	for bits := range 1 << 5 {
		for _, separator := range []string{"\n", " "} {
			for _, hidden := range []string{"", "%hidden "} {
				flag := func(i int) string { return strconv.Itoa(bits >> i & 1) }
				branch := func(n string) string {
					return hidden + "B=" + n + separator + "set -g @branch " + n + separator
				}
				s := "B=unchanged\n%if " + flag(0) + "\n%if " + flag(1) + separator + branch("0")
				s += "%elif " + flag(2) + separator + branch("1") + "%elif " + flag(3) + separator + branch("2")
				if flag(4) == "1" {
					s += "%else" + separator + branch("else")
				}
				s += "%endif\n%endif\nset -g @value \"$B\"\n"
				questions = append(questions, everyWay(s, ParseVerbose)...)
			}
		}
	}
	t.Run("Scripts", func(t *testing.T) { compare(t, bin, questions) })

	questions = questions[:0]
	for range 5000 {
		fields := make([]string, 0, 8)
		for range g.IntN(8) {
			s := "s" + strings.TrimSpace(pieces[g.IntN(len(pieces))]) + g.pick("", "", "", ";", "\\;")
			if g.IntN(6) == 0 {
				s = "c" + g.sequence(1)
			}
			fields = append(fields, strings.ReplaceAll(s, "\x00", ""))
		}
		questions = append(questions, parseQuestion("arguments", flags(), fields...))
	}
	t.Run("Arguments", func(t *testing.T) { compare(t, bin, questions) })
}

// TestTheLimitsAgreeWithTheReference compares texts that are near a limit.
func TestTheLimitsAgreeWithTheReference(t *testing.T) {
	t.Parallel()
	bin := buildOracle(t)
	var questions []question
	add := func(s string) {
		questions = append(questions, parseQuestion("file", 0, s), parseQuestion("buffer", ParseOnly, s))
	}
	// The word pattern of each case takes a few symbols of the parser. Counts
	// around the quotient of the limit find the exact place.
	around := func(symbols int, text func(n int) string) {
		exhausted := 0
		for n := maxDepth/symbols - 3; n <= maxDepth/symbols+1; n++ {
			s := text(n)
			questions = append(questions, parseQuestion("file", 0, s))
			if _, err := new(Parser).parse(new(Input), []byte(s), true); err != nil && err.Error() == "memory exhausted" {
				exhausted++
			}
		}
		if exhausted == 0 || exhausted == 5 {
			t.Errorf("%.40q: the limit is not near %d", text(3), maxDepth/symbols)
		}
	}
	repeat := strings.Repeat
	around(1, func(n int) string { return "display" + repeat(" a", n) })
	around(1, func(n int) string { return "A=1 display" + repeat(" a", n) + "\n}" })
	// These braces stay open. The reference needs minutes to look up commands
	// that are this deep, because it writes them to its log at each level.
	around(3, func(n int) string { return repeat("nothing {", n) })
	around(4, func(n int) string { return repeat("\nnothing {", n) + "x" })
	around(3, func(n int) string { return repeat("%if 1\nx\n", n) })
	around(3, func(n int) string { return repeat("%if 0\nx\n", n) + repeat("%endif\n", n) })
	around(1, func(n int) string { return repeat("%if 0 ", n) + "x" + repeat(" %endif", n) })
	around(2, func(n int) string { return "%if 0 x" + repeat(" %elif 0 x", n) + " %endif" })
	around(2, func(n int) string { return "%if 0 x" + repeat(" %elif 0 x", n) + " %else x %endif" })
	around(3, func(n int) string { return "%if 0\nx\n" + repeat("%elif 0\nx\n", n) + "%endif" })
	around(3, func(n int) string { return "%if 0\nx\n" + repeat("%elif 0\n\n", n) + "%else\n\n%endif" })
	for n := maxName - 3; n <= maxName+2; n++ {
		add("display ~" + repeat("a", n))
		add("display $" + repeat("a", n))
		add("display ${" + repeat("a", n) + "}")
	}
	for n := maxAssignment - 3; n <= maxAssignment+2; n++ {
		add("A=" + repeat("a", n))
		add("%hidden A=" + repeat("a", n))
	}
	add(repeat("display a;", 2000))
	compare(t, bin, questions)
}

// TestTheConfigurationsAgreeWithTheReference parses the files of the
// regression scripts.
func TestTheConfigurationsAgreeWithTheReference(t *testing.T) {
	t.Parallel()
	dir := referenceDir(t)
	bin := buildOracle(t)
	files, err := filepath.Glob(filepath.Join(dir, "regress", "conf", "*.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no configurations")
	}
	g := generator{rand.New(rand.NewPCG(3, 4))}
	var questions []question
	for _, name := range append(files, filepath.Join(dir, "example_tmux.conf")) {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		questions = append(questions, everyWay(string(b), ParseVerbose)...)
		// Each line alone finds more than the first error of a file.
		for line := range strings.Lines(string(b)) {
			questions = append(questions, parseQuestion("file", ParseVerbose, line))
		}
		for range 20 {
			questions = append(questions, parseQuestion("file", 0, g.mutate(string(b))))
		}
	}
	compare(t, bin, questions)
}

func TestTheRestAgreesWithTheReference(t *testing.T) {
	t.Parallel()
	bin := buildOracle(t)
	g := generator{rand.New(rand.NewPCG(5, 6))}
	noNUL := func(s string) string { return strings.ReplaceAll(s, "\x00", "") }

	var questions []question
	add := func(name string, fields ...string) {
		questions = append(questions, question{name, fields})
	}
	run := func(name string) {
		list := questions
		questions = nil
		t.Run(name, func(t *testing.T) { compare(t, bin, list) })
	}

	for c := 1; c < 256; c++ {
		for _, s := range []string{"%c", "%ca", "a%c", " %c", "\"%c", "$%c", "~%c", "\xc3%c", "\xe2%c\xac", "é%c"} {
			add("escape", strings.ReplaceAll(s, "%c", string([]byte{byte(c)})))
		}
	}
	for range 5000 {
		s := noNUL(g.mutate(randomText(g.Rand)))
		add("escape", s)
		add("join", s, noNUL(randomText(g.Rand)), "")
	}
	run("Escape")

	parts := []string{"%", "%", "%%", "%%%", "%1", "%2", "%9", "%1%", "%2%", "%0", "a", "'", "\"", " "}
	for range 5000 {
		s := ""
		for range g.IntN(8) {
			s += parts[g.IntN(len(parts))]
		}
		add("replace", s, g.pick("v", "it's", `a"b\c$d;e~f`, "", "%1", "%%"), g.pick("0", "1", "2", "9", "10"))
	}
	run("Replace")

	numbers := []string{
		"", "0", "5", "-5", "+5", " 5", "\t\v5", "5 ", "5x", "x", "-", "+", "+-5", "%", "50%", "-50%", "1000%", "1001%", " 5%", "5%%", "5 %",
		"9223372036854775807", "9223372036854775808", "-9223372036854775808", "-9223372036854775809", "99999999999999999999%", "0x10", "1_0", "007", "5.0", "٥",
		"#{X}", "#{ZERO}", "#{7}", "#{7}%",
	}
	limits := []string{"-9223372036854775808", "-10", "0", "1", "5", "100", "9223372036854775807"}
	for _, s := range numbers {
		for _, lowest := range limits {
			for _, highest := range limits {
				for _, current := range []string{"0", "1", "80", "333"} {
					add("number", s, lowest, highest, current)
				}
			}
		}
	}
	run("Number")

	for e := range Entries() {
		for i := range len(e.Name) + 1 {
			add("find", e.Name[:i])
		}
		add("find", e.Name+"x")
		add("find", e.Alias)
	}
	run("Find")

	for range 3000 {
		size := strconv.Itoa(1 + g.IntN(30))
		argv := append(make([]string, 0, 6), size)
		for range g.IntN(6) {
			argv = append(argv, strings.Repeat("a", g.IntN(8)))
		}
		if len(argv) > 1 {
			add("pack", argv...)
		}
		b := make([]byte, g.IntN(12))
		for i := range b {
			b[i] = "\x00ab"[g.IntN(3)]
		}
		add("unpack", strconv.Itoa(g.IntN(6)), string(b))
	}
	add("unpack", "1001", strings.Repeat("\x00", 1200))
	add("unpack", "1000", strings.Repeat("\x00", 1200))
	add("unpack", "-1", "a")
	run("Vector")

	templates := []string{
		"if -F 1 { display '%1 %%' ; set -g x \"%2%\" } 'display %1; display \"%%%\"'",
		"bind x { display %1 } ", "resizep -D", "resizep -D -L 5 -x %1", "display -ppp a%%b%%c",
		"run -C { if -F %1 { display %2 } }", "confirm \"display '%%'\"", "confirm 'nothing'", "confirm 'display a\ndisplay b'", "confirm 'display a\nnothing b'",
		"confirm '#{X}'", "confirm {}", "confirm { two }", "choose-tree", "choose-tree 'display,a'", "new -e A=%1 -e B=%2 -d a b",
	}
	vectors := [][]string{nil, {"v"}, {"it's", `"$x;~\`}, {"", "%1", "%%"}, {"1", "2", "3", "4", "5", "6", "7", "8", "9", "10"}}
	for _, s := range templates {
		for _, argv := range vectors {
			add("copy", append([]string{s}, argv...)...)
			for i := range 4 {
				for _, expand := range []string{"0", "1"} {
					add("prepare", append([]string{strconv.Itoa(i), expand, s}, argv...)...)
				}
			}
		}
	}
	for range 3000 {
		add("copy", append([]string{noNUL(g.sequence(2))}, vectors[g.IntN(len(vectors))]...)...)
	}
	run("Template")
}

func TestTheTableAgreesWithTheReference(t *testing.T) {
	t.Parallel()
	bin := buildOracle(t)
	var b strings.Builder
	n := 0
	for e := range Entries() {
		n++
		fmt.Fprintf(&b, "%s|%s|%s|%s|%d|%d|%d|%s|%d,%d,%d|%d,%d,%d|%d\n", e.Name, e.Description, e.Alias,
			e.Args.Flags, e.Args.Min, e.Args.Max, bit(e.Args.Accept != nil), e.Usage,
			e.Source.Flag, e.Source.Type, e.Source.Flags, e.Target.Flag, e.Target.Type, e.Target.Flags, e.Flags)
	}
	if n != 92 {
		t.Errorf("expected 92 commands, got: %d", n)
	}
	want, err := hex.DecodeString(oracletest.Ask(t, bin, nil, []string{"table"})[0])
	if err != nil {
		t.Fatal(err)
	}
	if b.String() != string(want) {
		t.Errorf("expected:\n%s\ngot:\n%s", want, b.String())
	}
}
