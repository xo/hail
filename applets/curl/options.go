package curl

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

// output is what one -o or -O names.
type output struct {
	name   string
	remote bool
}

// config holds what the options ask for. It applies to every URL of the
// run.
type config struct {
	urls    []string
	outputs []output
	uploads []string

	silent, showError, verbose       bool
	fail, failWithBody               bool
	location, locationTrusted        bool
	include, head, get               bool
	insecure, compressed             bool
	createDirs, remoteNameAll        bool
	netrc, netrcOptional             bool
	ipv4, ipv6                       bool
	retryAllErrors, retryConnRefused bool
	pathAsIs, http10                 bool
	post301, post302, post303        bool
	progressBar                      bool

	netrcFile  string
	outputDir  string
	dumpHeader string
	headers    []string
	userAgent  *string
	referer    string
	autoRef    bool
	method     string
	user       *string
	proxyUser  *string
	cacert     string
	writeOut   string
	stderrFile string

	// data holds the body of -d and its kin, joined as curl joins them,
	// and dataSet says that one of them was given. jsonSet says that one
	// was --json.
	data    []byte
	dataSet bool
	jsonSet bool
	form    []formPart

	maxTime, connectTimeout  time.Duration
	retry                    int
	retryDelay, retryMaxTime time.Duration
	retryDelaySet            bool
	resume                   int64
	resumeAuto, resumeSet    bool
	rangeSpec                string
	maxRedirs                int
	maxFilesize              int64
	cookies                  []string
	cookieJar                string
	proxy                    *string
	noproxy                  *string
	resolve                  []string
	unixSocket               string
	urlQueries               []string
	configDepth              int
	helpAsked, versionAsked  bool
}

// argError is a fault in the arguments. curl writes it after "option
// NAME: " and points to --help, and ends with the status status.
type argError struct {
	status int
	text   string
	// before holds lines that curl writes before the line of the option,
	// such as "Failed to open nofile".
	before []string
	// plain says that text is the whole line, without the name of the
	// option.
	plain bool
}

func (e *argError) Error() string { return e.text }

// errNumber is the fault of an option that takes a number.
var errNumber = &argError{status: 2, text: "expected a proper numerical parameter"}

// errPositive is the fault of a negative count.
var errPositive = &argError{status: 2, text: "expected a positive numerical parameter"}

// optionKind says how an option reads its argument.
type optionKind int

// The kinds of options.
const (
	// kindBool takes no argument, and --no-NAME turns it off.
	kindBool optionKind = iota
	// kindFlag takes no argument, and cannot be turned off.
	kindFlag
	// kindArg takes an argument.
	kindArg
	// kindUnsupported is an option of curl that the applet does not
	// have. It takes an argument when arg is true.
	kindUnsupported
)

// option is one option of curl.
type option struct {
	long  string
	short byte
	kind  optionKind
	// arg is true for an unsupported option that takes an argument.
	arg bool
	// spec names the argument in the help.
	spec string
	help string
	set  func(p *parser, v string, on bool) error
}

// takesArg reports whether the option reads an argument.
func (o *option) takesArg() bool {
	return o.kind == kindArg || o.kind == kindUnsupported && o.arg
}

// boolOpt returns an option that sets the field that f returns.
func boolOpt(long string, short byte, help string, f func(c *config) *bool) option {
	return option{long: long, short: short, kind: kindBool, help: help, set: func(p *parser, _ string, on bool) error {
		*f(p.c) = on
		return nil
	}}
}

// argOpt returns an option that takes the argument named spec.
func argOpt(long string, short byte, spec, help string, set func(p *parser, v string) error) option {
	return option{long: long, short: short, kind: kindArg, spec: spec, help: help, set: func(p *parser, v string, _ bool) error {
		return set(p, v)
	}}
}

// unsupported returns an option of curl that the applet lacks.
func unsupported(long string, short byte, arg bool) option {
	return option{long: long, short: short, kind: kindUnsupported, arg: arg}
}

