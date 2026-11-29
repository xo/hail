package interp

// This file follows readline_binding.rs and interfaces/keybindings.rs of
// brush-core: the key bindings that bind shows and changes. It keeps a
// model of the keymaps of readline: the binding of each key sequence to a
// command or to a macro, the shell commands of bind -x, and the variables
// of readline. github.com/xo/inputrc gives the default bindings of
// readline and reads the lines of an inputrc file.
//
// bash sets the keymaps up the first time that bind runs, or when an
// interactive shell starts: the defaults of readline, and then the inputrc
// file of the user. The model does the same.
//
// The model is what bind prints, and a shell with no terminal has only the
// model, as a bash with no terminal does. An interactive shell on a
// terminal also has a line editor, a KeyBinder, which reads the defaults
// and the inputrc file itself. Each change to the model after that, by
// bind, by set -o vi or by config.yaml, also goes to the editor, as a
// change: a key sequence that is bound or unbound, or a variable that is
// set. The changes before the editor starts wait, and go to it when it
// starts (Shell.SetKeyBinder).

import (
	"bytes"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/inputrc"
)

// shellCommandAction is the action of a key sequence that bind -x binds to
// a shell command. It is not the name of a command of readline, so bind -p
// does not list it, as bash does not.
const shellCommandAction = "\x00shell-command"

// KeyBinder is the line editor of an interactive shell, as bind, set -o vi
// and the key bindings of config.yaml change it. Package repl gives one for
// rline. A key sequence and the text of a macro are written as an inputrc
// file writes them between double quotes, such as \C-a. A keymap is emacs,
// vi-move or vi-insert.
//
// An error wraps ErrUnknownFunction, ErrUnknownKeymap, ErrUnknownVariable,
// ErrInvalidSequence or ErrInvalidValue, and the shell prints it as bash
// prints the same fault.
type KeyBinder interface {
	// Bind binds seq in keymap to the function name, or to a macro when
	// name is in double quotes.
	Bind(keymap, seq, name string) error
	// Unbind takes away what seq in keymap runs.
	Unbind(keymap, seq string) error
	// BindShellCommand binds seq in keymap to a shell command, as bind -x
	// does. The editor runs it with Shell.RunKeyCommand.
	BindShellCommand(keymap, seq, command string) error
	// SetVariable sets a variable of readline, as "set name value" does in
	// an inputrc file.
	SetVariable(name, value string) error
	// Variables returns every variable of readline with its value now.
	Variables() map[string]string
}

// The faults of a KeyBinder.
var (
	// ErrUnknownFunction is a function that the editor does not have.
	ErrUnknownFunction = errors.New("unknown function name")
	// ErrUnknownKeymap is a keymap that the editor does not have.
	ErrUnknownKeymap = errors.New("invalid keymap name")
	// ErrUnknownVariable is a variable that the editor does not have.
	ErrUnknownVariable = errors.New("unknown variable name")
	// ErrInvalidSequence is a key sequence that the editor cannot read.
	ErrInvalidSequence = errors.New("invalid key sequence")
	// ErrInvalidValue is a value that a variable cannot take.
	ErrInvalidValue = errors.New("invalid value")
)

// keymaps holds the key bindings, the macros and the variables of the line
// editor, as bind sees them. A subshell shares the data of its parent
// until one of them changes it.
type keymaps struct {
	data *keymapData
	// own is false while another shell can see data, which must then be
	// copied before it changes.
	own bool

	// editor is the line editor that each change goes to, or nil. A
	// subshell has none, as a change in a subshell of bash stays there.
	editor KeyBinder
	// pending holds the changes that wait for an editor, in order.
	pending []keyChange
	// mode is the editing mode that set -o vi or set -o emacs chose
	// before the shell read the keymaps, or "". It applies before the
	// inputrc file, which can change it, as in bash.
	mode string
	// loading is true while load reads the defaults and the inputrc file,
	// which the editor reads itself.
	loading bool
}

// keyChangeKind says what a change to the keymaps does.
type keyChangeKind int

// The kinds of changes.
const (
	// changeBind binds a key sequence to a function, a macro or a shell
	// command.
	changeBind keyChangeKind = iota
	// changeUnbind takes the binding of a key sequence away.
	changeUnbind
	// changeSet sets a variable.
	changeSet
)

// keyChange is one change to the keymaps, as it goes to the editor.
type keyChange struct {
	kind keyChangeKind
	// keymap is emacs, vi-move or vi-insert, and seq the bytes of the key
	// sequence in it.
	keymap, seq string
	// bind is what seq is bound to, and shell the command of bind -x.
	bind  inputrc.Bind
	shell string
	// name and value are the variable that changeSet sets.
	name, value string
}

