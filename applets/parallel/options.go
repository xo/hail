package parallel

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// argKind says what an option takes.
type argKind byte

// The kinds of options.
const (
	// takesNone is an option without a value.
	takesNone argKind = iota
	// takesValue is an option that takes a value.
	takesValue
	// takesMaybe is an option whose value can be absent. The next argument
	// is the value unless it starts with "-".
	takesMaybe
	// takesCount is an option whose value can be absent. The next argument
	// is the value when it is a number.
	takesCount
)

// option is one option of parallel.
type option struct {
	// names holds the names, without the dashes, and the best known first.
	// A name of one letter is a short option.
	names []string
	kind  argKind
	// help says what the option does. It is "" for an option that the help
	// leaves out.
	help string
	// set takes the value v. given is false when a value that can be absent
	// is absent.
	set func(o *options, v string, given bool) error
}

// outputMode says when parallel writes the output of a job.
type outputMode byte

// The modes of output.
const (
	// outGroup writes the output of a job after its end.
	outGroup outputMode = iota
	// outLine writes each full line at once.
	outLine
	// outDirect gives the job the output of parallel itself.
	outDirect
)

// rplDef is a replacement string that --rpl defines.
type rplDef struct {
	tag, expr string
}

// options holds the options of one run.
type options struct {
	// The sources of arguments.
	argFiles         []string
	argSep           string
	argFileSep       string
	delimiter        string
	colsep           string
	colsepSet        bool
	csv              bool
	header           string
	headerSet        bool
	link             bool
	trim             string
	eof              string
	eofSet           bool
	skipEmpty        bool
	match            []string
	filter           []string
	shuf             bool
	skipFirst        bool
	shebang          bool
	templates        []string
	cleanup          bool
	totalJobs        int
	milestone        string
	milestoneSet     bool
	replaceStr       string
	extension        string
	basename         string
	dirname          string
	basenameExt      string
	seqStr           string
	slotStr          string
	rpl              []rplDef
	plus             bool
	parens           string
	maxArgs          int
	maxArgsSet       bool
	maxReplace       bool
	maxLines         int
	maxLinesSet      bool
	joinLines        bool
	context          bool
	many             bool
	xargs            bool
	maxChars         int
	showLimits       bool
	quote            bool
	shellQuote       int
	jobs             string
	jobsSet          bool
	delay            string
	load             string
	memFree          int64
	memSuspend       int64
	noSwap           bool
	limit            string
	nice             int
	niceSet          bool
	retries          int
	timeout          string
	termSeq          string
	halt             string
	workDir          string
	slotVar          string
	tmpDir           string
	cpuKind          string
	interactive      bool
	dryRun           bool
	mode             outputMode
	modeSet          bool
	keepOrder        bool
	tag              bool
	tagString        string
	color            bool
	colorFailed      bool
	files            bool
	filesEnd         string
	results          string
	joblog           string
	resume           bool
	resumeFailed     bool
	retryFailed      bool
	progress         bool
	eta              bool
	bar              bool
	verbose          int
	trace            bool
	tty              bool
	openTTY          bool
	pipe             bool
	pipePart         bool
	block            string
	blockTimeout     string
	cat              bool
	fifo             bool
	recStart         string
	recStartSet      bool
	recEnd           string
	recEndSet        bool
	recRegexp        bool
	removeSep        bool
	sem              bool
	semName          string
	semTimeout       string
	semSlot          string
	foreground       bool
	background       bool
	wait             bool
	sshLogins        []string
	version          bool
	citation         bool
	help             bool
	minVersion       string
	minVersionSet    bool
	showCPUs         string
	maxLengthAllowed bool
	profiles         []string
	plain            bool
	envVars          []string
}

// newOptions returns the options before the first argument.
func newOptions() *options {
	return &options{
		argSep: ":::", argFileSep: "::::", delimiter: "\n",
		replaceStr: "{}", extension: "{.}", basename: "{/}", dirname: "{//}", basenameExt: "{/.}",
		seqStr: "{#}", slotStr: "{%}", parens: "{==}",
		retries: 1, filesEnd: "\n", termSeq: "TERM,200,TERM,100,TERM,50,KILL,25",
	}
}