// options holds the options of the applet, in the order of the help.
var options = []option{
	argOpt("url", 0, "URL", "add the URL URL", func(p *parser, v string) error {
		p.c.urls = append(p.c.urls, v)
		return nil
	}),
	argOpt("output", 'o', "FILE", "write the body of the next URL to FILE, or - for the standard output", func(p *parser, v string) error {
		p.c.outputs = append(p.c.outputs, output{name: v})
		return nil
	}),
	{long: "remote-name", short: 'O', kind: kindBool, help: "write the body of the next URL to a file named as the last part of its path", set: func(p *parser, _ string, on bool) error {
		p.c.outputs = append(p.c.outputs, output{remote: on})
		return nil
	}},
	boolOpt("remote-name-all", 0, "act as if each URL had -O", func(c *config) *bool { return &c.remoteNameAll }),
	argOpt("output-dir", 0, "DIR", "put the files of -o and -O in DIR", func(p *parser, v string) error {
		p.c.outputDir = v
		return nil
	}),
	boolOpt("create-dirs", 0, "make the directories of the files of -o and -O", func(c *config) *bool { return &c.createDirs }),
	boolOpt("silent", 's', "write no meter and no error", func(c *config) *bool { return &c.silent }),
	boolOpt("show-error", 'S', "write the errors even with -s", func(c *config) *bool { return &c.showError }),
	boolOpt("verbose", 'v', "write the request, the headers and what happens to the standard error", func(c *config) *bool { return &c.verbose }),
	boolOpt("progress-bar", '#', "accepted, the applet writes no meter", func(c *config) *bool { return &c.progressBar }),
	{long: "progress-meter", kind: kindBool, help: "accepted, the applet writes no meter", set: func(*parser, string, bool) error { return nil }},
	boolOpt("fail", 'f', "fail with the status 22 and write no body when the server answers with an error", func(c *config) *bool { return &c.fail }),
	boolOpt("fail-with-body", 0, "fail with the status 22 when the server answers with an error, after the body", func(c *config) *bool { return &c.failWithBody }),
	boolOpt("location", 'L', "follow redirects", func(c *config) *bool { return &c.location }),
	{long: "location-trusted", kind: kindBool, help: "follow redirects, and send the user and the password to another host too", set: func(p *parser, _ string, on bool) error {
		p.c.location, p.c.locationTrusted = on, on
		return nil
	}},
	argOpt("max-redirs", 0, "NUM", "follow at most NUM redirects, or -1 for no limit", func(p *parser, v string) error {
		n, err := parseInt(v, true)
		if err != nil {
			return err
		}
		p.c.maxRedirs = int(n)
		return nil
	}),
	boolOpt("post301", 0, "keep the method POST after a redirect 301", func(c *config) *bool { return &c.post301 }),
	boolOpt("post302", 0, "keep the method POST after a redirect 302", func(c *config) *bool { return &c.post302 }),
	boolOpt("post303", 0, "keep the method POST after a redirect 303", func(c *config) *bool { return &c.post303 }),
	boolOpt("include", 'i', "write the headers of the response before the body", func(c *config) *bool { return &c.include }),
	boolOpt("show-headers", 0, "write the headers of the response before the body", func(c *config) *bool { return &c.include }),
	boolOpt("head", 'I', "ask for the headers only, with the method HEAD", func(c *config) *bool { return &c.head }),
	argOpt("dump-header", 'D', "FILE", "write the headers of the responses to FILE", func(p *parser, v string) error {
		p.c.dumpHeader = v
		return nil
	}),
	argOpt("header", 'H', "HEADER/@FILE", "send the header HEADER, or each line of FILE", func(p *parser, v string) error {
		if name, ok := strings.CutPrefix(v, "@"); ok {
			b, err := p.readFile(name)
			if err != nil {
				return &argError{status: 26, text: "error encountered when reading a file"}
			}
			for _, line := range strings.Split(string(b), "\n") {
				line = strings.TrimRight(line, "\r")
				if line != "" {
					p.c.headers = append(p.c.headers, line)
				}
			}
			return nil
		}
		p.c.headers = append(p.c.headers, v)
		return nil
	}),
	argOpt("user-agent", 'A', "NAME", "send the user agent NAME", func(p *parser, v string) error {
		p.c.userAgent = &v
		return nil
	}),
	argOpt("referer", 'e', "URL", "send the referer URL, and with ;auto the URL before each redirect", func(p *parser, v string) error {
		ref, auto := strings.CutSuffix(v, ";auto")
		p.c.referer, p.c.autoRef = ref, auto
		return nil
	}),
	argOpt("request", 'X', "METHOD", "use the method METHOD", func(p *parser, v string) error {
		p.c.method = v
		return nil
	}),
	argOpt("data", 'd', "DATA", "send DATA with POST, or the content of a file @FILE without its newlines", func(p *parser, v string) error {
		return p.addData(v, dataASCII)
	}),
	argOpt("data-ascii", 0, "DATA", "the same as -d", func(p *parser, v string) error {
		return p.addData(v, dataASCII)
	}),
	argOpt("data-binary", 0, "DATA", "send DATA with POST, or the content of a file @FILE as it is", func(p *parser, v string) error {
		return p.addData(v, dataBinary)
	}),
	argOpt("data-raw", 0, "DATA", "send DATA with POST, with no meaning for @", func(p *parser, v string) error {
		return p.addData(v, dataRaw)
	}),
	argOpt("data-urlencode", 0, "DATA", "send DATA with POST, encoded for a URL", func(p *parser, v string) error {
		return p.addData(v, dataURLEncode)
	}),
	argOpt("json", 0, "DATA", "send the JSON DATA with POST, or the content of a file @FILE", func(p *parser, v string) error {
		return p.addData(v, dataJSON)
	}),
	argOpt("form", 'F', "NAME=CONTENT", "send a part of a form of multipart/form-data, from a file with @FILE or <FILE", func(p *parser, v string) error {
		return p.addForm(v, false)
	}),
	argOpt("form-string", 0, "NAME=STRING", "send a part of a form with the value STRING as it is", func(p *parser, v string) error {
		return p.addForm(v, true)
	}),
	boolOpt("get", 'G', "send the data of -d in the query of the URL, with GET", func(c *config) *bool { return &c.get }),
	argOpt("url-query", 0, "DATA", "add DATA to the query of the URL, as --data-urlencode encodes it", func(p *parser, v string) error {
		b, err := p.urlEncodeArg(v)
		if err != nil {
			return err
		}
		p.c.urlQueries = append(p.c.urlQueries, string(b))
		return nil
	}),
	argOpt("upload-file", 'T', "FILE", "send FILE with PUT, or the standard input for -", func(p *parser, v string) error {
		p.c.uploads = append(p.c.uploads, v)
		return nil
	}),
	argOpt("user", 'u', "USER:PASSWORD", "send the user and the password with basic authentication", func(p *parser, v string) error {
		p.c.user = &v
		return nil
	}),
	boolOpt("netrc", 'n', "read the user and the password from the file of $NETRC, or from ~/.netrc", func(c *config) *bool { return &c.netrc }),
	boolOpt("netrc-optional", 0, "as --netrc, when the file exists", func(c *config) *bool { return &c.netrcOptional }),
	argOpt("netrc-file", 0, "FILE", "read the user and the password from FILE", func(p *parser, v string) error {
		p.c.netrcFile = v
		return nil
	}),
	argOpt("cookie", 'b', "DATA/FILE", "send the cookies DATA, or read the cookies of FILE", func(p *parser, v string) error {
		p.c.cookies = append(p.c.cookies, v)
		return nil
	}),
	argOpt("cookie-jar", 'c', "FILE", "write the cookies to FILE at the end", func(p *parser, v string) error {
		p.c.cookieJar = v
		return nil
	}),
	boolOpt("compressed", 0, "ask for a compressed body, and decompress it", func(c *config) *bool { return &c.compressed }),
	argOpt("continue-at", 'C', "OFFSET", "resume at OFFSET, or at the size of the file of -o with -", func(p *parser, v string) error {
		p.c.resumeSet = true
		if v == "-" {
			p.c.resumeAuto = true
			return nil
		}
		n, err := parseInt(v, false)
		if err != nil {
			return err
		}
		p.c.resume, p.c.resumeAuto = n, false
		return nil
	}),
	argOpt("range", 'r', "RANGE", "ask for the bytes RANGE, such as 0-99", func(p *parser, v string) error {
		p.c.rangeSpec = v
		return nil
	}),
	argOpt("write-out", 'w', "FORMAT", "write FORMAT after each transfer, or the content of @FILE", func(p *parser, v string) error {
		if name, ok := strings.CutPrefix(v, "@"); ok {
			b, err := p.readFile(name)
			if err != nil {
				return &argError{status: 26, text: "error encountered when reading a file"}
			}
			// curl reads the lines of the file without their ends
			v = strings.NewReplacer("\r", "", "\n", "").Replace(string(b))
		}
		p.c.writeOut = v
		return nil
	}),
	argOpt("max-time", 'm', "SECONDS", "stop each transfer after SECONDS", func(p *parser, v string) error {
		d, err := parseSeconds(v)
		p.c.maxTime = d
		return err
	}),
	argOpt("connect-timeout", 0, "SECONDS", "stop a connect after SECONDS", func(p *parser, v string) error {
		d, err := parseSeconds(v)
		p.c.connectTimeout = d
		return err
	}),
	argOpt("retry", 0, "NUM", "try NUM more times after a transient error", func(p *parser, v string) error {
		n, err := parseInt(v, false)
		if err != nil {
			return err
		}
		p.c.retry = int(n)
		return nil
	}),
	argOpt("retry-delay", 0, "SECONDS", "wait SECONDS before each retry", func(p *parser, v string) error {
		n, err := parseInt(v, false)
		if err != nil {
			return err
		}
		p.c.retryDelay, p.c.retryDelaySet = time.Duration(n)*time.Second, true
		return nil
	}),
	argOpt("retry-max-time", 0, "SECONDS", "make no retry after SECONDS", func(p *parser, v string) error {
		n, err := parseInt(v, false)
		if err != nil {
			return err
		}
		p.c.retryMaxTime = time.Duration(n) * time.Second
		return nil
	}),
	boolOpt("retry-all-errors", 0, "retry after every error", func(c *config) *bool { return &c.retryAllErrors }),
	boolOpt("retry-connrefused", 0, "retry after a refused connection too", func(c *config) *bool { return &c.retryConnRefused }),
	argOpt("max-filesize", 0, "BYTES", "fail when the body is larger than BYTES", func(p *parser, v string) error {
		n, err := parseInt(v, false)
		if err != nil {
			return err
		}
		p.c.maxFilesize = n
		return nil
	}),
	boolOpt("insecure", 'k', "do not check the certificate of the server", func(c *config) *bool { return &c.insecure }),
	argOpt("cacert", 0, "FILE", "trust the authorities in the PEM file FILE", func(p *parser, v string) error {
		if _, err := p.inv.Stat(v); err != nil {
			return &argError{status: 2, text: "is badly used here", before: p.loud(fmt.Sprintf("The file '%s' provided to --cacert does not exist", v))}
		}
		p.c.cacert = v
		return nil
	}),
	argOpt("proxy", 'x', "[PROTOCOL://]HOST[:PORT]", "use the HTTP proxy HOST, or no proxy for an empty value", func(p *parser, v string) error {
		p.c.proxy = &v
		return nil
	}),
	argOpt("proxy-user", 'U', "USER:PASSWORD", "send the user and the password to the proxy", func(p *parser, v string) error {
		p.c.proxyUser = &v
		return nil
	}),
	argOpt("noproxy", 0, "HOSTS", "use no proxy for the hosts HOSTS, separated by commas, or * for all", func(p *parser, v string) error {
		p.c.noproxy = &v
		return nil
	}),
	argOpt("resolve", 0, "HOST:PORT:ADDR", "connect to ADDR for HOST and PORT", func(p *parser, v string) error {
		p.c.resolve = append(p.c.resolve, v)
		return nil
	}),
	argOpt("unix-socket", 0, "PATH", "connect to the Unix socket PATH", func(p *parser, v string) error {
		p.c.unixSocket = v
		return nil
	}),
	boolOpt("ipv4", '4', "connect over IPv4 only", func(c *config) *bool { return &c.ipv4 }),
	boolOpt("ipv6", '6', "connect over IPv6 only", func(c *config) *bool { return &c.ipv6 }),
	{long: "http1.0", short: '0', kind: kindFlag, help: "speak HTTP/1.0", set: func(p *parser, _ string, _ bool) error {
		p.c.http10 = true
		return nil
	}},
	{long: "http1.1", kind: kindFlag, help: "speak HTTP/1.1, which the applet always speaks", set: func(p *parser, _ string, _ bool) error {
		p.c.http10 = false
		return nil
	}},
	{long: "http2", kind: kindFlag, help: "accepted, the applet speaks HTTP/1.1, as curl does with a server that has no HTTP/2", set: func(p *parser, _ string, _ bool) error {
		p.c.http10 = false
		return nil
	}},
	{long: "globoff", short: 'g', kind: kindBool, help: "accepted, the applet does not expand {} and [] in a URL", set: func(*parser, string, bool) error { return nil }},
	boolOpt("path-as-is", 0, "keep /../ and /./ in the path of the URL", func(c *config) *bool { return &c.pathAsIs }),
	{long: "buffer", kind: kindBool, help: "accepted", set: func(*parser, string, bool) error { return nil }},
	{long: "no-buffer", short: 'N', kind: kindFlag, help: "accepted", set: func(*parser, string, bool) error { return nil }},
	{long: "tcp-nodelay", kind: kindBool, help: "accepted", set: func(*parser, string, bool) error { return nil }},
	{long: "styled-output", kind: kindBool, help: "accepted", set: func(*parser, string, bool) error { return nil }},
	{long: "fail-early", kind: kindBool, help: "accepted", set: func(*parser, string, bool) error { return nil }},
	argOpt("stderr", 0, "FILE", "write the standard error to FILE, or - for the standard output", func(p *parser, v string) error {
		p.c.stderrFile = v
		return nil
	}),
	argOpt("config", 'K', "FILE", "read options from FILE, or - for the standard input", func(p *parser, v string) error {
		return p.readConfig(v)
	}),
	{long: "disable", short: 'q', kind: kindBool, help: "read no .curlrc, as the first option", set: func(*parser, string, bool) error { return nil }},
	{long: "help", short: 'h', kind: kindFlag, help: "show this help and exit", set: func(p *parser, _ string, _ bool) error {
		p.c.helpAsked = true
		return nil
	}},
	{long: "version", short: 'V', kind: kindFlag, help: "show the version and exit", set: func(p *parser, _ string, _ bool) error {
		p.c.versionAsked = true
		return nil
	}},

	// The options of curl that the applet does not have. D64 and
	// docs/APPLETS.md give the reasons.
	unsupported("next", ':', false),
	unsupported("parallel", 'Z', false),
	unsupported("cert", 'E', true),
	unsupported("key", 0, true),
	unsupported("cert-type", 0, true),
	unsupported("key-type", 0, true),
	unsupported("pass", 0, true),
	unsupported("capath", 0, true),
	unsupported("crlfile", 0, true),
	unsupported("pinnedpubkey", 0, true),
	unsupported("ciphers", 0, true),
	unsupported("tlsv1", '1', false),
	unsupported("tlsv1.0", 0, false),
	unsupported("tlsv1.1", 0, false),
	unsupported("tlsv1.2", 0, false),
	unsupported("tlsv1.3", 0, false),
	unsupported("tls-max", 0, true),
	unsupported("sslv2", '2', false),
	unsupported("sslv3", '3', false),
	unsupported("ssl", 0, false),
	unsupported("ssl-reqd", 0, false),
	unsupported("http2-prior-knowledge", 0, false),
	unsupported("http3", 0, false),
	unsupported("http3-only", 0, false),
	unsupported("http0.9", 0, false),
	unsupported("remote-header-name", 'J', false),
	unsupported("remote-time", 'R', false),
	unsupported("time-cond", 'z', true),
	unsupported("limit-rate", 0, true),
	unsupported("speed-limit", 'Y', true),
	unsupported("speed-time", 'y', true),
	unsupported("interface", 0, true),
	unsupported("local-port", 0, true),
	unsupported("connect-to", 0, true),
	unsupported("doh-url", 0, true),
	unsupported("dns-servers", 0, true),
	unsupported("trace", 0, true),
	unsupported("trace-ascii", 0, true),
	unsupported("trace-time", 0, false),
	unsupported("trace-config", 0, true),
	unsupported("libcurl", 0, true),
	unsupported("manual", 'M', false),
	unsupported("digest", 0, false),
	unsupported("ntlm", 0, false),
	unsupported("negotiate", 0, false),
	unsupported("anyauth", 0, false),
	unsupported("basic", 0, false),
	unsupported("aws-sigv4", 0, true),
	unsupported("oauth2-bearer", 0, true),
	unsupported("socks4", 0, true),
	unsupported("socks4a", 0, true),
	unsupported("socks5", 0, true),
	unsupported("socks5-hostname", 0, true),
	unsupported("preproxy", 0, true),
	unsupported("proxy-header", 0, true),
	unsupported("proxytunnel", 'p', false),
	unsupported("proxy-insecure", 0, false),
	unsupported("proxy-cacert", 0, true),
	unsupported("raw", 0, false),
	unsupported("tr-encoding", 0, false),
	unsupported("junk-session-cookies", 'j', false),
	unsupported("ignore-content-length", 0, false),
	unsupported("list-only", 'l', false),
	unsupported("ftp-pasv", 0, false),
	unsupported("quote", 'Q', true),
	unsupported("append", 'a', false),
	unsupported("use-ascii", 'B', false),
	unsupported("crlf", 0, false),
	unsupported("telnet-option", 't', true),
	unsupported("mail-from", 0, true),
	unsupported("mail-rcpt", 0, true),
	unsupported("upload-flags", 0, true),
	unsupported("variable", 0, true),
	unsupported("expand-url", 0, true),
	unsupported("rate", 0, true),
	unsupported("keepalive-time", 0, true),
	unsupported("dump-ca-embed", 0, false),
	unsupported("etag-save", 0, true),
	unsupported("etag-compare", 0, true),
	unsupported("hsts", 0, true),
	unsupported("alt-svc", 0, true),
	unsupported("request-target", 0, true),
	unsupported("abstract-unix-socket", 0, true),
	unsupported("skip-existing", 0, false),
	unsupported("no-clobber", 0, false),
	unsupported("remove-on-error", 0, false),
}

