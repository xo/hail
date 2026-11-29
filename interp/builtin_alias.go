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
	var b strings.Builder
	if len(rest) == 0 || flags['p'] {
		names := make([]string, 0, len(s.aliases))
		for name := range s.aliases {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			b.WriteString("alias " + name + "=" + singleQuote(s.aliases[name]) + "\n")
		}
	}
	status := 0
	for _, a := range rest {
		name, value, ok := strings.Cut(a, "=")
		if ok {
			if name == "" || strings.ContainsAny(name, " \t\n/$`=\\'\"|&;()<>") {
				s.errorf("alias: `%s': invalid alias name", name)
				status = 1
				continue
			}
			s.aliases[name] = value
			continue
		}
		v, found := s.aliases[name]
		if !found {
			if st, err := s.writeOut("alias", b.String()); st != 0 || err != nil {
				return st, err
			}
			b.Reset()
			s.errorf("alias: %s: not found", name)
			status = 1
			continue
		}
		b.WriteString("alias " + name + "=" + singleQuote(v) + "\n")
	}
	if st, err := s.writeOut("alias", b.String()); st != 0 || err != nil {
		return st, err
	}
	return status, nil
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
