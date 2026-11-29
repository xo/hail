package interp

// This file follows bind.rs of brush-builtins: bind, which shows and
// changes the key bindings of the line editor. The output and the errors
// follow bind_builtin of bash 5.3 and the dumpers of readline, in
// builtins/bind.def and bind.c of bash. bind changes the model of
// bind.go, which gives each change to the line editor when the shell has
// one (keybinder.go).

import (
	"slices"
	"strconv"
	"strings"

	"github.com/xo/inputrc"
)

// bindUsage is the usage of bind.
const bindUsage = "bind [-lpsvPSVX] [-m keymap] [-f filename] [-q name] [-u name] [-r keyseq] [-x keyseq:shell-command] [keyseq:readline-function or readline-command]"

// builtinBind is bind.
func builtinBind(s *Shell, args []string) (int, error) {
	if !s.lineEditing() {
		s.errorf("bind: warning: line editing not enabled")
	}
	items, rest, bad := parseOpts(args[1:], "lvpVPsSXf:q:u:m:r:x:")
	if bad != nil {
		return s.optFailed("bind", bad, bindUsage), nil
	}
	s.keys.load(s)
	// A key can change the editing mode while the editor reads a line.
	s.SyncEditingMode()
	set := make(map[byte]string)
	for _, it := range items {
		set[it.c] = it.arg
	}
	has := func(c byte) bool {
		_, ok := set[c]
		return ok
	}
	keymap := s.keys.data.currentKeymap()
	if name, ok := set['m']; ok {
		if _, _, known := keymapPart(name); !known {
			s.errorf("bind: `%s': invalid keymap name", name)
			return 1, nil
		}
		keymap = name
	}
	var out strings.Builder
	flush := func() (int, error) {
		st, err := s.writeOut("bind", out.String())
		out.Reset()
		return st, err
	}
	if has('l') {
		for _, name := range readlineFuncs {
			out.WriteString(name + "\n")
		}
	}
	if has('p') {
		s.keys.data.dumpFunctions(&out, keymap, true)
	}
	if has('P') {
		s.keys.data.dumpFunctions(&out, keymap, false)
	}
	if has('s') {
		s.keys.data.dumpMacros(&out, keymap, true)
	}
	if has('S') {
		s.keys.data.dumpMacros(&out, keymap, false)
	}
	if has('v') {
		for _, v := range readlineVars {
			out.WriteString("set " + v.name + " " + s.keys.data.vars[v.name] + "\n")
		}
	}
	if has('V') {
		for _, v := range readlineVars {
			out.WriteString(v.name + " is set to `" + s.keys.data.vars[v.name] + "'\n")
		}
	}
	if st, err := flush(); st != 0 || err != nil {
		return st, err
	}
	status := 0
	if file, ok := set['f']; ok {
		data, err := s.readFile(file)
		if err != nil {
			s.errorf("bind: %s: cannot read: %s", file, errText(err))
			return 1, nil
		}
		_ = s.keys.parse(s, data, file)
	}
	if name, ok := set['q']; ok {
		seqs := s.keys.data.invokers(keymap, name)
		switch {
		case !slices.Contains(readlineFuncs, name):
			s.errorf("bind: `%s': unknown function name", name)
			status = 1
		case len(seqs) == 0:
			out.WriteString(name + " is not bound to any keys.\n")
			status = 1
		default:
			out.WriteString(name + " can be invoked via " + listSeqs(seqs))
		}
		if st, err := flush(); st != 0 || err != nil {
			return st, err
		}
	}
	if name, ok := set['u']; ok && !slices.Contains(readlineFuncs, name) {
		s.errorf("bind: `%s': unknown function name", name)
		status = 1
	} else if ok {
		d := s.keys.change(s)
		base, prefix, _ := keymapPart(keymap)
		var seqs []string
		for seq, b := range d.binds[base] {
			if strings.HasPrefix(seq, prefix) && !b.Macro && sameFunc(b.Action, name) {
				seqs = append(seqs, seq)
			}
		}
		slices.Sort(seqs)
		for _, seq := range seqs {
			d.unbind(base, seq)
			s.keys.record(s, keyChange{kind: changeUnbind, keymap: base, seq: seq})
		}
	}
	if seq, ok := set['r']; ok {
		d := s.keys.change(s)
		base, prefix, _ := keymapPart(keymap)
		key := prefix + inputrc.Unescape(seq)
		d.unbind(base, key)
		s.keys.record(s, keyChange{kind: changeUnbind, keymap: base, seq: key})
		return 0, nil
	}
	if spec, ok := set['x']; ok {
		if st := s.bindShellCommand(keymap, spec); st != 0 {
			status = st
		}
	}
	if has('X') {
		s.keys.data.dumpShellCommands(&out, keymap)
		if st, err := flush(); st != 0 || err != nil {
			return st, err
		}
	}
	for _, line := range rest {
		text := line
		if has('m') {
			text = "set keymap " + keymap + "\n" + line
		}
		s.bindLine(text, line)
	}
	return status, nil
}

