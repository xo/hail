package icdiff

import (
	"slices"
	"strings"
)

// options holds the options of icdiff. The numbers stay text until a pair
// of files needs them, as icdiff reads them (W133).
type options struct {
	cols, head, tabsize, context string
	exclude, colorMap            string
	labels, excludeFiles         []string

	highlight, numbers, noBold, noHeaders bool
	recursive, reportSame, allSpaces      bool
	noSpaces, truncate, whole, perms      bool
	stripCR, gitDiff                      bool
	help, version                         bool
}

// option is one option of icdiff: its short name, its long names, and
// whether it takes a value.
type option struct {
	short byte
	long  []string
	value bool
	set   func(o *options, v string)
}

// optionList holds the options of icdiff 2.0.10, without --encoding and
// --output-encoding.
var optionList = []option{
	{long: []string{"version"}, set: func(o *options, _ string) { o.version = true }},
	{short: 'h', long: []string{"help"}, set: func(o *options, _ string) { o.help = true }},
	{long: []string{"cols"}, value: true, set: func(o *options, v string) { o.cols = v }},
	{short: 'E', long: []string{"exclude-lines"}, value: true, set: func(o *options, v string) { o.exclude = v }},
	{long: []string{"head"}, value: true, set: func(o *options, v string) { o.head = v }},
	{short: 'H', long: []string{"highlight"}, set: func(o *options, _ string) { o.highlight = true }},
	{short: 'L', long: []string{"label"}, value: true, set: func(o *options, v string) { o.labels = append(o.labels, v) }},
	{short: 'N', long: []string{"line-numbers"}, set: func(o *options, _ string) { o.numbers = true }},
	{long: []string{"no-bold"}, set: func(o *options, _ string) { o.noBold = true }},
	{long: []string{"no-headers"}, set: func(o *options, _ string) { o.noHeaders = true }},
	{short: 'r', long: []string{"recursive"}, set: func(o *options, _ string) { o.recursive = true }},
	{short: 's', long: []string{"report-identical-files"}, set: func(o *options, _ string) { o.reportSame = true }},
	{long: []string{"show-all-spaces"}, set: func(o *options, _ string) { o.allSpaces = true }},
	{long: []string{"show-no-spaces"}, set: func(o *options, _ string) { o.noSpaces = true }},
	{long: []string{"tabsize"}, value: true, set: func(o *options, v string) { o.tabsize = v }},
	{short: 't', long: []string{"truncate"}, set: func(o *options, _ string) { o.truncate = true }},
	{short: 'u', long: []string{"patch"}, set: func(o *options, _ string) {}},
	{short: 'U', long: []string{"unified", "numlines"}, value: true, set: func(o *options, v string) { o.context = v }},
	{short: 'W', long: []string{"whole-file"}, set: func(o *options, _ string) { o.whole = true }},
	{short: 'P', long: []string{"permissions"}, set: func(o *options, _ string) { o.perms = true }},
	{long: []string{"strip-trailing-cr"}, set: func(o *options, _ string) { o.stripCR = true }},
	{long: []string{"color-map"}, value: true, set: func(o *options, v string) { o.colorMap = v }},
	{long: []string{"is-git-diff"}, set: func(o *options, _ string) { o.gitDiff = true }},
	{short: 'x', long: []string{"exclude"}, value: true, set: func(o *options, v string) { o.excludeFiles = append(o.excludeFiles, v) }},
}

// optError is an error of the options, with the message that icdiff
// writes after "error: ".
type optError struct {
	msg string
}

func (e *optError) Error() string {
	return e.msg
}

// parseOptions reads the arguments args as icdiff reads them (W133). A
// long option can be cut to a prefix that names one option, and the
// options and the operands can mix. It stops at --help or --version, as
// icdiff acts on them as soon as it reads them.
func parseOptions(args []string) (*options, []string, error) {
	o := &options{tabsize: "8", context: "5", head: "0"}
	var operands []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			return o, append(operands, args[i+1:]...), nil
		case strings.HasPrefix(arg, "--"):
			name, value, hasValue := strings.Cut(arg[2:], "=")
			opt, long, err := findLong(name)
			if err != nil {
				return nil, nil, err
			}
			switch {
			case opt.value && hasValue:
			case opt.value && i+1 < len(args):
				i++
				value = args[i]
			case opt.value:
				return nil, nil, &optError{"--" + long + " option requires 1 argument"}
			case hasValue:
				return nil, nil, &optError{"--" + long + " option does not take a value"}
			}
			opt.set(o, value)
		case len(arg) > 1 && arg[0] == '-':
			r := []rune(arg)
			for k := 1; k < len(r); k++ {
				opt := findShort(r[k])
				if opt == nil {
					return nil, nil, &optError{"no such option: -" + string(r[k])}
				}
				if !opt.value {
					opt.set(o, "")
				} else {
					v := string(r[k+1:])
					if v == "" {
						if i+1 >= len(args) {
							return nil, nil, &optError{"-" + string(r[k]) + " option requires 1 argument"}
						}
						i++
						v = args[i]
					}
					opt.set(o, v)
					k = len(r)
				}
				if o.help || o.version {
					return o, operands, nil
				}
			}
		default:
			operands = append(operands, arg)
		}
		if o.help || o.version {
			return o, operands, nil
		}
	}
	return o, operands, nil
}

// findLong returns the option of the long name name, or of the one long
// name that starts with name, and that long name.
func findLong(name string) (*option, string, error) {
	var found []string
	var opts []*option
	for k := range optionList {
		for _, l := range optionList[k].long {
			if l == name {
				return &optionList[k], l, nil
			}
			if strings.HasPrefix(l, name) {
				found = append(found, l)
				opts = append(opts, &optionList[k])
			}
		}
	}
	switch len(found) {
	case 0:
		return nil, "", &optError{"no such option: --" + name}
	case 1:
		return opts[0], found[0], nil
	}
	slices.Sort(found)
	for k := range found {
		found[k] = "--" + found[k]
	}
	return nil, "", &optError{"ambiguous option: --" + name + " (" + strings.Join(found, ", ") + "?)"}
}

// findShort returns the option of the short name c, or nil.
func findShort(c rune) *option {
	for k := range optionList {
		if rune(optionList[k].short) == c {
			return &optionList[k]
		}
	}
	return nil
}