// usageError is an error of the command line. parallel writes its text, a
// line that points to the help, and ends with the status 255.
type usageError struct {
	text string
}

// Error satisfies error.
func (e *usageError) Error() string {
	return e.text
}

// absentError is the error of a known option that hail does not have.
type absentError struct {
	option, reason string
}

// Error satisfies error.
func (e *absentError) Error() string {
	return fmt.Sprintf("hail does not have the option %s: %s", e.option, e.reason)
}

// flag returns the option of a truth.
func flag(names, help string, set func(o *options)) option {
	return option{names: strings.Split(names, "|"), help: help, set: func(o *options, _ string, _ bool) error {
		set(o)
		return nil
	}}
}

// text returns the option of a value that parallel stores as it is.
func text(names, help string, set func(o *options, v string)) option {
	return option{names: strings.Split(names, "|"), kind: takesValue, help: help, set: func(o *options, v string, _ bool) error {
		set(o, v)
		return nil
	}}
}

// value returns the option of a value that set reads.
func value(names, help string, set func(o *options, v string) error) option {
	return option{names: strings.Split(names, "|"), kind: takesValue, help: help, set: func(o *options, v string, _ bool) error {
		return set(o, v)
	}}
}

// maybe returns the option of a value that can be absent.
func maybe(names, help string, set func(o *options, v string, given bool) error) option {
	return option{names: strings.Split(names, "|"), kind: takesMaybe, help: help, set: set}
}

// absent returns the options that hail refuses. The help leaves them out.
func absent(kind argKind, reason string, names ...string) []option {
	var out []option
	for _, n := range names {
		all := strings.Split(n, "|")
		shown := "--" + all[0]
		if len(all[0]) == 1 {
			shown = "-" + all[0]
		}
		out = append(out, option{names: all, kind: kind, set: func(*options, string, bool) error {
			return &absentError{option: shown, reason: reason}
		}})
	}
	return out
}

// nothing takes an option without effect.
func nothing(*options) {}

// The reasons of the options that hail does not have.
const (
	reasonRemote  = "hail runs jobs on this computer only"
	reasonSQL     = "hail has no client of a database"
	reasonTmux    = "start hail tmux and run parallel in it"
	reasonSpread  = "use --pipe with --block, -N or -L"
	reasonProgram = "it makes a program that needs the script of GNU parallel"
	reasonPerl    = "it needs the functions of env_parallel"
)

// intValue reads a count, which can end with a unit.
func intValue(name, v string) (int, error) {
	n, err := parseSize(v)
	if err != nil {
		return 0, &usageError{fmt.Sprintf("the value %q of %s is not a number", v, name)}
	}
	if n < 0 || n > maxInt {
		return 0, &usageError{fmt.Sprintf("the value %q of %s is not in the range of 0 to %d", v, name, maxInt)}
	}
	return int(n), nil
}

// maxInt is the largest count of an option.
const maxInt = 1<<31 - 1