// findLong returns the option with the long name name.
func (p *parser) findLong(name string) *option {
	for i := range p.opts {
		if p.opts[i].long == name {
			return &p.opts[i]
		}
	}
	return nil
}

// findShort returns the option with the short name c.
func (p *parser) findShort(c byte) *option {
	for i := range p.opts {
		if p.opts[i].short == c {
			return &p.opts[i]
		}
	}
	return nil
}

// parseInt reads a whole number as curl does for an option. A negative
// number is a fault unless neg is true.
func parseInt(s string, neg bool) (int64, error) {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0, errNumber
	}
	if n < 0 && !neg {
		return 0, errPositive
	}
	return n, nil
}

// parseSeconds reads a time in seconds, such as 2 or 0.5.
func parseSeconds(s string) (time.Duration, error) {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || f < 0 || math.IsInf(f, 0) || math.IsNaN(f) || strings.ContainsAny(s, "xXpPeEnN") {
		return 0, errNumber
	}
	if f > float64(math.MaxInt64/int64(time.Second)) {
		f = float64(math.MaxInt64 / int64(time.Second))
	}
	return time.Duration(f * float64(time.Second)), nil
}

// The kinds of data.
const (
	dataASCII = iota
	dataBinary
	dataRaw
	dataURLEncode
	dataJSON
)

