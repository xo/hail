// Package feature holds the features of a terminal that no database of
// terminals names well. The user, the options and the answers of the terminal
// add them.
package feature

import (
	"iter"
	"strings"
)

// Set is a set of features. Its numbers are part of the protocol.
type Set int32

// Flags say what a terminal can do beyond its capabilities. The numbers are
// those of tmux.h.
type Flags uint32

// The flags of a terminal.
const (
	Colours256    Flags = 0x1
	NoWrap        Flags = 0x2
	Margins       Flags = 0x4
	RectFill      Flags = 0x8
	ColoursRGB    Flags = 0x10
	LikeVT100     Flags = 0x20
	Sixel         Flags = 0x40
	InvalidMs     Flags = 0x80
	NoReplace     Flags = 0x100
	KittyGraphics Flags = 0x200
	DirectCUP     Flags = 0x400
	DirectRGB     Flags = 0x800
	ProgramStatus Flags = 0x1000
)

// Feature is one feature.
type Feature struct {
	Name string
	// Capabilities are NAME=VALUE, a NAME that is a flag, or NAME@ for one
	// to remove.
	Capabilities []string
	Flags        Flags
}

// All yields the features of a set, each with the set that holds only it.
func (s Set) All() iter.Seq2[Set, Feature] {
	return func(yield func(Set, Feature) bool) {
		for i, f := range table {
			if bit := Set(1) << i; s&bit != 0 && !yield(bit, f) {
				return
			}
		}
	}
}

// Find returns the feature with a name. The case of a letter does not matter.
func Find(name string) (Set, Feature, bool) {
	for i, f := range table {
		if strings.EqualFold(f.Name, name) {
			return Set(1) << i, f, true
		}
	}
	return 0, Feature{}, false
}

// Parse adds the features of a list to on. A character of separators ends a
// name. A name with an @ at its end goes away, and off keeps it, so that a later
// list does not add it. A nil off keeps nothing. As in tmux, an unknown name
// ends the list.
func Parse(list, separators string, on, off *Set) {
	for list += separators[:1]; list != ""; {
		i := strings.IndexAny(list, separators)
		name, remove := strings.CutSuffix(list[:i], "@")
		list = list[i+1:]
		bit, _, ok := Find(name)
		switch {
		case !ok:
			return
		case remove:
			*on &^= bit
			if off != nil {
				*off |= bit
			}
		case off == nil || *off&bit == 0:
			*on |= bit
		}
	}
}

// String returns the names with a comma between two.
func (s Set) String() string {
	var names []string
	for _, f := range s.All() {
		names = append(names, f.Name)
	}
	return strings.Join(names, ",")
}

// Defaults returns the list of the features that the terminal with this name
// has. The list is empty for a terminal that tmux does not know.
func Defaults(name string) string { return defaults[name] }
