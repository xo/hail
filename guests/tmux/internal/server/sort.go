/*
 * Copyright (c) 2007 Nicholas Marriott <nicholas.marriott@gmail.com>
 *
 * Permission to use, copy, modify, and distribute this software for any
 * purpose with or without fee is hereby granted, provided that the above
 * copyright notice and this permission notice appear in all copies.
 *
 * THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
 * WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
 * MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
 * ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
 * WHATSOEVER RESULTING FROM LOSS OF MIND, USE, DATA OR PROFITS, WHETHER
 * IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING
 * OUT OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
 */

package server

import (
	"cmp"
	"slices"
	"strings"
)

// sortOrder is an order for a list of objects.
type sortOrder uint8

const (
	sortActivity sortOrder = iota
	sortCreation
	sortIndex
	sortModifier
	sortName
	sortByOrder
	sortSize
	sortZ
	// sortNone is the order in which the server keeps the objects.
	sortNone
)

// sortCriteria is what a user asks for with the flags -O and -r.
type sortCriteria struct {
	order    sortOrder
	reversed bool
}

func parseSortOrder(name string) sortOrder {
	switch strings.ToLower(name) {
	case "activity":
		return sortActivity
	case "creation":
		return sortCreation
	case "index", "key":
		return sortIndex
	case "modifier":
		return sortModifier
	case "name", "title":
		return sortName
	case "order":
		return sortByOrder
	case "size":
		return sortSize
	case "z":
		return sortZ
	}
	return sortNone
}

func (o sortOrder) String() string {
	return [...]string{"activity", "creation", "index", "modifier", "name", "order", "size", "z", ""}[o]
}

// sorted returns a sorted copy of a list.
func sorted[T any](list []T, by sortCriteria, compare func(a, b T) int) []T {
	list = slices.Clone(list)
	switch by.order {
	case sortNone:
		return list
	case sortByOrder:
		if by.reversed {
			slices.Reverse(list)
		}
		return list
	}
	slices.SortStableFunc(list, func(a, b T) int {
		n := compare(a, b)
		if by.reversed {
			return -n
		}
		return n
	})
	return list
}

func (s *server) sortedSessions(by sortCriteria) []*session {
	return sorted(s.sessions, by, func(a, b *session) int {
		n := 0
		switch by.order {
		case sortIndex:
			n = cmp.Compare(a.id, b.id)
		case sortCreation:
			n = a.created.Compare(b.created)
		case sortActivity:
			n = b.activity.Compare(a.activity)
		}
		return cmp.Or(n, strings.Compare(a.name, b.name))
	})
}
