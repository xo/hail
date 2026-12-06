package interp

// This file is not a port. brush has no select command. It follows
// execute_select_command, select_query and print_select_list in
// execute_cmd.c of bash.

import (
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/xo/hail/expand"
	"github.com/xo/hail/syntax"
)

// runSelect runs a select command. It prints a menu of the words on the
// standard error, with the prompt PS3, and reads a line into REPLY. A
// number of the menu sets the variable to its word, and any other line
// sets it to nothing, and the body runs. An empty line prints the menu
// again. The command ends at a break, or at the end of the input, with
// status 1.
func (s *Shell) runSelect(c *syntax.ForClauseCommand) error {
	if !validName(c.VariableName) {
		s.errorf("`%s': not a valid identifier", c.VariableName)
		if s.opts.on("posix") && !s.opts.interactive {
			s.status = 2
			return &exitError{status: 2}
		}
		s.status = 1
		return nil
	}
	if loc, ok := c.Location(); ok {
		s.line = s.lineBase + loc.Start.Line
	}
	var values []string
	if c.Values == nil {
		values = append(values, s.params...)
	} else {
		for _, w := range c.Values {
			fields, err := expand.Fields(s.expandConfig(), w.Value)
			if err != nil {
				return s.expandFailed(err)
			}
			values = append(values, fields...)
		}
	}
	s.status = 0
	if len(values) == 0 {
		return nil
	}
	s.loopDepth++
	defer func() { s.loopDepth-- }()
	header := "select " + c.VariableName
	if c.Values != nil {
		header += " in"
		for _, w := range c.Values {
			header += " " + w.Value
		}
	}
	if err := s.runDebugTrap(header); err != nil && err != errSkip {
		return err
	}
	showMenu := true
	for {
		prompt, ok := s.vars.get("PS3")
		if !ok {
			prompt = "#? "
		}
		choice, ok, err := s.selectQuery(values, prompt, showMenu)
		if err != nil {
			return err
		}
		if !ok {
			s.status = 1
			return nil
		}
		// Unlike for, select assigns the variable that a name reference
		// refers to, as bind_variable of bash does.
		if err := s.assignVar(c.VariableName, choice, false); err != nil {
			return s.loopVarFailed(err)
		}
		end, err := s.loopControl(s.runList(&c.Body.List))
		s.reapLoop()
		if end {
			return err
		}
		// As in ksh, the menu comes again only after an empty line.
		reply, _ := s.vars.get("REPLY")
		showMenu = reply == ""
	}
}

// selectQuery prints the menu of values when menu is true, and the prompt,
// and reads a line into REPLY, as read with no options does. An empty line
// prints the menu again. It returns the word whose number the line holds,
// or "" for any other line. ok is false when the read fails, as at the end
// of the input, and selectQuery then prints a new line on the standard
// output, as bash does.
func (s *Shell) selectQuery(values []string, prompt string, menu bool) (string, bool, error) {
	cols := 80
	if v, ok := s.vars.get("COLUMNS"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
			cols = n
		}
	}
	maxLen := 0
	for _, v := range values {
		maxLen = max(maxLen, s.displayLen(v))
	}
	indexLen := len(strconv.Itoa(len(values)))
	maxLen += indexLen + 4
	stderr := s.files.writer(2)
	for {
		if menu {
			_, _ = io.WriteString(stderr, selectMenu(values, cols, maxLen, indexLen, s.displayLen))
		}
		_, _ = io.WriteString(stderr, prompt)
		status, err := builtinRead(s, []string{"read"})
		if err != nil {
			return "", false, err
		}
		if status != 0 {
			_, _ = io.WriteString(s.files.writer(1), "\n")
			return "", false, nil
		}
		reply, ok := s.vars.get("REPLY")
		if !ok {
			return "", false, nil
		}
		if reply == "" {
			menu = true
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSpace(reply), 10, 64)
		if err != nil || n < 1 || n > int64(len(values)) {
			return "", true, nil
		}
		return values[n-1], true, nil
	}
}

// displayLen returns the number of columns that bash counts for text: its
// characters in a UTF-8 locale, and its bytes otherwise.
func (s *Shell) displayLen(text string) int {
	if s.utf8Locale() {
		return utf8.RuneCountInString(text)
	}
	return len(text)
}

// selectMenu returns the menu of values, in columns across a line of cols
// columns, as print_select_list of bash prints it. maxLen is the width of
// a column, and indexLen the width of the largest number.
func selectMenu(values []string, cols, maxLen, indexLen int, width func(string) int) string {
	n := len(values)
	c := max(cols/maxLen, 1)
	rows := n/c + min(n%c, 1)
	c = n/rows + min(n%rows, 1)
	if rows == 1 {
		rows, c = c, 1
	}
	firstLen := len(strconv.Itoa(rows))
	var b strings.Builder
	for row := range rows {
		ind, pos := row, 0
		for {
			w := indexLen
			if pos == 0 {
				w = firstLen
			}
			num := strconv.Itoa(ind + 1)
			b.WriteString(strings.Repeat(" ", max(w-len(num), 0)))
			b.WriteString(num)
			b.WriteString(") ")
			b.WriteString(values[ind])
			elemLen := width(values[ind]) + w + 2
			ind += rows
			if ind >= n {
				break
			}
			selectIndent(&b, pos+elemLen, pos+maxLen)
			pos += maxLen
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// selectIndent writes tabs and spaces from the column from to the column
// to, with tab stops of 8, as indent of bash does.
func selectIndent(b *strings.Builder, from, to int) {
	const tabSize = 8
	for from < to {
		if to/tabSize > from/tabSize {
			b.WriteByte('\t')
			from += tabSize - from%tabSize
		} else {
			b.WriteByte(' ')
			from++
		}
	}
}