// optionList returns the options. It is a function and not a variable, so
// that a program that does not run parallel makes no table.
func optionList() []option {
	list := []option{
		text("arg-file|a", "read arguments from the file `FILE`, or from the standard input for -", func(o *options, v string) { o.argFiles = append(o.argFiles, v) }),
		text("arg-sep", "use `TEXT` in place of :::", func(o *options, v string) { o.argSep = v }),
		text("arg-file-sep", "use `TEXT` in place of ::::", func(o *options, v string) { o.argFileSep = v }),
		flag("null|0", "end each argument with a NUL byte", func(o *options) { o.delimiter = "\x00" }),
		text("delimiter|d", "end each argument with `TEXT`", func(o *options, v string) { o.delimiter = unescape(v) }),
		text("colsep|C", "split each argument into columns at the regular expression `REGEXP`", func(o *options, v string) { o.colsep, o.colsepSet = v, true }),
		flag("csv", "read the arguments as lines of a CSV file", func(o *options) { o.csv = true }),
		text("header", "take names from the first line of each source, for : or a `REGEXP`", func(o *options, v string) { o.header, o.headerSet = v, true }),
		flag("link|xapply", "read one argument from each source for each job", func(o *options) { o.link = true }),
		value("trim", "remove blanks from arguments: `HOW` is n, l, r, lr or rl", func(o *options, v string) error {
			if !slices.Contains([]string{"n", "l", "r", "lr", "rl"}, v) {
				return fmt.Errorf("--trim must be one of: n l r lr rl")
			}
			o.trim = v
			return nil
		}),
		text("E", "stop reading arguments at the argument `TEXT`", func(o *options, v string) { o.eof, o.eofSet = v, true }),
		maybe("eof|e", "stop reading arguments at the argument `TEXT`", func(o *options, v string, given bool) error {
			o.eof, o.eofSet = v, given
			return nil
		}),
		flag("no-run-if-empty|r", "run no job for an argument that is empty or blank", func(o *options) { o.skipEmpty = true }),
		text("match", "give the groups of `REGEXP` the names {1.1}, {1.2} and so on", func(o *options, v string) { o.match = append(o.match, v) }),
		text("filter", "run only the jobs for which the expression `EXPR` is true", func(o *options, v string) { o.filter = append(o.filter, v) }),
		flag("shuf", "run the jobs in a random order", func(o *options) { o.shuf = true }),
		flag("skip-first-line", "leave out the first line of the input", func(o *options) { o.skipFirst = true }),
		flag("shebang|hashbang", "read the arguments from the script that starts parallel", func(o *options) { o.shebang = true }),
		text("template|tmpl", "write `FILE=NAME`, a copy of FILE with its replacement strings replaced", func(o *options, v string) { o.templates = append(o.templates, v) }),
		flag("cleanup", "remove the files of --template and the directories of --workdir ...", func(o *options) { o.cleanup = true }),
		value("total-jobs|total", "take `N` as the number of jobs", func(o *options, v string) (err error) {
			o.totalJobs, err = intValue("--total-jobs", v)
			return err
		}),
		text("milestone", "wait for all jobs before the argument `TEXT`", func(o *options, v string) { o.milestone, o.milestoneSet = v, true }),

		text("I", "use `TEXT` in place of {}", func(o *options, v string) { o.replaceStr = v }),
		maybe("replace|i", "use `TEXT` in place of {}", func(o *options, v string, given bool) error {
			if given {
				o.replaceStr = v
			}
			return nil
		}),
		text("extensionreplace|er", "use `TEXT` in place of {.}", func(o *options, v string) { o.extension = v }),
		text("basenamereplace|bnr", "use `TEXT` in place of {/}", func(o *options, v string) { o.basename = v }),
		text("dirnamereplace|dnr", "use `TEXT` in place of {//}", func(o *options, v string) { o.dirname = v }),
		text("basenameextensionreplace|bner", "use `TEXT` in place of {/.}", func(o *options, v string) { o.basenameExt = v }),
		text("seqreplace", "use `TEXT` in place of {#}", func(o *options, v string) { o.seqStr = v }),
		text("slotreplace", "use `TEXT` in place of {%}", func(o *options, v string) { o.slotStr = v }),
		text("rpl", "define a replacement string: `TAG EXPR`", func(o *options, v string) {
			tag, expr, _ := strings.Cut(v, " ")
			o.rpl = append(o.rpl, rplDef{tag, expr})
		}),
		flag("plus", "add more replacement strings, such as {+/} and {##}", func(o *options) { o.plus = true }),
		value("parens", "use the two halves of `TEXT` in place of {= and =}", func(o *options, v string) error {
			if len(v) < 2 || len(v)%2 != 0 {
				return fmt.Errorf("--parens needs two parts of the same length")
			}
			o.parens = v
			return nil
		}),

		value("max-args|n", "use at most `N` arguments for a job", func(o *options, v string) (err error) {
			o.maxArgs, err = intValue("-n", v)
			o.maxArgsSet, o.maxReplace = true, false
			return err
		}),
		value("max-replace-args|N", "use `N` arguments for a job, with the names {1} to {N}", func(o *options, v string) (err error) {
			o.maxArgs, err = intValue("-N", v)
			o.maxArgsSet, o.maxReplace = true, true
			return err
		}),
		value("L", "use at most `N` lines for a job", func(o *options, v string) (err error) {
			o.maxLines, err = intValue("-L", v)
			o.maxLinesSet, o.joinLines = true, false
			return err
		}),
		{names: []string{"max-lines", "l"}, kind: takesCount, help: "use at most `N` lines for a job, or 1", set: func(o *options, v string, given bool) (err error) {
			o.maxLines, o.maxLinesSet, o.joinLines = 1, true, true
			if given {
				if o.maxLines, err = intValue("-l", v); o.maxLines == 0 {
					o.maxLines = 1
				}
			}
			return err
		}},
		flag("X", "use as many arguments for a job as fit, and repeat the word around {}", func(o *options) { o.context = true }),
		flag("m", "use as many arguments for a job as fit", func(o *options) { o.many = true }),
		flag("xargs", "use as many arguments for a job as fit, also at the end of the input", func(o *options) { o.xargs = true }),
		value("max-chars|s", "use at most `N` bytes for a command line", func(o *options, v string) (err error) {
			o.maxChars, err = intValue("-s", v)
			return err
		}),
		flag("exit|x", "", nothing),
		flag("show-limits", "write the limits of the length of a command line", func(o *options) { o.showLimits = true }),
		flag("max-line-length-allowed", "write the longest command line and stop", func(o *options) { o.maxLengthAllowed = true }),
		flag("quote|q", "quote the command, so that the shell does not change it", func(o *options) { o.quote = true }),
		flag("shell-quote|shellquote", "write the arguments with quotes for the shell, and run nothing", func(o *options) { o.shellQuote++ }),

		text("jobs|j|max-procs|P", "run `N` jobs at once, where N can be 0, +N, -N, N% or a file", func(o *options, v string) { o.jobs, o.jobsSet = v, true }),
		text("delay", "wait for `TIME` between the starts of two jobs", func(o *options, v string) { o.delay = v }),
		text("load", "start a job only when fewer than `N` processes run", func(o *options, v string) { o.load = v }),
		value("memfree", "start a job only when `SIZE` bytes of memory are free", func(o *options, v string) (err error) {
			o.memFree, err = sizeValue("--memfree", v)
			return err
		}),
		value("memsuspend", "suspend jobs when less than twice `SIZE` bytes of memory are free", func(o *options, v string) (err error) {
			o.memSuspend, err = sizeValue("--memsuspend", v)
			return err
		}),
		flag("noswap", "start no job while the computer swaps", func(o *options) { o.noSwap = true }),
		text("limit", "start a job only when `COMMAND` ends with the status 0", func(o *options, v string) { o.limit = v }),
		value("nice", "run the jobs with the niceness `N`", func(o *options, v string) (err error) {
			if _, err = fmt.Sscanf(v, "%d", &o.nice); err != nil {
				return &usageError{fmt.Sprintf("the value %q of --nice is not a number", v)}
			}
			o.niceSet = true
			return nil
		}),
		value("retries", "run a job that fails up to `N` times, or without end for 0", func(o *options, v string) (err error) {
			o.retries, err = intValue("--retries", v)
			return err
		}),
		text("timeout", "end a job after `TIME`, or after a percentage of the median time", func(o *options, v string) { o.timeout = v }),
		text("termseq|term-seq", "end a job with the signals and the waits of `LIST`", func(o *options, v string) { o.termSeq = v }),
		text("halt|halt-on-error", "stop when jobs fail, succeed or end, as `WHEN,WHY` says", func(o *options, v string) { o.halt = v }),
		text("workdir|wd", "run each job in the directory `DIR`", func(o *options, v string) { o.workDir = v }),
		text("process-slot-var", "set the variable `NAME` to the number of the slot, from 0", func(o *options, v string) { o.slotVar = v }),
		text("tmpdir|tempdir", "put temporary files in the directory `DIR`", func(o *options, v string) { o.tmpDir = v }),
		flag("use-cores-instead-of-threads", "count the cores of the processors for -j", func(o *options) { o.cpuKind = "cores" }),
		flag("use-sockets-instead-of-threads|use-cpus-instead-of-cores", "count the processors for -j", func(o *options) { o.cpuKind = "sockets" }),
		flag("interactive|p", "ask before each job", func(o *options) { o.interactive, o.trace = true, true }),
		flag("dry-run|dryrun", "write the jobs and do not run them", func(o *options) { o.dryRun = true }),
		text("env", "take the variable `NAME`, which every job gets already", func(o *options, v string) { o.envVars = append(o.envVars, v) }),

		flag("group", "write the output of a job after its end, which is the default", func(o *options) { o.mode, o.modeSet = outGroup, true }),
		flag("line-buffer|linebuffer|lb", "write each full line of output at once", func(o *options) { o.mode, o.modeSet = outLine, true }),
		flag("ungroup|u", "let the jobs write their output directly", func(o *options) { o.mode, o.modeSet = outDirect, true }),
		flag("keep-order|k", "write the output in the order of the arguments", func(o *options) { o.keepOrder = true }),
		flag("no-keep-order|nokeep-order|nok", "write the output of a job when the job ends", func(o *options) { o.keepOrder = false }),
		flag("tag|ctag", "start each line of output with the arguments and a tab", func(o *options) { o.tag, o.tagString = true, "" }),
		text("tagstring|tag-string|ctagstring|ctag-string", "start each line of output with `TEXT` and a tab", func(o *options, v string) { o.tag, o.tagString = true, v }),
		flag("color|colour", "give the output of each job a color", func(o *options) { o.color = true }),
		flag("color-failed|colour-failed|cf", "write the output of a job that failed in white on red", func(o *options) { o.colorFailed = true }),
		flag("files|output-as-files|outputasfiles", "keep the output of each job in a file and write its name", func(o *options) { o.files, o.filesEnd = true, "\n" }),
		flag("files0", "do what --files does, and end each name with a NUL byte", func(o *options) { o.files, o.filesEnd = true, "\x00" }),
		text("results|res", "keep the output of each job in the directory or the file `NAME`", func(o *options, v string) { o.results = v }),
		text("joblog|jl", "write a line about each job to the file `FILE`", func(o *options, v string) { o.joblog = v }),
		flag("resume", "leave out the jobs that --joblog or --results lists", func(o *options) { o.resume = true }),
		flag("resume-failed", "do what --resume does, and run failed jobs again", func(o *options) { o.resumeFailed = true }),
		flag("retry-failed", "run the failed jobs of --joblog again", func(o *options) { o.retryFailed = true }),
		flag("progress", "show how many jobs run and ended", func(o *options) { o.progress = true }),
		flag("eta", "show how much time is left", func(o *options) { o.eta, o.progress = true, true }),
		flag("bar", "show a bar of the progress", func(o *options) { o.bar = true }),
		flag("v", "write each job to the standard output before its output", func(o *options) { o.verbose++ }),
		flag("verbose|t", "write each job to the standard error when it starts", func(o *options) { o.trace = true }),
		flag("silent", "undo -v", func(o *options) { o.verbose = 0 }),
		flag("tty", "give the terminal to one job at a time", func(o *options) { o.tty = true }),
		flag("open-tty|o", "give the terminal to the jobs", func(o *options) { o.openTTY = true }),

		flag("pipe|spreadstdin", "give each job a part of the standard input", func(o *options) { o.pipe = true }),
		flag("pipe-part|pipepart", "give each job a part of the file of -a", func(o *options) { o.pipePart = true }),
		text("block|block-size", "give each job about `SIZE` bytes, or 1M", func(o *options, v string) { o.block = v }),
		text("block-timeout|blocktimeout|bt", "give a job what came after `TIME`, when that is less than a block", func(o *options, v string) { o.blockTimeout = v }),
		flag("cat", "put the part of each job in a temporary file with the name {}", func(o *options) { o.cat = true }),
		flag("fifo", "give the part of each job through a named pipe with the name {}", func(o *options) { o.fifo = true }),
		text("recstart", "start each record with `TEXT`", func(o *options, v string) { o.recStart, o.recStartSet = unescape(v), true }),
		text("recend", "end each record with `TEXT`, or with a newline", func(o *options, v string) { o.recEnd, o.recEndSet = unescape(v), true }),
		flag("regexp", "read --recstart and --recend as regular expressions", func(o *options) { o.recRegexp = true }),
		flag("rrs|remove-rec-sep|removerecsep", "remove the texts of --recstart and --recend", func(o *options) { o.removeSep = true }),

		flag("semaphore", "run one command when a counter of all runs allows it, as sem does", func(o *options) { o.sem = true }),
		text("semaphore-name|semaphorename|id", "use the counter `NAME`", func(o *options, v string) { o.sem, o.semName = true, v }),
		text("semaphore-timeout|semaphoretimeout|st", "wait for the counter for `TIME`, and give up when it is negative", func(o *options, v string) { o.sem, o.semTimeout = true, v }),
		flag("fg", "wait for the command of --semaphore", func(o *options) { o.foreground = true }),
		flag("bg", "do not wait for the command of --semaphore", func(o *options) { o.background = true }),
		flag("wait", "wait for all commands of --semaphore", func(o *options) { o.wait = true }),
		text(slotOption, "", func(o *options, v string) { o.semSlot = v }),

		value("sshlogin|S", "run jobs on `HOST`, where : is this computer and the only one", func(o *options, v string) error {
			o.sshLogins = append(o.sshLogins, v)
			return nil
		}),

		flag("number-of-threads", "write the number of threads of the processors and stop", func(o *options) { o.showCPUs = "threads" }),
		flag("number-of-cores|number-of-cpus", "write the number of cores and stop", func(o *options) { o.showCPUs = "cores" }),
		flag("number-of-sockets", "write the number of processors and stop", func(o *options) { o.showCPUs = "sockets" }),
		text("minversion", "write the version of GNU parallel that hail follows, and fail when it is older than `N`", func(o *options, v string) { o.minVersion, o.minVersionSet = v, true }),
		text("profile|J", "read options from the file `NAME`", func(o *options, v string) { o.profiles = append(o.profiles, v) }),
		flag("plain", "read no options from files and from the variable PARALLEL", func(o *options) { o.plain = true }),
		flag("version|V", "write the version and stop", func(o *options) { o.version = true }),
		flag("help|h", "write this help and stop", func(o *options) { o.help = true }),
		flag("citation|bibtex", "stop at once, because hail writes no notice about citation", func(o *options) { o.citation = true }),
		flag("will-cite|willcite", "do nothing, because hail writes no notice about citation", nothing),

		// These options change nothing here.
		flag("gnu", "", nothing),
		flag("unsafe", "", nothing),
		flag("fast", "", nothing),
		flag("controlmaster|M", "", nothing),
		flag("compress", "", nothing),
		text("compress-program", "", func(*options, string) {}),
		text("decompress-program", "", func(*options, string) {}),
		text("ssh-delay", "", func(*options, string) {}),
	}
	list = append(list, absent(takesValue, reasonRemote,
		"sshloginfile|slf", "return", "trc", "transferfile|tf", "basefile|bf", "ssh", "rsync-opts")...)
	list = append(list, absent(takesNone, reasonRemote,
		"transfer", "onall", "nonall", "hostgroups|hgrp", "filter-hosts")...)
	list = append(list, absent(takesValue, reasonSQL, "sql", "sql-master|sqlmaster", "sql-worker|sqlworker", "sql-and-worker|sqlandworker")...)
	list = append(list, absent(takesNone, reasonTmux, "tmux", "tmuxpane", "latest-line|ll|latestline")...)
	list = append(list, absent(takesValue, reasonSpread, "shard", "bin", "group-by|groupby")...)
	list = append(list, absent(takesNone, reasonSpread, "round-robin|roundrobin|round", "tee")...)
	list = append(list, absent(takesNone, reasonProgram, "embed", "shebang-wrap")...)
	list = append(list, absent(takesValue, reasonProgram, "combine-executable|combineexecutable|combineexec", "shell-completion")...)
	list = append(list, absent(takesNone, reasonPerl, "record-env", "session")...)
	return list
}

