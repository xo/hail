package format

import (
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/char/tmuxtest"
	"github.com/xo/hail/guests/tmux/internal/environ"
	"github.com/xo/hail/guests/tmux/internal/options"
	"github.com/xo/hail/guests/tmux/internal/oracletest"
)

const (
	testZone = "America/New_York"
	testNow  = 1785600000
)

// world is a source with options and an environment and no other object, as in
// test/oracle/format.c.
type world struct {
	NoSource
	engine  *Engine
	globals *options.Globals
	env     *environ.Env
	steps   []string
}

func newWorld(t testing.TB) *world {
	t.Helper()
	zone, err := time.LoadLocation(testZone)
	if err != nil {
		t.Fatal(err)
	}
	w := &world{globals: options.NewGlobals(nil), env: &environ.Env{}}
	w.env.Set("ENVIRON", 0, "of/the server")
	w.env.Clear("CLEARED")
	w.env.Set("SECRET", environ.Hidden, "x")
	w.engine = &Engine{
		Chars: char.NewTable(),
		Now:   func() time.Time { return time.Unix(testNow, 0).In(zone) },
	}
	return w
}

func (w *world) Variable(name string) (Value, bool) {
	switch name {
	case "host":
		return Text("host.example"), true
	case "host_short":
		return Text("host"), true
	case "pane_id", "window_flags", "window_index", "pane_index", "session_name", "pane_title", "window_name":
		return Value{}, true
	}
	return Value{}, false
}

func (w *world) Options(which OptionSet) *options.Set {
	switch which {
	case ServerOptions:
		return w.globals.Server
	case GlobalSessionOptions:
		return w.globals.Session
	case GlobalWindowOptions:
		return w.globals.Window
	}
	return nil
}

func (w *world) Environ(which EnvironSet) *environ.Env {
	if which == GlobalEnviron {
		return w.env
	}
	return nil
}

func (w *world) Same(setup func(*Tree)) *Tree {
	t := w.engine.New(w, 0)
	setup(t)
	return t
}

func (w *world) log(line string) { w.steps = append(w.steps, strings.TrimPrefix(line, "format: ")) }

// userOptions and userVariables are what the expressions of the test read.
var userOptions = [][2]string{
	{"@s", "abcdefghij"},
	{"@path", "/usr/local/bin/foo"},
	{"@dir", "//a//b///"},
	{"@slashes", "//"},
	{"@empty", ""},
	{"@zero", "0"},
	{"@one", "1"},
	{"@greek", "αβγ"},
	{"@cjk", "中文字"},
	{"@emoji", "a👨‍👩‍👧b🇩🇪c👍🏽"},
	{"@ts", "1000000000"},
	{"@recent", "1785590000"},
	{"@days", "1783600000"},
	{"@months", "1760000000"},
	{"@future", "1785700000"},
	{"@huge", "253402300800"},
	{"@max", "9223372036854775807"},
	{"@special", "a b$c'd\"e\\f#g[h]%i\tj\nk"},
	{"@style", "#[fg=red]中#[align=right]ab#[list=on]c##d###[bold]e##[x"},
	{"@openstyle", "ab#[fg=red"},
	{"@format", "x#{@s}#,y#{l:z}%H"},
	{"@loop", "#{E:@loop}"},
	{"@bad", "\xf0ab\xffc\xe4\xb8"},
	{"@number", "-12.75"},
	{"@time", "%Y-%m-%d %%"},
}

var userVariables = [][2]string{
	{"variable", "value of/a #{@s}"},
	{"when", "1700000000"},
}

type maker struct{ *rand.Rand }

func (r maker) pick(list ...string) string { return list[r.IntN(len(list))] }

func (r maker) name() string {
	switch r.IntN(12) {
	case 0:
		return r.pick("variable", "when", "host", "host_short", "session_name", "ENVIRON", "CLEARED", "SECRET", "nothing", "")
	case 1:
		return r.pick("status-format[0]", "status-format[9]", "history-limit", "mouse", "default-terminal", "@s[1]", "@undefined",
			"update-environment", "status-left-length", "word-separators")
	}
	return userOptions[r.IntN(len(userOptions))][0]
}

