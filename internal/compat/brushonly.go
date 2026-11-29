package compat

import "slices"

// The maintainer decided on 2026-11-29 that the YAML cases of features that
// only brush has are skipped. bash has none of them, and hail follows bash
// (D34), so hail gives the answer of bash and fails the answer of brush.
// The features are the builtin brushctl, the hooks precmd and preexec of
// zsh, the colors of help, and the options --xtrace-file and --inherit-fd.

// brushOnlyFiles are the YAML files whose every case tests a feature that
// only brush has.
var brushOnlyFiles = []string{
	"brush/brushctl.yaml",
	"brush/zsh_hooks.yaml",
}

// brushOnlyCases are the cases, by file and name, that test a feature that
// only brush has, in a file that also tests what bash does.
var brushOnlyCases = map[string][]string{
	"brush/external_commands.yaml": {
		// The option --inherit-fd.
		"Other file descriptors",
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
