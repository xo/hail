// Package curl is the applet curl, which follows curl 8.24.0 (D51, D64).
// It sends requests of HTTP and HTTPS with the flags that scripts use most,
// on the parser of responses of net/http. It reaches the network only
// through the part Sockets of the host, and TLS only through the
// invocation (D49). The body, the headers of -i and -D, the variables of -w
// and the exit statuses follow curl. The meter of progress, the text of -v
// and the text of the errors need not. curl reads its options by hand, not
// with getopt, and so does the applet.
package curl

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Curl is the applet curl.
var Curl = &applet.Command{Name: "curl", Run: run}

// The exit statuses of curl that the applet gives for a run that does not
// reach a transfer.
const (
	statusUsage = 2
)

// spec returns the options for the help, which ox writes.
func spec() applet.Spec {
	flags := ox.Flags()
	for i := range options {
		o := &options[i]
		if o.kind == kindUnsupported || o.long == "help" || o.long == "version" {
			continue
		}
		var opts []ox.Option
		if o.short != 0 {
			opts = append(opts, ox.Short(string(o.short)))
		}
		if o.kind == kindArg {
			opts = append(opts, ox.Spec(o.spec))
			flags = flags.String(o.long, o.help, opts...)
			continue
		}
		flags = flags.Bool(o.long, o.help, opts...)
	}
	return applet.Spec{
		Usage:        "send requests of HTTP and HTTPS, and write what the servers answer",
		Operands:     "URL...",
		Flags:        flags,
		HelpShort:    "h",
		VersionShort: "V",
	}
}

// run runs curl.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	c := &config{maxRedirs: 50}
	p := &parser{inv: inv, c: c, opts: options}
	args := inv.Args[1:]
	usageErr := func(lines ...string) applet.Result {
		for _, l := range lines {
			fmt.Fprintf(inv.Stderr, "curl: %s\n", l)
		}
		fmt.Fprintf(inv.Stderr, "curl: try 'curl --help' for more information\n")
		return applet.Exit(statusUsage)
	}
	if len(args) == 0 || args[0] != "-q" && args[0] != "--disable" {
		if name, text, ok := curlrc(inv); ok {
			if err := p.parseConfig(name, text); err != nil {
				if res, stop := parseFault(inv, err); stop {
					return res
				}
			}
		}
	}
	err := p.parseArgs(args)
	switch {
	case c.helpAsked:
		h := *inv
		h.Args = []string{inv.Args[0], "--help"}
		_, res, _ := h.Parse(spec())
		return res
	case c.versionAsked:
		inv.WriteVersion()
		fmt.Fprintf(inv.Stdout, "Protocols: %s\nFeatures: %s\n", protocols, features)
		return applet.Exit(0)
	case err != nil:
		res, _ := parseFault(inv, err)
		return res
	case len(c.urls) == 0 && len(args) == 0:
		return usageErr()
	case len(c.urls) == 0:
		return usageErr("(2) no URL specified")
	}
	if c.head && (c.dataSet || len(c.form) > 0 || len(c.uploads) > 0) {
		if !c.silent {
			fmt.Fprintf(inv.Stderr, "Warning: You can only select one HTTP request method! You asked for both POST \nWarning: (-d, --data) and HEAD (-I, --head).\n")
		}
		return applet.Exit(statusUsage)
	}
	if c.dataSet && len(c.form) > 0 {
		if !c.silent {
			fmt.Fprintf(inv.Stderr, "Warning: You can only select one HTTP request method! You asked for both POST \nWarning: (-d, --data) and multipart formpost (-F, --form).\n")
		}
		return applet.Exit(statusUsage)
	}
	s := &state{inv: inv, c: c, stdout: inv.Stdout, stderr: inv.Stderr, stdinUsed: p.stdinUsed}
	if inv.Host.Fetch != nil {
		if err := s.browserFaults(); err != nil {
			res, _ := parseFault(inv, err)
			return res
		}
	}
	switch c.stderrFile {
	case "":
	case "-":
		s.stderr = inv.Stdout
	default:
		f, err := inv.OpenFile(c.stderrFile, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o666)
		if err == nil {
			defer f.Close()
			s.stderr = f
		}
	}
	if f := s.setup(); f != nil {
		return applet.Exit(f.code)
	}
	defer s.closeHeaders()
	status := 0
	for i, raw := range c.urls {
		out := output{remote: c.remoteNameAll}
		if i < len(c.outputs) {
			out = c.outputs[i]
		}
		upload := ""
		if i < len(c.uploads) {
			upload = c.uploads[i]
		}
		r := s.transfer(ctx, raw, i, out, upload)
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		if c.writeOut != "" {
			writeOut(c.writeOut, r, inv.Stdout, s.stderr, s.stderr)
		}
		status = r.code
	}
	s.saveCookies()
	return applet.Exit(status)
}

// parseFault writes the fault err of the arguments as curl writes it, and
// returns the result. stop is false for a fault that curl only warns of.
func parseFault(inv *applet.Invocation, err error) (applet.Result, bool) {
	var oe *optionError
	var ae *argError
	switch {
	case errors.As(err, &oe):
		for _, l := range oe.err.before {
			fmt.Fprintf(inv.Stderr, "curl: %s\n", l)
		}
		fmt.Fprintf(inv.Stderr, "curl: option %s: %s\n", oe.opt, oe.err.text)
		fmt.Fprintf(inv.Stderr, "curl: try 'curl --help' for more information\n")
		return applet.Exit(oe.err.status), true
	case errors.As(err, &ae):
		for _, l := range ae.before {
			fmt.Fprintf(inv.Stderr, "curl: %s\n", l)
		}
		fmt.Fprintf(inv.Stderr, "curl: %s\n", ae.text)
		return applet.Exit(ae.status), true
	}
	fmt.Fprintf(inv.Stderr, "curl: %s\n", err)
	return applet.Exit(statusUsage), true
}

