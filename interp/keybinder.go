package interp

// This file joins the model of the key bindings in bind.go to the line
// editor of an interactive shell, a KeyBinder. bash has one set of keymaps,
// those of readline. hail has two: the model, which bind prints, and the
// keymaps of rline, which run the keys. Each change to the model goes to
// the editor, so that the two stay in step.

import (
	"errors"
	"strconv"
	"strings"
	"sync"

	"github.com/xo/inputrc"
)

// SetKeyBinder gives the shell the line editor of its terminal, so that
// each change to the key bindings goes to it, as well as to the model that
// bind prints. The editor read the defaults of readline and the inputrc
// file of the user itself. SetKeyBinder then gives it the bindings that
// bash adds to those of readline, the changes that waited for it, such as
// those of bind in a startup file and of config.yaml, and the editing mode.
// A nil b takes the editor away.
func (s *Shell) SetKeyBinder(b KeyBinder) {
	k := s.keys
	k.editor = nil
	if b == nil {
		return
	}
	k.load(s)
	k.editor = b
	s.bindBashDefaults()
	pending := k.pending
	k.pending = nil
	for _, c := range pending {
		s.applyKeyChange(c, false)
	}
	if mode := k.data.vars["editing-mode"]; b.Variables()["editing-mode"] != mode {
		s.applyKeyChange(keyChange{kind: changeSet, name: "editing-mode", value: mode}, false)
	}
}

// SyncEditingMode takes the editing mode of the editor into the model and
// into the options vi and emacs. A key can change the mode while the
// editor reads a line, as Ctrl-Alt-J does in emacs mode, and readline
// then holds the mode that set -o and bind -v show, as in bash.
func (s *Shell) SyncEditingMode() {
	k := s.keys
	if k.editor == nil || k.data == nil {
		return
	}
	mode := k.editor.Variables()["editing-mode"]
	if mode == "" || mode == k.data.vars["editing-mode"] {
		return
	}
	k.change(s).setVar("editing-mode", mode)
	s.editingModeSet(mode)
}

// setMode sets the editing mode of readline, as set -o vi and set -o emacs
// do. Before the shell reads the keymaps, the mode waits for them.
func (k *keymaps) setMode(s *Shell, mode string) {
	if k.data == nil {
		k.mode = mode
		return
	}
	k.change(s).setVar("editing-mode", mode)
	k.record(s, keyChange{kind: changeSet, name: "editing-mode", value: mode})
}

// editingModeSet follows a change of the editing mode of readline in the
// options vi and emacs. They say the mode while the shell edits its lines,
// and are both off when it does not, as in bash.
func (s *Shell) editingModeSet(mode string) {
	if s.opts.set["vi"] || s.opts.set["emacs"] {
		s.opts.set["vi"] = mode == "vi"
		s.opts.set["emacs"] = mode != "vi"
	}
}

// bashDefaults returns the bindings that bash starts with, by keymap and
// by the bytes of the key sequence, from defaultBindings.
var bashDefaults = sync.OnceValue(func() map[string]map[string]inputrc.Bind {
	out := make(map[string]map[string]inputrc.Bind, len(defaultBindings))
	for name, text := range defaultBindings {
		cfg := inputrc.NewConfig()
		_ = inputrc.Parse(strings.NewReader("set keymap "+name+"\n"+text), cfg, inputrc.WithApp("bash"))
		out[name] = make(map[string]inputrc.Bind)
		for _, binds := range cfg.Binds {
			for seq, b := range binds {
				out[name][seq] = b
			}
		}
	}
	return out
})

// readlineKeymap is the name that the defaults of readline in inputrc give
// to each keymap of the model.
var readlineKeymap = map[string]string{
	"emacs":     "emacs",
	"vi-move":   "vi-command",
	"vi-insert": "vi-insert",
}

// bindBashDefaults gives the editor the bindings that bash adds to those
// of readline, such as "\e/" to complete-filename and "\C-x\C-e" to
// edit-and-execute-command, where the model still holds them. A key that
// bash binds to a function that the editor does not have keeps what
// readline binds it to, such as = of vi command mode, which runs
// vi-complete in place of bash-vi-complete.
func (s *Shell) bindBashDefaults() {
	d := s.keys.data
	readline := inputrc.DefaultBinds()
	for keymap, binds := range bashDefaults() {
		ours := readline[readlineKeymap[keymap]]
		for seq, b := range binds {
			if rl, ok := ours[seq]; ok && rl == b {
				continue
			}
			if cur, ok := d.binds[keymap][seq]; !ok || cur != b {
				// The inputrc file changed it, and the editor read that.
				continue
			}
			s.applyKeyChange(keyChange{kind: changeBind, keymap: keymap, seq: seq, bind: b}, true)
		}
	}
}

// editorFunction returns the name of the function of readline that the
// editor knows for name. bash adds insert-last-argument as a second name of
// yank-last-arg.
func editorFunction(name string) string {
	if name == "insert-last-argument" {
		return "yank-last-arg"
	}
	return name
}