// addData adds the data of an option of the kind kind to the body.
func (p *parser) addData(v string, kind int) error {
	var b []byte
	switch kind {
	case dataRaw:
		b = []byte(v)
	case dataURLEncode:
		var err error
		if b, err = p.urlEncodeArg(v); err != nil {
			return err
		}
	default:
		if name, ok := strings.CutPrefix(v, "@"); ok {
			var err error
			if b, err = p.readData(name); err != nil {
				return err
			}
			if kind == dataASCII {
				b = bytes.ReplaceAll(b, []byte("\r"), nil)
				b = bytes.ReplaceAll(b, []byte("\n"), nil)
			}
		} else {
			b = []byte(v)
		}
	}
	c := p.c
	if c.dataSet && !(kind == dataJSON && c.jsonSet) {
		c.data = append(c.data, '&')
	}
	c.data = append(c.data, b...)
	c.dataSet = true
	if kind == dataJSON {
		c.jsonSet = true
	}
	return nil
}

// readData reads the file of an argument @FILE of data, or the standard
// input for -.
func (p *parser) readData(name string) ([]byte, error) {
	b, err := p.readFile(name)
	if err != nil {
		return nil, &argError{status: 26, text: "error encountered when reading a file", before: p.loud("Failed to open " + name)}
	}
	return b, nil
}

