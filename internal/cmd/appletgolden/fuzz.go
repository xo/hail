package main

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/internal/compat"
)

// fuzzOptions are the options of -fuzz.
type fuzzOptions struct {
	// runs is the number of random runs of each applet.
	runs int
	// seed is the seed of the random runs. The same seed gives the same
	// runs.
	seed uint64
	// out is the folder where each case that differs goes, or "".
	out string
	// jobs is how many applets run at once.
	jobs int
}

// fuzzer holds what the random runs of one applet need, beyond the flags
// that its help lists. A new applet takes an entry in fuzzers.
type fuzzer struct {
	// always holds the arguments that each run starts with.
	always []string
	// values holds the values to try for a flag, by the name of its value
	// in the help, such as LIST or [-]NUM. A name that is not here takes
	// the values of numbers.
	values map[string][]string
	// leave holds the flags that the runs leave out, by their long name or
	// their short name, with the reason.
	leave map[string]string
	// operands holds the operands to try, beside the files of the tree.
	// files is false for an applet that takes no file, such as tr.
	operands []string
	files    bool
	// maxOperands is the most operands of a run.
	maxOperands int
	// exact gives each run exactly maxOperands operands, and no junk
	// argument, for an applet whose answer to another count is not the
	// answer of the reference, such as the help of icdiff (W133).
	exact bool
	// flags holds the flags of the applet, for an applet whose help is
	// not in the form that ox writes, such as the help of optparse that
	// icdiff writes. Without it the runs read the flags from the help.
	flags []flagSpec
	// flagsFirst puts every flag before the operands, for a reference
	// that stops at the first operand, as GNU tr does. Without it the
	// flags and the operands mix.
	flagsFirst bool
	// words are the words of the random input.
	words []string
	// program makes the random input of an applet that runs a program,
	// such as bc. Without it the input is lines of words.
	program func(r *rand.Rand) string
}

// numbers are values for a flag that takes a number, with the edges that
// a parser of numbers gets wrong.
var numbers = []string{
	"0", "1", "2", "3", "5", "-1", "-2", "+2", "10", "1k", "1K", "2b", "1M", "1KB", "1kB", "0x10", "010",
	"", "x", "1x", " 1", "1.5", "-0",
	"18446744073709551615", "18446744073709551616", "9223372036854775807", "9223372036854775808",
	"99999999999999999999999", "-9223372036854775808",
}

// lists are values for a list of positions, as cut takes it.
var lists = []string{
	"1", "2", "1,3", "1-2", "2-", "-2", "3-1", "0", "1-", "-", "1,,2", "1-2,4-", "2,1", "x", "", "1 2",
	"9223372036854775807", "18446744073709551616", "1-18446744073709551616",
}

// delims are values for a separator.
var delims = []string{":", ",", " ", "\t", "a", "", "ab", "\\", "é", "\xff"}

// textWords are the words of an input of text.
var textWords = []string{
	"a", "b", "B", "abc", "Abc", "x:y", "1:2:3", "a,b", "10", "2", "-3", "+4", "1.5", "1e3", "2K", "1M", "0x1f",
	"Jan", "feb", "DEC", "1.2.10", "1.10", " ", "  ", "\t", "é", "\xff", "\x01", "\x00", "zz", "a b",
}