// optionTable finds an option by its name.
type optionTable struct {
	list []option
	// names holds the index of each name.
	names map[string]int
	// long holds the long names in the order of the list.
	long []string
}

// newOptionTable returns the table of the options.
func newOptionTable() *optionTable {
	t := &optionTable{list: optionList(), names: map[string]int{}}
	for i := range t.list {
		for _, n := range t.list[i].names {
			t.names[n] = i
			if len(n) > 1 {
				t.long = append(t.long, n)
			}
		}
	}
	return t
}

// findLong finds the long option of the name, which can be a part from the
// start of one name, in letters of any case.
func (t *optionTable) findLong(name string) (*option, error) {
	low := strings.ToLower(name)
	if i, ok := t.names[low]; ok && len(low) > 1 {
		return &t.list[i], nil
	}
	found := -1
	var all []string
	for _, n := range t.long {
		if !strings.HasPrefix(n, low) {
			continue
		}
		i := t.names[n]
		if found != i {
			all = append(all, n)
		}
		found = i
	}
	switch {
	case len(all) == 0:
		return nil, &usageError{"Unknown option: " + name}
	case len(all) > 1:
		slices.Sort(all)
		return nil, &usageError{fmt.Sprintf("Option %s is ambiguous (%s)", name, strings.Join(all, ", "))}
	}
	return &t.list[found], nil
}

