// Package wget is the applet wget, which follows GNU Wget (D47, D51, W157).
// It fetches files over HTTP and HTTPS with the flags that scripts and
// Dockerfiles use. In the spirit of D64, the files that it writes, its exit
// statuses and the lines of -nv and -S keep the form of wget, because
// scripts read them. The meter of progress and the other lines of the log
// need not match wget byte for byte. It reaches the network only through
// the part Sockets of the host (D49), and speaks HTTP/1.1 itself, so that a
// build by TinyGo fetches over HTTP too.
package wget

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Wget is the applet wget.
var Wget = &applet.Command{Name: "wget", Run: run}

// version is the release of GNU Wget that the applet follows, which it
// sends in the header User-Agent, as wget does.
const version = "1.25.0"

// The exit statuses of wget.
const (
	exitOK      = 0
	exitGeneric = 1
	exitParse   = 2
	exitIO      = 3
	exitNetwork = 4
	exitSSL     = 5
	exitAuth    = 6
	exitProto   = 7
	exitServer  = 8
)

// The levels of the log.
const (
	levelQuiet = iota
	levelNV
	levelVerbose
)

// options holds what the flags ask for.
type options struct {
	level       int
	logFile     string
	logAppend   bool
	inputFile   string
	tries       int // 0 is without end
	retryRefuse bool
	waitRetry   time.Duration
	output      string
	outputSet   bool
	noClobber   bool
	cont        bool
	timestamp   bool
	noServerTS  bool
	response    bool
	spider      bool
	dnsTimeout  time.Duration
	connTimeout time.Duration
	readTimeout time.Duration
	user, pass  string
	userSet     bool
	passSet     bool
	noProxy     bool
	family      string // "", "4" or "6"
	bind        string
	headers     []string
	maxRedirect int
	method      string
	body        string
	bodySet     bool
	bodyFile    string
	postForm    bool
	bodyFlag    bool // --body-data or --body-file
	disposition bool
	noChallenge bool
	agent       string
	agentSet    bool
	noCheck     bool
	caFile      string
	prefix      string
	defaultPage string
	referer     string
	noCache     bool
	saveHeaders bool
}

// wget is one run of wget.
type wget struct {
	ctx context.Context
	inv *applet.Invocation
	o   options
	log *logger
	// out is the file of -O, which every URL writes into.
	out      io.Writer
	outClose func() error
	// status is the exit status so far, by the order of precedence of
	// wget.
	status int
	// files and bytes count what was fetched, for the summary.
	files int
	bytes int64
	spent time.Duration // the time of the downloads
	start time.Time
	// spiderNoted is true once the line of --spider was written.
	spiderNoted bool
	// pipe is true when a write to the standard output found no reader,
	// which ends wget as SIGPIPE ends it.
	pipe bool
	// keep is the connection that the last response left open, which the
	// next request to the same host uses, as wget does.
	keep *kept
	// basic holds the hosts that asked for Basic, which get the user and the
	// password with every later request.
	basic map[string]bool
}

// kept is a connection that waits for the next request.
type kept struct {
	key string
	c   net.Conn
	br  *bufio.Reader
}

// dropKept closes the connection that waits, if there is one.
func (w *wget) dropKept() {
	if w.keep != nil {
		_ = w.keep.c.Close()
		w.keep = nil
	}
}

// fail records the status st, as wget does when it meets several faults:
// a lower status wins, except that 1 loses to every other.
func (w *wget) fail(st int) {
	switch {
	case st == exitOK:
	case w.status == exitOK, w.status == exitGeneric:
		w.status = st
	case st != exitGeneric && st < w.status:
		w.status = st
	}
}

