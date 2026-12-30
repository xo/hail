package parallel

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// maxName is the longest name of a file on the systems of hail.
const maxName = 255

// makeDirs makes the folder dir and those above it.
func makeDirs(inv *applet.Invocation, dir string) error {
	if dir == "" || dir == "." {
		return nil
	}
	if fi, err := inv.Stat(dir); err == nil && fi.IsDir() {
		return nil
	}
	if up := dirname(dir); up != dir {
		if err := makeDirs(inv, up); err != nil {
			return err
		}
	}
	fsys, name, err := inv.Resolve(dir)
	if err == nil {
		err = vfs.Mkdir(fsys, name, 0o777&^inv.Umask)
	}
	if err != nil && !isExist(err) {
		return fmt.Errorf("making the directory %q: %w", dir, plainError{err})
	}
	return nil
}

// isExist reports whether err says that a file exists.
func isExist(err error) bool {
	return errors.Is(err, fs.ErrExist)
}

// resultName writes the argument s as the name of a folder of --results. The
// value cannot name another folder.
func resultName(s string) string {
	switch s {
	case "":
		return "+m"
	case ".":
		return "+_"
	case "..":
		return "+__"
	}
	s = strings.NewReplacer("+", "++", "/", "+z", "\x00", "+0").Replace(s)
	return cutText(s, maxName)
}

// resultPath returns the names of the files of the job j for --results.
func (p *run) resultPath(j *job) (out, errw, seq string, err error) {
	if p.results.found {
		name, err := p.rep.render(p.results, &row{args: j.args, seq: j.seq, slot: j.slot})
		if err != nil {
			return "", "", "", err
		}
		if dir, ok := strings.CutSuffix(name, "/"); ok {
			return dir + "/stdout", dir + "/stderr", dir + "/seq", nil
		}
		return name, name + ".err", name + ".seq", nil
	}
	dir := strings.TrimRight(p.o.results, "/")
	if dir == "" {
		dir = "/."
	}
	for i, a := range j.args {
		c := j.columns[i]
		name := strconv.Itoa(c)
		if c <= len(p.feedNames) && p.feedNames[c-1] != "" {
			name = resultName(p.feedNames[c-1])
		}
		dir += "/" + name + "/" + resultName(a)
	}
	return dir + "/stdout", dir + "/stderr", dir + "/seq", nil
}

// openResults makes the files of --results for the job j.
func (p *run) openResults(j *job) error {
	if err := makeDirs(p.inv, dirname(j.files[0])); err != nil {
		return err
	}
	var err error
	if j.out, err = p.fileCapture(j.files[0]); err != nil {
		return err
	}
	if j.err, err = p.fileCapture(j.files[1]); err != nil {
		return err
	}
	c, err := p.fileCapture(j.files[2])
	if err != nil {
		return err
	}
	_, err = io.WriteString(c.file, strconv.Itoa(j.seq))
	c.remove()
	return err
}

// tableKind is the format of a file of --results that holds every job.
type tableKind byte

// The formats of tables.
const (
	tableCSV tableKind = iota
	tableTSV
	tableJSON
)

// table is a file of --results that holds every job.
type table struct {
	kind tableKind
	// w is the file, or nil for the standard output.
	w     io.WriteCloser
	names []string
	begun bool
}

// openTable returns the table of --results, or nil when its value names no
// table.
func (p *run) openTable() (*table, error) {
	name := p.o.results
	t := &table{names: p.feedNames}
	switch {
	case strings.HasSuffix(name, ".csv"):
		t.kind = tableCSV
	case strings.HasSuffix(name, ".tsv"):
		t.kind = tableTSV
	case strings.HasSuffix(name, ".json"):
		t.kind = tableJSON
	default:
		return nil, nil
	}
	if strings.HasPrefix(name, "-.") {
		return t, nil
	}
	f, err := p.inv.OpenFile(name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o666)
	if err != nil {
		return nil, cannotOpen(name, err)
	}
	t.w = f
	return t, nil
}

