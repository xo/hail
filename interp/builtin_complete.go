package interp

// This file follows complete.rs of brush-builtins, and complete.def of
// bash: the builtins complete, compgen and compopt, and the specifications
// that they make and print.

import (
	"strings"
)

// compActions is a set of the actions of complete -A, which name the kinds
// of words to generate.
type compActions uint32

// The actions, in the order that bash generates them.
const (
	cactAlias compActions = 1 << iota
	cactArrayVar
	cactBinding
	cactBuiltin
	cactCommand
	cactDirectory
	cactDisabled
	cactEnabled
	cactExport
	cactFile
	cactFunction
	cactGroup
	cactHelpTopic
	cactHostname
	cactJob
	cactKeyword
	cactRunning
	cactService
	cactSetopt
	cactShopt
	cactSignal
	cactStopped
	cactUser
	cactVariable
)

// compAction is an action of complete -A, with its name and the letter
// that stands for it, or 0.
type compAction struct {
	name   string
	letter byte
	act    compActions
}

// compActionTable lists the actions in the order that bash generates them.
var compActionTable = []compAction{
	{"alias", 'a', cactAlias},
	{"arrayvar", 0, cactArrayVar},
	{"binding", 0, cactBinding},
	{"builtin", 'b', cactBuiltin},
	{"command", 'c', cactCommand},
	{"directory", 'd', cactDirectory},
	{"disabled", 0, cactDisabled},
	{"enabled", 0, cactEnabled},
	{"export", 'e', cactExport},
	{"file", 'f', cactFile},
	{"function", 0, cactFunction},
	{"group", 'g', cactGroup},
	{"helptopic", 0, cactHelpTopic},
	{"hostname", 0, cactHostname},
	{"job", 'j', cactJob},
	{"keyword", 'k', cactKeyword},
	{"running", 0, cactRunning},
	{"service", 's', cactService},
	{"setopt", 0, cactSetopt},
	{"shopt", 0, cactShopt},
	{"signal", 0, cactSignal},
	{"stopped", 0, cactStopped},
	{"user", 'u', cactUser},
	{"variable", 'v', cactVariable},
}

// compOptions is a set of the options of complete -o.
type compOptions uint16

// The options of complete -o.
const (
	coptBashDefault compOptions = 1 << iota
	coptDefault
	coptDirnames
	coptFilenames
	coptFullQuote
	coptNoQuote
	coptNoSort
	coptNoSpace
	coptPlusDirs
)

// compOptionNames names the options of complete -o, in the order that
// complete -p and compopt print them.
var compOptionNames = []struct {
	name string
	opt  compOptions
}{
	{"bashdefault", coptBashDefault},
	{"default", coptDefault},
	{"dirnames", coptDirnames},
	{"filenames", coptFilenames},
	{"fullquote", coptFullQuote},
	{"noquote", coptNoQuote},
	{"nosort", coptNoSort},
	{"nospace", coptNoSpace},
	{"plusdirs", coptPlusDirs},
}

// compOptionByName returns the option of complete -o name.
func compOptionByName(name string) (compOptions, bool) {
	for _, o := range compOptionNames {
		if o.name == name {
			return o.opt, true
		}
	}
	return 0, false
}

// compSpec is a specification of complete: how to complete the words of a
// command. A specification does not change once made. compopt makes a new
// one.
type compSpec struct {
	actions compActions
	options compOptions
	// The arguments of -G, -W, -P, -S, -X, -C and -F. has tells which of
	// them were given, because an empty one is printed too.
	globPat, words, prefix, suffix, filterPat, command, funcName string
	has                                                          compArgs
}

// compArgs is a set of the arguments of a specification that were given.
type compArgs uint8

// The arguments of a specification.
const (
	cargGlob compArgs = 1 << iota
	cargWords
	cargPrefix
	cargSuffix
	cargFilter
	cargCommand
	cargFunc
)

// compFlags holds what the options of complete, compgen or compopt said.
type compFlags struct {
	spec compSpec
	// on and off are the options that compopt turns on with -o and off
	// with +o.
	on, off compOptions
	// print and remove are -p and -r. special is the name of -D, -E or -I.
	print, remove bool
	special       string
	// varName is the name of compgen -V.
	varName string
	// given is true when an option that makes a specification was given.
	given bool
}