func (r maker) plain() string {
	return r.pick("a", "b", "abc", "0", "1", "2", "3", "10", "-1", "5.5", "", " ", "x*", "*c*", "[a-c]+", "^a", "中", "é", "👍🏽",
		"#", "##", "###", "#,", "#}", "#{", "#:", "}", ",", ":", ";", "(", ")", "#[fg=red]", "##[", "#[", "]", "%", "%%", "%H", "%Y",
		"#H", "#h", "#S", "#W", "#x", "#1", "nan", "inf", "-inf", "1e3", "0x1p4", "\xff", "\t", "\n", "|", "/", "red", "none",
		"colour4", "#7f7f7f", "acj", "^a !x")
}

func (r maker) argument(depth int) string {
	if r.IntN(6) == 0 && depth > 0 {
		return r.format(depth - 1)
	}
	return r.pick("1", "2", "3", "5", "-1", "-2", "-5", "20", "0", "x", "...", "a", "b", "f", "p", "r", "i", "z", "ri", "zr", "+", "-", "*", "m",
		"==", "!=", "<", ">", "<=", ">=", "%%", "%", "s", "h", "e", "w", "g", "v", "d", "c", "[bd]", "(.)(.)", `\2\1`, "^a", "$", "", "#,", "#:", "%Y-%m",
		"%H#:%M", "x*", "10001", "100", "n", "t", "|", "#")
}

func (r maker) modifiers(depth int) string {
	var out []string
	for range 1 + r.IntN(8)/6 {
		switch r.IntN(5) {
		case 0:
			out = append(out, r.pick("l", "a", "b", "d", "n", "w", "E", "T", "S", "W", "P", "V", "L", "!", "<", ">", "A", "||", "&&", "!!", "!=",
				"==", "<=", ">=", "m", "C", "N", "O", "s", "t", "=", "p", "R", "e", "q", "c", "I"))
		case 1:
			out = append(out, r.pick("=", "p", "t", "q", "m", "A", "c")+r.argument(depth))
		case 2:
			wrap := r.pick("/", "|", "/", "!")
			out = append(out, r.pick("s", "e", "=", "t", "m", "p", "V", "N", "A", "c", "q", "e", "s", "C")+
				wrap+r.argument(depth)+wrap+r.argument(depth)+r.pick("", wrap, wrap+r.argument(depth), wrap+"i"))
		case 3:
			out = append(out, r.pick("e|+|", "e|-|", "e|*|f", "e|/|f|3", "e|m|", "e|/|", "e|%%|f|-3", "e|<|", "e|==|f", "e|*|f|100"))
		case 4:
			out = append(out, r.pick("t/p", "t/r", "t/d", "t/f/%Y %b", "q/s", "q/e", "q/a", "m/r", "m/i", "m/ri", "m/z", "m/p", "V/g", "=/3/…",
				"=/-3/<", "p12", "p-12", "c/f", "c/b", "s/b/X/", "s/^a|c/<\\0>/", "s/x*/-/", `s/(.)(b)/\2\1/i`))
		}
	}
	return strings.Join(out, ";")
}

func (r maker) format(depth int) string {
	var out strings.Builder
	for range 1 + r.IntN(3) {
		switch n := r.IntN(10); {
		case n < 3 || depth == 0:
			out.WriteString(r.plain())
		case n < 4:
			out.WriteString("#{" + r.name() + "}")
		case n < 5:
			out.WriteString("#{" + r.modifiers(depth) + ":" + r.name() + "}")
		case n < 6:
			out.WriteString("#{?" + r.operand(depth) + "," + r.format(depth-1) + "," + r.format(depth-1) + "}")
		default:
			out.WriteString("#{" + r.modifiers(depth) + ":" + r.operand(depth))
			for range r.IntN(3) {
				out.WriteString("," + r.operand(depth))
			}
			out.WriteString("}")
		}
	}
	return out.String()
}

