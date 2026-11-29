package interp

// This file follows src/options.rs and src/namedoptions.rs of brush-core:
// the options of set -o and of shopt.

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// setOption is an option of set -o, with its letter for set and $-. A
// letter of 0 means that the option has no letter.
type setOption struct {
	name   string
	letter byte
}

// setOptions lists the options of set -o, in the order that set -o prints
// them.
var setOptions = []setOption{
	{"allexport", 'a'},
	{"braceexpand", 'B'},
	{"emacs", 0},
	{"errexit", 'e'},
	{"errtrace", 'E'},
	{"functrace", 'T'},
	{"hashall", 'h'},
	{"histexpand", 'H'},
	{"history", 0},
	{"ignoreeof", 0},
	{"interactive-comments", 0},
	{"keyword", 'k'},
	{"monitor", 'm'},
	{"noclobber", 'C'},
	{"noexec", 'n'},
	{"noglob", 'f'},
	{"nolog", 0},
	{"notify", 'b'},
	{"nounset", 'u'},
	{"onecmd", 't'},
	{"physical", 'P'},
	{"pipefail", 0},
	{"posix", 0},
	{"privileged", 'p'},
	{"verbose", 'v'},
	{"vi", 0},
	{"xtrace", 'x'},
}

// flagOrder is the order of the letters in $-, as bash gives it.
const flagOrder = "abefhikmnprtuvxBCEHPT"

// shoptNames lists the options of shopt.
var shoptNames = []string{
	"array_expand_once", "assoc_expand_once", "autocd", "bash_source_fullpath",
	"cdable_vars", "cdspell", "checkhash", "checkjobs", "checkwinsize",
	"cmdhist", "compat31", "compat32", "compat40", "compat41", "compat42",
	"compat43", "compat44", "complete_fullquote", "direxpand", "dirspell",
	"dotglob", "execfail", "expand_aliases", "extdebug", "extglob", "extquote",
	"failglob", "force_fignore", "globasciiranges", "globskipdots", "globstar",
	"gnu_errfmt", "histappend", "histreedit", "histverify", "hostcomplete",
	"huponexit", "inherit_errexit", "interactive_comments", "lastpipe",
	"lithist", "localvar_inherit", "localvar_unset", "login_shell",
	"mailwarn", "no_empty_cmd_completion", "nocaseglob", "nocasematch",
	"noexpand_translation", "nullglob", "patsub_replacement", "progcomp",
	"progcomp_alias", "promptvars", "restricted_shell", "shift_verbose",
	"sourcepath", "varredir_close", "xpg_echo",
}

// options holds the options of a shell.
type options struct {
	// set holds the options of set -o that are on.
	set map[string]bool
	// shopt holds the options of shopt that are on.
	shopt map[string]bool
	// interactive, stdin and command give the letters i, s and c of $-.
	interactive, stdin, command bool
	// restricted is true when the restrictions of a restricted shell are
	// on, as -r gives in $- (restricted.go).
	restricted bool
}

// newOptions returns the options that bash starts with.
func newOptions() options {
	return options{
		set: map[string]bool{
			"braceexpand":          true,
			"hashall":              true,
			"interactive-comments": true,
		},
		shopt: map[string]bool{
			"checkwinsize": true, "cmdhist": true, "complete_fullquote": true,
			"extquote": true, "force_fignore": true, "globasciiranges": true,
			"globskipdots": true, "hostcomplete": true,
			"interactive_comments": true, "patsub_replacement": true,
			"progcomp": true, "promptvars": true, "sourcepath": true,
		},
	}
}

// clone returns a copy of o, for a subshell.
func (o options) clone() options {
	c := o
	c.set = maps.Clone(o.set)
	c.shopt = maps.Clone(o.shopt)
	return c
}

// on reports whether the option of set -o name is on.
func (o options) on(name string) bool {
	return o.set[name]
}

// flags returns the value of $-.
func (o options) flags() string {
	var b strings.Builder
	for i := 0; i < len(flagOrder); i++ {
		c := flagOrder[i]
		if c == 'i' || c == 'r' {
			if c == 'i' && o.interactive || c == 'r' && o.restricted {
				b.WriteByte(c)
			}
			continue
		}
		if name := optionOfLetter(c); name != "" && o.set[name] {
			b.WriteByte(c)
		}
	}
	if o.stdin {
		b.WriteByte('s')
	}
	if o.command {
		b.WriteByte('c')
	}
	return b.String()
}

// shellopts returns the value of $SHELLOPTS: the options of set -o that are
// on, joined by colons.
func (o options) shellopts() string {
	var on []string
	for _, opt := range setOptions {
		if o.set[opt.name] {
			on = append(on, opt.name)
		}
	}
	return strings.Join(on, ":")
}

// bashopts returns the value of $BASHOPTS: the options of shopt that are on,
// joined by colons.
func (o options) bashopts() string {
	var on []string
	for _, name := range shoptNames {
		if o.shopt[name] {
			on = append(on, name)
		}
	}
	return strings.Join(on, ":")
}

// optionOfLetter returns the name of the option of set whose letter is c, or
// "".
func optionOfLetter(c byte) string {
	for _, opt := range setOptions {
		if opt.letter == c {
			return opt.name
		}
	}
	return ""
}

// isSetOption reports whether name is an option of set -o.
func isSetOption(name string) bool {
	for _, opt := range setOptions {
		if opt.name == name {
			return true
		}
	}
	return false
}

// IsOption reports whether name is an option of set -o, so that the command
// line can refuse a name as bash does, before the shell exists.
func IsOption(name string) bool {
	return isSetOption(name)
}

// IsShopt reports whether name is an option of shopt.
func IsShopt(name string) bool {
	return slices.Contains(shoptNames, name)
}