// keymapData is the state of the keymaps.
type keymapData struct {
	// binds holds the bindings of each keymap, by the bytes of the key
	// sequence. The keymaps are "emacs", "vi-move" and "vi-insert". The
	// other names of keymaps are parts of these: emacs-meta is the part
	// of emacs after Esc, and emacs-ctlx the part after Ctrl-X.
	binds map[string]map[string]inputrc.Bind
	// shell holds the shell commands of bind -x, by keymap and by key
	// sequence.
	shell map[string]map[string]string
	// vars holds the value of each variable of readline, as text.
	vars map[string]string
}

// newKeymaps returns the key bindings that a shell starts with. The shell
// reads them when it first needs them.
func newKeymaps() *keymaps {
	return &keymaps{own: true}
}

// clone returns a copy of k, for a subshell. The two share the data until
// one of them changes it. The copy has no editor.
func (k *keymaps) clone() *keymaps {
	k.own = false
	return &keymaps{data: k.data, mode: k.mode}
}

// load reads the keymaps that s starts with, unless it read them before:
// the defaults of readline, and the inputrc file of the user.
func (k *keymaps) load(s *Shell) {
	if k.data != nil {
		return
	}
	d := &keymapData{
		binds: make(map[string]map[string]inputrc.Bind),
		shell: make(map[string]map[string]string),
		vars:  make(map[string]string, len(readlineVars)),
	}
	for _, name := range []string{"emacs", "vi-move", "vi-insert"} {
		d.binds[name] = make(map[string]inputrc.Bind)
	}
	for _, v := range readlineVars {
		d.vars[v.name] = v.value
	}
	k.data, k.own = d, true
	k.loading = true
	defer func() { k.loading = false }()
	for name, text := range defaultBindings {
		_ = k.parse(s, []byte("set keymap "+name+"\n"+text), "")
	}
	if k.mode != "" {
		d.setVar("editing-mode", k.mode)
	}
	name, data, ok := s.userInputrc()
	if ok {
		_ = k.parse(s, data, name)
	}
}

// record sends a change to the editor, or keeps it for an editor that
// comes later. The defaults and the inputrc file of load are no changes.
func (k *keymaps) record(s *Shell, c keyChange) {
	switch {
	case k.loading:
	case k.editor != nil:
		s.applyKeyChange(c, false)
	default:
		k.pending = append(k.pending, c)
	}
}

// change makes the data of k its own, so that it can change, and returns
// it.
func (k *keymaps) change(s *Shell) *keymapData {
	k.load(s)
	if !k.own {
		d := &keymapData{
			binds: make(map[string]map[string]inputrc.Bind, len(k.data.binds)),
			shell: make(map[string]map[string]string, len(k.data.shell)),
			vars:  maps.Clone(k.data.vars),
		}
		for name, m := range k.data.binds {
			d.binds[name] = maps.Clone(m)
		}
		for name, m := range k.data.shell {
			d.shell[name] = maps.Clone(m)
		}
		k.data, k.own = d, true
	}
	return k.data
}

// userInputrc reads the inputrc file of the user, as readline finds it:
// the file that $INPUTRC names, or else ~/.inputrc, or else /etc/inputrc.
// It returns the name of the file and its text.
func (s *Shell) userInputrc() (string, []byte, bool) {
	var names []string
	if v, ok := s.getVar("INPUTRC"); ok && v != "" {
		names = []string{v}
	} else {
		// With HOME unset, readline reads the home directory of the user
		// from the system. hail does not, so that a run with no HOME
		// never reads the file of a real user.
		if home, ok := s.getVar("HOME"); ok && home != "" {
			names = append(names, home+"/.inputrc")
		}
		names = append(names, "/etc/inputrc")
	}
	for _, name := range names {
		if data, err := s.readFile(name); err == nil {
			return name, data, true
		}
	}
	return "", nil, false
}

// parse reads the lines of an inputrc file, or of the arguments of bind,
// into the keymaps. name names the file, for the messages of errors. The
// lines bind in the keymap of the editing mode until one of them sets
// another, as readline reads a file in the keymap in use.
func (k *keymaps) parse(s *Shell, text []byte, name string) error {
	d := k.change(s)
	term, _ := s.getVar("TERM")
	h := &bindHandler{s: s, k: k, d: d}
	// The parser starts in emacs, so a first line names the keymap, and
	// the lines of the text keep their numbers in the messages.
	text = append([]byte("set keymap "+d.currentKeymap()+"\n"), text...)
	h.skip = 1
	return inputrc.Parse(bytes.NewReader(text), h,
		inputrc.WithApp("bash"),
		inputrc.WithTerm(term),
		inputrc.WithMode(d.vars["editing-mode"]),
		inputrc.WithName(name),
		inputrc.WithVersion(bashRelease),
	)
}

