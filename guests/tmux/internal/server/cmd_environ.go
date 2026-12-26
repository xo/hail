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

// This file translates cmd-set-environment.c and cmd-show-environment.c of tmux (D107).

package server

import (
	"strings"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/environ"
)

// chosenEnviron returns the environment of the flags -g and -t. It returns nil
// after an error.
func (it *item) chosenEnviron(args *cmdlang.Args) *environ.Env {
	if args.Has('g') {
		return it.srv.environ
	}
	if ses := it.target.session; ses != nil {
		return ses.environ
	}
	if name, ok := args.Get('t'); ok {
		it.errorf("no such session: %s", name)
	} else {
		it.errorf("no current session")
	}
	return nil
}

func (it *item) cmdSetEnvironment(args *cmdlang.Args) result {
	name, _ := args.Text(0)
	switch {
	case name == "":
		return it.fail("empty variable name")
	case strings.Contains(name, "="):
		return it.fail("variable name contains =")
	}
	value, given := args.Text(1)
	if given && args.Has('F') {
		value = it.expand(value)
	}
	env := it.chosenEnviron(args)
	switch {
	case env == nil:
		return resultError
	case args.Has('u'):
		if given {
			return it.fail("can't specify a value with -u")
		}
		env.Unset(name)
	case args.Has('r'):
		if given {
			return it.fail("can't specify a value with -r")
		}
		env.Clear(name)
	case !given:
		return it.fail("no value specified")
	default:
		var flags environ.Flags
		if args.Has('h') {
			flags = environ.Hidden
		}
		env.Set(name, flags, value)
	}
	return resultNormal
}

func (it *item) cmdShowEnvironment(args *cmdlang.Args) result {
	if name, ok := args.Get('t'); ok && it.target.session == nil {
		return it.fail("no such session: %s", name)
	}
	env := it.chosenEnviron(args)
	if env == nil {
		return resultError
	}
	if name, ok := args.Text(0); ok {
		e, ok := env.Find(name)
		if !ok {
			return it.fail("unknown variable: %s", name)
		}
		it.printVariable(args, e)
		return resultNormal
	}
	for e := range env.All() {
		it.printVariable(args, e)
	}
	return resultNormal
}

// printVariable shows a variable. With -s, a shell can read it.
func (it *item) printVariable(args *cmdlang.Args, e environ.Entry) {
	if args.Has('h') != (e.Flags&environ.Hidden != 0) {
		return
	}
	switch shell := args.Has('s'); {
	case shell && e.Cleared:
		it.printf("unset %s;", e.Name)
	case shell:
		value := strings.NewReplacer("$", `\$`, "`", "\\`", `"`, `\"`, `\`, `\\`).Replace(e.Value)
		it.printf("%s=\"%s\"; export %s;", e.Name, value, e.Name)
	case e.Cleared:
		it.printf("-%s", e.Name)
	default:
		it.printf("%s=%s", e.Name, e.Value)
	}
}