// OptionDefault reports whether the option name of set -o, or of shopt
// with shopt, is on when a shell starts, before its command line and its
// startup files change it.
func OptionDefault(name string, shopt bool) bool {
	o := newOptions()
	if shopt {
		return o.shopt[name]
	}
	return o.on(name)
}

// ListOptions returns every option of set -o, or of shopt with shopt, with
// the state that on gives it. Without commands, each line holds the name
// and on or off, as set -o and shopt print them. With commands, each line
// is a command that sets the option again, as set +o and shopt -p print
// them. bash lists the options so for a lone -o, +o, -O or +O on its
// command line.
func ListOptions(shopt, commands bool, on func(name string) bool) string {
	var b strings.Builder
	if shopt {
		for _, name := range shoptNames {
			b.WriteString(shoptLine(name, on(name), false, commands, 20))
		}
		return b.String()
	}
	for _, opt := range setOptions {
		b.WriteString(shoptLine(opt.name, on(opt.name), true, commands, 15))
	}
	return b.String()
}

// SetOption turns the option of set -o name on or off, as set -o and the
// command line do. vi and emacs set the editing mode of readline, as in
// bash. ignoreeof sets IGNOREEOF to 10, and turning it off unsets
// IGNOREEOF, as in bash.
func (s *Shell) SetOption(name string, on bool) error {
	if !isSetOption(name) {
		return fmt.Errorf("%s: invalid option name", name)
	}
	s.opts.set[name] = on
	switch {
	case name == "vi" && on:
		s.opts.set["emacs"] = false
		s.keys.setMode(s, "vi")
	case name == "emacs" && on:
		s.opts.set["vi"] = false
		s.keys.setMode(s, "emacs")
	case name == "ignoreeof" && on:
		s.setVar("IGNOREEOF", "10")
		s.inter.eofs = 0
	case name == "ignoreeof":
		_ = s.vars.unset("IGNOREEOF")
	case name == "monitor" || name == "notify":
		s.jobOptionsChanged()
	case name == "posix":
		s.posixOptions(on)
	}
	return nil
}

// setOptionBuiltin is SetOption for the builtins set -o and shopt -o.
// set -o history also reads the history file there, as bash does, and
// not when the command line turns the history on.
func (s *Shell) setOptionBuiltin(name string, on bool) error {
	if err := s.SetOption(name, on); err != nil {
		return err
	}
	if name == "history" && on {
		s.enableHistory()
	}
	return nil
}

// posixOptions sets the options of shopt that the POSIX mode changes, as
// posix_initialize of bash does. The mode turns on interactive_comments,
// sourcepath, expand_aliases, inherit_errexit and shift_verbose. When it
// ends, expand_aliases is on only in an interactive shell, and
// shift_verbose is off. The others stay as they are.
func (s *Shell) posixOptions(on bool) {
	if on {
		for _, name := range []string{"interactive_comments", "sourcepath", "expand_aliases", "inherit_errexit", "shift_verbose"} {
			s.opts.shopt[name] = true
		}
		return
	}
	s.opts.shopt["expand_aliases"] = s.opts.interactive
	s.opts.shopt["shift_verbose"] = false
}

// SetLetter turns the option of set with the letter c on or off, as set -e
// and the command line do.
func (s *Shell) SetLetter(c byte, on bool) error {
	name := optionOfLetter(c)
	if name == "" {
		return fmt.Errorf("-%c: invalid option", c)
	}
	return s.SetOption(name, on)
}

// Shopt turns the option of shopt name on or off, as shopt -s and the
// command line option -O do.
func (s *Shell) Shopt(name string, on bool) error {
	for _, n := range shoptNames {
		if n != name {
			continue
		}
		if name == "restricted_shell" {
			// It tells whether the shell started restricted, and shopt
			// does not change it, as in bash.
			return nil
		}
		s.opts.shopt[name] = on
		if name == "array_expand_once" || name == "assoc_expand_once" {
			// bash 5.3 gives one option these two names.
			s.opts.shopt["array_expand_once"] = on
			s.opts.shopt["assoc_expand_once"] = on
		}
		if name == "extdebug" {
			// bash turns set -T and set -E on or off with extdebug,
			// and set can change them after.
			s.opts.set["functrace"] = on
			s.opts.set["errtrace"] = on
			if on && !s.argvInit {
				// It adds the arguments of the shell to BASH_ARGV, as
				// init_bash_argv of bash does.
				s.argvInit = true
				s.updateArgv()
			}
		}
		return nil
	}
	return fmt.Errorf("%s: invalid shell option name", name)
}

// SetStdinMode records that the shell reads its program from standard
// input, which puts s in $-.
func (s *Shell) SetStdinMode(on bool) {
	s.opts.stdin = on
}

// SetInteractive records whether the shell is interactive, which puts i in
// $-. A shell that is not interactive unsets PS1 and PS2. An interactive
// shell turns on the history, its expansion and the aliases, sets
// PS1 when it is not set, and sets the variables of the history, as bash
// does before it reads its startup files.
func (s *Shell) SetInteractive(on bool) {
	s.opts.interactive = on
	s.fam.interactive.Store(on)
	defer s.jobOptionsChanged()
	if !on {
		// bash unsets the prompts in a shell that is not interactive,
		// even when they come from the environment.
		_ = s.vars.unset("PS1")
		_ = s.vars.unset("PS2")
		return
	}
	s.opts.set["history"] = true
	s.opts.set["histexpand"] = true
	s.opts.shopt["expand_aliases"] = true
	if v := s.vars.lookup("PS1"); v == nil {
		s.setVar("PS1", `\s-\v\$ `)
	}
	s.startHistory()
}
