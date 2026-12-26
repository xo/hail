/*-
 * Copyright (c) 1989, 1993
 *	The Regents of the University of California.  All rights reserved.
 *
 * Redistribution and use in source and binary forms, with or without
 * modification, are permitted provided that the following conditions
 * are met:
 * 1. Redistributions of source code must retain the above copyright
 *    notice, this list of conditions and the following disclaimer.
 * 2. Redistributions in binary form must reproduce the above copyright
 *    notice, this list of conditions and the following disclaimer in the
 *    documentation and/or other materials provided with the distribution.
 * 3. Neither the name of the University nor the names of its contributors
 *    may be used to endorse or promote products derived from this software
 *    without specific prior written permission.
 *
 * THIS SOFTWARE IS PROVIDED BY THE REGENTS AND CONTRIBUTORS ``AS IS'' AND
 * ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE
 * IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE
 * ARE DISCLAIMED.  IN NO EVENT SHALL THE REGENTS OR CONTRIBUTORS BE LIABLE
 * FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL
 * DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS
 * OR SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION)
 * HOWEVER CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT
 * LIABILITY, OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY
 * OUT OF THE USE OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF
 * SUCH DAMAGE.
 */

// This file translates compat/vis.c of tmux (D107).

package char

import "strings"

// VisFlags says which bytes Vis writes as an escape, and how.
type VisFlags uint16

// The flags of vis(3) that tmux uses.
const (
	// VisOctal writes \ and three octal digits.
	VisOctal VisFlags = 0x01
	// VisCStyle writes an escape of C such as \n where there is one.
	VisCStyle VisFlags = 0x02
	// VisSpace, VisTab and VisNewline escape these characters too.
	VisSpace   VisFlags = 0x04
	VisTab     VisFlags = 0x08
	VisNewline VisFlags = 0x10
	VisWhite            = VisSpace | VisTab | VisNewline
	// VisSafe keeps the bell, the backspace and the carriage return.
	VisSafe VisFlags = 0x20
	// VisNoSlash writes no \ before an escape or another \.
	VisNoSlash VisFlags = 0x40
	// VisGlob escapes the characters of a pattern and #.
	VisGlob VisFlags = 0x100
	// VisQuote writes \ before a double quote, and before a dollar sign that
	// starts a variable.
	VisQuote VisFlags = 0x200
	// VisAll escapes every character.
	VisAll VisFlags = 0x400
)

func isGraph(c byte) bool {
	return c > ' ' && c < 0x7f
}

func isMagic(c byte) bool {
	return c == '*' || c == '?' || c == '[' || c == '#'
}

func visible(c byte, flags VisFlags) bool {
	if c != '\\' && flags&VisAll != 0 {
		return false
	}
	switch c {
	case ' ':
		return flags&VisSpace == 0
	case '\t':
		return flags&VisTab == 0
	case '\n':
		return flags&VisNewline == 0
	case '\b', '\a', '\r':
		return flags&VisSafe != 0
	}
	return isGraph(c) && (flags&VisGlob == 0 || !isMagic(c) || flags&VisSafe != 0)
}

// Vis adds the byte c to dst in a form that a terminal shows. next is the byte
// after c, or 0.
func Vis(dst []byte, c byte, flags VisFlags, next byte) []byte {
	if visible(c, flags) {
		if c == '"' && flags&VisQuote != 0 || c == '\\' && flags&VisNoSlash == 0 {
			dst = append(dst, '\\')
		}
		return append(dst, c)
	}
	if flags&VisCStyle != 0 {
		if c == 0 {
			dst = append(dst, '\\', '0')
			if next >= '0' && next <= '7' {
				dst = append(dst, '0', '0')
			}
			return dst
		}
		if i := strings.IndexByte("\n\r\b\a\v\t\f ", c); i >= 0 {
			return append(dst, '\\', "nrbavtfs"[i])
		}
	}
	if c&0x7f == ' ' || flags&VisOctal != 0 || flags&VisGlob != 0 && isMagic(c) {
		return append(dst, '\\', c>>6+'0', c>>3&7+'0', c&7+'0')
	}
	if flags&VisNoSlash == 0 {
		dst = append(dst, '\\')
	}
	if c&0x80 != 0 {
		c &= 0x7f
		dst = append(dst, 'M')
	}
	switch {
	case c == 0x7f:
		return append(dst, '^', '?')
	case c < ' ':
		return append(dst, '^', c+'@')
	}
	return append(dst, '-', c)
}
