package curl

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// version is the release of curl that the applet follows, as -w and the
// header User-Agent give it.
const version = "8.24.0"

// headerField is one line of the headers of a response.
type headerField struct {
	name, value string
}

// result is what one transfer gave, for -w and for the exit status.
type result struct {
	code   int
	errmsg string

	url       string
	input     *target
	effective *target
	urlnum    int

	httpCode    int
	httpConnect int
	httpVersion string
	contentType *string
	headers     []headerField
	redirectURL *string
	referer     *string
	filename    *string
	method      string
	proxyUsed   bool
	// browser is true for a transfer through a browser, which does not
	// tell the hiddenVariables.
	browser bool

	numRedirects, numConnects, numRetries int

	sizeDownload, sizeHeader, sizeRequest int64
	sizeUpload, sizeDelivered             int64
	localIP, remoteIP                     string
	localPort, remotePort                 int
	sslVerify                             int
	tNamelookup, tConnect, tAppconnect    time.Duration
	tPretransfer, tStarttransfer, tTotal  time.Duration
	tRedirect                             time.Duration
}

// The variables of -w and of %{json}, in the order of %{json}, which is
// the order of their names. curl_version comes last.
var jsonKeys = []string{
	"certs", "conn_id", "content_type", "errormsg", "exitcode",
	"filename_effective", "ftp_entry_path", "http_code", "http_connect",
	"http_version", "local_ip", "local_port", "method", "num_certs",
	"num_connects", "num_headers", "num_redirects", "num_retries",
	"proxy_ssl_verify_result", "proxy_used", "redirect_url", "referer",
	"remote_ip", "remote_port", "response_code", "scheme",
	"size_delivered", "size_download", "size_header", "size_request",
	"size_upload", "speed_download", "speed_upload", "ssl_verify_result",
	"time_appconnect", "time_connect", "time_namelookup",
	"time_posttransfer", "time_pretransfer", "time_queue",
	"time_redirect", "time_starttransfer", "time_total", "tls_earlydata",
	"url", "url.fragment", "url.host", "url.options", "url.password",
	"url.path", "url.port", "url.query", "url.scheme", "url.user",
	"url.zoneid", "url_effective", "urle.fragment", "urle.host",
	"urle.options", "urle.password", "urle.path", "urle.port",
	"urle.query", "urle.scheme", "urle.user", "urle.zoneid", "urlnum",
	"xfer_id", "curl_version",
}

// The kinds of the value of a variable.
const (
	valNull = iota
	valString
	valInt
	valTime
)

// value is the value of a variable of -w.
type value struct {
	kind int
	s    string
	n    int64
	d    time.Duration
}

func str(s string) value { return value{kind: valString, s: s} }

func strp(s *string) value {
	if s == nil {
		return value{}
	}
	return str(*s)
}

func num(n int64) value { return value{kind: valInt, n: n} }

func dur(d time.Duration) value { return value{kind: valTime, d: d} }

// text returns the value as -w writes it.
func (v value) text() string {
	switch v.kind {
	case valString:
		return v.s
	case valInt:
		return strconv.FormatInt(v.n, 10)
	case valTime:
		return fmt.Sprintf("%.6f", v.d.Seconds())
	}
	return ""
}

// json returns the value as %{json} writes it.
func (v value) json() string {
	switch v.kind {
	case valString:
		return jsonString(v.s)
	case valInt:
		return strconv.FormatInt(v.n, 10)
	case valTime:
		return fmt.Sprintf("%.6f", v.d.Seconds())
	}
	return "null"
}

// urlPart returns the part part of the URL t, for url.* and urle.*.
func urlPart(t *target, part string) value {
	if t == nil {
		return value{}
	}
	opt := func(s string, ok bool) value {
		if !ok {
			return value{}
		}
		return str(s)
	}
	switch part {
	case "fragment":
		return opt(t.frag, t.hasFrag)
	case "host":
		return str(t.host)
	case "password":
		return opt(t.password, t.hasPass)
	case "path":
		return str(t.path)
	case "port":
		return str(t.portNum())
	case "query":
		return opt(t.query, t.hasQuery)
	case "scheme":
		return str(t.scheme)
	case "user":
		return opt(t.user, t.hasUser)
	}
	return value{}
}

