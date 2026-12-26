/*-
 * Copyright (c) 1989, 1993
 *	The Regents of the University of California.  All rights reserved.
 *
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

// This file translates compat/unvis.c of tmux (D107).

package tty

import "strings"

// unvis decodes the escapes of vis(3) in s. It returns false when s has an
// escape that it does not know, or ends in one. As in C, a NUL ends the result.
func unvis(s string) (string, bool) {
	if strings.IndexByte(s, '\\') < 0 {
		return s, true
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			continue
		}
		c, n, ok := unvisOne(s[i+1:])
		if !ok {
			return "", false
		}
		if i += n; c >= 0 {
			b.WriteByte(byte(c))
		}
	}
	text, _, _ := strings.Cut(b.String(), "\x00")
	return text, true
}

// unvisOne decodes the escape whose text after the \ is at the start of s. It
// returns the byte, or -1 for an escape that stands for nothing, and the length
// of the text.
func unvisOne(s string) (c, n int, ok bool) {
	// An escape without its end stands for nothing.
	if s == "" {
		return -1, 0, true
	}
	if i := strings.IndexByte(`\nrbavtfsE`, s[0]); i >= 0 {
		return int("\\\n\r\b\a\v\t\f \x1b"[i]), 1, true
	}
	switch s[0] {
	case '\n', '$':
		return -1, 1, true
	case '^':
		if len(s) < 2 {
			return -1, 1, true
		}
		return unvisControl(s[1]), 2, true
	case 'M':
		switch {
		case len(s) < 2 || len(s) < 3 && (s[1] == '-' || s[1] == '^'):
			return -1, len(s), true
		case s[1] == '-':
			return 0x80 | int(s[2]), 3, true
		case s[1] == '^':
			return 0x80 | unvisControl(s[2]), 3, true
		}
		return 0, 0, false
	}
	for n < 3 && n < len(s) && s[n] >= '0' && s[n] <= '7' {
		c = c<<3 + int(s[n]-'0')
		n++
	}
	return c, n, n > 0
}

func unvisControl(c byte) int {
	if c == '?' {
		return 0x7f
	}
	return int(c & 0x1f)
}