// setup reads the cookies of -b, the authorities of --cacert and opens
// the file of -D.
func (s *state) setup() *failure {
	c := s.c
	now := s.inv.Now()
	for _, v := range c.cookies {
		if strings.Contains(v, "=") {
			s.cookieText = append(s.cookieText, v)
			continue
		}
		if s.jar == nil {
			s.jar = &jar{}
		}
		if v == "" {
			continue
		}
		if b, err := s.readFile(v); err == nil {
			s.jar.load(string(b), now)
		}
	}
	if c.cookieJar != "" && s.jar == nil {
		s.jar = &jar{}
	}
	ca := c.cacert
	if ca == "" {
		ca = s.inv.Env.Get("CURL_CA_BUNDLE")
	}
	if ca == "" {
		ca = s.inv.Env.Get("SSL_CERT_FILE")
	}
	if ca != "" {
		b, err := s.readFile(ca)
		if err != nil {
			s.rootsErr = ca
		}
		s.roots = b
	}
	switch c.dumpHeader {
	case "":
	case "-":
		s.headerOut = s.stdout
	case "%":
		s.headerOut = s.stderr
	default:
		k := &sink{inv: s.inv, name: c.dumpHeader, createDirs: c.createDirs}
		s.headerOut = k
	}
	return nil
}

// closeHeaders closes the file of -D.
func (s *state) closeHeaders() {
	if k, ok := s.headerOut.(*sink); ok {
		_ = k.close()
	}
}

// saveCookies writes the jar to the file of -c.
func (s *state) saveCookies() {
	if s.c.cookieJar == "" || s.jar == nil {
		return
	}
	if s.c.cookieJar == "-" {
		_ = s.jar.write(s.stdout, s.inv.Now())
		return
	}
	f, err := s.inv.OpenFile(s.c.cookieJar, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o666)
	if err != nil {
		fmt.Fprintf(s.stderr, "curl: WARNING: failed to save cookies in %s\n", s.c.cookieJar)
		return
	}
	defer f.Close()
	_ = s.jar.write(f, s.inv.Now())
}

// report writes the failure f as curl writes an error, unless -s hides it.
func (s *state) report(f *failure) {
	if f == nil || s.c.silent && !s.c.showError {
		return
	}
	fmt.Fprintf(s.stderr, "curl: (%d) %s\n", f.code, f.msg)
}

// transfer runs the transfer of the URL raw, the URL number urlnum, with
// its retries.
func (s *state) transfer(ctx context.Context, raw string, urlnum int, o output, upload string) *result {
	c := s.c
	r := &result{url: raw, urlnum: urlnum, method: "GET"}
	t, ue := parseTarget(raw, c.pathAsIs)
	if ue != nil {
		r.code, r.errmsg = ue.code, ue.msg
		s.report(&failure{code: ue.code, msg: ue.msg})
		return r
	}
	r.input = t
	if upload != "" && upload != "-" {
		f, err := s.inv.Open(upload)
		if err != nil {
			fmt.Fprintf(s.inv.Stderr, "curl: cannot open '%s'\ncurl: try 'curl --help' for more information\n", upload)
			r.code, r.errmsg = 26, "Failed to open/read local data from file/application"
			s.report(&failure{code: r.code, msg: r.errmsg})
			return r
		}
		f.Close()
	}
	out, name := s.openOutput(t, o)
	r.filename = name
	defer out.close()
	start := s.inv.Now()
	delay := time.Second
	for tries := 0; ; tries++ {
		f, httpRetry, after := s.perform(ctx, r, t, out, upload)
		r.code, r.errmsg = 0, ""
		if f != nil {
			r.code, r.errmsg = f.code, f.msg
		}
		if ctx.Err() != nil {
			return r
		}
		transient := f != nil && f.code == 28 ||
			f != nil && f.code == 7 && c.retryConnRefused ||
			httpRetry && (f == nil || f.code == 22) ||
			c.retryAllErrors && f != nil
		if tries >= c.retry || !transient {
			s.report(f)
			return r
		}
		wait := delay
		switch {
		case c.retryDelaySet:
			wait = c.retryDelay
		case after > 0:
			wait = after
		default:
			delay = min(delay*2, 10*time.Minute)
		}
		if c.retryMaxTime > 0 && s.inv.Now().Sub(start)+wait > c.retryMaxTime {
			s.report(f)
			return r
		}
		s.report(f)
		if !c.silent {
			what := "HTTP error"
			switch {
			case f != nil && f.code == 28:
				what = "timeout"
			case f != nil && f.code == 7:
				what = "connection refused"
			case f != nil && f.code != 22:
				what = "error"
			}
			left := c.retry - tries
			fmt.Fprintf(s.stderr, "Warning: Problem : %s. Retrying in %s. %d %s left.\n", what, plural(int(wait/time.Second), "second", "seconds"), left, pluralWord(left, "retry", "retries"))
		}
		if err := s.inv.Sleep(ctx, wait); err != nil {
			return r
		}
		out.reset()
		retries := r.numRetries + 1
		*r = result{url: raw, urlnum: urlnum, input: t, filename: name, numRetries: retries, method: "GET"}
	}
}

// plural returns n and the word of its number.
func plural(n int, one, many string) string {
	return fmt.Sprintf("%d %s", n, pluralWord(n, one, many))
}

// pluralWord returns one or many by the number n.
func pluralWord(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