func (r maker) operand(depth int) string {
	switch r.IntN(4) {
	case 0:
		return r.name()
	case 1:
		return "#{" + r.name() + "}"
	case 2:
		return r.plain()
	}
	return r.format(depth - 1)
}

// damage changes some bytes of a text.
func (r maker) damage(s string) string {
	b := []byte(s)
	for range r.IntN(3) {
		if len(b) == 0 {
			break
		}
		i := r.IntN(len(b))
		switch r.IntN(3) {
		case 0:
			b = append(b[:i], b[i+1:]...)
		case 1:
			b[i] = r.pick("#", "{", "}", ":", ",", ";", "/", "[", "]", "%", "a")[0]
		case 2:
			j := r.IntN(len(b))
			b = append(b[:j:j], b[i:]...)
		}
	}
	return string(b)
}

func unhex(t *testing.T, s string) string {
	t.Helper()
	if s == "-" {
		return ""
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("the answer %q: %v", s, err)
	}
	return string(b)
}

func TestFormatsAgreeWithC(t *testing.T) {
	t.Parallel()
	bin := tmuxtest.Build(t, "format")
	w := newWorld(t)

	lines := make([]string, 0, 100000)
	for _, o := range userOptions {
		w.globals.Session.SetText(o[0], o[1], false)
		lines = append(lines, "set "+oracletest.Hex(o[0])+" "+oracletest.Hex(o[1]))
	}
	for _, v := range userVariables {
		lines = append(lines, "set "+oracletest.Hex("+"+v[0])+" "+oracletest.Hex(v[1]))
	}
	skip := len(lines)

	type question struct {
		text     string
		flags    Flags
		withTime bool
	}
	questions := make([]question, 0, 100000)
	for _, text := range fixedFormats() {
		questions = append(questions, question{text, NoJobs, false}, question{text, NoJobs | Status, true})
	}
	n := 30000
	if testing.Short() {
		n = 5000
	}
	r := maker{rand.New(rand.NewPCG(1, 2))}
	for i := range n {
		text := r.format(3)
		if i%4 == 0 {
			text = r.damage(text)
		}
		questions = append(questions, question{text, NoJobs | Flags(r.IntN(2)), r.IntN(2) == 0})
	}
	for _, q := range questions {
		withTime := 0
		if q.withTime {
			withTime = 1
		}
		lines = append(lines, fmt.Sprintf("expand %d %d %s", q.flags, withTime, oracletest.Hex(q.text)))
	}

	w.engine.Debug = w.log
	answers := oracletest.Ask(t, bin, []string{"TZ=" + testZone}, lines)[skip:]
	wrong := 0
	for i, q := range questions {
		result, steps, _ := strings.Cut(answers[i], " ")
		want, wantSteps := unhex(t, result), unhex(t, steps)
		w.steps = nil
		tree := w.engine.New(w, q.flags)
		for _, v := range userVariables {
			tree.Add(v[0], v[1])
		}
		expand := tree.Expand
		if q.withTime {
			expand = tree.ExpandTime
		}
		got := expand(q.text)
		gotSteps := strings.Join(append(w.steps, ""), "\n")
		if got == want && gotSteps == wantSteps {
			continue
		}
		t.Errorf("%q with time %v:\n got %q\nwant %q\n%s", q.text, q.withTime, got, want, firstDifference(gotSteps, wantSteps))
		if wrong++; wrong == 20 {
			break
		}
	}
	t.Logf("compared %d formats", len(questions))
}

func firstDifference(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := range min(len(g), len(w)) {
		if g[i] != w[i] {
			return fmt.Sprintf("step %d:\n got %q\nwant %q", i, g[i], w[i])
		}
	}
	return fmt.Sprintf("%d steps, want %d", len(g), len(w))
}

