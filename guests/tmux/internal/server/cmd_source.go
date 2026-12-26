/*
 * Copyright (c) 2008 Tiago Cunha <me@tiagocunha.org>
 *
 * Permission to use, copy, modify, and distribute this software for any
 * purpose with or without fee is hereby granted, provided that the above
 * copyright notice and this permission notice appear in all copies.
 *
 * THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
 * WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
 * MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
 * ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
 * WHATSOEVER RESULTING FROM LOSS OF MIND, USE, DATA OR PROFITS, WHETHER
 * IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING
 * OUT OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
 */

// This file translates cmd-source-file.c of tmux (D107).

package server

import (
	"os"
	"slices"
	"strings"
	"syscall"

	"github.com/xo/hail/guests/tmux/internal/cerr"
	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/fnmatch"
)

// maxSourceDepth is how many files can read each other.
const maxSourceDepth = 50

// sourceFiles is one source-file that runs.
type sourceFiles struct {
	item *item
	// client is the one of the command. The item has none while it waits, when
	// it is in the queue of the server.
	client *client
	flags  cmdlang.ParseFlags
	files  []string
	// after is the last item that a file gave.
	after  *item
	failed bool
}

func (it *item) cmdSourceFile(args *cmdlang.Args) result {
	s, c := it.srv, it.client
	depth := s.sourceDepthOf(c)
	if *depth >= maxSourceDepth {
		return it.fail("too many nested files")
	}
	*depth++
	r := &sourceFiles{item: it, client: c, after: it}
	if args.Has('q') {
		r.flags |= cmdlang.ParseQuiet
	}
	if args.Has('n') {
		r.flags |= cmdlang.ParseOnly
	}
	if (c == nil || c.flags&clientControl == 0) &&
		(args.Has('v') || it.command.ParseFlags()&cmdlang.ParseVerbose != 0) {
		r.flags |= cmdlang.ParseVerbose
	}
	for _, path := range args.Vector() {
		if args.Has('F') {
			path = it.expand(path)
		}
		if path == "-" {
			r.files = append(r.files, path)
			continue
		}
		pattern := path
		if !strings.HasPrefix(path, "/") {
			pattern = quoteGlob(s.cwdOf(c, nil)) + "/" + path
		}
		files := glob(pattern)
		if len(files) == 0 && !args.Has('q') {
			it.errorf("%s: %s", cerr.Text(syscall.ENOENT), path)
			r.failed = true
		}
		r.files = append(r.files, files...)
	}
	if len(r.files) == 0 {
		r.complete()
		if r.failed {
			return resultError
		}
		return resultNormal
	}
	r.readNext()
	return resultWait
}

// sourceDepthOf returns the count of files that read each other, which each
// client has for itself.
func (s *server) sourceDepthOf(c *client) *int {
	if c == nil {
		return &s.sourceDepth
	}
	return &c.sourceDepth
}

func (r *sourceFiles) readNext() {
	path := r.files[0]
	r.files = r.files[1:]
	r.item.srv.readFile(r.client, path, nil, r.loaded)
}

// loaded queues the commands of a file, behind those of the files before it.
func (r *sourceFiles) loaded(f *file, err error) {
	it, c := r.item, r.client
	if c == nil || c.flags&clientDead == 0 {
		switch {
		case err != nil:
			it.errorf("%s: %s", fileError(err), f.path)
		case len(f.data) != 0:
			last, err := it.srv.loadConfigText(c, f.data, f.path, r.after, &it.target, r.flags)
			if err != nil {
				r.failed = true
			} else if last != nil {
				r.after = last
			}
		}
		if len(r.files) > 0 {
			r.readNext()
			return
		}
	}
	r.complete()
	it.proceed()
}

// complete shows the errors after the commands of the files.
func (r *sourceFiles) complete() {
	s, c := r.item.srv, r.client
	if s.configured.done && r.failed && c != nil && c.session == nil {
		c.exitStatus = 1
	}
	r.after.insertAfter(s.callback("end of source-file", func(it *item) result {
		*s.sourceDepthOf(c)--
		if s.configured.done {
			it.printCauses()
		}
		return resultNormal
	}))
}

// quoteGlob returns a path as a pattern that matches only this path.
func quoteGlob(path string) string {
	var b strings.Builder
	for i := range len(path) {
		c := path[i]
		if c < 0x80 && c != '/' && (c < '0' || c > '9') && (c|0x20 < 'a' || c|0x20 > 'z') {
			b.WriteByte('\\')
		}
		b.WriteByte(c)
	}
	return b.String()
}

// glob returns the files that match a pattern in the order of their names, as
// glob(3) does.
func glob(pattern string) []string {
	if rest, ok := strings.CutSuffix(pattern, "/"); ok && rest != "" {
		// glob(3) finds the files too, and marks the folders.
		found := glob(rest)
		for i, path := range found {
			if st, err := os.Stat(path); err == nil && st.IsDir() {
				found[i] += "/"
			}
		}
		return found
	}
	found := []string{""}
	for pattern != "" && len(found) > 0 {
		n := 0
		for n < len(pattern) && pattern[n] == '/' {
			n++
		}
		slashes := pattern[:n]
		pattern = pattern[n:]
		part := pattern
		if i := strings.IndexByte(pattern, '/'); i >= 0 {
			part = pattern[:i]
		}
		pattern = pattern[len(part):]
		var next []string
		for _, dir := range found {
			next = appendMatches(next, dir+slashes, part)
		}
		found = next
	}
	slices.Sort(found)
	return found
}

// appendMatches adds the files of a folder that match one part of a pattern.
// The folder ends with a slash.
func appendMatches(list []string, dir, part string) []string {
	name, plain := unquoteGlob(part)
	if plain {
		if _, err := os.Lstat(dir + name); err != nil {
			return list
		}
		return append(list, dir+name)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return list
	}
	for _, name := range append([]string{".", ".."}, entryNames(entries)...) {
		// A pattern matches a name with a period only when it starts with one.
		if name[0] == '.' && !strings.HasPrefix(strings.TrimPrefix(part, `\`), ".") {
			continue
		}
		if fnmatch.Match(part, name, false) {
			list = append(list, dir+name)
		}
	}
	return list
}

func entryNames(entries []os.DirEntry) []string {
	list := make([]string, len(entries))
	for i, e := range entries {
		list[i] = e.Name()
	}
	return list
}

// unquoteGlob returns the name that a pattern stands for. It returns false when
// the pattern can match more than one.
func unquoteGlob(part string) (string, bool) {
	var b strings.Builder
	bracket := false
	for i := 0; i < len(part); i++ {
		c := part[i]
		switch {
		case c == '*', c == '?', c == ']' && bracket:
			return "", false
		case c == '[':
			bracket = true
		case c == '\\' && i+1 < len(part):
			i++
			c = part[i]
		}
		b.WriteByte(c)
	}
	return b.String(), true
}
