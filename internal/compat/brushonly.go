package compat

import "slices"

// The maintainer decided on 2026-11-29 that the YAML cases of features that
// only brush has are skipped. bash has none of them, and hail follows bash
// (D34), so hail gives the answer of bash and fails the answer of brush.
// The features are the builtin brushctl, the hooks precmd and preexec of
// zsh, the colors of help, the options --xtrace-file and --inherit-fd, the
// rest of the command line of brush, and the value of $_ that brush gives
// a new shell.

// brushOnlyFiles are the YAML files whose every case tests a feature that
// only brush has.
var brushOnlyFiles = []string{
	"brush/brushctl.yaml",
	"brush/zsh_hooks.yaml",
}

// brushOnlyCases are the cases, by file and name, that test a feature that
// only brush has, in a file that also tests what bash does.
var brushOnlyCases = map[string][]string{
	"brush/cli.yaml": {
		// The command line of brush: its version, its completion
		// callback, its configuration file and the options --input-backend,
		// --debug, --log-enable, --disable-event, --log-disable, --noenv,
		// --sh and --inherit-fd.
		"Completion callback completes a flag value after other flags",
		"Completion callback completes a long flag name",
		"Completion callback completes an attached flag value",
		"Completion callback offers files, not attached flag values, after a script",
		"Completion callback offers files, not flag names, after --",
		"Completion callback offers files, not flag names, after a -c command",
		"Completion callback offers files, not flag names, after a script",
		"Completion callback offers files, not flag values, after a -c command",
		"Completion callback offers files, not flag values, after a script",
		"Completion script callback answers from the CLI spec",
		"Config file with unknown fields succeeds",
		"--debug enables an event class",
		"--debug rejects an unknown event class",
		"--debug takes an attached event class",
		"--disable-event disables an event class",
		"--enable-highlighting runs a -c command",
		"--enable-terminal-integration runs a -c command",
		"Explicit config file not found fails",
		"Explicit config file valid",
		"--inherit-fd hands the shell a descriptor",
		"--input-backend selects the basic backend",
		"--input-backend selects the minimal backend",
		"--input-backend selects the reedline backend",
		"--input-backend selects the vt backend",
		"--input-backend takes an attached value",
		"--log-disable is another name for --disable-event",
		"--log-enable is another name for --debug",
		"--noenv starts without the caller's environment",
		"--sh turns on the posix option",
		"Version goes to stdout and names the shell",
		"--version wins over a later -c",
		"--version wins over a later short option missing its value",
	},
	"brush/external_commands.yaml": {
		// The option --inherit-fd.
		"Other file descriptors",
		// brush sets $_ to $0 as it was given, and bash to the full path
		// of the program.
		"_ is the path the command was run by",
	},
	"brush/help.yaml": {
		"Help printed to a pipe isn't painted",
		"Help is painted where color is forced",
		"NO_COLOR wins over forced color",
		"--disable-color turns help colors off",
	},
	"brush/tracing.yaml": {
		"xtrace-file captures trace output",
	},
}

// brushOnly reports whether the case name of the YAML file file tests a
// feature that only brush has.
func brushOnly(file, name string) bool {
	return slices.Contains(brushOnlyFiles, file) || slices.Contains(brushOnlyCases[file], name)
}
