package rar

import (
	"strings"
	"unicode/utf16"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// logFile is a file of -log, which gets the names of the archives or of the
// files.
type logFile struct {
	name string
	// files is true for the names of the files, and false for those of the
	// archives.
	files bool
	// after keeps the text that the file has.
	after bool
	// wide writes UTF-16 with the low byte first, and no mark.
	wide bool
}

// setLog reads the letters and the name of -log. As in RAR 7.30, the last of
// the letters a and f holds.
func (o *options) setLog(s string) bool {
	letters, name, ok := strings.Cut(s, "=")
	if !ok {
		name = "rarinfo.log"
	}
	l := &logFile{name: name}
	for _, c := range strings.ToLower(letters) {
		switch c {
		case 'a':
			l.files = false
		case 'f':
			l.files = true
		case 'p':
			l.after = true
		case 'u':
			l.wide = true
		default:
			return false
		}
	}
	o.logs = append(o.logs, l)
	return true
}

// logArchive writes the name of an archive to the files of -log.
func (p *program) logArchive(name string) error { return p.log(name, false) }

// logFile writes the name of a file to the files of -log.
func (p *program) logFile(name string) error { return p.log(strings.TrimSuffix(name, "/"), true) }

// logMember writes the name of a member of an archive to the files of -log,
// as -cl and -cu change it.
func (p *program) logMember(name string) error { return p.logFile(p.o.foldCase(name)) }

// log writes a name to the files of -log that take it. Two switches with the
// same name share the file. A file that the program cannot make ends it.
func (p *program) log(name string, files bool) error {
	for _, l := range p.o.logs {
		if l.files != files {
			continue
		}
		f := p.logs[l.name]
		if f == nil {
			flags := vfs.O_WRONLY | vfs.O_CREATE | vfs.O_APPEND
			if !l.after {
				flags |= vfs.O_TRUNC
			}
			var err error
			if f, err = p.inv.OpenFile(l.name, flags, 0o666&^p.inv.Umask); err != nil {
				p.fail(statusCreate, "Cannot create", l.name, err)
				return errAbort
			}
			if p.logs == nil {
				p.logs = map[string]vfs.File{}
			}
			p.logs[l.name] = f
		}
		b := []byte(name + "\n")
		if l.wide {
			b = utf16LE(name + "\n")
		}
		if _, err := f.Write(b); err != nil {
			p.fail(statusWrite, "Write error in the file", l.name, err)
			return errAbort
		}
	}
	return nil
}

// closeLogs closes the files of -log.
func (p *program) closeLogs() {
	for name, f := range p.logs {
		if err := f.Close(); err != nil {
			p.fail(statusWrite, "Write error in the file", name, applet.Unwrap(err))
		}
	}
	p.logs = nil
}

// utf16LE returns the text s in UTF-16 with the low byte first.
func utf16LE(s string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		b = append(b, byte(u), byte(u>>8))
	}
	return b
}