// The usages of the three builtins, as bash prints them.
const (
	completeUsage = "complete [-abcdefgjksuv] [-pr] [-DEI] [-o option] [-A action] [-G globpat] [-W wordlist] [-F function] [-C command] [-X filterpat] [-P prefix] [-S suffix] [name ...]"
	compgenUsage  = "compgen [-V varname] [-abcdefgjksuv] [-o option] [-A action] [-G globpat] [-W wordlist] [-F function] [-C command] [-X filterpat] [-P prefix] [-S suffix] [word]"
	compoptUsage  = "compopt [-o|+o option] [-DEI] [name ...]"
)

// parseCompFlags reads the options of the builtin name. letters holds the
// options without a value, and values the options with one. With plus, an
// option can start with "+", as for compopt. It returns the names after
// the options, or the status of an option that it did not take.
func (s *Shell) parseCompFlags(name string, args []string, letters, values string, plus bool) (*compFlags, []string, int) {
	f := &compFlags{}
	usage := map[string]string{"complete": completeUsage, "compgen": compgenUsage, "compopt": compoptUsage}[name]
	for len(args) > 0 {
		a := args[0]
		if a == "--" {
			args = args[1:]
			break
		}
		if len(a) < 2 || a[0] != '-' && !(plus && a[0] == '+') {
			break
		}
		args = args[1:]
		sign := a[0]
		for i := 1; i < len(a); i++ {
			c := a[i]
			switch {
			case strings.IndexByte(letters, c) >= 0:
				if !f.flag(c) {
					return nil, nil, s.usageError(name, string(sign)+string(c), usage)
				}
				continue
			case strings.IndexByte(values, c) < 0:
				return nil, nil, s.usageError(name, string(sign)+string(c), usage)
			}
			var v string
			switch {
			case i+1 < len(a):
				v = a[i+1:]
			case len(args) > 0:
				v, args = args[0], args[1:]
			default:
				s.markFatal(fatalUsage)
				s.errorf("%s: %c%c: option requires an argument", name, sign, c)
				_, _ = s.files.writer(2).Write([]byte(name + ": usage: " + usage + "\n"))
				return nil, nil, 2
			}
			if st := s.compValue(name, f, sign, c, v); st != 0 {
				return nil, nil, st
			}
			break
		}
	}
	return f, args, 0
}

// flag applies an option of the builtins that takes no value, and reports
// whether it is one.
func (f *compFlags) flag(c byte) bool {
	switch c {
	case 'p':
		f.print = true
		return true
	case 'r':
		f.remove = true
		return true
	case 'D':
		f.setSpecial(compDefault)
		return true
	case 'E':
		f.setSpecial(compEmpty)
		return true
	case 'I':
		f.setSpecial(compInitial)
		return true
	}
	for _, a := range compActionTable {
		if a.letter == c {
			f.spec.actions |= a.act
			f.given = true
			return true
		}
	}
	return false
}

// setSpecial records -D, -E or -I. bash picks one of them, in that order.
func (f *compFlags) setSpecial(name string) {
	rank := map[string]int{"": 3, compDefault: 0, compEmpty: 1, compInitial: 2}
	if rank[name] < rank[f.special] {
		f.special = name
	}
}

// compValue applies an option with a value. It returns a status that is
// not 0 for a value that the builtin does not take.
func (s *Shell) compValue(name string, f *compFlags, sign, c byte, v string) int {
	cs := &f.spec
	switch c {
	case 'o':
		opt, ok := compOptionByName(v)
		if !ok {
			s.errorf("%s: %s: invalid option name", name, v)
			return 2
		}
		if sign == '+' {
			f.off |= opt
		} else {
			f.on |= opt
			cs.options |= opt
		}
		f.given = true
	case 'A':
		found := false
		for _, a := range compActionTable {
			if a.name == v {
				cs.actions |= a.act
				found = true
			}
		}
		if !found {
			s.errorf("%s: %s: invalid action name", name, v)
			return 2
		}
		f.given = true
	case 'G':
		cs.globPat, cs.has = v, cs.has|cargGlob
	case 'W':
		cs.words, cs.has = v, cs.has|cargWords
	case 'P':
		cs.prefix, cs.has = v, cs.has|cargPrefix
	case 'S':
		cs.suffix, cs.has = v, cs.has|cargSuffix
	case 'X':
		cs.filterPat, cs.has = v, cs.has|cargFilter
	case 'C':
		cs.command, cs.has = v, cs.has|cargCommand
	case 'F':
		cs.funcName, cs.has = v, cs.has|cargFunc
	case 'V':
		f.varName = v
	}
	if strings.IndexByte("GWPSXCF", c) >= 0 {
		f.given = true
	}
	return 0
}