// fixedFormats are the expressions for each corner that the random ones reach
// seldom. There is no loop over the options of the server, because a C tmux
// without utempter does not have the option utmp.
func fixedFormats() []string {
	list := make([]string, 0, 10000)
	list = append(list,
		"#", "##", "###", "####", "#[", "##[", "###[x", "#[fg=#H]", "#[#H", "#{", "#{}", "#{:}", "#{;}", "#{;l:x}", "#{l;:x}", "#(", "#(x", "#(a(b)c)d",
		"#{O:#{option_name}=#{option_value},}", "#{O/gs:[#{option_name}|#{option_value}|#{option_array_key}|#{option_array_first}#{option_array_last}"+
			"|#{option_array_count}|#{option_is_array}#{option_is_hook}#{option_is_user}|#{loop_index}#{loop_last_flag}]}",
		"#{O/gs:[#{option_name}|#{option_value}|#{option_array_index}|#{option_is_hook}#{option_is_user}]}",
		"#{O/gw:[#{option_name}|#{option_value}|#{option_array_count}]}", "#{O/g:#{loop_index}}", "#{O/gp:x}", "#{O/p:x}", "#{O/w:x}", "#{O/x:x}",
		"#{V/g:#{environ_name}=#{environ_value}#{environ_hidden}#{environ_removed}#{loop_index}#{loop_last_flag},}", "#{V/c:x}", "#{V:x}",
		"#{S:x}", "#{L:x}", "#{W:x}", "#{P:x}", "#{N:x}", "#{N/s:x}", "#{C:x}", "a#{W:x}b", "a#{==:x}b",
		"%"+strings.Repeat("Y", 9000), strings.Repeat("%c", 400), strings.Repeat("#{T:%c}", 5), "%9000Y", "%8191Y", "%8192d", "%99999999999999999999Y", "%_600d|#{t/f/%600Y:@ts}", "%9000 x",
		"#{t/f/%511d:@ts}", "#{t/f/%512d:@ts}", "%%9000d", "#{T:"+strings.Repeat("%c", 400)+"}x",
		"#{t/f/"+strings.Repeat("%c", 21)+":@ts}|#{t/f/"+strings.Repeat("%c", 22)+":@ts}", "#{R:x,300}", "#{R:abcdefgh,8192}", "#{R:abcdefgh,8193}",
		"#{R:x,0}", "#{R:,5}", "#{E:@loop}", strings.Repeat("#{E:", 120)+"@s"+strings.Repeat("}", 120),
		"#{t:@huge}", "#{t/f/%Y:@huge}", "#{t/p:@huge}", "#{t:@max}", "#{t/f/%Y:@max}", "#{t/p:@max}", "#{t/d:@max}", "#{b:@slashes}#{d:@slashes}#{b;d:@dir}",
		"#{d:@empty}#{b:@empty}#{d:@s}", "#{t/p;t/r:@ts}#{t/d;t/p:@ts}#{t/p;t/f/%Y:@ts}", "#{?a,b}", "#{?a}", "#{?,b,c}", "#{?@one}", "#{?@zero,a,@one,b,c}",
		"#{s/\\<a/X/:@s}", "#{s/\\bb*/X/:@s}", "#{s/^a|^b/X/:@s}", "#{s/(^a)|b/X/:@s}", "#{s/x*/-/:@cjk}", "#{s/^x*/-/:@cjk}", "#{s/./<\\0>/:@bad}",
		"#{s/[^a]/X/:@s}", "#{s/[^a]/X/:@cjk}", "#{s/(a)|(b)/[\\1\\2\\3]/:@s}", "#{s/a*?/X/:@s}", "#{s/(/X/:@s}", "#{s/(.)\\1/X/:#{l:aabbcd}}", "#{s/$/X/:@s}",
		"#{s/^/X/:@s}", "#{s/a$|^b/X/:@s}", "#{s/^$/X/:@s}", "#{s/\\Bb/X/:@s}",
	)
	numbers := []string{
		"", " ", "0", "-0", "1", "2.5", "-7", "3", " 4", "4 ", "+5", "--5", "1e400", "-1e400", "1e-400", "nan", "-nan", "NAN(x_1)", "nan(-)", "inf", "-Infinity", "infin",
		"0x", "0x10", "0x.8p1", "0x1p", ".", ".5", "5.", "1e", "1e+", "1_0", "9223372036854775807", "9223372036854774784", "-9223372036854775808", "1e-10", "12345678901234567890.123",
	}
	for _, a := range numbers {
		for _, b := range numbers {
			for _, operator := range []string{"+", "-", "*", "/", "m"} {
				list = append(list, "#{e|"+operator+"|f|3:"+a+","+b+"}")
			}
			list = append(list, "#{e|/|:"+a+","+b+"}#{e|m|:"+a+","+b+"}#{e|==|f:"+a+","+b+"}#{e|!=|:"+a+","+b+"}#{e|<=|f:"+a+","+b+"}")
		}
		list = append(list, "#{a:"+a+"}#{R:x,"+a+"}#{="+a+":@s}#{p"+a+":@s}#{e|+|f|"+a+":1,2}")
	}
	for _, o := range userOptions {
		for _, m := range []string{
			"n", "w", "b", "d", "q", "q/s", "q/e", "q/a", "t", "t/p", "t/r", "t/d", "t/f/%c", "E", "T", "=1", "=2", "=4", "=-1", "=-2", "=-4", "=/3/x", "=/-3/x", "p20", "p-20",
			"m/z", "c", "s/b/#{@one}/", "l", "a", "!!", "!",
		} {
			list = append(list, "#{"+m+":"+o[0]+"}")
		}
		for i := range 12 {
			list = append(list, fmt.Sprintf("#{=%d:%s}#{=%d:%[2]s}", i, o[0], -i))
		}
	}
	return list
}

