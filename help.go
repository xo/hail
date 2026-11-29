package main

// This file writes the help of hail: --help, and the usage after an option
// that hail does not take. A build with the tag gnubash, run under the name
// bash or sh, writes the texts of GNU bash, as bash does (D38). Any other
// build, and any other name, writes the help that ox makes from the
// options.

import (
	"path"
	"path/filepath"
	"strings"

	"github.com/xo/hail/interp"
	"github.com/xo/ox"
)

// gnuUsageText holds the texts of bash --help. nameMark stands for the
// name of the shell in them.
type gnuUsageText struct {
	// usage is what bash prints after an option that it does not take,
	// and in the middle of --help.
	usage string
	// footer is what --help prints after the usage.
	footer string
}

// gnuUsage holds the texts of GNU bash, in a build with the tag gnubash,
// and is nil in any other build. gnu_texts.go sets it.
var gnuUsage *gnuUsageText

// nameMark stands for the name of the shell in gnuUsage.
const nameMark = "BASHNAME"

// commandName returns the name of the command for the help of ox: the base
// of argv[0], without a "-" before it for a login shell or ".exe" after it.
func commandName(argv []string) string {
	if len(argv) == 0 {
		return "hail"
	}
	base := path.Base(filepath.ToSlash(strings.TrimPrefix(argv[0], "-")))
	return strings.TrimSuffix(base, ".exe")
}

// gnuText returns the texts of GNU bash when hail runs under the name name
// gives them, and nil otherwise.
func gnuText(name string) *gnuUsageText {
	if shellName(name) == "" {
		return nil
	}
	return gnuUsage
}

// helpText returns what --help writes under the name name.
func helpText(name string) string {
	if g := gnuText(name); g != nil {
		return "GNU bash, version " + interp.BashVersion + "-(" + interp.MachType() + ")\n" +
			strings.ReplaceAll(g.usage+g.footer, nameMark, name)
	}
	return oxHelp(name)
}

// usageText returns what hail writes after an option that it does not
// take, under the name name.
func usageText(name string) string {
	if g := gnuText(name); g != nil {
		return strings.ReplaceAll(g.usage, nameMark, name)
	}
	return oxHelp(name)
}

// oxHelp returns the help that ox makes from the options of hail under the
// name name.
func oxHelp(name string) string {
	c, err := ox.NewContext(commandOptions(new(cmdline), []string{name})...)
	if err != nil {
		return ""
	}
	var b strings.Builder
	_, _ = c.Root.HelpContext(c).WriteTo(&b)
	return b.String()
}