// fuzzers holds the applets that -fuzz knows. Each key is the name of an
// applet.
var fuzzers = map[string]fuzzer{
	// The runs of bc give no wrong flag, because GNU bc writes its whole
	// help then, and leave out -i, which prints a version in the words of
	// hail.
	"bc": {
		flags:   []flagSpec{{short: "l"}, {short: "q"}, {short: "s"}, {short: "w"}},
		exact:   true,
		program: bcProgram,
	},
	"cat": {files: true, maxOperands: 3},
	"column": {
		values: map[string][]string{
			"COLUMNS": {"0", "1", "2", "3", "-1", "1-2", "3-1", "2-9", "-", "A", "B", "a", "5", "1,3", ""},
			"NAMES":   {"A,B,C", "A", "A,,B", "", "A,B,C,D,E"},
			"WIDTH":   {"0", "1", "5", "8", "10", "13", "20", "40", "80", "unlimited", "x", "", " 5"},
			"NUMBER":  {"0", "1", "2", "3", "x"},
			"STRING":  {"|", " ", "", ",", "→"},
			"CHARS":   delims,
			"NAME":    {"t", "x\"y", ""},
			"WHEN":    {"auto", "always", "never", "x", ""},
		},
		leave: map[string]string{
			"table-column": "the applet does not take it",
			"C":            "the applet does not take it",
			"tree":         "the applet does not take it",
			"r":            "the applet does not take it",
		},
		files: true, maxOperands: 2,
	},
	"look": {
		values:   map[string][]string{"CHAR": {"a", "b", "", ":", " ", "é", "1"}},
		operands: []string{"a", "b", "1", "", "A", "x:y", "1.", "-"},
		files:    true, maxOperands: 2,
	},
	"rename": {
		operands: []string{"f", "1", "2", "x", "", "d", "/", "f3", "e"},
		files:    true, maxOperands: 4,
	},
	"cut": {
		values: map[string][]string{
			"LIST": lists, "DELIM": delims, "STRING": {":", "--", "", "\t", "ab"},
			// -w takes an optional value.
			"trimmed": {"trimmed", "x", ""},
		},
		files: true, maxOperands: 2,
	},
	// The values of icdiff leave out what Python ends with a traceback or
	// a loop without end: a value that int() refuses, a negative -U, a
	// pattern that re refuses, a color map that is not CATEGORY:COLOR, a
	// width whose column is less than 0, and --is-git-diff without the
	// variable BASE (W133). An empty value joined to a short flag, as in -L,
	// would take the next operand as its value.
	"icdiff": {
		flags: []flagSpec{
			{long: "cols", value: "COLS"},
			{short: "E", long: "exclude-lines", value: "MATCHER"},
			{long: "head", value: "HEAD"},
			{short: "H", long: "highlight"},
			{short: "L", long: "label", value: "LABELS"},
			{short: "N", long: "line-numbers"},
			{long: "no-bold"},
			{long: "no-headers"},
			{short: "r", long: "recursive"},
			{short: "s", long: "report-identical-files"},
			{long: "show-all-spaces"},
			{long: "show-no-spaces"},
			{long: "tabsize", value: "TABSIZE"},
			{short: "t", long: "truncate"},
			{short: "u", long: "patch"},
			{short: "U", long: "unified", value: "NUM"},
			{long: "numlines", value: "NUM"},
			{short: "W", long: "whole-file"},
			{short: "P", long: "permissions"},
			{long: "strip-trailing-cr"},
			{long: "color-map", value: "COLOR_MAP"},
			{short: "x", long: "exclude", value: "PAT"},
		},
		values: map[string][]string{
			"COLS":      {"20", "21", "22", "25", "30", "41", "80", "100", " 60", "4_0"},
			"MATCHER":   {"a", "^a", "b$", "\\d", "[ab]", "x:y", "é", "\\s", "(?i)A", "^$", "\\t"},
			"HEAD":      {"0", "1", "2", "3", "-1", "-2", "+2", "10", " 1", "-0", "99999999999999999999999"},
			"LABELS":    {"x", "{path}", "{basename}", "{{}}", "L {path:>5}"},
			"TABSIZE":   {"0", "1", "2", "4", "8", "-1", " 3"},
			"NUM":       {"0", "1", "2", "3", "5", "+1", " 2", "100"},
			"COLOR_MAP": {"add:red", "change:blue_bold,add:none", "x:red", "add:x", "meta:magenta", "line-numbers:cyan", "subtract:white_bold,separator:red"},
			"PAT":       {"f1", "*1", "d", "[!f]*", "?"},
		},
		files: true, maxOperands: 2, exact: true,
	},
	"pr": {
		// The header holds the time, so no run writes it.
		always: []string{"-t"},
		flags: []flagSpec{
			{short: "2"}, {short: "3"}, {short: "4"}, {short: "a"}, {short: "d"}, {short: "m"}, {short: "r"},
			{short: "c"}, {short: "v"}, {short: "J"},
			{short: "e", value: "TAB"}, {short: "i", value: "TAB"}, {short: "n", value: "TAB"},
			{short: "l", value: "LINES"}, {short: "o", value: "MARGIN"}, {short: "N", value: "MARGIN"},
			{short: "S", value: "SEP"}, {short: "s", value: "SEP"},
			{short: "w", value: "WIDTH"}, {short: "W", value: "WIDTH"},
		},
		values: map[string][]string{
			"TAB":    {"", "1", "2", "3", "4", "8", ":", ":2", "x", "0", ":0", " 1"},
			"LINES":  {"1", "2", "3", "5", "10", "11", "20", "0"},
			"MARGIN": {"0", "1", "2", "3", "8", "-1", "x"},
			"SEP":    {"", " ", ":", "::", " | ", "\t", "x"},
			"WIDTH":  {"1", "2", "3", "5", "7", "8", "9", "10", "15", "20", "40", "0"},
		},
		words: []string{"a", "b", "abc", "abcdefghij", " ", "  ", "\t", "\t\t", "\f", "\x01", "\xff", "é", "\r"},
	},
	"head": {
		values: map[string][]string{"[-]NUM": append(slices.Clone(numbers), "-0", "-1", "-5", "-1k", "+1")},
		files:  true, maxOperands: 2,
	},
	"tr": {
		operands: []string{
			"a-z", "A-Z", "[:upper:]", "[:lower:]", "[:digit:]", "[:alpha:]", "[:space:]", "[:punct:]",
			"abc", "xyz", "a", "\\n", "\\t", "\\0", "\\101", "a-", "z-a", "[a*3]", "[a*]", "[=a=]",
			"", "\\", "[:foo:]", "-", "x-y", "0-9", "[a*0x2]",
		},
		maxOperands: 3,
		// GNU tr stops at the first operand, and the applet does not:
		// "tr a -d" deletes in the applet, and translates to "-d" in GNU.
		// The runs keep the flags first, so that they find other faults.
		flagsFirst: true,
	},
	"sort": {
		values: map[string][]string{
			"KEYDEF": {"1", "2", "1,1", "2,2", "2n", "2,2n", "1.2", "1.2,1.3", "2nr", "1b,1", "1,2M", "1g", "1.0",
				"0", "3,1", "x", "1,", "1.", "2h", "1V", "1d,1", "1f", "1i", "1n,1g", "9223372036854775808"},
			"SEP":    delims,
			"WORD":   {"numeric", "general-numeric", "human-numeric", "month", "version", "n", "x", ""},
			"FILE":   {"out", "f1", "missing", "d"},
			"F":      {"list0", "missing", "-"},
			"NMERGE": {"2", "1", "0", "x", "18446744073709551616"},
			// -c takes an optional value.
			"diagnose-first": {"diagnose-first", "quiet", "silent", "x", ""},
		},
		leave: map[string]string{
			"random-sort":         "the order is random",
			"R":                   "the order is random",
			"sort":                "--sort=random gives a random order",
			"random-source":       "the order follows the bytes of the source",
			"buffer-size":         "the applet takes the size and does not use it",
			"S":                   "the applet takes the size and does not use it",
			"parallel":            "the applet takes the number and does not use it",
			"temporary-directory": "the run writes no temporary file",
			"T":                   "the run writes no temporary file",
			"compress-program":    "the applet takes the program and does not use it",
			"debug":               "the applet takes --debug and does not use it",
		},
		files: true, maxOperands: 2,
	},
	"shasum": {
		values: map[string][]string{
			"N": append([]string{"1", "224", "256", "384", "512", "512224", "512256", "+1", "-b", "--"}, numbers...),
		},
		operands: []string{"-c", "-c", "+tag", "+", "-b-t", "-0c"},
		files:    true, maxOperands: 3,
		// Most words are lines of a list, for the files of the tree and
		// for the names that they lack.
		words: []string{
			"da39a3ee5e6b4b0d3255bfef95601890afd80709  empty\n", "da39a3ee5e6b4b0d3255bfef95601890afd80709 Uempty\r\n",
			"\\da39a3ee5e6b4b0d3255bfef95601890afd80709 ^empty\n", "da39a3ee5e6b4b0d3255bfef95601890afd80709 *f1\n",
			"da39a3ee5e6b4b0d3255bfef95601890afd80709  -\n", "da39a3ee5e6b4b0d3255bfef95601890afd80709  d\n",
			"da39a3ee5e6b4b0d3255bfef95601890afd80709  missing\n", "SHA1 (empty) = da39a3ee5e6b4b0d3255bfef95601890afd80709\n",
			"d14a028c2a3a2bc9476102bb288234c415a2b01f828ea62ac5b3e42f  empty\n",
			"6ed0dd02806fa89e25de060c19d3ac86cabb87d6a0ddd05c333b84f4  empty\n",
			"SHA512/224 (empty) = 6ed0dd02806fa89e25de060c19d3ac86cabb87d6a0ddd05c333b84f4\r\n",
			"SHA256 (missing) = da39a3ee\n", "# da39a3ee5e6b4b0d3255bfef95601890afd80709  empty\n",
			"0", "1", "01101", "a", "\r", "\r\n", "\n", "é", "\xff", "\x01", "\x00", ") = ", "SHA1 (",
		},
	},
	"uniq": {
		values: map[string][]string{
			"N": numbers,
			// --all-repeated and --group take an optional value.
			"METHOD": {"none", "prepend", "separate", "append", "both", "x", ""},
		},
		files: true, maxOperands: 2,
	},
	"wc": {
		values: map[string][]string{"F": {"list0", "missing", "-", "f1"}, "WHEN": {"auto", "always", "only", "never", "x", ""}},
		leave:  map[string]string{"debug": "the words of --debug are the words of hail"},
		files:  true, maxOperands: 3,
	},
}