// bindLine binds what one argument of bind says, as a line of an inputrc
// file. It reports a line that readline cannot read, as readline does.
func (s *Shell) bindLine(text, line string) {
	t := strings.TrimLeft(line, " \t")
	if t != "" && t[0] != '"' && t[0] != '\'' && t[0] != '$' && t[0] != '#' &&
		!strings.HasPrefix(t, "set ") && !strings.Contains(t, ":") {
		_, _ = s.files.writer(2).Write([]byte("readline: " + line + ": no key sequence terminator\n"))
		return
	}
	if err := s.keys.parse(s, []byte(text), ""); err != nil {
		_, _ = s.files.writer(2).Write([]byte("readline: " + line + ": " + err.Error() + "\n"))
	}
}

// bindShellCommand binds a key sequence to a shell command, for bind -x.
// spec is a key sequence in double quotes, a colon, and the command, which
// can be in quotes. It returns the status of bind.
func (s *Shell) bindShellCommand(keymap, spec string) int {
	t := strings.TrimLeft(spec, " \t")
	if !strings.HasPrefix(t, `"`) {
		s.errorf("bind: %s: first non-whitespace character is not `\"'", spec)
		return 1
	}
	end := 1
	for end < len(t) && t[end] != '"' {
		if t[end] == '\\' {
			end++
		}
		end++
	}
	if end >= len(t) {
		s.errorf("bind: %s: no closing `\"' in key binding", spec)
		return 1
	}
	seq := inputrc.Unescape(t[1:end])
	rest := t[end+1:]
	colon := strings.IndexByte(rest, ':')
	if colon < 0 {
		s.errorf("bind: %s: missing colon separator", spec)
		return 1
	}
	cmd := strings.TrimLeft(rest[colon+1:], " \t")
	if len(cmd) >= 2 && (cmd[0] == '"' || cmd[0] == '\'') && cmd[len(cmd)-1] == cmd[0] {
		cmd = cmd[1 : len(cmd)-1]
	}
	d := s.keys.change(s)
	c, _ := d.bind(keymap, seq, inputrc.Bind{Action: shellCommandAction})
	if d.shell[c.keymap] == nil {
		d.shell[c.keymap] = make(map[string]string)
	}
	d.shell[c.keymap][c.seq] = cmd
	c.shell = cmd
	s.keys.record(s, c)
	return 0
}

// invokers returns the key sequences of the keymap name that run the
// command fn, in the order of their bytes, as readline gives them.
func (d *keymapData) invokers(name, fn string) []string {
	base, prefix, _ := keymapPart(name)
	var seqs []string
	for seq, b := range d.binds[base] {
		if !b.Macro && sameFunc(b.Action, fn) && strings.HasPrefix(seq, prefix) && len(seq) > len(prefix) {
			seqs = append(seqs, seq[len(prefix):])
		}
	}
	slices.Sort(seqs)
	for i, seq := range seqs {
		seqs[i] = untranslateSeq(seq)
	}
	return seqs
}

// sameFunc reports whether the commands a and b are one command of
// readline. bash adds insert-last-argument as a second name of
// yank-last-arg.
func sameFunc(a, b string) bool {
	if a == b {
		return true
	}
	pair := map[string]string{"insert-last-argument": "yank-last-arg", "yank-last-arg": "insert-last-argument"}
	return pair[a] == b
}

