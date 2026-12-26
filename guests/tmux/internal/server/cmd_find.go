/*
 * Copyright (c) 2009 Nicholas Marriott <nicholas.marriott@gmail.com>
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

package server

import (
	"strings"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
)

func (it *item) cmdFindWindow(args *cmdlang.Args) result {
	tree := &cmdlang.Args{}
	if args.Has('Z') {
		tree.Set('Z', cmdlang.Value{})
	}
	tree.Set('f', cmdlang.StringValue(findFilter(args)))
	return it.openTree(it.target.pane, tree)
}

// findFilter returns the filter for the windows that find-window looks for.
func findFilter(args *cmdlang.Args) string {
	text, _ := args.Text(0)
	suffix, star := "", "*"
	switch {
	case args.Has('r') && args.Has('i'):
		suffix, star = "/ri", ""
	case args.Has('r'):
		suffix, star = "/r", ""
	case args.Has('i'):
		suffix = "/i"
	}
	all := !args.Has('C') && !args.Has('N') && !args.Has('T')
	var list []string
	if all || args.Has('C') {
		list = append(list, "#{C"+suffix+":"+text+"}")
	}
	for _, f := range []struct {
		flag byte
		name string
	}{{'N', "window_name"}, {'T', "pane_title"}} {
		if all || args.Has(f.flag) {
			list = append(list, "#{m"+suffix+":"+star+text+star+",#{"+f.name+"}}")
		}
	}
	filter := list[len(list)-1]
	for i := len(list) - 2; i >= 0; i-- {
		filter = strings.Join([]string{"#{||:", list[i], ",", filter, "}"}, "")
	}
	return filter
}