// flagSpec is a flag that the help of an applet lists.
type flagSpec struct {
	short, long string
	// value is the name of the value of the flag in the help, or "".
	value string
	// optional is set when the value is optional, as in --check[=WORD].
	optional bool
}

// fuzzPrograms runs random arguments and random input under the program of
// each name in the folder dir and under its reference on the PATH of the
// host, and compares the standard output, the standard error, the status
// and the tree after each run (W87, W109). It starts itself again inside
// limits of processes and memory first (rule 15).
func fuzzPrograms(dir string, names []string, o fuzzOptions) error {
	how, err := compat.Contain(compat.DefaultLimits)
	if err != nil {
		return err
	}
	defer compat.KillLeftovers()
	fmt.Fprintf(os.Stderr, "running %s\n", how)
	if dir, err = filepath.Abs(dir); err != nil {
		return err
	}
	if len(names) == 0 {
		for name := range fuzzers {
			names = append(names, name)
		}
		slices.Sort(names)
	}
	for _, name := range names {
		if _, ok := fuzzers[name]; !ok {
			return fmt.Errorf("-fuzz knows no applet %s: add it to fuzzers in internal/cmd/appletgolden/fuzz.go", name)
		}
	}
	if o.out != "" {
		if err := os.MkdirAll(o.out, 0o755); err != nil {
			return err
		}
	}
	type result struct {
		runs  int
		diffs []fuzzDiff
		err   error
	}
	results := make([]result, len(names))
	var wg sync.WaitGroup
	ch := make(chan int)
	for range max(o.jobs, 1) {
		wg.Go(func() {
			for i := range ch {
				diffs, n, err := fuzzOne(dir, names[i], o)
				results[i] = result{runs: n, diffs: diffs, err: err}
			}
		})
	}
	for i := range names {
		ch <- i
	}
	close(ch)
	wg.Wait()
	var failed []string
	for i, res := range results {
		name := names[i]
		switch {
		case res.err != nil:
			fmt.Printf("%s: %v\n", name, res.err)
			failed = append(failed, name)
			continue
		case len(res.diffs) == 0:
			fmt.Printf("%s: %d runs, no difference\n", name, res.runs)
			continue
		}
		failed = append(failed, name)
		fmt.Printf("%s: %d runs, %d differ\n", name, res.runs, len(res.diffs))
		for _, d := range res.diffs[:min(len(res.diffs), 5)] {
			fmt.Printf("  %s\n", strings.ReplaceAll(d.text, "\n", "\n    "))
		}
		if o.out != "" {
			if err := writeFuzzCases(o.out, name, res.diffs); err != nil {
				return err
			}
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("runs differ from the reference in %d applets: %s", len(failed), strings.Join(failed, " "))
	}
	return nil
}

// fuzzDiff is a random run whose answer differs from that of the
// reference.
type fuzzDiff struct {
	c    applettest.Case
	text string
}

// fuzzOne runs o.runs random runs of the applet name. It returns the runs
// that differ, and the number of runs.
func fuzzOne(dir, name string, o fuzzOptions) ([]fuzzDiff, int, error) {
	fz := fuzzers[name]
	applet := runner{programs: dir, timeout: 10 * time.Second, limit: 1 << 20}
	ref := runner{timeout: 10 * time.Second, limit: 1 << 20}
	if _, err := applet.program(name); err != nil {
		return nil, 0, err
	}
	if _, err := ref.program(name); err != nil {
		return nil, 0, fmt.Errorf("no reference: %w", err)
	}
	flags := fz.flags
	if flags == nil {
		var err error
		if flags, err = helpFlags(filepath.Join(dir, name)); err != nil {
			return nil, 0, err
		}
	}
	flags = slices.DeleteFunc(flags, func(f flagSpec) bool {
		_, long := fz.leave[f.long]
		_, short := fz.leave[f.short]
		return long || short
	})
	h := fnv.New64a()
	h.Write([]byte(name))
	r := rand.New(rand.NewPCG(o.seed, h.Sum64()))
	var diffs []fuzzDiff
	for i := range o.runs {
		c := fz.randomCase(r, name, flags)
		c.Name = fmt.Sprintf("fuzz %d of seed %d", i, o.seed)
		want, werr := ref.run(&c)
		got, gerr := applet.run(&c)
		var text []string
		switch {
		case werr != nil || gerr != nil:
			if !sameRunError(werr, gerr) {
				text = append(text, fmt.Sprintf("%q\nerror = %v\nwant    %v", c.Args, gerr, werr))
			}
		default:
			text = applettest.Diff(&c, got, want)
		}
		if len(text) > 0 {
			diffs = append(diffs, fuzzDiff{c: c, text: c.Name + ": " + strings.Join(text, "\n")})
		}
	}
	return diffs, o.runs, nil
}

// sameRunError reports whether the two errors of runs a and b are of the
// same kind: both nil, both past the time limit, or both past the limit
// of output.
func sameRunError(a, b error) bool {
	for _, target := range []error{context.DeadlineExceeded, errTooLong} {
		if errors.Is(a, target) && errors.Is(b, target) {
			return true
		}
	}
	return a == nil && b == nil
}

// helpFlags returns the flags that the help of the program p lists, less
// --help and --version, whose texts are in the words of hail (D53).
func helpFlags(p string) ([]flagSpec, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, p, "--help")
	cmd.Env = []string{"LC_ALL=C"}
	out := &capped{limit: 1 << 20}
	cmd.Stdout = out
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%s --help: %w", p, err)
	}
	flags := parseHelp(out.String())
	if len(flags) == 0 {
		return nil, fmt.Errorf("%s --help lists no flag", p)
	}
	return flags, nil
}

