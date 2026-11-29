package interp

// This file follows history.rs of brush-builtins: history, which shows and
// changes the history. Where brush and bash differ, it follows history.def
// of bash 5.3.

import (
	"strconv"
	"strings"
)

// historyUsage is the usage of history, as bash prints it.
const historyUsage = "history [-c] [-d offset] [n] or history -anrw [filename] or history -ps arg [arg...]"

// builtinHistory is history.
func builtinHistory(s *Shell, args []string) (int, error) {
	opts, rest, oerr := parseOpts(args[1:], "acd:npsrw")
	if oerr != nil {
		return s.optFailed("history", oerr, historyUsage), nil
	}
	flags := make(map[byte]bool)
	var deleteArg string
	for _, o := range opts {
		flags[o.c] = true
		if o.c == 'd' {
			deleteArg = o.arg
		}
	}
	n := 0
	for _, c := range "anrw" {
		if flags[byte(c)] {
			n++
		}
	}
	if n > 1 {
		s.errorf("history: cannot use more than one of -anrw")
		return 1, nil
	}
	if flags['c'] {
		s.clearHistory()
		if len(rest) == 0 {
			return 0, nil
		}
	}
	switch {
	case flags['s']:
		if len(rest) > 0 {
			s.pushHistory(strings.Join(rest, " "))
		}
		return 0, nil
	case flags['p']:
		return s.historyPrint(rest)
	case flags['d']:
		return s.historyDelete(deleteArg), nil
	case !flags['a'] && !flags['n'] && !flags['r'] && !flags['w'] && !flags['c']:
		return s.historyList(rest)
	}
	name := ""
	if len(rest) > 0 {
		name = rest[0]
	} else {
		v, ok := s.vars.get("HISTFILE")
		if !ok || v == "" {
			s.errorf("history: HISTFILE: parameter null or not set")
			return 0, nil
		}
		name = v
	}
	if s.hasSlash(name) && s.refused("history", name) {
		return 1, nil
	}
	h := s.hist
	var err error
	switch {
	case flags['a']:
		if h.session > 0 {
			err = s.appendHistoryFile(name, h.session)
			if err == nil {
				h.inFile += h.session
			}
		}
		h.session = 0
	case flags['w']:
		err = s.writeHistoryFile(name, true)
	case flags['r']:
		err = s.readHistoryFile(name, 0)
	case flags['n']:
		old, base := h.inFile, h.base
		err = s.readHistoryFile(name, old)
		if err == nil && !s.opts.shopt["histappend"] {
			h.session += h.inFile - old + h.base - base
		}
	}
	if err != nil {
		return 1, nil
	}
	return 0, nil
}

// pushHistory adds line as an entry, in place of the entry of the line of
// history -s itself, as push_history of bash does.
func (s *Shell) pushHistory(line string) {
	h := s.hist
	if s.opts.on("history") && !h.pushed && h.lastAdded {
		if !s.deleteLastEntry() {
			return
		}
	}
	s.checkAddHistory(line)
	h.pushed = true
}

// historyList prints the history, or its newest count entries, as history
// with no option does.
func (s *Shell) historyList(rest []string) (int, error) {
	h := s.hist
	start := 0
	if len(rest) > 0 {
		if len(rest) > 1 {
			s.errorf("history: too many arguments")
			return 2, &discardError{status: 2}
		}
		n, err := strconv.ParseInt(rest[0], 10, 64)
		if err != nil {
			s.errorf("history: %s: numeric argument required", rest[0])
			return 2, nil
		}
		if n < 0 {
			n = -n
		}
		if n < int64(len(h.entries)) {
			start = len(h.entries) - int(n)
		}
	}
	var b strings.Builder
	for i := start; i < len(h.entries); i++ {
		e := h.entries[i]
		num := strconv.Itoa(i + h.base)
		if len(num) < 5 {
			num = strings.Repeat(" ", 5-len(num)) + num
		}
		b.WriteString(num + "  " + s.histTime(e) + e.line + "\n")
	}
	return s.writeOut("history", b.String())
}

// historyDelete deletes the entry or the range of entries that arg names,
// as history -d does. A negative offset counts back from the end, where -1
// is the line of history -d itself.
func (s *Shell) historyDelete(arg string) int {
	h := s.hist
	outOfRange := func() int {
		s.errorf("history: %s: history position out of range", arg)
		return 1
	}
	rangeAt := -1
	if len(arg) > 1 {
		if i := strings.IndexByte(arg[1:], '-'); i >= 0 {
			rangeAt = i + 1
		}
	}
	if rangeAt > 0 {
		startText, endText := arg[:rangeAt], arg[rangeAt+1:]
		start, err1 := strconv.ParseInt(startText, 10, 64)
		end, err2 := strconv.ParseInt(endText, 10, 64)
		if err1 != nil || err2 != nil {
			return outOfRange()
		}
		length := int64(len(h.entries))
		index := func(n int64, text string) (int64, bool) {
			switch {
			case strings.HasPrefix(text, "-") && n < 0:
				n += length
			case n > 0:
				n -= int64(h.base)
			}
			return n, n >= 0 && n < length
		}
		first, ok := index(start, startText)
		if !ok {
			// bash names only the start of the range here.
			s.errorf("history: %s: history position out of range", startText)
			return 1
		}
		last, ok := index(end, endText)
		if !ok {
			s.errorf("history: %s: history position out of range", endText)
			return 1
		}
		if first > last {
			return 1
		}
		for i := last; i >= first; i-- {
			s.deleteEntry(int(i))
		}
		return 0
	}
	n, err := strconv.ParseInt(arg, 10, 64)
	if err != nil {
		s.errorf("history: %s: invalid number", arg)
		return 1
	}
	var idx int64
	if strings.HasPrefix(arg, "-") && n < 0 {
		idx = int64(len(h.entries)) + n
		if idx < 0 {
			return outOfRange()
		}
	} else {
		if n < int64(h.base) || n >= int64(h.base+len(h.entries)) {
			return outOfRange()
		}
		idx = n - int64(h.base)
	}
	if !s.deleteEntry(int(idx)) {
		return 1
	}
	return 0
}

// historyPrint expands the history references of each argument and prints
// the result, as history -p does. The line of history -p itself leaves the
// history first.
func (s *Shell) historyPrint(args []string) (int, error) {
	h := s.hist
	if !h.pushed && h.lastAdded && !s.deleteLastEntry() {
		return 1, nil
	}
	var b strings.Builder
	for _, a := range args {
		out, _, err := s.expandHistoryLine(a)
		if err != nil {
			if st, werr := s.writeOut("history", b.String()); st != 0 || werr != nil {
				return st, werr
			}
			s.errorf("history: %s: history expansion failed", a)
			return 1, nil
		}
		b.WriteString(out + "\n")
	}
	return s.writeOut("history", b.String())
}
