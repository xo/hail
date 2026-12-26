package interp

// This file follows help.rs of brush-builtins: help, which describes the
// builtins. hail gives a short form: the synopsis of each builtin, as
// bash gives it, and one line of its own that says what the builtin does.
// A build with the tag gnubash gives the texts of bash under the names
// bash and sh, in help_gnu.go (D38).

import (
	"maps"
	"slices"
	"strings"

	"github.com/xo/hail/pattern"
)

// helpTopic is the help of one builtin.
type helpTopic struct {
	synopsis string
	// short says what the builtin does. The short text of a loadable builtin
	// has more lines, and help -d writes the first one.
	short string
}

// text returns what help writes for the builtin name with the topic t.
func (t helpTopic) text(name string) string {
	return name + ": " + t.synopsis + "\n    " + strings.ReplaceAll(t.short, "\n", "\n    ") + "\n"
}

// helpTopics holds the help of each builtin of hail.
var helpTopics = map[string]helpTopic{
	":":         {":", "Do nothing, and succeed."},
	".":         {". [-p path] filename [arguments]", "Run the commands of a file in this shell."},
	"[":         {"[ arg... ]", "Evaluate a test, as test does."},
	"alias":     {"alias [-p] [name[=value] ... ]", "Define or show aliases."},
	"bg":        {"bg [job_spec ...]", "Make jobs go on in the background."},
	"break":     {"break [n]", "Leave a for, while or until loop."},
	"builtin":   {"builtin [shell-builtin [arg ...]]", "Run a builtin, even when a function has its name."},
	"caller":    {"caller [expr]", "Show where the function that runs was called from."},
	"cd":        {"cd [-L|[-P [-e]]] [-@] [dir]", "Change the working directory."},
	"command":   {"command [-pVv] command [arg ...]", "Run a command and not a function, or describe it."},
	"continue":  {"continue [n]", "Start the next turn of a for, while or until loop."},
	"disown":    {"disown [-h] [-ar] [jobspec ... | pid ...]", "Take jobs out of the table of jobs."},
	"declare":   {"declare [-aAfFgiIlnrtux] [name[=value] ...] or declare -p [-aAfFilnrtux] [name ...]", "Set variables and their attributes."},
	"dirs":      {"dirs [-clpv] [+N] [-N]", "Show the directory stack."},
	"echo":      {"echo [-neE] [arg ...]", "Write the arguments to standard output."},
	"enable":    {"enable [-a] [-dnps] [-f filename] [name ...]", "Turn builtins on and off."},
	"eval":      {"eval [arg ...]", "Run the arguments as commands of the shell."},
	"exec":      {"exec [-cl] [-a name] [command [argument ...]] [redirection ...]", "Replace the shell with a command, or change its descriptors."},
	"exit":      {"exit [n]", "End the shell."},
	"export":    {"export [-fn] [name[=value] ...] or export -p", "Mark variables for the environment of commands."},
	"false":     {"false", "Do nothing, and fail."},
	"fg":        {"fg [job_spec]", "Put a job in the foreground."},
	"getopts":   {"getopts optstring name [arg ...]", "Read the options of a script or a function."},
	"hash":      {"hash [-lr] [-p pathname] [-dt] [name ...]", "Remember or show the paths of commands."},
	"help":      {"help [-dms] [pattern ...]", "Describe the builtins."},
	"jobs":      {"jobs [-lnprs] [jobspec ...] or jobs -x command [args]", "Show the jobs and their states."},
	"kill":      {"kill [-s sigspec | -n signum | -sigspec] pid | jobspec ... or kill -l [sigspec]", "Send a signal to processes."},
	"let":       {"let arg [arg ...]", "Evaluate arithmetic expressions."},
	"local":     {"local [option] name[=value] ...", "Set variables of the function that runs."},
	"logout":    {"logout [n]", "End a login shell."},
	"mapfile":   {"mapfile [-d delim] [-n count] [-O origin] [-s count] [-t] [-u fd] [-C callback] [-c quantum] [array]", "Read lines into an indexed array."},
	"popd":      {"popd [-n] [+N | -N]", "Remove a directory from the directory stack."},
	"printf":    {"printf [-v var] format [arguments]", "Format and write the arguments."},
	"pushd":     {"pushd [-n] [+N | -N | dir]", "Add a directory to the directory stack."},
	"pwd":       {"pwd [-LP]", "Write the working directory."},
	"read":      {"read [-Eers] [-a array] [-d delim] [-i text] [-n nchars] [-N nchars] [-p prompt] [-t timeout] [-u fd] [name ...]", "Read a line and split it into fields."},
	"readarray": {"readarray [-d delim] [-n count] [-O origin] [-s count] [-t] [-u fd] [-C callback] [-c quantum] [array]", "Read lines into an indexed array."},
	"readonly":  {"readonly [-aAf] [name[=value] ...] or readonly -p", "Mark variables that cannot change."},
	"return":    {"return [n]", "Return from a function or a sourced file."},
	"set":       {"set [-abefhkmnptuvxBCEHPT] [-o option-name] [--] [-] [arg ...]", "Set options and positional parameters."},
	"shift":     {"shift [n]", "Shift the positional parameters."},
	"shopt":     {"shopt [-pqsu] [-o] [optname ...]", "Set and show the options of shopt."},
	"source":    {"source [-p path] filename [arguments]", "Run the commands of a file in this shell."},
	"suspend":   {"suspend [-f]", "Stop the shell until it gets SIGCONT."},
	"test":      {"test [expr]", "Evaluate a test."},
	"times":     {"times", "Show the time of the processor that the shell used."},
	"trap":      {"trap [-Plp] [[action] signal_spec ...]", "Run commands when the shell gets signals."},
	"true":      {"true", "Do nothing, and succeed."},
	"type":      {"type [-afptP] name [name ...]", "Describe what a name runs."},
	"typeset":   {"typeset [-aAfFgiIlnrtux] name[=value] ... or typeset -p [-aAfFilnrtux] [name ...]", "Set variables and their attributes."},
	"ulimit":    {"ulimit [-SHabcdefiklmnpqrstuvxPRT] [limit]", "Show and set the limits of resources."},
	"umask":     {"umask [-p] [-S] [mode]", "Show and set the mask of new files."},
	"unalias":   {"unalias [-a] name [name ...]", "Remove aliases."},
	"unset":     {"unset [-f] [-v] [-n] [name ...]", "Remove variables and functions."},
	"wait":      {"wait [-fn] [-p var] [id ...]", "Wait for jobs to end."},
	"bind":      {"bind [-lpsvPSVX] [-m keymap] [-f filename] [-q name] [-u name] [-r keyseq] [-x keyseq:shell-command] [keyseq:readline-function or readline-command]", "Show or change the key bindings of the line editor."},
	"compgen":   {"compgen [-V varname] [-abcdefgjksuv] [-o option] [-A action] [-G globpat] [-W wordlist] [-F function] [-C command] [-X filterpat] [-P prefix] [-S suffix] [word]", "Write the completions of a word."},
	"complete":  {"complete [-abcdefgjksuv] [-pr] [-DEI] [-o option] [-A action] [-G globpat] [-W wordlist] [-F function] [-C command] [-X filterpat] [-P prefix] [-S suffix] [name ...]", "Say how Tab completes the arguments of a command."},
	"compopt":   {"compopt [-o|+o option] [-DEI] [name ...]", "Change the options of a completion."},
	"fc":        {"fc [-e ename] [-lnr] [first] [last] or fc -s [pat=rep] [command]", "List, edit or run commands of the history."},
	"history":   {"history [-c] [-d offset] [n] or history -anrw [filename] or history -ps arg [arg...]", "Show or change the history."},
}

