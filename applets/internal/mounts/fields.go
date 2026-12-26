package mounts

import (
	"slices"
	"strings"
)

// OptionalFields returns the optional fields of the line of mountinfo, which
// say where the mounts below the mount show, such as "shared:1 master:2".
func OptionalFields(line string) string {
	f := strings.Split(line, " ")
	if len(f) < 7 {
		return ""
	}
	f = f[6:]
	return strings.Join(f[:max(0, slices.Index(f, "-"))], " ")
}

// Propagation returns the kind of propagation of the optional fields: shared
// or private, and slave and unbindable when the mount is that too.
func Propagation(fields string) string {
	kind, more := "private", ""
	for f := range strings.FieldsSeq(fields) {
		switch name, _, _ := strings.Cut(f, ":"); name {
		case "shared":
			kind = "shared"
		case "master":
			more += ",slave"
		case "unbindable":
			more += ",unbindable"
		}
	}
	return kind + more
}