// run runs wget.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	w := &wget{ctx: ctx, inv: inv, start: inv.Now()}
	w.o = options{level: levelVerbose, tries: 20, waitRetry: 10 * time.Second, readTimeout: 900 * time.Second, maxRedirect: 20, defaultPage: "index.html"}
	urls, res, ok := w.parse()
	if !ok {
		return res
	}
	o := &w.o
	if len(urls) == 0 && o.inputFile == "" {
		inv.Errorf("missing URL")
		_, _ = fmt.Fprintf(inv.Stderr, "Usage: %s [OPTION]... [URL]...\n\nTry `%s --help' for more options.\n", inv.ShortName(), inv.ShortName())
		return applet.Exit(exitGeneric)
	}
	if o.bodyFlag && o.method == "" {
		_, _ = io.WriteString(inv.Stderr, "You must specify a method through --method=HTTPMethod to use with --body-data or --body-file.\n")
		return applet.Exit(exitGeneric)
	}
	switch {
	case o.method != "":
	case o.postForm:
		o.method = "POST"
	default:
		o.method = "GET"
	}
	w.log = &logger{w: inv.Stderr, level: o.level, utf8: inv.LocaleUTF8("LC_MESSAGES"), inv: inv, numbers: inv.Numbers()}
	if o.logFile != "" {
		flag := vfs.O_WRONLY | vfs.O_CREATE | vfs.O_TRUNC
		if o.logAppend {
			flag = vfs.O_WRONLY | vfs.O_CREATE | vfs.O_APPEND
		}
		f, err := inv.OpenFile(o.logFile, flag, 0o666)
		if err != nil {
			inv.Errorf("%s: %s", o.logFile, applet.ErrorText(err))
			return applet.Exit(exitGeneric)
		}
		defer f.Close()
		bw := bufio.NewWriter(f)
		defer bw.Flush()
		w.log.w = bw
	}
	if o.outputSet && o.output != "-" {
		f, err := inv.OpenFile(o.output, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o666)
		if err != nil {
			w.log.errorf("%s: %s\n", o.output, applet.ErrorText(err))
			return applet.Exit(exitGeneric)
		}
		w.out, w.outClose = f, f.Close
	} else if o.outputSet {
		w.out = inv.Stdout
	}
	n := 0
	for _, u := range urls {
		if ctx.Err() != nil || w.pipe {
			break
		}
		w.fetchURL(u, "")
		n++
	}
	if o.inputFile != "" && ctx.Err() == nil && !w.pipe {
		n += w.inputURLs()
	}
	w.dropKept()
	if w.outClose != nil {
		if err := w.outClose(); err != nil {
			w.log.errorf("%s: %s\n", o.output, applet.ErrorText(err))
			w.fail(exitIO)
		}
	}
	if (n > 1 || o.inputFile != "") && w.bytes != 0 {
		elapsed := inv.Now().Sub(w.start)
		w.log.nvf("FINISHED --%s--\nTotal wall clock time: %s\nDownloaded: %d files, %s in %s (%s)\n",
			w.stamp(), w.log.wallTime(elapsed), w.files, w.log.humanSize(w.bytes), w.log.wallTime(w.spent), w.log.rate(w.bytes, w.spent, false))
	}
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	if w.pipe {
		return applet.Killed(applet.SIGPIPE)
	}
	return applet.Exit(w.status)
}

// inputURLs fetches each URL of the file of -i, and returns how many it
// read.
func (w *wget) inputURLs() int {
	name := w.o.inputFile
	var r io.Reader
	if name == "-" {
		r = w.inv.Stdin
	} else {
		f, err := w.inv.Open(name)
		if err != nil {
			w.log.nvf("%s: %s\n", name, applet.ErrorText(err))
			w.log.nvf("No URLs found in %s.\n", name)
			return 0
		}
		defer f.Close()
		r = f
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	// wget reads the whole list, and writes the errors of its URLs,
	// before it fetches the first.
	var ts []*target
	n := 0
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		n++
		if t := w.parseURL(line, name); t != nil {
			ts = append(ts, t)
		}
	}
	for _, t := range ts {
		if w.ctx.Err() != nil || w.pipe {
			break
		}
		w.fetch(t)
	}
	if n == 0 {
		w.log.nvf("No URLs found in %s.\n", name)
	}
	return n
}