// specialFlag returns the flag that prints the special name name, or "".
func specialFlag(name string) string {
	switch name {
	case compDefault:
		return "-D"
	case compEmpty:
		return "-E"
	case compInitial:
		return "-I"
	}
	return ""
}

// compName returns name as complete -p prints the name of a command: -D,
// -E or -I for a special one, and in single quotes when it holds a
// character that is special to the shell.
func compName(name string) string {
	if f := specialFlag(name); f != "" {
		return f
	}
	return metaQuote(name)
}

// metaQuote quotes s in single quotes when it holds a character that is
// special to the shell, as sh_contains_shell_metas of bash finds it.
func metaQuote(s string) string {
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case ' ', '\t', '\n', '\'', '"', '\\', '|', '&', ';', '(', ')', '<', '>',
			'!', '{', '}', '*', '[', '?', ']', '^', '$', '`':
			return singleQuote(s)
		case '~':
			if i == 0 || s[i-1] == '=' || s[i-1] == ':' {
				return singleQuote(s)
			}
		case '#':
			if i == 0 {
				return singleQuote(s)
			}
		}
	}
	return s
}

// format returns the command of complete that makes cs for name, as
// complete -p prints it.
func (cs *compSpec) format(name string) string {
	var b strings.Builder
	b.WriteString("complete")
	for _, o := range compOptionNames {
		if cs.options&o.opt != 0 {
			b.WriteString(" -o " + o.name)
		}
	}
	for _, a := range compActionTable {
		if cs.actions&a.act != 0 && a.letter != 0 {
			b.WriteString(" -" + string(a.letter))
		}
	}
	for _, a := range compActionTable {
		if cs.actions&a.act != 0 && a.letter == 0 {
			b.WriteString(" -A " + a.name)
		}
	}
	args := []struct {
		flag string
		has  compArgs
		v    string
	}{
		{"-G", cargGlob, cs.globPat},
		{"-W", cargWords, cs.words},
		{"-P", cargPrefix, cs.prefix},
		{"-S", cargSuffix, cs.suffix},
		{"-X", cargFilter, cs.filterPat},
		{"-C", cargCommand, cs.command},
	}
	for _, a := range args {
		if cs.has&a.has != 0 {
			b.WriteString(" " + a.flag + " " + singleQuote(a.v))
		}
	}
	if cs.has&cargFunc != 0 {
		b.WriteString(" -F " + metaQuote(cs.funcName))
	}
	b.WriteString(" " + compName(name) + "\n")
	return b.String()
}

// formatOptions returns the line of compopt that shows the options opts of
// the specification name.
func formatOptions(name string, opts compOptions) string {
	var b strings.Builder
	b.WriteString("compopt")
	for _, o := range compOptionNames {
		if opts&o.opt != 0 {
			b.WriteString(" -o " + o.name)
		} else {
			b.WriteString(" +o " + o.name)
		}
	}
	b.WriteString(" " + compName(name) + "\n")
	return b.String()
}

// builtinComplete is complete.
func builtinComplete(s *Shell, args []string) (int, error) {
	f, names, st := s.parseCompFlags("complete", args[1:], "abcdefgjksuvprDEI", "oAGWFCXPS", false)
	if st != 0 {
		return st, nil
	}
	if f.print || !f.given && !f.remove && len(names) == 0 && f.special == "" {
		return s.printSpecs(f, names)
	}
	if f.remove {
		switch {
		case f.special != "":
			s.comp.remove(f.special)
		case len(names) == 0:
			s.comp.clear()
		}
		status := 0
		for _, n := range names {
			if !s.comp.remove(n) {
				s.errorf("complete: %s: no completion specification", n)
				status = 1
			}
		}
		return status, nil
	}
	if f.special == "" && len(names) == 0 {
		_, _ = s.files.writer(2).Write([]byte("complete: usage: " + completeUsage + "\n"))
		return 2, nil
	}
	if f.spec.has&cargFunc != 0 && strings.ContainsAny(f.spec.funcName, " \t\n|&;()<>") {
		s.errorf("complete: `%s': invalid function name", f.spec.funcName)
		return 2, nil
	}
	if f.special != "" {
		names = []string{f.special}
	}
	for _, n := range names {
		cs := f.spec
		s.comp.set(n, &cs)
	}
	return 0, nil
}