// variable returns the value of the variable name, and false for a name
// that -w does not know. A variable that the browser does not tell has no
// value, which %{json} writes as null.
func (r *result) variable(name string) (value, bool) {
	if r.browser && hiddenVariables[name] {
		return value{}, true
	}
	if part, ok := strings.CutPrefix(name, "url."); ok {
		return urlPart(r.input, part), true
	}
	if part, ok := strings.CutPrefix(name, "urle."); ok {
		return urlPart(r.effective, part), true
	}
	speed := func(n int64) value {
		s := r.tTotal.Seconds()
		if s <= 0 {
			return num(0)
		}
		return num(int64(float64(n) / s))
	}
	switch name {
	case "certs", "ftp_entry_path":
		if name == "certs" {
			return str(""), true
		}
		return value{}, true
	case "conn_id", "xfer_id", "num_certs", "proxy_ssl_verify_result", "tls_earlydata":
		return num(0), true
	case "content_type":
		return strp(r.contentType), true
	case "errormsg":
		if r.code == 0 {
			return value{}, true
		}
		return str(r.errmsg), true
	case "exitcode":
		return num(int64(r.code)), true
	case "filename_effective":
		return strp(r.filename), true
	case "http_code", "response_code":
		return num(int64(r.httpCode)), true
	case "http_connect":
		return num(int64(r.httpConnect)), true
	case "http_version":
		if r.httpVersion == "" {
			return str("0"), true
		}
		return str(r.httpVersion), true
	case "local_ip":
		return str(r.localIP), true
	case "local_port":
		if r.localIP == "" {
			return num(-1), true
		}
		return num(int64(r.localPort)), true
	case "method":
		return str(r.method), true
	case "num_connects":
		return num(int64(r.numConnects)), true
	case "num_headers":
		return num(int64(len(r.headers))), true
	case "num_redirects":
		return num(int64(r.numRedirects)), true
	case "num_retries":
		return num(int64(r.numRetries)), true
	case "proxy_used":
		if r.proxyUsed {
			return num(1), true
		}
		return num(0), true
	case "redirect_url":
		return strp(r.redirectURL), true
	case "referer":
		return strp(r.referer), true
	case "remote_ip":
		return str(r.remoteIP), true
	case "remote_port":
		if r.remoteIP == "" {
			return num(-1), true
		}
		return num(int64(r.remotePort)), true
	case "scheme":
		if r.effective != nil {
			return str(r.effective.scheme), true
		}
		if r.input != nil {
			return str(r.input.scheme), true
		}
		return value{}, true
	case "size_delivered":
		return num(r.sizeDelivered), true
	case "size_download":
		return num(r.sizeDownload), true
	case "size_header":
		return num(r.sizeHeader), true
	case "size_request":
		return num(r.sizeRequest), true
	case "size_upload":
		return num(r.sizeUpload), true
	case "speed_download":
		return speed(r.sizeDownload), true
	case "speed_upload":
		return speed(r.sizeUpload), true
	case "ssl_verify_result":
		return num(int64(r.sslVerify)), true
	case "time_appconnect":
		return dur(r.tAppconnect), true
	case "time_connect":
		return dur(r.tConnect), true
	case "time_namelookup":
		return dur(r.tNamelookup), true
	case "time_posttransfer", "time_pretransfer":
		return dur(r.tPretransfer), true
	case "time_queue":
		return dur(0), true
	case "time_redirect":
		return dur(r.tRedirect), true
	case "time_starttransfer":
		return dur(r.tStarttransfer), true
	case "time_total":
		return dur(r.tTotal), true
	case "url":
		return str(r.url), true
	case "url_effective":
		if r.effective == nil {
			return str(r.url), true
		}
		return str(r.effective.public()), true
	case "urlnum":
		return num(int64(r.urlnum)), true
	case "curl_version":
		return str("libcurl/" + version), true
	}
	return value{}, false
}

