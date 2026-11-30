package interp

// This file follows alias.rs and unalias.rs of brush-builtins: alias and
// unalias, which keep the aliases of the shell.
//
// brush expands an alias when it runs a simple command. hail expands one
// while it reads a command, as bash does (W24): package syntax reads the
// text of the alias in place of the word, with the aliases that readOptions
// gives. So an alias can hold the start of a construct, such as an if, and
// a definition takes effect from the next command that the shell reads.

import (
	"slices"
	"strings"
)

// builtinAlias is alias.
func builtinAlias(s *Shell, args []string) (int, error) {
	flags, rest, bad := parseFlags(args[1:], "p")
	if bad != "" {
		return s.usageError("alias", bad, "alias [-p] [name[=value] ... ]"), nil
	}
	// In the POSIX mode, alias without -p lists a definition as name=value,
	// with no "alias" before it, as in bash.
	reusable := flags['p'] || !s.opts.on("posix")
	var b strings.Builder
	if len(rest) == 0 || flags['p'] {
		// With no name, or with -p, alias lists every definition and does
		// nothing more. It ignores the names, as bash does.
		names := make([]string, 0, len(s.aliases))
		for name := range s.aliases {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			b.WriteString(aliasDefinition(name, s.aliases[name], reusable))
		}
		return s.writeOut("alias", b.String())
	}
	status := 0
	for _, a := range rest {
		// A word that starts with "=" is a name to print, as in bash.
		name, value, ok := strings.Cut(a, "=")
		if ok && name != "" {
			if !validAliasName(name) {
				s.errorf("alias: `%s': invalid alias name", name)
				status = 1
				continue
			}
			s.aliases[name] = value
			continue
		}
		v, found := s.aliases[a]
		if !found {
			if st, err := s.writeOut("alias", b.String()); st != 0 || err != nil {
				return st, err
			}
			b.Reset()
			s.errorf("alias: %s: not found", a)
			status = 1
			continue
		}
		b.WriteString(aliasDefinition(a, v, reusable))
	}
	if st, err := s.writeOut("alias", b.String()); st != 0 || err != nil {
		return st, err
	}
	return status, nil
}

// aliasDefinition returns the line that alias prints for the alias name
// with the value, as print_alias of bash does. A reusable line starts with
// "alias ", or with "alias -- " when the name starts with "-".
func aliasDefinition(name, value string, reusable bool) string {
	prefix := ""
	if reusable {
		prefix = "alias "
		if strings.HasPrefix(name, "-") {
			prefix = "alias -- "
		}
	}
	return prefix + name + "=" + singleQuote(value) + "\n"
}

// validAliasName returns true if name can be an alias, as valid_alias_name
// of bash decides. The name holds no character that ends a word, no quote,
// no "\", no "$" and no "/".
func validAliasName(name string) bool {
	return !strings.ContainsAny(name, " \t\n()<>;&|\"'`\\$/")
}

// builtinUnalias is unalias.
func builtinUnalias(s *Shell, args []string) (int, error) {
	flags, rest, bad := parseFlags(args[1:], "a")
	if bad != "" {
		return s.usageError("unalias", bad, "unalias [-a] name [name ...]"), nil
	}
	if flags['a'] {
		clear(s.aliases)
		return 0, nil
	}
	if len(rest) == 0 {
		_, _ = s.files.writer(2).Write([]byte("unalias: usage: unalias [-a] name [name ...]\n"))
		return 2, nil
	}
	status := 0
	for _, name := range rest {
		if _, ok := s.aliases[name]; !ok {
			s.errorf("unalias: %s: not found", name)
			status = 1
			continue
		}
		delete(s.aliases, name)
	}
	return status, nil
}
