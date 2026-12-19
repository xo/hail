package curl

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"path"
	"strings"
)

// formPart is one part of -F.
type formPart struct {
	name string
	// value is the text of the part, or the name of its file.
	value string
	// file is true for @FILE, which sends the file as a file.
	file bool
	// content is true for <FILE, which sends the content of the file as
	// the value.
	content     bool
	contentType string
	filename    string
	hasFilename bool
}

// addForm adds the part v of -F, or of --form-string when literal is true.
func (p *parser) addForm(v string, literal bool) error {
	name, rest, ok := strings.Cut(v, "=")
	if !ok {
		return &argError{status: 2, text: "is badly used here", before: []string{"Illegally formatted input field"}}
	}
	fp := formPart{name: name}
	if literal {
		fp.value = rest
		p.c.form = append(p.c.form, fp)
		return nil
	}
	switch {
	case strings.HasPrefix(rest, "@"):
		fp.file = true
		rest = rest[1:]
	case strings.HasPrefix(rest, "<"):
		fp.content = true
		rest = rest[1:]
	}
	val, mods := formValue(rest)
	fp.value = val
	for _, m := range mods {
		k, mv, _ := strings.Cut(m, "=")
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "type":
			fp.contentType = strings.TrimSpace(mv)
		case "filename":
			fp.filename, fp.hasFilename = unquote(strings.TrimSpace(mv)), true
		}
	}
	if fp.file || fp.content {
		if fp.value != "-" {
			if _, err := p.inv.Stat(fp.value); err != nil {
				return &argError{status: 26, text: "error encountered when reading a file"}
			}
		}
	}
	p.c.form = append(p.c.form, fp)
	return nil
}

// formValue splits the value of a part of -F from its modifiers after ;,
// such as ;type=text/plain. A value in double quotes can hold ;.
func formValue(s string) (string, []string) {
	var val string
	if strings.HasPrefix(s, `"`) {
		var b strings.Builder
		i := 1
		for ; i < len(s) && s[i] != '"'; i++ {
			if s[i] == '\\' && i+1 < len(s) {
				i++
			}
			b.WriteByte(s[i])
		}
		val = b.String()
		s = s[min(i+1, len(s)):]
	} else {
		i := strings.IndexByte(s, ';')
		if i < 0 {
			return s, nil
		}
		val, s = s[:i], s[i:]
	}
	var mods []string
	for _, m := range strings.Split(s, ";") {
		if strings.TrimSpace(m) != "" {
			mods = append(mods, m)
		}
	}
	return val, mods
}

// unquote removes the double quotes around s.
func unquote(s string) string {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return s[1 : len(s)-1]
	}
	return s
}

// mimeTypes holds the types that curl gives a file of -F by its suffix.
var mimeTypes = map[string]string{
	".gif":  "image/gif",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".png":  "image/png",
	".svg":  "image/svg+xml",
	".txt":  "text/plain",
	".htm":  "text/html",
	".html": "text/html",
	".pdf":  "application/pdf",
	".xml":  "application/xml",
}

// boundary returns a new boundary of a multipart body, as curl makes it:
// 24 dashes and 22 letters and digits.
func boundary() string {
	const chars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	var r [22]byte
	_, _ = rand.Read(r[:])
	for i := range r {
		r[i] = chars[int(r[i])%len(chars)]
	}
	return strings.Repeat("-", 24) + string(r[:])
}

// multipartBody returns the body of the parts parts with the boundary b.
// read reads a file of a part.
func multipartBody(parts []formPart, b string, read func(string) ([]byte, error)) ([]byte, error) {
	var buf bytes.Buffer
	for _, fp := range parts {
		fmt.Fprintf(&buf, "--%s\r\n", b)
		data := []byte(fp.value)
		filename, hasName := fp.filename, fp.hasFilename
		ctype := fp.contentType
		if fp.file || fp.content {
			var err error
			if data, err = read(fp.value); err != nil {
				return nil, err
			}
		}
		if fp.file && !hasName {
			filename, hasName = path.Base(strings.ReplaceAll(fp.value, `\`, "/")), true
			if fp.value == "-" {
				hasName = false
			}
		}
		if fp.file && ctype == "" {
			ctype = mimeTypes[strings.ToLower(path.Ext(fp.value))]
			if ctype == "" {
				ctype = "application/octet-stream"
			}
		}
		fmt.Fprintf(&buf, "Content-Disposition: form-data; name=\"%s\"", escapeQuote(fp.name))
		if hasName {
			fmt.Fprintf(&buf, "; filename=\"%s\"", escapeQuote(filename))
		}
		buf.WriteString("\r\n")
		if ctype != "" {
			fmt.Fprintf(&buf, "Content-Type: %s\r\n", ctype)
		}
		buf.WriteString("\r\n")
		buf.Write(data)
		buf.WriteString("\r\n")
	}
	fmt.Fprintf(&buf, "--%s--\r\n", b)
	return buf.Bytes(), nil
}

// escapeQuote escapes the double quotes of a name in a header, as curl
// does with %22.
func escapeQuote(s string) string {
	s = strings.ReplaceAll(s, `"`, "%22")
	s = strings.ReplaceAll(s, "\r", "%0D")
	return strings.ReplaceAll(s, "\n", "%0A")
}