// parseHelp returns the flags that the help help lists, in the form that
// ox writes: a line of a flag starts with spaces and a dash, and two
// spaces end its names, as in "  -b, --bytes LIST  select ...".
func parseHelp(help string) []flagSpec {
	var flags []flagSpec
	for line := range strings.SplitSeq(help, "\n") {
		// A flag with no short name is indented more, as in
		// "      --complement". A line of a text that goes on is indented
		// further, and can start with a dash.
		trimmed := strings.TrimLeft(line, " ")
		if indent := len(line) - len(trimmed); indent < 2 || indent > 6 || !strings.HasPrefix(trimmed, "-") {
			continue
		}
		head, _, _ := strings.Cut(strings.TrimSpace(line), "  ")
		var f flagSpec
		if s, rest, ok := strings.Cut(head, ", "); ok && !strings.HasPrefix(s, "--") {
			f.short, head = strings.TrimPrefix(s, "-"), rest
		}
		name, value, _ := strings.Cut(head, " ")
		if n, v, ok := strings.Cut(name, "[="); ok {
			name, value, f.optional = n, strings.TrimSuffix(v, "]"), true
		}
		switch {
		case strings.HasPrefix(name, "--"):
			f.long = strings.TrimPrefix(name, "--")
		case f.short == "":
			f.short = strings.TrimPrefix(name, "-")
		}
		f.value = value
		if f.long == "help" || f.long == "version" {
			continue
		}
		flags = append(flags, f)
	}
	return flags
}

