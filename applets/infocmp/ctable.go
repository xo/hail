package infocmp

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/xo/terminfo"
)

// variable returns the name of a variable of C for the entry e: the name of
// the terminal, "_", and then rest.
func (e *entry) variable(rest string) string {
	name, _, _ := strings.Cut(e.names, "|")
	if name != "" && name[0] >= '0' && name[0] <= '9' {
		name = "ti_" + name
	}
	return identifier(name) + "_" + rest
}

// identifier returns name with a "_" for each byte that an identifier of C
// cannot have.
func identifier(name string) string {
	b := []byte(name)
	for i, c := range b {
		if !alnum(c) && c != '_' {
			b[i] = '_'
		}
	}
	return string(b)
}

// extName returns the name of a variable for the extended capability name.
func extName(prefix, name string) string {
	if name != "" && name[0] >= '0' && name[0] <= '9' {
		return "_" + prefix + name
	}
	return prefix + name
}

// extended reports whether e has extended capabilities.
func (e *entry) extended() bool { return len(e.extBools)+len(e.extNums)+len(e.extStrs) > 0 }

// initializer returns the entry as the values of a structure of C, for -e.
func (e *entry) initializer() string {
	names := "(char **)0"
	if e.extended() {
		names = e.variable("string_ext_data")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\t{\n\t\t%s,\n\t\t(char *)0,\t/* pointer to string table */\n", e.variable("alias_data"))
	for _, s := range []string{"bool", "number", "string"} {
		fmt.Fprintf(&b, "\t\t%s,\n", e.variable(s+"_data"))
	}
	fmt.Fprintf(&b, "#if NCURSES_XNAMES\n\t\t(char *)0,\t/* pointer to extended string table */\n"+
		"\t\t%s,\t/* ...corresponding names */\n", names)
	kinds := [...]string{"Booleans", "Numbers", "Strings"}
	for i, s := range kinds {
		fmt.Fprintf(&b, "\t\t%d,\t\t/* count total %s */\n", e.count(kind(i)), s)
	}
	for i, s := range kinds {
		fmt.Fprintf(&b, "\t\t%d,\t\t/* count extensions to %s */\n", e.count(kind(i))-standard(kind(i)), s)
	}
	b.WriteString("#endif /* NCURSES_XNAMES */\n\t}\n")
	return b.String()
}

// maxC is the longest string of C that a table shows.
const maxC = 1013

// tables returns the entry as tables of C, for -E.
func (e *entry) tables() string {
	var b strings.Builder
	fmt.Fprintf(&b, "\nstatic char %s[] = \"%s\";\n\n", e.variable("alias_data"),
		strings.NewReplacer(`"`, `\"`, `\`, `\\`).Replace(e.names))
	for i, s := range e.strs {
		if !s.ok() {
			continue
		}
		q := []byte{'"'}
		for i := 0; i < len(s.s) && len(q) < maxC; i++ {
			if c := s.s[i]; printable(c) && c != '\\' && c != '"' {
				q = append(q, c)
			} else {
				q = fmt.Appendf(q, `\%03o`, c)
			}
		}
		fmt.Fprintf(&b, "static char %-20s[] = %s\";\n", e.variable("s_"+e.name(text, i, terminfoNames)), q)
	}
	b.WriteByte('\n')
	table := func(head string, k kind, value func(i int) string) {
		fmt.Fprintf(&b, "static %s[] = {\n", head)
		for i := range e.count(k) {
			fmt.Fprintf(&b, "\t/* %3d: %-8s */\t%s,\n", i, e.name(k, i, terminfoNames), value(i))
		}
		b.WriteString("};\n")
	}
	table("char "+e.variable("bool_data"), boolean, func(i int) string {
		switch e.bools[i] {
		case 0:
			return "FALSE"
		case cancelled:
			return "CANCELLED_BOOLEAN"
		}
		return "TRUE"
	})
	table("short "+e.variable("number_data"), number, func(i int) string {
		switch n := e.nums[i]; n {
		case absent:
			return "ABSENT_NUMERIC"
		case cancelled:
			return "CANCELLED_NUMERIC"
		default:
			return strconv.Itoa(n)
		}
	})
	table("char * "+e.variable("string_data"), text, func(i int) string {
		switch e.strs[i].state {
		case absent:
			return "ABSENT_STRING"
		case cancelled:
			return "CANCELLED_STRING"
		}
		return e.variable("s_" + e.name(text, i, terminfoNames))
	})
	if e.extended() {
		e.extensions(&b)
	}
	return b.String()
}

// extensions writes the tables of the names of the extended capabilities.
func (e *entry) extensions(b *strings.Builder) {
	lists := [...]struct {
		kind  string
		first int
		names []string
	}{
		{"bool", terminfo.CapCountBool, e.extBools},
		{"num", terminfo.CapCountNum, e.extNums},
		{"str", terminfo.CapCountString, e.extStrs},
	}
	for _, l := range lists {
		for _, name := range l.names {
			fmt.Fprintf(b, "\n#ifndef %[1]s\nstatic char %[2]s[] = \"%[3]s\";\n#define %[1]s 1\n#endif\n",
				extName("extension_", name), extName("name_of_", name), name)
		}
	}
	fmt.Fprintf(b, "\nstatic char * %s[] = {\n", e.variable("string_ext_data"))
	for _, l := range lists {
		for i, name := range l.names {
			fmt.Fprintf(b, "\t/* %3d: %s */\t%s,\n", l.first+i, l.kind, extName("name_of_", name))
		}
	}
	b.WriteString("};\n")
}
