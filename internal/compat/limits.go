package compat

import (
	"path"
	"regexp"
)

// hostLimitCases names the cases whose answer holds a limit of resources of
// the host, by the path of their YAML file under the folder of cases, with
// "/". Each case maps to the limits that the lines of the answer hold alone,
// in order. A limit is the flag of ulimit, such as "n" for the soft limit of
// open files, or the flag after "H" for a hard limit, such as "Hn". A case
// whose answer holds no value alone maps to nil.
//
// The kernel and the system of the host set the limits. Linux sets the limit
// of processes of a user (RLIMIT_NPROC) and the limit of pending signals
// (RLIMIT_SIGPENDING) from the memory of the host, and the two can change by
// one after a restart. Each distribution sets others, such as the limit of
// locked memory and of core files. So a golden answer holds the limits of
// the host and of the moment of the recording. The harness puts in the
// limits of the host that runs it instead (HostLimits), which the shell
// under test inherits, and compares the answer exactly.
var hostLimitCases = map[string]map[string][]string{
	"compat/builtins/ulimit.yaml": {
		"ulimit -c": {"c"},
		"ulimit -d": {"d"},
		"ulimit -f": {"f"},
		"ulimit -l": {"l"},
		"ulimit -m": {"m"},
		"ulimit -n": {"n"},
		"ulimit -s": {"s"},
		"ulimit -t": {"t"},
		"ulimit -u": {"u"},
		"ulimit -v": {"v"},
		"ulimit with no options reports the file size limit":        {"f"},
		"ulimit -S and -H report the soft and hard limits":          {"n", "Hn", "n"},
		"ulimit sets a limit to its soft limit":                     {"n"},
		"ulimit lists several resources in the order given":         nil,
		"ulimit labels a resource it reports alongside one it sets": nil,
		"ulimit -a lists every limit":                               nil,
	},
}

// limitLine matches a line of ulimit -a, such as "max user processes
// (-u) 246135" or "stack size (kbytes, -s) 8192". The first group is the
// text before the value, the second the flag, and the third the value.
var limitLine = regexp.MustCompile(`(?m)^(.*\((?:[^()]*, )?-([A-Za-z])\) )(\S+)$`)

// aloneLine matches a line that holds only the value of a limit.
var aloneLine = regexp.MustCompile(`(?m)^([0-9]+|unlimited)$`)

// HostLimits returns text, the output of the case name of the YAML file file,
// with each limit of hostLimitCases set to the limit of the process that
// calls it, as ulimit prints it. file is the path of the YAML file under the
// folder of cases, with "/", such as "compat/builtins/ulimit.yaml". A limit
// that is not known here stays as it is, and so does the answer of another
// case. When the count of the values alone in text is not the count that
// hostLimitCases gives, they stay as they are too.
func HostLimits(file, name string, text []byte) []byte {
	alone, ok := hostLimitCases[path.Clean(file)][name]
	if !ok {
		return text
	}
	text = limitLine.ReplaceAllFunc(text, func(line []byte) []byte {
		m := limitLine.FindSubmatch(line)
		v, ok := hostLimit(m[2][0], false)
		if !ok {
			return line
		}
		return append(append([]byte(nil), m[1]...), v...)
	})
	if len(alone) == 0 || len(aloneLine.FindAllIndex(text, -1)) != len(alone) {
		return text
	}
	i := 0
	return aloneLine.ReplaceAllFunc(text, func(value []byte) []byte {
		limit := alone[i]
		i++
		hard := limit[0] == 'H'
		if hard {
			limit = limit[1:]
		}
		if v, ok := hostLimit(limit[0], hard); ok {
			return []byte(v)
		}
		return value
	})
}
