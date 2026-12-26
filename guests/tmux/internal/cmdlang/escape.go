/*
 * Copyright (c) 2010 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file quotes an argument, from args_escape in arguments.c of tmux (D107).

package cmdlang

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Escape returns s as an argument that the parser reads as s again. C has a
// fault here that this function keeps. A text with a double quote, but with
// no space and none of #';${}%, goes in single quotes. The parser does not
// read escapes there, so a backslash or a control character does not come
// back.
func Escape(s string) string {
	if s == "" {
		return "''"
	}
	double := strings.ContainsAny(s, " #';${}%")
	single := !double && strings.Contains(s, `"`)
	if len(s) == 1 && s != " " && (double || single || s == "~") {
		return `\` + s
	}

	escaped := escapeBytes(s, double)
	tilde := ""
	if escaped[0] == '~' {
		tilde = `\`
	}
	switch {
	case double:
		return `"` + tilde + escaped + `"`
	case single:
		return "'" + escaped + "'"
	}
	return tilde + escaped
}

// escapeBytes puts a backslash before the characters that need one, and
// writes each byte that is not visible as an escape. With double, the text is
// for double quotes.
func escapeBytes(s string, double bool) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if _, size := utf8.DecodeRuneInString(s[i:]); size > 1 {
			b.WriteString(s[i : i+size])
			i += size
			continue
		}
		c := s[i]
		i++
		switch {
		case double && c == '$':
			if i < len(s) && (isNameByte(int(s[i]), true) || s[i] == '{') {
				b.WriteByte('\\')
			}
			b.WriteByte('$')
		case c == '\\', double && c == '"':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c >= ' ' && c <= '~':
			b.WriteByte(c)
		case c >= '\a' && c <= '\r':
			b.WriteByte('\\')
			b.WriteByte("abtnvfr"[c-'\a'])
		default:
			fmt.Fprintf(&b, `\%03o`, c)
		}
	}
	return b.String()
}
