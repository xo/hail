package applettest

import (
	"encoding/base64"
	"fmt"
	"reflect"
	"unicode/utf8"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/printer"
	"github.com/goccy/go-yaml/token"
)

// A YAML string holds text. A byte that is not valid UTF-8, such as a byte
// of a gzip file, does not come back from YAML as it went in. The fields
// that end in 64 hold such bytes in base64. The readers decode them into
// the plain fields, so that a test sees the bytes, and [Goldens.Encode]
// moves bytes that YAML cannot hold into them before the recorder writes
// the answers.

// decode decodes the fields in base64 of the cases c.
func (c *Cases) decode() error {
	for i := range c.Cases {
		k := &c.Cases[i]
		if k.Stdin64 != "" {
			buf, err := base64.StdEncoding.DecodeString(k.Stdin64)
			if err != nil {
				return fmt.Errorf("case %q: stdin64: %w", k.Name, err)
			}
			k.Stdin, k.Stdin64 = string(buf), ""
		}
		if err := decodeFiles(k.Files); err != nil {
			return fmt.Errorf("case %q: %w", k.Name, err)
		}
	}
	return nil
}

// decode decodes the fields in base64 of the answers g.
func (g *Goldens) decode() error {
	for i := range g.Cases {
		a := &g.Cases[i]
		if a.Stdout64 != "" {
			buf, err := base64.StdEncoding.DecodeString(a.Stdout64)
			if err != nil {
				return fmt.Errorf("case %q: stdout64: %w", a.Name, err)
			}
			a.Stdout, a.Stdout64 = string(buf), ""
		}
		if a.Stderr64 != "" {
			buf, err := base64.StdEncoding.DecodeString(a.Stderr64)
			if err != nil {
				return fmt.Errorf("case %q: stderr64: %w", a.Name, err)
			}
			a.Stderr, a.Stderr64 = string(buf), ""
		}
		if err := decodeFiles(a.Files); err != nil {
			return fmt.Errorf("case %q: %w", a.Name, err)
		}
	}
	return nil
}

// decodeFiles decodes the data and the attributes in base64 of the files
// files.
func decodeFiles(files []File) error {
	for i := range files {
		f := &files[i]
		for j := range f.Xattrs {
			x := &f.Xattrs[j]
			if x.Value64 == "" {
				continue
			}
			buf, err := base64.StdEncoding.DecodeString(x.Value64)
			if err != nil {
				return fmt.Errorf("%s: value64 of %s: %w", f.Path, x.Name, err)
			}
			x.Value, x.Value64 = string(buf), ""
		}
		if f.Data64 == "" {
			continue
		}
		buf, err := base64.StdEncoding.DecodeString(f.Data64)
		if err != nil {
			return fmt.Errorf("%s: data64: %w", f.Path, err)
		}
		f.Data, f.Data64 = string(buf), ""
	}
	return nil
}

// Encode moves each standard output and each data of a file that YAML
// cannot hold into its field in base64, and each standard error that is
// not valid UTF-8. [Goldens.Marshal] calls it.
func (g *Goldens) Encode() {
	for i := range g.Cases {
		a := &g.Cases[i]
		if !yamlSafe(a.Stdout) {
			a.Stdout64, a.Stdout = base64.StdEncoding.EncodeToString([]byte(a.Stdout)), ""
		}
		if !utf8.ValidString(a.Stderr) {
			a.Stderr64, a.Stderr = base64.StdEncoding.EncodeToString([]byte(a.Stderr)), ""
		}
		encodeFiles(a.Files)
	}
}

// Encode moves each standard input and each data of a file that YAML
// cannot hold into its field in base64, as [Goldens.Encode] does for the
// answers. A tool that writes cases, such as the fuzzer of
// internal/cmd/appletgolden, calls it.
func (c *Cases) Encode() {
	for i := range c.Cases {
		k := &c.Cases[i]
		if !yamlSafe(k.Stdin) {
			k.Stdin64, k.Stdin = base64.StdEncoding.EncodeToString([]byte(k.Stdin)), ""
		}
		encodeFiles(k.Files)
	}
}

// encodeFiles moves the data and the attributes of the files files that YAML
// cannot hold into their fields in base64.
func encodeFiles(files []File) {
	for i := range files {
		f := &files[i]
		if !yamlSafe(f.Data) {
			f.Data64, f.Data = base64.StdEncoding.EncodeToString([]byte(f.Data)), ""
		}
		for j := range f.Xattrs {
			x := &f.Xattrs[j]
			if !yamlSafe(x.Value) {
				x.Value64, x.Value = base64.StdEncoding.EncodeToString([]byte(x.Value)), ""
			}
		}
	}
}

// yamlSafe reports whether the string s comes back from YAML unchanged.
func yamlSafe(s string) bool {
	type box struct {
		S string `yaml:"s"`
	}
	buf, err := yaml.Marshal(box{s})
	if err != nil {
		return false
	}
	var b box
	if err := yaml.Unmarshal(buf, &b); err != nil {
		return false
	}
	return b.S == s
}

// Marshal encodes the answers g with [Goldens.Encode] and returns them as
// YAML. The encoder of YAML writes a text with a line feed as a block
// scalar, and a block scalar cannot hold every text: a lone line feed
// comes back as "". Marshal writes such a text in double quotes. It
// reads the YAML back, and fails if an answer does not come back
// unchanged.
func (g *Goldens) Marshal() ([]byte, error) {
	want := normal(g)
	g.Encode()
	node, err := yaml.ValueToNode(g)
	if err != nil {
		return nil, err
	}
	for _, n := range ast.Filter(ast.StringType, node) {
		s := n.(*ast.StringNode)
		switch s.Token.Type {
		case token.SingleQuoteType, token.DoubleQuoteType:
			continue
		}
		if !yamlSafe(s.Value) && utf8.ValidString(s.Value) {
			s.Token.Type = token.DoubleQuoteType
		}
	}
	var p printer.Printer
	buf := p.PrintNode(node)
	var got Goldens
	if err := yaml.UnmarshalWithOptions(buf, &got, yaml.Strict()); err != nil {
		return nil, fmt.Errorf("reading the answers back: %w", err)
	}
	if err := got.decode(); err != nil {
		return nil, fmt.Errorf("reading the answers back: %w", err)
	}
	if !reflect.DeepEqual(normal(&got), want) {
		return nil, fmt.Errorf("an answer does not come back from YAML unchanged")
	}
	return buf, nil
}

// normal returns a deep copy of the answers g, in which an empty list of
// files is nil, as YAML gives it back.
func normal(g *Goldens) Goldens {
	n := Goldens{Reference: g.Reference, Cases: make([]Answer, len(g.Cases))}
	for i, a := range g.Cases {
		if len(a.Files) == 0 {
			a.Files = nil
		} else {
			a.Files = append([]File(nil), a.Files...)
			for j := range a.Files {
				a.Files[j].Xattrs = append([]Xattr(nil), a.Files[j].Xattrs...)
			}
		}
		n.Cases[i] = a
	}
	return n
}
