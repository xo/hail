/*
 * Copyright (c) 2008 Nicholas Marriott <nicholas.marriott@gmail.com>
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

package options

import (
	"cmp"
	"errors"
	"fmt"
	"iter"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/colour"
)

// itemKey is the key of an item. A key of digits is a number.
type itemKey struct {
	text     string
	number   uint32
	isNumber bool
}

// item is an item of an array.
type item struct {
	key   itemKey
	value Value
}

// parseKey reads a key. A number loses the zeros at its start.
func parseKey(s string) (itemKey, bool) {
	if s == "" {
		return itemKey{}, false
	}
	if strings.Trim(s, "0123456789") != "" {
		return itemKey{text: s}, true
	}
	n, err := cmdlang.ParseNumber(s, 0, 1<<32-1)
	if err != nil {
		return itemKey{}, false
	}
	return itemKey{text: numberKey(uint32(n)), number: uint32(n), isNumber: true}, true
}

func numberKey(n uint32) string {
	return strconv.FormatUint(uint64(n), 10)
}

// compare puts the numbers first.
func (k itemKey) compare(other itemKey) int {
	switch {
	case k.isNumber && other.isNumber:
		return cmp.Compare(k.number, other.number)
	case k.isNumber:
		return -1
	case other.isNumber:
		return 1
	}
	return strings.Compare(k.text, other.text)
}

func (o *Entry) searchItem(key itemKey) (int, bool) {
	return slices.BinarySearchFunc(o.items, key, func(it item, key itemKey) int { return it.key.compare(key) })
}

// Items returns the keys and the values of an array in order. The loop must not
// change the array.
func (o *Entry) Items() iter.Seq2[string, Value] {
	return func(yield func(string, Value) bool) {
		for i := range o.items {
			if !yield(o.items[i].key.text, o.items[i].value) {
				return
			}
		}
	}
}

// Len returns the number of items of an array.
func (o *Entry) Len() int {
	return len(o.items)
}

// Item returns an item of an array.
func (o *Entry) Item(key string) (Value, bool) {
	k, ok := parseKey(key)
	if !ok {
		return Value{}, false
	}
	i, ok := o.searchItem(k)
	if !ok {
		return Value{}, false
	}
	return o.items[i].value, true
}

// FreeKey returns the lowest number that is not a key of the array.
func (o *Entry) FreeKey() string {
	return numberKey(o.freeNumber(0))
}

// freeNumber returns the lowest number from first on that is not a key.
func (o *Entry) freeNumber(first uint32) uint32 {
	i, _ := o.searchItem(itemKey{number: first, isNumber: true})
	for ; i < len(o.items) && o.items[i].key.isNumber && o.items[i].key.number == first; i++ {
		first++
	}
	return first
}

// Clear removes every item of an array.
func (o *Entry) Clear() {
	o.items = nil
}

func (o *Entry) checkItem(key string) (itemKey, error) {
	if !o.IsArray() {
		return itemKey{}, errors.New("not an array")
	}
	k, ok := parseKey(key)
	if !ok {
		return itemKey{}, fmt.Errorf("bad array key: %s", key)
	}
	return k, nil
}

// SetItem sets an item of an array from a text. With add, the text goes to the
// end of an item that is a text.
func (o *Entry) SetItem(key, value string, add bool) error {
	k, err := o.checkItem(key)
	if err != nil {
		return err
	}
	i, found := o.searchItem(k)
	var v Value
	switch o.def.Type {
	case TypeCommand:
		if v.Commands, err = o.set.host.parse(value); err != nil {
			return err
		}
	case TypeString:
		v.Text = value
		if found && add {
			v.Text = o.items[i].value.Text + value
		}
	case TypeColour:
		c, ok := colour.Parse(value)
		if !ok {
			return fmt.Errorf("bad colour: %s", value)
		}
		v.Number = int64(c)
	default:
		return errors.New("wrong array type")
	}
	if found {
		o.items[i].value = v
	} else {
		o.items = slices.Insert(o.items, i, item{k, v})
	}
	return nil
}

// RemoveItem removes an item of an array. It is no error when there is none.
func (o *Entry) RemoveItem(key string) error {
	k, err := o.checkItem(key)
	if err != nil {
		return err
	}
	if i, ok := o.searchItem(k); ok {
		o.items = slices.Delete(o.items, i, i+1)
	}
	return nil
}

// Assign splits a text at the separators of an array, and adds each part under
// the lowest number that is free. It keeps the parts before one that is not
// valid. The caller clears the array first to replace its items.
func (o *Entry) Assign(s string) error {
	if !o.IsArray() {
		return errors.New("not an array")
	}
	if s == "" {
		return nil
	}
	if o.def.Separator == "" {
		return o.SetItem(o.FreeKey(), s, false)
	}
	n := uint32(0)
	for s != "" {
		part := s
		if i := strings.IndexAny(s, o.def.Separator); i >= 0 {
			part, s = s[:i], s[i+1:]
		} else {
			s = ""
		}
		if part == "" {
			continue
		}
		n = o.freeNumber(n)
		if err := o.SetItem(numberKey(n), part, false); err != nil {
			return err
		}
	}
	return nil
}