// applyKeyChange gives one change to the editor. With quiet false, the
// change comes from the user, and a fault is printed, as bash prints the
// same fault. A key that the user binds to a function that the editor does
// not have then runs nothing, so that it does not run what it ran before.
func (s *Shell) applyKeyChange(c keyChange, quiet bool) {
	ed := s.keys.editor
	seq := untranslateSeq(c.seq)
	var err error
	switch c.kind {
	case changeBind:
		switch {
		case c.bind.Action == shellCommandAction:
			err = ed.BindShellCommand(c.keymap, seq, c.shell)
		case c.bind.Macro:
			err = ed.Bind(c.keymap, seq, `"`+inputrc.EscapeMacro(c.bind.Action)+`"`)
		default:
			err = ed.Bind(c.keymap, seq, editorFunction(c.bind.Action))
			if errors.Is(err, ErrUnknownFunction) && !quiet {
				_ = ed.Unbind(c.keymap, seq)
			}
		}
	case changeUnbind:
		err = ed.Unbind(c.keymap, seq)
	case changeSet:
		// keymap is a variable of readline that bind -v prints, and a
		// directive of the parser of inputrc for the editor.
		if c.name == "keymap" {
			return
		}
		err = ed.SetVariable(c.name, c.value)
	}
	if err != nil && !quiet {
		s.keyChangeFailed(c, err)
	}
}

// keyChangeFailed prints the fault of the editor with a change, in the
// words of bash where bash has the same fault. A function or a key
// sequence that bash takes and the editor does not get words of hail.
func (s *Shell) keyChangeFailed(c keyChange, err error) {
	switch {
	case errors.Is(err, ErrUnknownFunction):
		s.errorf("bind: `%s': hail does not support this function yet", c.bind.Action)
	case errors.Is(err, ErrUnknownKeymap):
		s.errorf("bind: `%s': invalid keymap name", c.keymap)
	case errors.Is(err, ErrInvalidSequence):
		s.errorf("bind: `%s': hail cannot bind this key sequence", untranslateSeq(c.seq))
	case errors.Is(err, ErrUnknownVariable):
		_, _ = s.files.writer(2).Write([]byte("readline: " + c.name + ": unknown variable name\n"))
	case errors.Is(err, ErrInvalidValue):
		_, _ = s.files.writer(2).Write([]byte("readline: " + c.name + ": could not set value to `" + c.value + "'\n"))
	default:
		s.errorf("bind: %s", err.Error())
	}
}

// keyCommandVars are the variables that bind -x sets for its command.
var keyCommandVars = []string{"READLINE_LINE", "READLINE_POINT", "READLINE_MARK", "READLINE_ARGUMENT"}

// KeyLine is the line of the editor, as a shell command of bind -x sees it
// and changes it. Point and Mark are offsets in bytes.
type KeyLine struct {
	// Text is the line, and Point the cursor in it.
	Text  string
	Point int
	// Mark is the mark, as set-mark and the kill commands set it.
	Mark int
	// Count is the numeric argument of the key, and CountGiven is true
	// when the user typed one.
	Count      int
	CountGiven bool
}

// RunKeyCommand runs command, the shell command that bind -x bound to a
// key, for the line editor, as bash does. READLINE_LINE holds the line,
// READLINE_POINT the cursor and READLINE_MARK the mark. READLINE_ARGUMENT
// holds the numeric argument, only when the user typed one. RunKeyCommand
// returns the line, the cursor and the mark as the command left those
// variables, each within the line, and unsets them. Count and CountGiven
// come back as they went in.
//
// A command that runs exit ends only the command, because the editor has
// no way to end the shell.
func (s *Shell) RunKeyCommand(command string, l KeyLine) KeyLine {
	savedStatus := s.status
	defer func() { s.status = savedStatus }()
	s.setVar("READLINE_LINE", l.Text)
	s.setVar("READLINE_POINT", strconv.Itoa(l.Point))
	s.setVar("READLINE_MARK", strconv.Itoa(l.Mark))
	if l.CountGiven {
		s.setVar("READLINE_ARGUMENT", strconv.Itoa(l.Count))
	}
	_, _ = s.evalString(command)
	if v, ok := s.vars.get("READLINE_LINE"); ok {
		l.Text = v
	}
	// bash takes a number that is out of the line as its nearest end.
	offset := func(name string, pos int) int {
		if v, ok := s.vars.get(name); ok {
			if n, ok := parseNumber(v); ok {
				pos = int(min(max(n, 0), int64(len(l.Text))))
			}
		}
		return min(pos, len(l.Text))
	}
	l.Point = offset("READLINE_POINT", l.Point)
	l.Mark = offset("READLINE_MARK", l.Mark)
	for _, name := range keyCommandVars {
		_ = s.vars.unset(name)
	}
	return l
}

// ReadBindings reads text, the lines of an inputrc file, over the key
// bindings, as bind -f reads a file. name names the text in the messages.
// config.yaml gives its key bindings this way, after the inputrc file of
// the user (D14).
func (s *Shell) ReadBindings(name, text string) {
	if err := s.keys.parse(s, []byte(text), name); err != nil {
		_, _ = s.files.writer(2).Write([]byte("readline: " + name + ": " + err.Error() + "\n"))
	}
}