// keymapPart returns the keymap that the name of a keymap stands for, and
// the prefix of the part of it, such as Esc for emacs-meta. ok is false for
// a name that readline does not know.
func keymapPart(name string) (keymap, prefix string, ok bool) {
	switch name {
	case "emacs", "emacs-standard":
		return "emacs", "", true
	case "emacs-meta":
		return "emacs", "\x1b", true
	case "emacs-ctlx":
		return "emacs", "\x18", true
	case "vi", "vi-move", "vi-command":
		return "vi-move", "", true
	case "vi-insert":
		return "vi-insert", "", true
	}
	return "", "", false
}

// currentKeymap returns the name of the keymap that the editing mode
// selects: emacs, or vi-insert in vi mode.
func (d *keymapData) currentKeymap() string {
	if d.vars["editing-mode"] == "vi" {
		return "vi-insert"
	}
	return "emacs"
}

// bind binds the key sequence seq of the keymap name to b, and returns the
// change. A bind of a command that readline does not know removes the
// binding, as in readline. A new binding of a sequence replaces its shell
// command of bind -x. ok is false for a keymap that readline does not
// have.
func (d *keymapData) bind(name, seq string, b inputrc.Bind) (keyChange, bool) {
	keymap, prefix, ok := keymapPart(name)
	if !ok {
		return keyChange{}, false
	}
	seq = prefix + seq
	if d.shell[keymap] != nil {
		delete(d.shell[keymap], seq)
	}
	if !b.Macro && b.Action != shellCommandAction && !slices.Contains(readlineFuncs, b.Action) {
		d.unbind(keymap, seq)
		return keyChange{kind: changeUnbind, keymap: keymap, seq: seq}, true
	}
	d.binds[keymap][seq] = b
	return keyChange{kind: changeBind, keymap: keymap, seq: seq, bind: b}, true
}

// unbind takes away the binding and the shell command of the key sequence
// seq of the keymap, which is emacs, vi-move or vi-insert.
func (d *keymapData) unbind(keymap, seq string) {
	delete(d.binds[keymap], seq)
	if d.shell[keymap] != nil {
		delete(d.shell[keymap], seq)
	}
}

// setVar sets the variable name to the text value. The editing mode sets
// the keymap too, as in readline.
func (d *keymapData) setVar(name, value string) {
	if name == "editing-mode" {
		d.vars["keymap"] = "emacs"
		if value == "vi" {
			d.vars["keymap"] = "vi-insert"
		}
	}
	d.vars[name] = value
}

// bindHandler takes the lines of an inputrc file into the keymaps. It
// implements inputrc.Handler.
type bindHandler struct {
	s *Shell
	k *keymaps
	d *keymapData
	// file and line say where the parser is, for the messages of errors.
	file string
	line int
	// skip counts the lines in front of the text, which parse adds.
	skip int
}

// Locate records where the parser is. It implements inputrc.Locator.
func (h *bindHandler) Locate(name string, line int) {
	h.file, h.line = name, line-h.skip
}

// ReadFile reads a file that $include names, through the namespace of the
// shell.
func (h *bindHandler) ReadFile(name string) ([]byte, error) {
	if strings.HasPrefix(name, "~/") {
		if home, ok := h.s.getVar("HOME"); ok {
			name = home + name[1:]
		}
	}
	return h.s.readFile(name)
}

// Do runs a construct that the parser does not run itself. readline knows
// no other.
func (h *bindHandler) Do(string, string) error {
	return nil
}

// Set sets a variable of readline.
func (h *bindHandler) Set(name string, value any) error {
	var text string
	switch v := value.(type) {
	case bool:
		text = "off"
		if v {
			text = "on"
		}
	case int:
		text = strconv.Itoa(v)
	case string:
		text = v
	}
	if _, ok := h.d.vars[name]; !ok {
		where := ""
		if h.file != "" {
			where = h.file + ": line " + strconv.Itoa(h.line) + ": "
		}
		_, _ = h.s.files.writer(2).Write([]byte("readline: " + where + name + ": unknown variable name\n"))
		return nil
	}
	h.d.setVar(name, text)
	if name == "editing-mode" {
		h.s.editingModeSet(text)
	}
	h.k.record(h.s, keyChange{kind: changeSet, name: name, value: text})
	return nil
}

// Get returns the value of a variable of readline, typed as the parser
// reads a new value for it: a bool, an int or a string. It returns nil for
// a variable that readline does not know.
func (h *bindHandler) Get(name string) any {
	v, ok := h.d.vars[name]
	if !ok {
		return nil
	}
	switch v {
	case "on":
		return true
	case "off":
		return false
	}
	if n, err := strconv.Atoi(v); err == nil {
		return n
	}
	return v
}

// Bind binds a key sequence. The parser gives the sequence and the text of
// a macro as bytes, one for each key, as readline reads them: "\377" and
// "\xff" are the one byte 0xff, and "\C-\\" is the one byte 0x1c.
func (h *bindHandler) Bind(keymap, sequence, action string, macro bool) error {
	if c, ok := h.d.bind(keymap, sequence, inputrc.Bind{Action: action, Macro: macro}); ok {
		h.k.record(h.s, c)
	}
	return nil
}
