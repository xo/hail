package smartcols

import "strings"

// ParseList reads the names of the columns in list, as string_to_idarray of
// util-linux does, up to limit names. find returns the number of the column of
// a name, or a negative number. ParseList returns the rest of the list from
// the name that names no column, or false for a list that it cannot read, such
// as one with an empty name. A ',' at the end of the list joins the last name.
func ParseList(list string, limit int, find func(name string) int) (ids []int, unknown string, ok bool) {
	for list != "" {
		name, rest, more := strings.Cut(list, ",")
		if more && rest == "" {
			name, rest = list, ""
		}
		if name == "" || len(ids) == limit {
			return nil, "", false
		}
		id := find(name)
		if id < 0 {
			return nil, list, false
		}
		ids = append(ids, id)
		list = rest
	}
	return ids, "", len(ids) > 0
}