// listSeqs lists at most five key sequences in quotes, as bind -q and bind
// -P do.
func listSeqs(seqs []string) string {
	var b strings.Builder
	for i := 0; i < len(seqs) && i < 5; i++ {
		b.WriteString(`"` + seqs[i] + `"`)
		if i+1 < len(seqs) {
			b.WriteString(", ")
		} else {
			b.WriteString(".\n")
		}
	}
	if len(seqs) > 5 {
		b.WriteString("...\n")
	}
	return b.String()
}

// dumpFunctions writes the bindings of the commands of the keymap name,
// as bind -p does with readable true and as bind -P does with it false.
func (d *keymapData) dumpFunctions(out *strings.Builder, name string, readable bool) {
	out.WriteString("\n")
	for _, fn := range readlineFuncs {
		seqs := d.invokers(name, fn)
		switch {
		case readable && len(seqs) == 0:
			out.WriteString("# " + fn + " (not bound)\n")
		case readable:
			for _, seq := range seqs {
				out.WriteString(`"` + seq + `": ` + fn + "\n")
			}
		case len(seqs) == 0:
			out.WriteString(fn + " is not bound to any keys\n")
		default:
			out.WriteString(fn + " can be found on " + listSeqs(seqs))
		}
	}
}

// dumpMacros writes the macros of the keymap name, as bind -s does with
// readable true and as bind -S does with it false.
func (d *keymapData) dumpMacros(out *strings.Builder, name string, readable bool) {
	base, prefix, _ := keymapPart(name)
	var seqs []string
	for seq, b := range d.binds[base] {
		if b.Macro && strings.HasPrefix(seq, prefix) && len(seq) > len(prefix) {
			seqs = append(seqs, seq)
		}
	}
	slices.Sort(seqs)
	for _, seq := range seqs {
		key, value := untranslateSeq(seq[len(prefix):]), untranslateMacro(d.binds[base][seq].Action)
		if readable {
			out.WriteString(`"` + key + `": "` + value + "\"\n")
		} else {
			out.WriteString(key + " outputs " + value + "\n")
		}
	}
}

// dumpShellCommands writes the shell commands of bind -x in the keymap
// name, as bind -X does.
func (d *keymapData) dumpShellCommands(out *strings.Builder, name string) {
	base, prefix, _ := keymapPart(name)
	var seqs []string
	for seq := range d.shell[base] {
		if strings.HasPrefix(seq, prefix) && len(seq) > len(prefix) {
			seqs = append(seqs, seq)
		}
	}
	slices.Sort(seqs)
	for _, seq := range seqs {
		out.WriteString(`"` + untranslateSeq(seq[len(prefix):]) + `" "` + untranslateMacro(d.shell[base][seq]) + "\"\n")
	}
}

// untranslateSeq writes a key sequence as readline shows it, as
// _rl_get_keyname does for each key: \e for Esc, \C- for a control key, an
// octal escape for a key above 0x7f, and a backslash before '"' and '\'.
func untranslateSeq(seq string) string {
	var b strings.Builder
	for i := 0; i < len(seq); i++ {
		c := seq[i]
		switch {
		case c >= 0x80:
			b.WriteString(`\` + strconv.FormatInt(int64(c), 8))
			continue
		case c == 0x1b:
			b.WriteString(`\e`)
			continue
		case c < 0x20:
			b.WriteString(`\C-`)
			c = lowerByte(c | 0x40)
		case c == 0x7f:
			b.WriteString(`\C-?`)
			continue
		}
		switch {
		case c == 0x1b:
			b.WriteString(`\e`)
			continue
		case c == '\\' || c == '"':
			b.WriteByte('\\')
		}
		b.WriteByte(c)
	}
	return b.String()
}

// untranslateMacro writes the text of a macro as readline shows it, as
// _rl_untranslate_macro_value does. A byte above 0x7f is \M- and the byte
// without its top bit, so that 0xe1 is \M-a and 0x81 is \M-\C-a.
func untranslateMacro(text string) string {
	var b strings.Builder
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c >= 0x80 {
			b.WriteString(`\M-`)
			c &= 0x7f
		}
		switch {
		case c == 0x1b:
			b.WriteString(`\e`)
		case c < 0x20:
			b.WriteString(`\C-`)
			b.WriteByte(lowerByte(c | 0x40))
		case c == 0x7f:
			b.WriteString(`\C-?`)
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// lowerByte returns the ASCII letter c in lower case, and any other byte
// as it is.
func lowerByte(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}