// stamp returns the time now, as wget prints it.
func (w *wget) stamp() string {
	return w.inv.Now().In(w.inv.Zone()).Format("2006-01-02 15:04:05")
}

// value makes an option that runs f on the value of a flag.
func value(f func(string) error) ox.Option {
	return ox.Default(func(_ *ox.Context, s string) error { return f(s) })
}

// outFlag is a flag of GNU Wget that the applet does not have. It ends the
// run with a message that names it, and the status of a usage error, so
// that a script does not go on with a wrong result.
type outFlag struct {
	long, short string
	value       bool
}

// outFlags returns the flags of GNU Wget that the applet does not have.
// docs/APPLETS.md lists them.
func outFlags() []outFlag {
	return []outFlag{
		{"background", "b", false}, {"execute", "e", true}, {"debug", "d", false},
		{"force-html", "F", false}, {"base", "B", true}, {"config", "", true},
		{"rejected-log", "", true}, {"no-netrc", "", false},
		{"wait", "w", true}, {"random-wait", "", false}, {"quota", "Q", true},
		{"limit-rate", "", true}, {"no-dns-cache", "", false},
		{"restrict-file-names", "", true}, {"ignore-case", "", false},
		{"force-directories", "x", false}, {"protocol-directories", "", false},
		{"cut-dirs", "", true}, {"load-cookies", "", true}, {"save-cookies", "", true},
		{"keep-session-cookies", "", false}, {"no-cookies", "", false},
		{"ignore-length", "", false}, {"proxy-user", "", true}, {"proxy-password", "", true},
		{"no-http-keep-alive", "", false}, {"adjust-extension", "E", false},
		{"compression", "", true}, {"certificate", "", true}, {"certificate-type", "", true},
		{"private-key", "", true}, {"private-key-type", "", true},
		{"ca-directory", "", true}, {"crl-file", "", true}, {"pinnedpubkey", "", true},
		{"secure-protocol", "", true}, {"https-only", "", false}, {"hsts-file", "", true},
		{"no-hsts", "", false}, {"warc-file", "", true}, {"ftp-user", "", true},
		{"ftp-password", "", true}, {"no-remove-listing", "", false}, {"no-glob", "", false},
		{"no-passive-ftp", "", false}, {"retr-symlinks", "", false},
		{"recursive", "r", false}, {"level", "l", true}, {"delete-after", "", false},
		{"convert-links", "k", false}, {"backup-converted", "K", false},
		{"mirror", "m", false}, {"page-requisites", "p", false},
		{"accept", "A", true}, {"reject", "R", true}, {"domains", "D", true},
		{"exclude-domains", "", true}, {"follow-ftp", "", false},
		{"span-hosts", "H", false}, {"relative", "L", false},
		{"include-directories", "I", true}, {"exclude-directories", "X", true},
		{"trust-server-names", "", false},
		{"local-encoding", "", true}, {"remote-encoding", "", true},
		{"unlink", "", false}, {"xattr", "", false}, {"retry-on-http-error", "", true},
		{"report-speed", "", true}, {"start-pos", "", true},
	}
}