// parse reads the options at the start of args into o, and returns the rest,
// which starts at the first operand.
func (t *optionTable) parse(o *options, args []string) ([]string, error) {
	for len(args) > 0 {
		arg := args[0]
		if arg == "--" {
			return args[1:], nil
		}
		if len(arg) < 2 || arg[0] != '-' {
			return args, nil
		}
		args = args[1:]
		var err error
		if args, err = t.one(o, arg, args); err != nil {
			return nil, err
		}
	}
	return args, nil
}

// one reads the argument arg, which holds one or more options. args holds
// the arguments after it.
func (t *optionTable) one(o *options, arg string, args []string) ([]string, error) {
	if strings.HasPrefix(arg, "--") {
		name, v, given := strings.Cut(arg[2:], "=")
		opt, err := t.findLong(name)
		if err != nil {
			return nil, err
		}
		return t.apply(o, opt, name, v, given, args)
	}
	for rest := arg[1:]; rest != ""; {
		name := rest[:1]
		rest = rest[1:]
		i, ok := t.names[name]
		if !ok {
			return nil, &usageError{"Unknown option: " + name}
		}
		opt := &t.list[i]
		if opt.kind == takesNone {
			if err := opt.set(o, "", false); err != nil {
				return nil, err
			}
			continue
		}
		return t.apply(o, opt, name, strings.TrimPrefix(rest, "="), rest != "", args)
	}
	return args, nil
}

// apply sets the option opt, whose value is v when given is true and else
// comes from args.
func (t *optionTable) apply(o *options, opt *option, name, v string, given bool, args []string) ([]string, error) {
	switch {
	case opt.kind == takesNone && given:
		return nil, &usageError{fmt.Sprintf("Option %s does not take an argument", name)}
	case opt.kind == takesValue && !given:
		if len(args) == 0 {
			return nil, &usageError{fmt.Sprintf("Option %s requires an argument", name)}
		}
		v, given, args = args[0], true, args[1:]
	case opt.kind == takesMaybe && !given && len(args) > 0 && (args[0] == "" || args[0][0] != '-'):
		v, given, args = args[0], true, args[1:]
	case opt.kind == takesCount && !given && len(args) > 0:
		if _, err := strconv.Atoi(args[0]); err == nil {
			v, given, args = args[0], true, args[1:]
		}
	}
	return args, opt.set(o, v, given)
}
