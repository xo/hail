package interp

// This file follows hash.rs of brush-builtins: hash, which shows and
// changes the commands that the shell remembers.

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
)

// hashUsage is the usage of hash.
const hashUsage = "hash [-lr] [-p pathname] [-dt] [name ...]"

// builtinHash is hash.
func builtinHash(s *Shell, args []string) (int, error) {
	if !s.opts.on("hashall") {
		// bash checks this before the options.
		s.errorf("hash: hashing disabled")
		return 1, nil
	}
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
	if len(names) == 0 {
		// bash checks -d and -t first, before -r clears the table.
		if del || show {
			s.errorf("hash: -%s: option requires an argument", map[bool]string{true: "d", false: "t"}[del])
			return 1, nil
		}
		if hasPath {
			_, _ = s.files.writer(2).Write([]byte("hash: usage: " + hashUsage + "\n"))
			return 2, nil
		}
		if !reset {
			return s.listHash(list)
		}
	}
	if reset {
		clear(s.hash)
		if len(names) == 0 {
			return 0, nil
		}
	}
	if hasPath && !show {
		if err := s.restrictedHash(path); err != nil {
			s.errorf("hash: %s", err)
			return 1, nil
		}
	}
	status := 0
	var b strings.Builder
	for _, name := range names {
		switch {
		case show:
			p, ok := s.hashSearch(name)
			if !ok {
				s.errorf("hash: %s: not found", name)
				status = 1
				continue
			}
			switch {
			case list:
				b.WriteString("builtin hash -p " + p + " " + name + "\n")
				continue
			case len(names) > 1:
				b.WriteString(name + "\t")
			}
			b.WriteString(p + "\n")
		case strings.Contains(name, "/"):
			// bash skips a name with a "/", which is never looked up.
		case hasPath:
			if info, err := s.stat(path, false); err == nil && info.IsDir() {
				s.errorf("hash: %s: Is a directory", path)
				status = 1
				continue
			}
			s.hashPut(name, path, 0, true)
		case del:
			if s.hash[name] == nil {
				s.errorf("hash: %s: not found", name)
				status = 1
			}
			delete(s.hash, name)
		case s.builtinEnabled(name) || s.funcs[name] != nil:
		default:
			// bash removes the command first, so it moves in the table,
			// and it stays out when no file runs.
			delete(s.hash, name)
			p, dot, ok := s.findUserCommand(name)
			if !ok || !s.executableFile(p) {
				s.errorf("hash: %s: not found", name)
				status = 1
				continue
			}
			s.hashPut(name, p, 0, false)
			s.hash[name].chkDot = dot
		}
	}
	if st, err := s.writeOut("hash", b.String()); st != 0 || err != nil {
		return st, err
	}
	return status, nil
}

// findUserCommand finds the file of the command name in PATH, as
// find_user_command of bash does for hash. With PATH unset or empty, the
// file is name itself, which may not exist. dot is as searchPathDot gives
// it.
func (s *Shell) findUserCommand(name string) (path string, dot, ok bool) {
	if p, set := s.vars.get("PATH"); !set || p == "" {
		return name, false, true
	}
	path, dot, err := s.searchPathDot(name, "")
	return path, dot, err == nil
}

// listHash prints the commands that the shell remembers, in the order of
// the table of bash: as a table of hits, or with -l as commands that
// remember them again.
func (s *Shell) listHash(commands bool) (int, error) {
	if len(s.hash) == 0 {
		if commands {
			return 0, nil
		}
		return s.writeOut("hash", "hash: hash table empty\n")
	}
	names := s.hashOrder()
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

// hashSeq counts the commands that shells added to their tables, for the
// order of hash.
var hashSeq atomic.Int64

// hashPut remembers path for the command name, with hits. With keep, a
// command that the table holds keeps its place, as hash_insert of bash
// keeps it.
func (s *Shell) hashPut(name, path string, hits int, keep bool) {
	if e := s.hash[name]; e != nil && keep {
		e.path, e.hits, e.chkDot = path, hits, false
		return
	}
	s.hash[name] = &hashEntry{path: path, hits: hits, seq: hashSeq.Add(1)}
}

// hashOrder returns the names of the commands that the shell remembers, in
// the order that bash walks its table of them, of 256 buckets.
func (s *Shell) hashOrder() []string {
	names := make([]string, 0, len(s.hash))
	for name := range s.hash {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Compare(s.hash[a].seq, s.hash[b].seq)
	})
	return bashTableOrder(names, 256)
}

// bashTableOrder returns names, which are in the order that they went into
// a hash table of bash with n buckets, in the order that hash_walk of
// hashlib.c walks the table: by bucket, chosen by hash_string, the newest
// name of a bucket first. The table grows four times larger when it holds
// twice as many names as buckets.
func bashTableOrder(names []string, n int) []string {
	buckets := make([][]string, n)
	add := func(name string) {
		i := bashHashString(name) & uint32(len(buckets)-1)
		buckets[i] = append([]string{name}, buckets[i]...)
	}
	count := 0
	for _, name := range names {
		if count >= 2*len(buckets) {
			old := buckets
			buckets = make([][]string, 4*len(old))
			for _, list := range old {
				for _, name := range list {
					add(name)
				}
			}
		}
		add(name)
		count++
	}
	out := make([]string, 0, len(names))
	for _, list := range buckets {
		out = append(out, list...)
	}
	return out
}

// bashHashString is hash_string of hashlib.c of bash, a hash of FNV-1 that
// reads each byte as a signed char.
func bashHashString(s string) uint32 {
	h := uint32(2166136261)
	for i := 0; i < len(s); i++ {
		h *= 16777619
		h ^= uint32(int32(int8(s[i])))
	}
	return h
}
