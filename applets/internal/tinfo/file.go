package tinfo

import (
	"bytes"
	"slices"
	"strings"

	"github.com/xo/terminfo"
)

// File is a file of entries in the source form, or in the form of termcap.
type File struct {
	// Source decodes the entries. Entries holds them in the order of the file.
	Source  *terminfo.Source
	Entries []terminfo.SourceEntry
	// lines holds the text by line, each with its end.
	lines [][]byte
}

// NewFile returns the file with the text buf.
func NewFile(buf []byte) (*File, error) {
	source, err := terminfo.NewSource(buf)
	if err != nil {
		return nil, err //nolint:wrapcheck // the caller names the file
	}
	return &File{Source: source, Entries: slices.Collect(source.Entries()), lines: bytes.SplitAfter(buf, []byte("\n"))}, nil
}

// Aliases returns the names of an entry, without its description.
func Aliases(names []string) []string { return names[:max(1, len(names)-1)] }

// Header returns the line of the entry i that holds its names.
func (f *File) Header(i int) []byte { return f.lines[f.Entries[i].Line-1] }

// Text returns the lines of the entry i, without the comments and the empty
// lines after it.
func (f *File) Text(i int) [][]byte { return f.lines[f.Entries[i].Line-1 : f.end(i)] }

// end returns the number of the lines before the end of the entry i.
func (f *File) end(i int) int {
	end := len(f.lines)
	if i+1 < len(f.Entries) {
		end = f.Entries[i+1].Line - 1
	}
	for end > f.Entries[i].Line {
		line := f.lines[end-1]
		if !bytes.HasPrefix(line, []byte("#")) && len(bytes.TrimSpace(line)) > 0 {
			break
		}
		end--
	}
	return end
}

// Before returns the comments and the empty lines before the entry i. After
// the last entry, i is the number of the entries.
func (f *File) Before(i int) [][]byte {
	start, end := 0, len(f.lines)
	if i > 0 {
		start = f.end(i - 1)
	}
	if i < len(f.Entries) {
		end = f.Entries[i].Line - 1
	}
	return f.lines[start:end]
}

// Own returns the capabilities that the text of the entry i gives itself,
// without those of the entries that it uses.
func (f *File) Own(i int) (*terminfo.Terminfo, error) {
	source, err := terminfo.NewSource(bytes.Join(f.Text(i), nil))
	if err != nil {
		return nil, err //nolint:wrapcheck // the caller names the entry
	}
	source.Lookup = func(name string) (*terminfo.Terminfo, error) {
		return &terminfo.Terminfo{Names: []string{name, "an empty entry"}}, nil
	}
	for e := range source.Entries() {
		return source.DecodeEntry(e) //nolint:wrapcheck // the caller names the entry
	}
	return nil, terminfo.ErrInvalidNames
}

// Unknown returns the names of the extended capabilities of ti, in order.
func Unknown(ti *terminfo.Terminfo) []string {
	var list []string
	for _, names := range []map[int][]byte{ti.ExtBoolNames, ti.ExtNumNames, ti.ExtStringNames} {
		for _, name := range names {
			list = append(list, string(name))
		}
	}
	slices.SortFunc(list, strings.Compare)
	return list
}