// junk are arguments that are not flags of the applet.
var junk = []string{"--bogus", "-%", "--", "-", "", "--=", "---", "-\n", "--hail-starter", "--applet=cat"}

// randomCase returns a random case of the applet name with the flags
// flags.
func (fz fuzzer) randomCase(r *rand.Rand, name string, flags []flagSpec) applettest.Case {
	c := applettest.Case{Args: []string{name}}
	var args []string
	for range r.IntN(4) {
		args = append(args, fz.randomFlag(r, flags)...)
	}
	if !fz.exact && r.IntN(20) == 0 {
		args = append(args, pick(r, junk))
	}
	var operands []string
	choices := slices.Clone(fz.operands)
	if fz.files {
		choices = append(choices, "f1", "f2", "-", "missing", "d", "empty")
	}
	count := r.IntN(fz.maxOperands + 1)
	if fz.exact {
		count = fz.maxOperands
	}
	if len(choices) > 0 {
		for range count {
			operands = append(operands, pick(r, choices))
		}
	}
	// Most GNU programs read the flags after the operands as well, so the
	// two mix.
	for _, op := range operands {
		at := len(args)
		if !fz.flagsFirst {
			at = r.IntN(len(args) + 1)
		}
		args = slices.Insert(args, at, op)
	}
	c.Args = append(append(c.Args, fz.always...), args...)
	words := fz.words
	if words == nil {
		words = textWords
	}
	if c.Stdin = randomText(r, words); fz.program != nil {
		c.Stdin = fz.program(r)
	}
	if fz.files {
		c.Files = []applettest.File{
			{Path: "f1", Data: randomText(r, words)},
			{Path: "f2", Data: randomText(r, words)},
			{Path: "empty"},
			{Path: "d", Dir: true},
			{Path: "list0", Data: "f1\x00f2\x00"},
		}
	}
	return c
}

