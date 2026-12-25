package wget

import (
	"bufio"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// header is a field of a request or a response, in the order of the
// message.
type header struct {
	name, value string
}

// headers is the head of a message, in order.
type headers []header

// get returns the value of the first field named name, without regard to
// case.
func (h headers) get(name string) string {
	for _, f := range h {
		if strings.EqualFold(f.name, name) {
			return f.value
		}
	}
	return ""
}

// set replaces the value of the first field named name, or adds the field
// at the end.
func (h *headers) set(name, value string) {
	for i, f := range *h {
		if strings.EqualFold(f.name, name) {
			(*h)[i].value = value
			return
		}
	}
	*h = append(*h, header{name, value})
}

// del removes every field named name.
func (h *headers) del(name string) {
	out := (*h)[:0]
	for _, f := range *h {
		if !strings.EqualFold(f.name, name) {
			out = append(out, f)
		}
	}
	*h = out
}

// basicAuth returns the value of the header Authorization for user and
// pass.
func basicAuth(user, pass string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
}

// request is a request of HTTP.
type request struct {
	method string
	// target is the path, or the whole URL for a proxy.
	target string
	head   headers
	body   []byte
}

// write writes the request to w, as wget writes it.
func (r *request) write(w io.Writer) error {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s HTTP/1.1\r\n", r.method, r.target)
	for _, f := range r.head {
		fmt.Fprintf(&b, "%s: %s\r\n", f.name, f.value)
	}
	b.WriteString("\r\n")
	if _, err := io.WriteString(w, b.String()); err != nil {
		return err
	}
	if len(r.body) > 0 {
		if _, err := w.Write(r.body); err != nil {
			return err
		}
	}
	return nil
}

// response is the head of a response of HTTP, and its body.
type response struct {
	proto  string
	code   int
	reason string
	// lines holds the status line and the fields as the server sent
	// them, for -S.
	lines []string
	head  headers
	body  io.Reader
	// length is the value of Content-Length, or -1.
	length int64
}

// errNoData is the error of a server that closed the connection before it
// sent a byte.
var errNoData = errors.New("no data received")

// errMalformed is the error of a status line that is not HTTP.
var errMalformed = errors.New("malformed status line")

// readResponse reads the head of a response from br. head is true for the
// answer to HEAD, which has no body.
func readResponse(br *bufio.Reader, head bool) (*response, error) {
	for {
		r, err := readHead(br)
		if err != nil {
			return nil, err
		}
		// A response of 1xx comes before the real response, except 101.
		if r.code >= 100 && r.code < 200 && r.code != 101 {
			continue
		}
		r.length = -1
		if v := r.head.get("Content-Length"); v != "" {
			if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && n >= 0 {
				r.length = n
			}
		}
		switch {
		case head, r.code == 204, r.code == 304:
			r.body = strings.NewReader("")
		case strings.Contains(strings.ToLower(r.head.get("Transfer-Encoding")), "chunked"):
			r.body = &chunked{r: br}
			r.length = -1
		case r.length >= 0:
			r.body = io.LimitReader(br, r.length)
		default:
			r.body = br
		}
		return r, nil
	}
}

// maxHead is the most bytes that the head of a response has, as in wget.
const maxHead = 65536

// errLongHead is the error of a head that is longer than maxHead. It has
// the text of the error that wget gives.
var errLongHead = errors.New("Cannot allocate memory")

// readLine reads a line of at most *left bytes from br, and takes them from
// *left.
func readLine(br *bufio.Reader, left *int) (string, error) {
	var line []byte
	for {
		part, err := br.ReadSlice('\n')
		if *left -= len(part); *left < 0 {
			return "", errLongHead
		}
		line = append(line, part...)
		if !errors.Is(err, bufio.ErrBufferFull) {
			return string(line), err
		}
	}
}

// readHead reads the status line and the fields of a response.
func readHead(br *bufio.Reader) (*response, error) {
	left := maxHead
	r := &response{}
	first := true
	for {
		line, err := readLine(br, &left)
		if err != nil {
			if first && line == "" && errors.Is(err, io.EOF) {
				return nil, errNoData
			}
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if first {
			first = false
			proto, rest, _ := strings.Cut(line, " ")
			code, reason, _ := strings.Cut(rest, " ")
			n, err := strconv.Atoi(code)
			if !strings.HasPrefix(proto, "HTTP/") || err != nil || len(code) != 3 {
				return nil, errMalformed
			}
			r.proto, r.code, r.reason = proto, n, reason
			r.lines = append(r.lines, line)
			continue
		}
		if line == "" {
			return r, nil
		}
		r.lines = append(r.lines, line)
		if (line[0] == ' ' || line[0] == '\t') && len(r.head) > 0 {
			r.head[len(r.head)-1].value += " " + strings.TrimSpace(line)
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		r.head = append(r.head, header{strings.TrimSpace(name), strings.TrimSpace(value)})
	}
}

// chunked reads a body in the chunked coding of HTTP/1.1.
type chunked struct {
	r    *bufio.Reader
	left int64
	done bool
}

func (c *chunked) Read(p []byte) (int, error) {
	if c.done {
		return 0, io.EOF
	}
	left := maxHead
	if c.left == 0 {
		line, err := readLine(c.r, &left)
		if err != nil {
			return 0, io.ErrUnexpectedEOF
		}
		size, _, _ := strings.Cut(strings.TrimSpace(line), ";")
		n, err := strconv.ParseInt(strings.TrimSpace(size), 16, 64)
		if err != nil || n < 0 {
			return 0, errors.New("malformed chunk")
		}
		if n == 0 {
			// the trailer ends with an empty line
			for {
				line, err := readLine(c.r, &left)
				if err != nil || strings.TrimRight(line, "\r\n") == "" {
					break
				}
			}
			c.done = true
			return 0, io.EOF
		}
		c.left = n
	}
	if int64(len(p)) > c.left {
		p = p[:c.left]
	}
	n, err := c.r.Read(p)
	c.left -= int64(n)
	if c.left == 0 && err == nil {
		// the CRLF after the data of a chunk
		if _, err := readLine(c.r, &left); err != nil {
			return n, io.ErrUnexpectedEOF
		}
	}
	if errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

// contentStart returns the first byte of the part that the header
// Content-Range v names, or 0 when v is not such a header.
func contentStart(v string) int64 {
	v, ok := strings.CutPrefix(v, "bytes")
	if !ok {
		return 0
	}
	first, rest, ok := strings.Cut(strings.TrimLeft(strings.TrimPrefix(v, ":"), " \t"), "-")
	last, size, ok2 := strings.Cut(rest, "/")
	if !ok || !ok2 {
		return 0
	}
	a, err := strconv.ParseInt(first, 10, 64)
	b, err2 := strconv.ParseInt(last, 10, 64)
	n, err3 := strconv.ParseInt(size, 10, 64)
	if size == "*" {
		n, err3 = b, nil
	}
	if err != nil || err2 != nil || err3 != nil || a < 0 || b < a || n < 0 {
		return 0
	}
	return a
}

// parseDisposition reads the value of the header Content-Disposition into
// its type and its parameters. A parameter in the extended form of
// RFC 5987, such as filename*, wins over the plain one.
func parseDisposition(v string) (string, map[string]string, error) {
	kind, rest, _ := strings.Cut(v, ";")
	params := make(map[string]string)
	ext := make(map[string]string)
	for rest != "" {
		rest = strings.TrimLeft(rest, " \t;")
		if rest == "" {
			break
		}
		name, after, ok := strings.Cut(rest, "=")
		if !ok {
			break
		}
		name = strings.ToLower(strings.TrimSpace(name))
		after = strings.TrimLeft(after, " \t")
		var val string
		if strings.HasPrefix(after, "\"") {
			var b strings.Builder
			i := 1
			for ; i < len(after) && after[i] != '"'; i++ {
				if after[i] == '\\' && i+1 < len(after) {
					i++
				}
				b.WriteByte(after[i])
			}
			val, rest = b.String(), after[min(i+1, len(after)):]
		} else {
			end := strings.IndexByte(after, ';')
			if end < 0 {
				end = len(after)
			}
			val, rest = strings.TrimSpace(after[:end]), after[end:]
		}
		if base, ok := strings.CutSuffix(name, "*"); ok {
			if _, enc, ok := strings.Cut(val, "''"); ok {
				if u, err := url.PathUnescape(enc); err == nil {
					ext[base] = u
				}
			}
			continue
		}
		params[name] = val
	}
	for k, v := range ext {
		params[k] = v
	}
	return strings.ToLower(strings.TrimSpace(kind)), params, nil
}

// lastModified reads the header Last-Modified.
func lastModified(v string) (time.Time, bool) {
	for _, layout := range []string{time.RFC1123, time.RFC850, time.ANSIC} {
		if t, err := time.ParseInLocation(layout, v, time.UTC); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