// TestTrimAgreesWithC compares the functions that measure and trim.
func TestTrimAgreesWithC(t *testing.T) {
	t.Parallel()
	bin := tmuxtest.Build(t, "format")
	r := maker{rand.New(rand.NewPCG(3, 4))}
	parts := []string{
		"#", "##", "###", "#[", "##[", "]", "a", "bc", "中", "é", "e\u0301", "👍", "🏽", "\u200d", "👩", "🇩", "🇪", "\ufe0f", "❤", "\x01", "\x7f", "\xff", "\xe4\xb8", "한", "ᄒ", "ᅡ",
		"#[fg=red]", "#[bold]", "#[align=right]", "#[align=left]", "#[list=on]", "#[list=focus]", "#[nolist]", "#[list=left-marker]", "#[nl]", "#[bad]", "#[ignore]", "#[default]", "#{", "}",
	}
	const each = 12000
	lines, results := make([]string, 0, 10*each), make([]string, 0, 10*each)
	for cluster := range 3 {
		chars := char.NewTable()
		chars.Configure(char.Settings{Cluster: char.ClusterWidth(cluster)})
		lines, results = append(lines, "cluster "+strconv.Itoa(cluster)), append(results, "")
		for range each {
			text := ""
			for range 1 + r.IntN(10) {
				text += r.pick(parts...)
			}
			limit := 1 + r.IntN(12)
			lines = append(lines, "width "+oracletest.Hex(text), fmt.Sprintf("left %d %s", limit, oracletest.Hex(text)),
				fmt.Sprintf("right %d %s", limit, oracletest.Hex(text)))
			results = append(results, strconv.Itoa(Width(chars, text)), oracletest.Hex(TrimLeft(chars, text, limit)),
				oracletest.Hex(TrimRight(chars, text, limit)))
		}
	}
	wrong := 0
	for i, want := range oracletest.Ask(t, bin, nil, lines) {
		if results[i] != want {
			t.Errorf("%s: got %s, want %s", lines[i], results[i], want)
			if wrong++; wrong == 20 {
				break
			}
		}
	}
}
