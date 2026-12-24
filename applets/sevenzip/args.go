package sevenzip

import (
	"bytes"
	"io"
	"slices"
	"strings"
	"unicode/utf8"
)

// The modes of -ao.
const (
	overwriteAsk       = 0
	overwriteAll       = 'a'
	overwriteSkip      = 's'
	overwriteRenameOld = 't'
	overwriteRenameNew = 'u'
)

// recursion says how a pattern finds names in the folders below.
type recursion int

// The kinds of recursion, as -r-, -r0 and -r give them.
const (
	recurseNo recursion = iota
	// recurseWild finds a name with a wildcard only.
	recurseWild
	recurseAll
)

// property is a value of -m, such as x and 9 for -mx=9.
type property struct {
	name, value string
}

// nameSpec is one name of the command line, or of -i, -x, -ai and -ax.
type nameSpec struct {
	text      string
	recursion recursion
	// include is false for -x and -ax.
	include bool
	// list is true for a file that holds names.
	list bool
}

// options holds the command line.
type options struct {
	command string
	help    bool
	// archive is the first name after the command.
	archive string
	// words holds the names of the command line, before the lists are
	// read. lists counts the words before "--", which can be a list.
	words []string
	lists int
	// names holds the names and the specs of -i and -x, and archives those
	// of -ai and -ax.
	names, specs, archives []nameSpec

	an, ba, slt, so, sdel, stl, spd, spe, yes, si, snl bool

	// askPass is true for -p without a password.
	askPass   bool
	password  string
	overwrite byte
	level     int
	// bso and bse are the numbers of -bs, or -1.
	bso, bse  int
	recursion recursion
	hasR      bool
	out       string
	hasOut    bool
	stdinName string
	typ       string
	excluded  []string
	props     []property
	hashes    []string
	sa        byte
	spf       int
	noCase    bool
	fields    string
}

// kind says what can follow the name of a switch.
type kind int

const (
	// kindSimple takes nothing.
	kindSimple kind = iota
	// kindMinus takes "-" or nothing.
	kindMinus
	// kindChar takes one letter of a set, or nothing when the set ends in
	// a space.
	kindChar
	// kindText takes any text, and kindNeeded some text.
	kindText
	kindNeeded
	// kindIgnored takes any text, which hail does not use.
	kindIgnored
	// kindMissing is a switch that hail does not have.
	kindMissing
)

// switchDef describes a switch.
type switchDef struct {
	name string
	kind kind
	// multi lets the switch occur more than once.
	multi bool
	chars string
}

// switches returns the switches of 7-Zip.
func switches() []switchDef {
	return []switchDef{
		{name: "?"}, {name: "h"}, {name: "-help"},
		{name: "ai", kind: kindNeeded, multi: true},
		{name: "ax", kind: kindNeeded, multi: true},
		{name: "an"},
		{name: "ao", kind: kindChar, chars: "astu"},
		{name: "ba"}, {name: "bd"},
		{name: "bb", kind: kindText},
		{name: "bso", kind: kindChar, chars: "012"},
		{name: "bse", kind: kindChar, chars: "012"},
		{name: "bsp", kind: kindChar, chars: "012"},
		{name: "bt", kind: kindMissing},
		{name: "i", kind: kindNeeded, multi: true},
		{name: "m", kind: kindNeeded, multi: true},
		{name: "o", kind: kindNeeded},
		{name: "p", kind: kindText},
		{name: "r", kind: kindChar, chars: "0- "},
		{name: "sa", kind: kindChar, chars: "aes"},
		{name: "scc", kind: kindIgnored},
		{name: "scs", kind: kindIgnored},
		{name: "scrc", kind: kindText, multi: true},
		{name: "sdel"},
		{name: "seml", kind: kindMissing},
		{name: "sfx", kind: kindMissing},
		{name: "si", kind: kindText},
		{name: "slf", kind: kindText},
		{name: "slp", kind: kindIgnored},
		{name: "slt"},
		{name: "snh", kind: kindMinus},
		{name: "snl", kind: kindMinus},
		{name: "snld", kind: kindMissing},
		{name: "sni"},
		{name: "sns", kind: kindMinus},
		{name: "so"}, {name: "spd"}, {name: "spe"},
		{name: "spf", kind: kindChar, chars: "2 "},
		{name: "ssc", kind: kindMinus},
		{name: "sse", kind: kindMissing},
		{name: "ssp"},
		{name: "ssw"}, {name: "stl"},
		{name: "stm", kind: kindIgnored},
		{name: "stx", kind: kindNeeded, multi: true},
		{name: "t", kind: kindNeeded},
		{name: "u", kind: kindMissing},
		{name: "v", kind: kindMissing},
		{name: "w", kind: kindIgnored},
		{name: "x", kind: kindNeeded, multi: true},
		{name: "y"},
	}
}