// printSpecs prints the specifications of names, or every one, as
// complete -p does.
func (s *Shell) printSpecs(f *compFlags, names []string) (int, error) {
	if f.special != "" {
		names = []string{f.special}
	}
	status := 0
	var b strings.Builder
	if len(names) == 0 {
		// bash lists them in the order of its table of 512 buckets.
		for _, n := range bashTableOrder(s.comp.names(), 512) {
			b.WriteString(s.comp.get(n).format(n))
		}
		return s.writeOut("complete", b.String())
	}
	for _, n := range names {
		cs := s.comp.get(n)
		if cs == nil {
			if st, err := s.writeOut("complete", b.String()); st != 0 || err != nil {
				return st, err
			}
			b.Reset()
			s.errorf("complete: %s: no completion specification", n)
			status = 1
			continue
		}
		b.WriteString(cs.format(n))
	}
	if st, err := s.writeOut("complete", b.String()); st != 0 || err != nil {
		return st, err
	}
	return status, nil
}

// builtinCompopt is compopt.
func builtinCompopt(s *Shell, args []string) (int, error) {
	f, names, st := s.parseCompFlags("compopt", args[1:], "DEI", "o", true)
	if st != 0 {
		return st, nil
	}
	change := f.on != 0 || f.off != 0
	apply := func(opts compOptions) compOptions {
		return (opts | f.on) &^ f.off
	}
	if f.special != "" {
		names = []string{f.special}
	} else if len(names) == 0 {
		a := s.comp.active
		if a == nil {
			s.errorf("compopt: not currently executing completion function")
			return 1, nil
		}
		if !change {
			return s.writeOut("compopt", formatOptions(a.name, a.options))
		}
		a.options = apply(a.options)
		return 0, nil
	}
	status := 0
	var b strings.Builder
	for _, n := range names {
		cs := s.comp.get(n)
		if cs == nil {
			if st, err := s.writeOut("compopt", b.String()); st != 0 || err != nil {
				return st, err
			}
			b.Reset()
			s.errorf("compopt: %s: no completion specification", n)
			status = 1
			continue
		}
		if !change {
			b.WriteString(formatOptions(n, cs.options))
			continue
		}
		c := *cs
		c.options = apply(c.options)
		s.comp.set(n, &c)
	}
	if st, err := s.writeOut("compopt", b.String()); st != 0 || err != nil {
		return st, err
	}
	return status, nil
}

// builtinCompgen is compgen.
func builtinCompgen(s *Shell, args []string) (int, error) {
	f, rest, st := s.parseCompFlags("compgen", args[1:], "abcdefgjksuv", "oAGWFCXPSV", false)
	if st != 0 {
		return st, nil
	}
	if f.varName != "" && !validName(f.varName) {
		s.errorf("compgen: `%s': not a valid identifier", f.varName)
		return 2, nil
	}
	word := ""
	if len(rest) > 0 {
		word = rest[0]
	}
	cs := &f.spec
	if cs.actions == 0 && cs.options == 0 && cs.has == 0 {
		return 0, nil
	}
	if cs.has&cargFunc != 0 {
		s.errorf("compgen: warning: -F option may not work as you expect")
	}
	if cs.has&cargCommand != 0 {
		s.errorf("compgen: warning: -C option may not work as you expect")
	}
	ctx := &compContext{cmd: "compgen", cword: -1}
	saved, savedCompgen := s.comp.active, s.comp.compgen
	s.comp.active, s.comp.compgen = nil, true
	out, _, err := s.genSpec(cs, ctx, word)
	s.comp.active, s.comp.compgen = saved, savedCompgen
	if err != nil {
		return s.status, err
	}
	if len(out) == 0 && cs.options&coptDefault != 0 {
		out = s.fileCompletions(word, false)
	}
	if f.varName != "" {
		if err := s.vars.unset(f.varName); err != nil {
			s.errorf("compgen: %s", err.Error())
			return 1, nil
		}
		v := s.vars.declare(f.varName)
		v.makeIndexed()
		for i, w := range out {
			v.idx.set(int64(i), w)
		}
		v.set = true
		if len(out) == 0 {
			return 1, nil
		}
		return 0, nil
	}
	if len(out) == 0 {
		return 1, nil
	}
	return s.writeOut("compgen", strings.Join(out, "\n")+"\n")
}