// randomFlag returns the arguments of one random flag of flags.
func (fz fuzzer) randomFlag(r *rand.Rand, flags []flagSpec) []string {
	f := flags[r.IntN(len(flags))]
	value := ""
	if f.value != "" {
		vals, ok := fz.values[f.value]
		if !ok {
			vals = numbers
		}
		value = pick(r, vals)
	}
	useShort := f.short != "" && (f.long == "" || r.IntN(2) == 0)
	switch {
	case useShort && f.value == "":
		return []string{"-" + f.short}
	case useShort && f.optional:
		// A short flag takes its optional value only in the same word.
		if r.IntN(2) == 0 {
			return []string{"-" + f.short}
		}
		return []string{"-" + f.short + value}
	case useShort && r.IntN(2) == 0:
		return []string{"-" + f.short + value}
	case useShort:
		return []string{"-" + f.short, value}
	}
	long := "--" + f.long
	if r.IntN(6) == 0 && len(f.long) > 3 {
		// An abbreviation, which getopt_long takes when it is unique. An
		// abbreviation of --help or --version, such as --vers of
		// --version-sort, would print a text in the words of hail.
		abbr := f.long[:2+r.IntN(len(f.long)-2)]
		if !strings.HasPrefix("help", abbr) && !strings.HasPrefix("version", abbr) {
			long = "--" + abbr
		}
	}
	switch {
	case f.value == "" && r.IntN(15) == 0:
		// A value for a flag that takes none, which is a usage error.
		return []string{long + "=x"}
	case f.value == "":
		return []string{long}
	case f.optional && r.IntN(2) == 0:
		return []string{long}
	case f.optional || r.IntN(2) == 0:
		return []string{long + "=" + value}
	}
	return []string{long, value}
}

// randomText returns a random input of lines of the words words. The last
// line ends without a newline in a fifth of the inputs.
func randomText(r *rand.Rand, words []string) string {
	var b strings.Builder
	for range r.IntN(9) {
		for j := range r.IntN(6) {
			if j > 0 {
				b.WriteString(pick(r, []string{" ", " ", "\t", ":", ","}))
			}
			b.WriteString(pick(r, words))
		}
		b.WriteByte('\n')
	}
	s := b.String()
	if r.IntN(5) == 0 {
		s = strings.TrimSuffix(s, "\n")
	}
	return s
}

// pick returns a random element of list.
func pick(r *rand.Rand, list []string) string {
	return list[r.IntN(len(list))]
}

// writeFuzzCases writes the cases that differ of the applet name into the
// folder out, as a file of cases that appletgolden can record after a
// review, with each difference as a comment above it.
func writeFuzzCases(out, name string, diffs []fuzzDiff) error {
	var b strings.Builder
	fmt.Fprintf(&b, "# The random runs of %s whose answer differs from the reference,\n# written by appletgolden -fuzz. Review each before it becomes a case.\ncases:\n", name)
	for _, d := range diffs {
		for line := range strings.SplitSeq(d.text, "\n") {
			fmt.Fprintf(&b, "  # %s\n", line)
		}
		one := applettest.Cases{Cases: []applettest.Case{d.c}}
		one.Encode()
		buf, err := yaml.Marshal(one.Cases)
		if err != nil {
			return err
		}
		for line := range strings.SplitSeq(strings.TrimSuffix(string(buf), "\n"), "\n") {
			fmt.Fprintf(&b, "  %s\n", line)
		}
	}
	return os.WriteFile(filepath.Join(out, name+".yaml"), []byte(b.String()), 0o644)
}