// parse reads the arguments after the name of the applet. A switch can
// stand anywhere before "--", and the case of its name has no meaning.
func parse(args []string) (*options, error) {
	o := &options{bso: -1, bse: -1, sa: 's', recursion: recurseNo}
	if len(args) == 0 {
		o.help = true
		return o, nil
	}
	defs := switches()
	seen := map[string]bool{}
	stop := false
	for _, arg := range args {
		if stop || !strings.HasPrefix(arg, "-") {
			o.words = append(o.words, arg)
			if !stop {
				o.lists = len(o.words)
			}
			continue
		}
		if arg == "--" {
			stop = true
			continue
		}
		var def *switchDef
		for i := range defs {
			d := &defs[i]
			if len(arg) > len(d.name) && strings.EqualFold(arg[1:1+len(d.name)], d.name) && (def == nil || len(d.name) > len(def.name)) {
				def = d
			}
		}
		if def == nil {
			return nil, &usageError{"Unknown switch:", arg}
		}
		if seen[def.name] && !def.multi {
			return nil, &usageError{"Multiple instances for switch:", arg}
		}
		seen[def.name] = true
		if err := o.set(def, arg, arg[1+len(def.name):]); err != nil {
			return nil, err
		}
	}
	return o, o.finish()
}

// set stores the switch arg, whose text after its name is rest.
func (o *options) set(def *switchDef, arg, rest string) error {
	var c byte
	switch def.kind {
	case kindSimple:
		if rest != "" {
			return &usageError{"Too long switch:", arg}
		}
	case kindMinus:
		if rest != "" && rest != "-" {
			return &usageError{"Incorrect switch postfix:", arg}
		}
	case kindChar:
		if rest == "" {
			if !strings.HasSuffix(def.chars, " ") {
				return &usageError{"Too short switch:", arg}
			}
			break
		}
		c = rest[0] | 0x20
		if rest[0] < 'A' {
			c = rest[0]
		}
		if len(rest) > 1 || !strings.Contains(strings.TrimSpace(def.chars), string(rune(c))) {
			return &usageError{"Incorrect switch postfix:", arg}
		}
	case kindNeeded:
		if rest == "" {
			return &usageError{"Too short switch:", arg}
		}
	case kindMissing:
		return &usageError{"hail does not have the switch:", arg}
	}
	on := rest != "-"
	switch def.name {
	case "?", "h", "-help":
		o.help = true
	case "ai", "ax":
		return o.spec(&o.archives, rest, def.name == "ai")
	case "i", "x":
		return o.spec(&o.specs, rest, def.name == "i")
	case "an":
		o.an = true
	case "ao":
		o.overwrite = c
	case "ba":
		o.ba = true
	case "bb":
		o.level = 1
		if rest != "" {
			o.level = 0
			for i := range len(rest) {
				if rest[i] < '0' || rest[i] > '9' {
					return &usageError{"Unsupported switch postfix -bb", rest}
				}
				o.level = min(o.level*10+int(rest[i]-'0'), 9)
			}
		}
	case "bso":
		o.bso = int(c - '0')
	case "bse":
		o.bse = int(c - '0')
	case "m":
		o.props = append(o.props, parseProperty(rest))
	case "o":
		o.out, o.hasOut = rest, true
	case "p":
		o.password, o.askPass = rest, rest == ""
	case "r":
		o.hasR = true
		o.recursion = map[byte]recursion{0: recurseAll, '-': recurseNo, '0': recurseWild}[c]
	case "sa":
		o.sa = c
	case "scrc":
		o.hashes = append(o.hashes, strings.TrimPrefix(rest, "="))
	case "sdel":
		o.sdel = true
	case "si":
		o.si, o.stdinName = true, rest
	case "slf":
		o.fields = strings.ToLower(rest)
	case "slt":
		o.slt = true
	case "snl":
		o.snl = on
	case "so":
		o.so = true
	case "spd":
		o.spd = true
	case "spe":
		o.spe = true
	case "spf":
		o.spf = 1
		if c == '2' {
			o.spf = 2
		}
	case "ssc":
		o.noCase = !on
	case "stl":
		o.stl = true
	case "stx":
		o.excluded = append(o.excluded, strings.ToLower(rest))
	case "t":
		o.typ = strings.ToLower(rest)
	case "y":
		o.yes = true
	}
	return nil
}

// parseProperty splits the text of -m: "name=value", or a name with a
// number after it, as in x9.
func parseProperty(s string) property {
	if name, value, ok := strings.Cut(s, "="); ok {
		return property{strings.ToLower(name), value}
	}
	i := len(s)
	for i > 0 && s[i-1] >= '0' && s[i-1] <= '9' {
		i--
	}
	if i > 0 && i == len(s) && (s[i-1] == '+' || s[i-1] == '-') {
		i--
	}
	return property{strings.ToLower(s[:i]), s[i:]}
}

