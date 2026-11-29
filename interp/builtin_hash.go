package interp

// This file follows hash.rs of brush-builtins: hash, which shows and
// changes the commands that the shell remembers.

import (
	"slices"
	"strconv"
	"strings"
)

// hashUsage is the usage of hash.
const hashUsage = "hash [-lr] [-p pathname] [-dt] [name ...]"

// builtinHash is hash.
func builtinHash(s *Shell, args []string) (int, error) {
	items, names, oe := parseOpts(args[1:], "lrp:dt")
	if oe != nil {
		return s.optFailed("hash", oe, hashUsage), nil
	}
	var list, reset, del, show bool
	path, hasPath := "", false
	for _, it := range items {
		switch it.c {
		case 'l':
			list = true
		case 'r':
			reset = true
		case 'p':
			path, hasPath = it.arg, true
		case 'd':
			del = true
		case 't':
			show = true
		}
	}
	if reset {
		clear(s.hash)
	}
	if len(names) == 0 {
		if del || show {
			s.errorf("hash: -%s: option requires an argument", map[bool]string{true: "d", false: "t"}[del])
			return 1, nil
		}
		if reset {
			return 0, nil
		}
		return s.listHash(list)
	}
	status := 0
	var b strings.Builder
	for _, name := range names {
		switch {
		case del:
			if s.hash[name] == nil {
				s.errorf("hash: %s: not found", name)
				status = 1
			}
			delete(s.hash, name)
		case show:
			e := s.hash[name]
			if e == nil {
				s.errorf("hash: %s: not found", name)
				status = 1
				continue
			}
			switch {
			case list:
				b.WriteString("builtin hash -p " + e.path + " " + name + "\n")
				continue
			case len(names) > 1:
				b.WriteString(name + "\t")
			}
			b.WriteString(e.path + "\n")
		case hasPath:
			if info, err := s.stat(path, false); err == nil && info.IsDir() {
				s.errorf("hash: %s: Is a directory", path)
				status = 1
				continue
			}
			s.hash[name] = &hashEntry{path: path}
		case strings.Contains(name, "/") || s.builtinEnabled(name) || s.funcs[name] != nil:
		default:
			p, err := s.searchPath(name, "")
			if err != nil {
				s.errorf("hash: %s: not found", name)
				status = 1
				continue
			}
			s.hash[name] = &hashEntry{path: p}
		}
	}
	if st, err := s.writeOut("hash", b.String()); st != 0 || err != nil {
		return st, err
	}
	return status, nil
}

// listHash prints the commands that the shell remembers, sorted by name:
// as a table of hits, or with -l as commands that remember them again.
func (s *Shell) listHash(commands bool) (int, error) {
	if len(s.hash) == 0 {
		if commands {
			return 0, nil
		}
		return s.writeOut("hash", "hash: hash table empty\n")
	}
	names := make([]string, 0, len(s.hash))
	for name := range s.hash {
		names = append(names, name)
	}
	slices.Sort(names)
	var b strings.Builder
	if !commands {
		b.WriteString("hits\tcommand\n")
	}
	for _, name := range names {
		e := s.hash[name]
		if commands {
			b.WriteString("builtin hash -p " + setQuote(e.path) + " " + name + "\n")
			continue
		}
		hits := strconv.Itoa(e.hits)
		if len(hits) < 4 {
			hits = strings.Repeat(" ", 4-len(hits)) + hits
		}
		b.WriteString(hits + "\t" + e.path + "\n")
	}
	return s.writeOut("hash", b.String())
}
