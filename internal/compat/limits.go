package compat

import (
	"path"
	"regexp"
)

// hostLimitCases names the cases whose answer holds a limit of resources that
// the kernel of the host sets as the host starts, by the path of their YAML
// file under the folder of cases, with "/". Each case maps to the flag of
// ulimit whose value a line of the answer holds alone, or to 0 when no line
// holds a value alone.
//
// Linux sets the limit of processes of a user (RLIMIT_NPROC) and the limit
// of pending signals (RLIMIT_SIGPENDING) from the memory of the host, and
// the two can change by one after a restart. So a golden answer holds the
// limits of the host and of the moment of the recording. The harness puts in
// the limits of the host that runs it instead (HostLimits), which the shell
// under test inherits, and compares the answer exactly.
var hostLimitCases = map[string]map[string]byte{
	"compat/builtins/ulimit.yaml": {
		"ulimit -u":                   'u',
		"ulimit -a lists every limit": 0,
	},
}

// hostLimitFlags are the flags of ulimit for the limits that hostLimitCases
// is about.
const hostLimitFlags = "iu"

// limitLine matches a line of ulimit -a for a limit of hostLimitFlags, such
// as "max user processes                  (-u) 246135". The first group is
// the text before the value, the second the flag, and the third the value.
var limitLine = regexp.MustCompile(`(?m)^(.*\(-([` + hostLimitFlags + `])\) )(\S+)$`)

// aloneLine matches a line that holds only the value of a limit.
var aloneLine = regexp.MustCompile(`(?m)^([0-9]+|unlimited)$`)

// HostLimits returns text, the output of the case name of the YAML file file,
// with each limit of hostLimitCases set to the limit of the process that
// calls it, as ulimit prints it. file is the path of the YAML file under the
// folder of cases, with "/", such as "compat/builtins/ulimit.yaml". Another
// case, or a system where the limits are not known, gets text as it is.
func HostLimits(file, name string, text []byte) []byte {
	alone, ok := hostLimitCases[path.Clean(file)][name]
	if !ok {
		return text
	}
	text = limitLine.ReplaceAllFunc(text, func(line []byte) []byte {
		m := limitLine.FindSubmatch(line)
		v, ok := hostLimit(m[2][0])
		if !ok {
			return line
		}
		return append(append([]byte(nil), m[1]...), v...)
	})
	if alone != 0 {
		if v, ok := hostLimit(alone); ok {
			text = aloneLine.ReplaceAll(text, []byte(v))
		}
	}
	return text
}