// builtinHelp is help.
func builtinHelp(s *Shell, args []string) (int, error) {
	flags, patterns, bad := parseFlags(args[1:], "dms")
	if bad != "" {
		return s.usageError("help", bad, "help [-dms] [pattern ...]"), nil
	}
	if g := s.gnuTexts(); g != nil {
		return s.gnuHelpBuiltin(g, flags, patterns)
	}
	topics := s.helpTopics()
	names := make([]string, 0, len(topics))
	for name := range topics {
		names = append(names, name)
	}
	slices.Sort(names)
	var b strings.Builder
	if len(patterns) == 0 {
		b.WriteString("hail, version " + s.version() + ", compatible with GNU bash, version " + BashVersion + "\n")
		b.WriteString("These shell commands are defined internally. Type `help name' to find out more\nabout the function `name'.\n\n")
		for _, name := range names {
			b.WriteString(" " + topics[name].synopsis + "\n")
		}
		return s.writeOutUnchecked("help", b.String())
	}
	found := false
	for _, pat := range patterns {
		for _, name := range names {
			if !pattern.Match(pat, name, 0) && !strings.HasPrefix(name, pat) {
				continue
			}
			found = true
			t := topics[name]
			switch {
			case flags['d']:
				first, _, _ := strings.Cut(t.short, "\n")
				b.WriteString(name + " - " + first + "\n")
			case flags['s']:
				b.WriteString(name + ": " + t.synopsis + "\n")
			default:
				b.WriteString(t.text(name))
			}
		}
	}
	if st, err := s.writeOut("help", b.String()); st != 0 || err != nil {
		return st, err
	}
	if !found {
		p := strings.Join(patterns, " ")
		s.errorf("help: no help topics match `%s'.  Try `help help' or `man -k %s' or `info %s'.", p, p, p)
		return 1, nil
	}
	return 0, nil
}

// helpTopics returns the topics of help: helpTopics, and the loadable
// builtins that enable -f turned on.
func (s *Shell) helpTopics() map[string]helpTopic {
	names := s.loadedNames()
	if len(names) == 0 {
		return helpTopics
	}
	topics := maps.Clone(helpTopics)
	for _, name := range names {
		l := loadables[name]
		topics[name] = helpTopic{synopsis: l.synopsis, short: strings.Join(l.doc, "\n")}
	}
	return topics
}

// version returns $HAIL_VERSION.
func (s *Shell) version() string {
	v, _ := s.vars.get("HAIL_VERSION")
	return v
}

// ShellVersion returns the line that bash's display-shell-version prints,
// on the key Ctrl-X Ctrl-V: the release of bash that hail follows and the
// type of the machine, as MACHTYPE gives it.
func ShellVersion() string {
	return "GNU bash, version " + BashVersion + " (" + machType() + ")\n"
}