// write writes the line of the job j. stdout is the standard output.
func (t *table) write(stdout io.Writer, j *job, o *options) error {
	w := stdout
	if t.w != nil {
		w = t.w
	}
	code, sig := j.status()
	line := decor{}
	if o.tag {
		line.prefix = j.tag + "\t"
	}
	var head bytes.Buffer
	if o.verbose > 0 {
		head.WriteString(line.wrap(j.cmd + "\n"))
	}
	start := fmt.Sprintf("%.3f", seconds(j.start.UnixNano()))
	took := fmt.Sprintf("%.3f", j.end.Sub(j.start).Seconds())
	if t.kind == tableJSON {
		var b bytes.Buffer
		fmt.Fprintf(&b, `{ "Seq": %d, "Host": ":", "Starttime": %s, "JobRuntime": %s, "Send": %d, "Receive": %d, "Exitval": %d, "Signal": %d, "Command": `,
			j.seq, start, took, j.sent, j.received, code, sig)
		writeJSON(&b, []byte(j.cmd))
		b.WriteString(`, "V": [ `)
		for i, a := range j.args {
			if i > 0 {
				b.WriteByte(',')
			}
			writeJSON(&b, []byte(a))
		}
		b.WriteString(` ], "Stdout": "`)
		if _, err := w.Write(b.Bytes()); err != nil {
			return err
		}
		jw := &jsonWriter{w: w}
		if _, err := jw.Write(head.Bytes()); err != nil {
			return err
		}
		if err := t.outputs(jw, line, j.out); err != nil {
			return err
		}
		jw.end()
		if _, err := io.WriteString(w, `", "Stderr": "`); err != nil {
			return err
		}
		jw = &jsonWriter{w: w}
		if err := t.outputs(jw, line, j.err); err != nil {
			return err
		}
		jw.end()
		_, err := io.WriteString(w, "\" }\n")
		return err
	}
	sep := ","
	if t.kind == tableTSV {
		sep = "\t"
	}
	var b bytes.Buffer
	if !t.begun {
		t.begun = true
		b.WriteString(strings.Join([]string{"Seq", "Host", "Starttime", "JobRuntime", "Send", "Receive", "Exitval", "Signal", "Command"}, sep))
		for i := range j.args {
			name := "V" + strconv.Itoa(i+1)
			if i < len(t.names) && t.names[i] != "" {
				name = t.names[i]
			}
			b.WriteString(sep + quoteCSV(name, sep))
		}
		b.WriteString(sep + "Stdout" + sep + "Stderr\n")
	}
	fmt.Fprint(&b, strings.Join([]string{
		strconv.Itoa(j.seq), ":", start, took, strconv.FormatInt(j.sent, 10), strconv.FormatInt(j.received, 10),
		strconv.Itoa(code), strconv.Itoa(sig), quoteCSV(j.cmd, sep),
	}, sep))
	for _, a := range j.args {
		b.WriteString(sep + quoteCSV(a, sep))
	}
	b.WriteString(sep)
	if _, err := w.Write(b.Bytes()); err != nil {
		return err
	}
	for i, c := range []*capture{j.out, j.err} {
		if i > 0 {
			if _, err := io.WriteString(w, sep); err != nil {
				return err
			}
			head.Reset()
		}
		if (c == nil || c.size == 0) && head.Len() == 0 {
			continue
		}
		if _, err := io.WriteString(w, `"`); err != nil {
			return err
		}
		q := csvWriter{w}
		if _, err := q.Write(head.Bytes()); err != nil {
			return err
		}
		if err := t.outputs(q, line, c); err != nil {
			return err
		}
		if _, err := io.WriteString(w, `"`); err != nil {
			return err
		}
	}
	_, err := io.WriteString(w, "\n")
	return err
}

// outputs writes the output c with the decoration line to w.
func (t *table) outputs(w io.Writer, line decor, c *capture) error {
	if c == nil {
		return nil
	}
	return c.writeTo(line.writer(w))
}

// quoteCSV returns s as a field of a CSV file.
func quoteCSV(s, sep string) string {
	if !strings.ContainsAny(s, "\"\r\n \t"+sep) {
		return s
	}
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

// csvWriter doubles the quotes of what goes to w.
type csvWriter struct {
	w io.Writer
}

// Write satisfies io.Writer.
func (c csvWriter) Write(b []byte) (int, error) {
	if _, err := c.w.Write(bytes.ReplaceAll(b, []byte(`"`), []byte(`""`))); err != nil {
		return 0, err
	}
	return len(b), nil
}

// writeJSON writes s as a string of JSON.
func writeJSON(b *bytes.Buffer, s []byte) {
	b.WriteByte('"')
	w := &jsonWriter{w: b}
	_, _ = w.Write(s)
	w.end()
	b.WriteByte('"')
}

// jsonWriter writes the inside of a string of JSON to w.
type jsonWriter struct {
	w io.Writer
	// part holds the start of a character that the last write cut.
	part []byte
}

// Write satisfies io.Writer.
func (j *jsonWriter) Write(b []byte) (int, error) {
	all := append(j.part, b...)
	j.part = nil
	var out bytes.Buffer
	for len(all) > 0 {
		r, n := utf8.DecodeRune(all)
		if r == utf8.RuneError && n == 1 {
			if !utf8.FullRune(all) {
				j.part = append([]byte{}, all...)
				break
			}
			out.WriteString(`\ufffd`)
			all = all[1:]
			continue
		}
		switch {
		case r == '"' || r == '\\':
			out.WriteByte('\\')
			out.WriteByte(byte(r))
		case r < ' ' || r == 0x7f:
			fmt.Fprintf(&out, `\u%04x`, r)
		default:
			out.Write(all[:n])
		}
		all = all[n:]
	}
	if _, err := j.w.Write(out.Bytes()); err != nil {
		return 0, err
	}
	return len(b), nil
}

// end writes a character that the last write cut.
func (j *jsonWriter) end() {
	if len(j.part) > 0 {
		_, _ = io.WriteString(j.w, `\ufffd`)
	}
}