// urlEncodeArg encodes the argument of --data-urlencode and --url-query:
// CONTENT, =CONTENT, NAME=CONTENT, @FILE or NAME@FILE.
func (p *parser) urlEncodeArg(v string) ([]byte, error) {
	eq := strings.IndexByte(v, '=')
	at := strings.IndexByte(v, '@')
	var name, content string
	switch {
	case eq >= 0 && (at < 0 || eq < at):
		name, content = v[:eq], v[eq+1:]
	case at >= 0:
		b, err := p.readData(v[at+1:])
		if err != nil {
			return nil, err
		}
		name, content = v[:at], string(b)
	default:
		content = v
	}
	enc := escapeForm(content)
	if name != "" {
		return []byte(name + "=" + enc), nil
	}
	return []byte(enc), nil
}

// escapeForm encodes s as curl encodes the data of --data-urlencode: each
// byte but a letter, a digit and -._~ becomes %XX, and a space becomes +.
func escapeForm(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9', c == '-', c == '.', c == '_', c == '~':
			b.WriteByte(c)
		case c == ' ':
			b.WriteByte('+')
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// loud returns the line line of a fault of an option, or nothing after
// -s, which hides it.
func (p *parser) loud(line string) []string {
	if p.c.silent && !p.c.showError {
		return nil
	}
	return []string{line}
}

// readFile reads the file name, or the standard input for -.
func (p *parser) readFile(name string) ([]byte, error) {
	if name == "-" {
		if p.stdinUsed {
			return nil, nil
		}
		p.stdinUsed = true
		return io.ReadAll(p.inv.Stdin)
	}
	f, err := p.inv.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// errStop ends the parse after --help or --version.
var errStop = errors.New("stop")