// parse reads the arguments, and returns the URLs.
func (w *wget) parse() ([]string, applet.Result, bool) {
	o := &w.o
	inv := w.inv
	stop := func(format string, args ...any) error {
		inv.Errorf(format, args...)
		return &applet.Stop{Status: exitParse}
	}
	seconds := func(name string, dst *time.Duration) func(string) error {
		return func(s string) error {
			v, err := strconv.ParseFloat(s, 64)
			if err != nil || v < 0 {
				return stop("%s: Invalid time period '%s'", name, s)
			}
			*dst = time.Duration(v * float64(time.Second))
			return nil
		}
	}
	// inBrowser returns f, or in a browser a function that ends the run,
	// for the flag name that fetch cannot serve (D80).
	inBrowser := func(name, why string, f func(string) error) func(string) error {
		if inv.Host.Fetch == nil {
			return f
		}
		return func(string) error { return stop("%s does not work in a browser: %s", name, why) }
	}
	hook := func(name, why string, f func()) func(*ox.Context) error {
		g := inBrowser(name, why, func(string) error {
			f()
			return nil
		})
		return func(*ox.Context) error { return g("") }
	}
	str := func(dst *string, set *bool) func(string) error {
		return func(s string) error {
			*dst = s
			if set != nil {
				*set = true
			}
			return nil
		}
	}
	on := func(b *bool) func(*ox.Context) { return func(*ox.Context) { *b = true } }
	off := func(b *bool) func(*ox.Context) { return func(*ox.Context) { *b = false } }
	flags := ox.Flags().
		Var("output-file", "write the log to FILE", ox.HookT, ox.Short("o"), ox.Spec("FILE"), value(func(s string) error {
			o.logFile, o.logAppend = s, false
			return nil
		})).
		Var("append-output", "add the log to the end of FILE", ox.HookT, ox.Short("a"), ox.Spec("FILE"), value(func(s string) error {
			o.logFile, o.logAppend = s, true
			return nil
		})).
		Hook("quiet", "write no log", func(*ox.Context) { o.level = levelQuiet }, ox.Short("q")).
		Hook("verbose", "write the whole log, the default", func(*ox.Context) { o.level = levelVerbose }, ox.Short("v")).
		Hook("no-verbose", "write one line for each file, and the errors", func(*ox.Context) { o.level = levelNV }).
		Var("n", "with v, c, d, H or p: --no-verbose, --no-clobber, or no folders", ox.HookT, ox.Short("n"), ox.ShortOnly(), ox.Spec("X"), value(func(s string) error {
			for _, c := range s {
				switch c {
				case 'v':
					o.level = levelNV
				case 'c':
					o.noClobber = true
				case 'd', 'H', 'p':
					// the applet makes no folders and does not recurse
				default:
					inv.Errorf("illegal option -- `-n%c'", c)
					_, _ = fmt.Fprintf(inv.Stderr, "Usage: %s [OPTION]... [URL]...\n\nTry `%s --help' for more options.\n", inv.ShortName(), inv.ShortName())
					return &applet.Stop{Status: exitGeneric}
				}
			}
			return nil
		})).
		Var("input-file", "read the URLs from FILE, or - for the standard input", ox.HookT, ox.Short("i"), ox.Spec("FILE"), value(str(&o.inputFile, nil))).
		Var("tries", "try each URL NUMBER times, where 0 and inf try without end", ox.HookT, ox.Short("t"), ox.Spec("NUMBER"), value(func(s string) error {
			if s == "inf" {
				o.tries = 0
				return nil
			}
			v, ok := number(s)
			if !ok {
				return stop("--tries: Invalid number '%s'.", s)
			}
			o.tries = v
			return nil
		})).
		Hook("retry-connrefused", "try again when the server refuses the connection", hook("--retry-connrefused", whyConnect, func() { o.retryRefuse = true })).
		Var("waitretry", "wait at most SECONDS between the tries", ox.HookT, ox.Spec("SECONDS"), value(seconds("--waitretry", &o.waitRetry))).
		Var("output-document", "write every file to FILE, or - for the standard output", ox.HookT, ox.Short("O"), ox.Spec("FILE"), value(str(&o.output, &o.outputSet))).
		Hook("no-clobber", "do not fetch a file that is there", on(&o.noClobber)).
		Hook("continue", "go on with a file that is there in part", on(&o.cont), ox.Short("c")).
		Var("progress", "the kind of meter of progress, which the applet takes and ignores", ox.HookT, ox.Spec("TYPE"), value(func(string) error { return nil })).
		Hook("show-progress", "show the meter, which the applet takes and ignores", func(*ox.Context) {}).
		Hook("no-directories", "make no folders, which the applet never makes", func(*ox.Context) {}).
		Hook("no-host-directories", "make no folder of the host, which the applet never makes", func(*ox.Context) {}).
		Hook("no-parent", "do not go up, which the applet never does", func(*ox.Context) {}).
		Hook("timestamping", "fetch a file only when it is newer than the local file", on(&o.timestamp), ox.Short("N")).
		Hook("no-use-server-timestamps", "do not give the file the time of the server", on(&o.noServerTS)).
		Hook("server-response", "print the headers of each response", on(&o.response), ox.Short("S")).
		Hook("spider", "only check that each file is there", on(&o.spider)).
		Var("timeout", "set the timeouts of the lookup, the connect and the reads to SECONDS", ox.HookT, ox.Short("T"), ox.Spec("SECONDS"), value(func(s string) error {
			var d time.Duration
			if err := seconds("--timeout", &d)(s); err != nil {
				return err
			}
			o.dnsTimeout, o.connTimeout, o.readTimeout = d, d, d
			return nil
		})).
		Var("dns-timeout", "set the timeout of the lookup of a name", ox.HookT, ox.Spec("SECONDS"), value(inBrowser("--dns-timeout", whyConnect, seconds("--dns-timeout", &o.dnsTimeout)))).
		Var("connect-timeout", "set the timeout of a connect", ox.HookT, ox.Spec("SECONDS"), value(inBrowser("--connect-timeout", whyConnect, seconds("--connect-timeout", &o.connTimeout)))).
		Var("read-timeout", "set the timeout of an idle read", ox.HookT, ox.Spec("SECONDS"), value(seconds("--read-timeout", &o.readTimeout))).
		Var("bind-address", "connect from the local address ADDRESS", ox.HookT, ox.Spec("ADDRESS"), value(inBrowser("--bind-address", whyConnect, str(&o.bind, nil)))).
		Var("user", "the user of HTTP", ox.HookT, ox.Spec("USER"), value(str(&o.user, &o.userSet)), ox.Aliases("http-user")).
		Var("password", "the password of HTTP", ox.HookT, ox.Spec("PASS"), value(str(&o.pass, &o.passSet)), ox.Aliases("http-password")).
		Hook("no-proxy", "use no proxy", on(&o.noProxy)).
		Hook("inet4-only", "connect to addresses of IPv4 only", hook("--inet4-only", whyConnect, func() { o.family = "4" }), ox.Short("4")).
		Hook("inet6-only", "connect to addresses of IPv6 only", hook("--inet6-only", whyConnect, func() { o.family = "6" }), ox.Short("6")).
		Var("default-page", "the name of the file of a URL that ends with /", ox.HookT, ox.Spec("NAME"), value(str(&o.defaultPage, nil))).
		Var("directory-prefix", "save the files under the folder PREFIX", ox.HookT, ox.Short("P"), ox.Spec("PREFIX"), value(str(&o.prefix, nil))).
		Var("header", "add the header STRING to each request", ox.HookT, ox.Spec("STRING"), value(func(s string) error {
			if s == "" {
				o.headers = nil
				return nil
			}
			if name, _, _ := strings.Cut(s, ":"); inv.Host.Fetch != nil && applet.FetchKeepsHeader(strings.TrimSpace(name)) {
				return stop("--header=%s does not work in a browser: %s", strings.TrimSpace(name), whyHeader)
			}
			o.headers = append(o.headers, s)
			return nil
		})).
		Var("max-redirect", "follow at most NUM redirections", ox.HookT, ox.Spec("NUM"), value(func(s string) error {
			v, ok := number(s)
			if !ok {
				return stop("--max-redirect: Invalid number '%s'.", s)
			}
			if v != 0 && inv.Host.Fetch != nil {
				return stop("--max-redirect does not work in a browser: it follows the redirects itself")
			}
			o.maxRedirect = v
			return nil
		})).
		Var("referer", "send the header Referer: URL", ox.HookT, ox.Spec("URL"), value(inBrowser("--referer", whyHeader, str(&o.referer, nil)))).
		Hook("save-headers", "save the headers of the response before the file", on(&o.saveHeaders)).
		Var("user-agent", "send AGENT as the header User-Agent", ox.HookT, ox.Short("U"), ox.Spec("AGENT"), value(inBrowser("--user-agent", whyHeader, str(&o.agent, &o.agentSet)))).
		Var("post-data", "send STRING with the method POST", ox.HookT, ox.Spec("STRING"), value(func(s string) error {
			o.body, o.bodySet, o.bodyFile, o.postForm = s, true, "", true
			return nil
		})).
		Var("post-file", "send the content of FILE with the method POST", ox.HookT, ox.Spec("FILE"), value(func(s string) error {
			o.bodyFile, o.bodySet, o.postForm = s, false, true
			return nil
		})).
		Var("method", "use the method HTTPMethod", ox.HookT, ox.Spec("HTTPMethod"), value(func(s string) error {
			o.method = strings.ToUpper(s)
			return nil
		})).
		Var("body-data", "send STRING as the body, with --method", ox.HookT, ox.Spec("STRING"), value(func(s string) error {
			o.body, o.bodySet, o.bodyFile, o.bodyFlag = s, true, "", true
			return nil
		})).
		Var("body-file", "send the content of FILE as the body, with --method", ox.HookT, ox.Spec("FILE"), value(func(s string) error {
			o.bodyFile, o.bodySet, o.bodyFlag = s, false, true
			return nil
		})).
		Hook("content-disposition", "name the file as the header Content-Disposition names it", on(&o.disposition)).
		Hook("auth-no-challenge", "send the user and the password before the server asks", on(&o.noChallenge)).
		Hook("no-cache", "ask the server and the proxies not to send a copy from a cache", on(&o.noCache)).
		Hook("no-check-certificate", "do not end the run for a fault of the certificate of the server", hook("--no-check-certificate", whyTLS, func() { o.noCheck = true })).
		Hook("check-certificate", "end the run for a fault of the certificate, the default", off(&o.noCheck)).
		Var("ca-certificate", "trust the authorities in FILE, in place of those of the system", ox.HookT, ox.Spec("FILE"), value(inBrowser("--ca-certificate", whyTLS, str(&o.caFile, nil))))
	for _, f := range outFlags() {
		name := "--" + f.long
		var opts []ox.Option
		if f.short != "" {
			opts = append(opts, ox.Short(f.short))
		}
		if f.value {
			opts = append(opts, ox.HookT, ox.Spec("VALUE"), value(func(string) error {
				return stop("%s is not supported by this wget", name)
			}))
			flags = flags.Var(f.long, "not supported by this wget", opts...)
			continue
		}
		flags = flags.Hook(f.long, "not supported by this wget", func(*ox.Context) error {
			return stop("%s is not supported by this wget", name)
		}, opts...)
	}
	urls, res, ok := inv.Parse(applet.Spec{
		Usage:        "fetch files over HTTP and HTTPS",
		Operands:     "[URL]...",
		Flags:        flags,
		Status:       exitParse,
		HelpShort:    "h",
		VersionShort: "V",
		Synopsis:     "Usage: " + inv.ShortName() + " [OPTION]... [URL]...\n",
		Hint:         "Try `" + inv.ShortName() + " --help' for more options.",
	})
	if !ok {
		return nil, res, false
	}
	if o.noClobber && o.timestamp {
		_, _ = fmt.Fprintf(inv.Stderr, "Can't timestamp and not clobber old files at the same time.\nUsage: %s [OPTION]... [URL]...\n", inv.ShortName())
		return nil, applet.Exit(exitGeneric), false
	}
	return urls, applet.Result{}, true
}

// number reads a count as wget does: the digits at the start of s, so that
// "x" is 0 and "1x" is 1. A count below zero is an error.
func number(s string) (int, bool) {
	s = strings.TrimLeft(s, " \t")
	if strings.HasPrefix(s, "-") {
		return 0, false
	}
	s = strings.TrimPrefix(s, "+")
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
		if n > 1<<30 {
			n = 1 << 30
		}
	}
	return n, true
}