// writeOut writes the format format of -w for the result r. It writes to
// out, and to errOut after %{stderr}. It writes a message for each
// variable that it does not know to warn.
func writeOut(format string, r *result, out, errOut, warn io.Writer) {
	var b strings.Builder
	w := out
	flush := func() {
		if b.Len() > 0 {
			_, _ = io.WriteString(w, b.String())
			b.Reset()
		}
	}
	for i := 0; i < len(format); i++ {
		c := format[i]
		switch {
		case c == '%' && i+1 < len(format) && format[i+1] == '%':
			b.WriteByte('%')
			i++
		case c == '%' && strings.HasPrefix(format[i+1:], "{"):
			end := strings.IndexByte(format[i+2:], '}')
			if end < 0 {
				// curl writes the %{ as it is, and goes on after it
				b.WriteString("%{")
				i++
				continue
			}
			name := format[i+2 : i+2+end]
			i += 2 + end
			switch name {
			case "stdout":
				flush()
				w = out
			case "stderr":
				flush()
				w = errOut
			case "onerror":
				if r.code == 0 {
					flush()
					return
				}
			case "json":
				b.WriteString(r.json())
			case "header_json":
				b.WriteString(headerJSON(r.headers))
			default:
				v, ok := r.variable(name)
				if !ok {
					fmt.Fprintf(warn, "curl: unknown --write-out variable: '%s'\n", name)
					continue
				}
				if name == "http_code" || name == "response_code" || name == "http_connect" {
					fmt.Fprintf(&b, "%03d", v.n)
					continue
				}
				b.WriteString(v.text())
			}
		case c == '%' && strings.HasPrefix(format[i+1:], "header{"):
			end := strings.IndexByte(format[i+8:], '}')
			if end < 0 {
				b.WriteString(format[i:])
				i = len(format)
				continue
			}
			name := format[i+8 : i+8+end]
			i += 8 + end
			for _, h := range r.headers {
				if strings.EqualFold(h.name, name) {
					b.WriteString(h.value)
					break
				}
			}
		case c == '\\' && i+1 < len(format):
			switch format[i+1] {
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			default:
				b.WriteByte(c)
				b.WriteByte(format[i+1])
			}
			i++
		default:
			b.WriteByte(c)
		}
	}
	flush()
}

// json returns the variables of r as %{json} gives them.
func (r *result) json() string {
	var b strings.Builder
	b.WriteByte('{')
	for i, k := range jsonKeys {
		if i > 0 {
			b.WriteByte(',')
		}
		v, _ := r.variable(k)
		b.WriteString(jsonString(k))
		b.WriteByte(':')
		b.WriteString(v.json())
	}
	b.WriteByte('}')
	return b.String()
}

// headerJSON returns the headers h as %{header_json} gives them: each
// name in lower case, in the order of its first line, with its values.
func headerJSON(h []headerField) string {
	var names []string
	values := make(map[string][]string)
	for _, f := range h {
		n := strings.ToLower(f.name)
		if _, ok := values[n]; !ok {
			names = append(names, n)
		}
		values[n] = append(values[n], f.value)
	}
	var b strings.Builder
	b.WriteByte('{')
	for i, n := range names {
		if i > 0 {
			b.WriteString(",\n")
		}
		b.WriteString(jsonString(n))
		b.WriteString(":[")
		for j, v := range values[n] {
			if j > 0 {
				b.WriteByte(',')
			}
			b.WriteString(jsonString(v))
		}
		b.WriteByte(']')
	}
	b.WriteString("\n}")
	return b.String()
}

// jsonString returns s as a string of JSON, as curl writes it.
func jsonString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if c < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, c)
			} else {
				b.WriteByte(c)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}
