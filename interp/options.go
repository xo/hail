package interp

// This file follows src/options.rs and src/namedoptions.rs of brush-core:
// the options of set -o and of shopt.

import (
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/xo/hail/expand"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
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

// appletShopts lists the options of shopt that only a build with an applet
// has (D48). shopt lists them under the name hail only, so that under bash,
// sh and rbash it lists what bash lists (D76).
// applet_fallback runs an applet for a name that PATH does not find, and
// applet_process runs each applet as a copy of hail. hailapplets runs an
// applet before a program of its name on PATH (D118).
var appletShopts = []string{"applet_fallback", "applet_process", "hailapplets"}

// hailShopts lists the other options of shopt that only hail has. Every
// build takes them by name, and shopt lists them where it lists
// appletShopts. hailz turns on the builtin z (builtin_z.go, W143).
var hailShopts = []string{"hailz"}

// IsShopt reports whether name is an option of shopt, in a build that holds
// an applet when applets is true.
func IsShopt(name string, applets bool) bool {
	return slices.Contains(hailShopts, name) || slices.Contains(ShoptNames(applets), name)
}

// ShoptNames returns the options of shopt, in the order that shopt lists
// them. With hail, the list holds the options of a build that holds an
// applet (D48) and the other options of hail, each in its place in the
// order.
func ShoptNames(hail bool) []string {
	if !hail {
		return slices.Clone(shoptNames)
	}
	names := append(slices.Clone(appletShopts), shoptNames...)
	names = append(names, hailShopts...)
	slices.Sort(names)
	return names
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
	// applets is true in a shell of a build that holds an applet. Its
	// shopt then has the options of appletShopts.
	applets bool
	// listHail is true when shopt lists the options that only hail has.
	listHail bool
}

// names returns the options of shopt of o, in the order that shopt lists
// them.
func (o options) names() []string {
	return ShoptNames(o.applets && o.listHail)
}

// isShopt reports whether name is an option of shopt of o.
func (o options) isShopt(name string) bool {
	return IsShopt(name, o.applets)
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
	for _, name := range o.names() {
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

// OptionDefault reports whether the option name of set -o, or of shopt
// with shopt, is on when a shell starts, before its command line and its
// startup files change it.
func OptionDefault(name string, shopt bool) bool {
	o := newOptions()
	if shopt {
		if name == "applet_fallback" {
			// A build that cannot start a process runs an applet for a
			// name that PATH does not find (D48). The main function knows
			// the default of a shell with the name hail (D76).
			return !proc.CanStart
		}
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
	if shopt {
		return ListShopts(shoptNames, commands, on)
	}
	var b strings.Builder
	for _, opt := range setOptions {
		b.WriteString(shoptLine(opt.name, on(opt.name), true, commands, 15))
	}
	return b.String()
}

// ListShopts lists the options names of shopt as [ListOptions] does, for
// the list of a build that holds an applet, which [ShoptNames] gives.
func ListShopts(names []string, commands bool, on func(name string) bool) string {
	var b strings.Builder
	for _, name := range names {
		b.WriteString(shoptLine(name, on(name), false, commands, 20))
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
	if name == "posix" {
		s.setPosixMode(on)
		return nil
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
	case name == "privileged" && !on:
		return s.dropIDs()
	case name == "monitor" || name == "notify":
		s.jobOptionsChanged()
	}
	return nil
}

// dropIDs sets the effective IDs of the process to its real IDs, as bash does
// when the option privileged goes off. It changes the whole process, also from a
// subshell, which bash runs in a process of its own. When it fails, the process
// must not go on with a part of the rights, so it ends.
func (s *Shell) dropIDs() error {
	if s.fam.users != nil || !proc.SetID() {
		return nil
	}
	if err := proc.DropIDs(); err != nil {
		_, _ = io.WriteString(s.files.writer(2), s.name+": "+err.Error()+"\n")
		os.Exit(1)
	}
	vfs.HoldDir()
	return nil
}

// setPosixMode turns the POSIX mode on or off, as set_posix_mode of bash
// does: the mode on sets POSIXLY_CORRECT to y, and the mode off unsets it.
// A change to nothing does nothing.
func (s *Shell) setPosixMode(on bool) {
	if s.opts.on("posix") == on {
		return
	}
	if on {
		s.setVar("POSIXLY_CORRECT", "y")
	} else {
		_ = s.vars.unset("POSIXLY_CORRECT")
	}
	s.posixVarChanged()
}

// posixVarChanged makes the POSIX mode follow the variable POSIXLY_CORRECT
// after a change to it, as sv_strict_posix of bash does: the mode is on
// while the variable is set.
func (s *Shell) posixVarChanged() {
	_, on := s.vars.get("POSIXLY_CORRECT")
	s.opts.set["posix"] = on
	s.posixOptions(on)
}

// posixShopts are the options of shopt that the POSIX mode changes, which
// save_posix_options of bash saves.
var posixShopts = []string{"interactive_comments", "sourcepath", "expand_aliases", "inherit_errexit", "shift_verbose"}

// savePosixOptions saves the options of shopt that the POSIX mode changes,
// as bash does before an assignment to POSIXLY_CORRECT before a command.
// posixOptions gives them back when the mode ends.
func (s *Shell) savePosixOptions() {
	s.savedPosix = make(map[string]bool, len(posixShopts))
	for _, name := range posixShopts {
		s.savedPosix[name] = s.opts.shopt[name]
	}
}

// ImportOptions turns on the options of set -o that SHELLOPTS names, and
// the options of shopt that BASHOPTS names, when the environment of the
// shell gave them, as bash does as it starts (initialize_shell_options and
// initialize_bashopts). bash does this after it applies the options of its
// command line, -O and +O too, so the environment can only turn options
// on. A name that set does not know is an error, which ImportOptions prints
// on stderr. A name that shopt does not know is left out without an error,
// as in bash.
func (s *Shell) ImportOptions() {
	if v, ok := s.envOpts["SHELLOPTS"]; ok {
		for _, name := range strings.Split(v, ":") {
			if name == "" {
				continue
			}
			if err := s.SetOption(name, true); err != nil {
				shell := s.shellName
				if shell == "" {
					shell = s.name
				}
				_, _ = io.WriteString(s.files.writer(2), shell+": line 0: "+err.Error()+"\n")
			}
		}
	}
	if v, ok := s.envOpts["BASHOPTS"]; ok {
		for _, name := range strings.Split(v, ":") {
			if name != "" && s.opts.isShopt(name) {
				_ = s.Shopt(name, true)
			}
		}
	}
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
		for _, name := range posixShopts {
			s.opts.shopt[name] = true
		}
		return
	}
	if s.savedPosix != nil {
		// The options that savePosixOptions saved come back.
		for name, v := range s.savedPosix {
			s.opts.shopt[name] = v
		}
		s.savedPosix = nil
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
	if s.opts.isShopt(name) {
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
		if name == "hostcomplete" {
			s.hostcompleteChanged(on)
		}
		if name == "hailz" {
			s.zChanged(on)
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

// hostcompleteChanged puts "@" in COMP_WORDBREAKS or takes it out, as
// enable_hostname_completion of bash does when shopt changes hostcomplete.
// With hostcomplete on, "@" goes before the characters when they hold none.
// With it off, each "@" goes. An unset COMP_WORDBREAKS stays unset.
func (s *Shell) hostcompleteChanged(on bool) {
	v := s.vars.lookup("COMP_WORDBREAKS")
	if v == nil || !v.set || v.kind != expand.Scalar {
		return
	}
	has := strings.IndexByte(v.value, '@') >= 0
	switch {
	case on && !has:
		v.value = "@" + v.value
	case !on && has:
		v.value = strings.ReplaceAll(v.value, "@", "")
	}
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
	if s.opts.applets {
		// An interactive shell runs each applet as a copy of hail, so
		// that its jobs act as jobs of programs (D48).
		s.opts.shopt["applet_process"] = proc.CanStart
	}
	if v := s.vars.lookup("PS1"); v == nil {
		s.setVar("PS1", `\s-\v\$ `)
	}
	s.startHistory()
}