// spec adds the text s of -i, -x, -ai or -ax to list.
func (o *options) spec(list *[]nameSpec, s string, include bool) error {
	n := nameSpec{include: include, recursion: -1}
	rest := s
	for rest != "" && rest[0] != '!' && rest[0] != '@' {
		switch rest[0] | 0x20 {
		case 'r':
			n.recursion = recurseAll
			rest = rest[1:]
			switch {
			case strings.HasPrefix(rest, "-"):
				n.recursion, rest = recurseNo, rest[1:]
			case strings.HasPrefix(rest, "0"):
				n.recursion, rest = recurseWild, rest[1:]
			}
		case 'm', 'w':
			// m says how a name matches a folder, and w turns off the
			// wildcards. hail has no use for m.
			rest = strings.TrimLeft(rest[1:], "-2")
		default:
			o.badSpec(s)
			return nil
		}
	}
	if len(rest) < 2 {
		o.badSpec(s)
		return nil
	}
	n.list, n.text = rest[0] == '@', rest[1:]
	*list = append(*list, n)
	return nil
}

// badSpec keeps the wrong spec s, whose error 7-Zip writes after its first
// lines.
func (o *options) badSpec(s string) {
	o.specs = append(o.specs, nameSpec{text: s, recursion: -2})
}

// finish checks the switches together, and splits the words into the
// command and the names.
func (o *options) finish() error {
	if o.help || len(o.words) == 0 {
		return nil
	}
	o.command = strings.ToLower(o.words[0])
	o.words = o.words[1:]
	o.lists--
	if o.so && o.bso < 0 {
		o.bso = 0
	}
	return nil
}

// readNames reads the names and the lists of names. archive is true for a
// command that has an archive.
func (z *sevenZip) readNames(archive bool) error {
	o := z.o
	if o.spf != 0 && (o.command == "x" || o.command == "e") {
		return &usageError{"hail never extracts outside the folder of -o:", "-spf"}
	}
	words := o.words
	if archive && !o.an {
		reads := o.command == "x" || o.command == "e" || o.command == "t" || o.command == "l"
		switch {
		case len(words) > 0 && !(o.si && reads):
			o.archive = words[0]
			words = words[1:]
			o.lists--
		case !(o.si && reads) && !slices.ContainsFunc(o.archives, func(n nameSpec) bool { return n.include }):
			return &usageError{"Cannot find archive name", ""}
		}
	}
	recursion := o.recursion
	for i, w := range words {
		n := nameSpec{text: w, include: true, recursion: recursion}
		if i < o.lists && strings.HasPrefix(w, "@") {
			n.text, n.list = w[1:], true
		}
		o.names = append(o.names, n)
	}
	for _, n := range o.specs {
		if n.recursion == -2 {
			return &usageError{"Incorrect wildcard type marker", n.text}
		}
		o.names = append(o.names, n)
	}
	for _, list := range []*[]nameSpec{&o.names, &o.archives} {
		out := []nameSpec{}
		for _, n := range *list {
			if n.recursion < 0 {
				n.recursion = recursion
			}
			if !n.list {
				out = append(out, n)
				continue
			}
			lines, err := z.readList(n.text)
			if err != nil {
				return err
			}
			for _, l := range lines {
				out = append(out, nameSpec{text: l, include: n.include, recursion: n.recursion})
			}
		}
		*list = out
	}
	return nil
}

// maxList is the size of the longest list of names.
const maxList = 1 << 30

// readList reads the names in the file p, one on each line.
func (z *sevenZip) readList(p string) ([]string, error) {
	f, err := z.inv.Open(p)
	var b []byte
	if err == nil {
		b, err = io.ReadAll(io.LimitReader(f, maxList))
		_ = f.Close()
	}
	if err != nil {
		return nil, &usageError{"The file operation error for listfile", errText(err) + "\n" + p}
	}
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(b) {
		return nil, &usageError{"Incorrect item in listfile.\nCheck charset encoding and -scs switch.", p}
	}
	var names []string
	for line := range strings.Lines(string(b)) {
		line = strings.Trim(line, " \t\r\n")
		if len(line) > 1 && line[0] == '"' && line[len(line)-1] == '"' {
			line = line[1 : len(line)-1]
		}
		if line != "" {
			names = append(names, line)
		}
	}
	return names, nil
}

// hasIncludes reports whether the names take files, and not only leave
// some out.
func hasIncludes(names []nameSpec) bool {
	return slices.ContainsFunc(names, func(n nameSpec) bool { return n.include })
}
