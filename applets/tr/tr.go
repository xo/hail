// Package tr is the applet tr, which follows tr of GNU coreutils (D47,
// D51). It translates, deletes or squeezes the bytes of the standard
// input. It works on bytes in every locale, as GNU tr 9.13 does, and its
// classes are the classes of the C locale.
package tr

import (
	"bufio"
	"context"
	"errors"
	"io"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// Tr is the applet tr.
var Tr = &applet.Command{Name: "tr", Run: run}

// run runs tr.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var complement, del, squeeze, truncate bool
	ops, res, ok := inv.Parse(applet.Spec{
		Usage:    "translate, delete or squeeze the bytes of the standard input",
		Operands: "STRING1 [STRING2]",
		LongOptions: []string{"complement", "delete", "squeeze-repeats", "truncate-set1",
			"help", "version"},
		Flags: ox.Flags().
			Bool("complement", "use the bytes that are not in STRING1", ox.Short("c"), ox.Aliases("C"), ox.Bind(&complement)).
			Bool("delete", "delete the bytes of STRING1", ox.Short("d"), ox.Bind(&del)).
			Bool("squeeze-repeats", "write one byte for each run of a byte of the last STRING", ox.Short("s"), ox.Bind(&squeeze)).
			Bool("truncate-set1", "first cut STRING1 to the length of STRING2", ox.Short("t"), ox.Bind(&truncate)).
			Hook("u", "write each block at once, which tr always does", func(*ox.Context) {}, ox.Short("u")),
	})
	if !ok {
		return res
	}
	translate := !del && len(ops) == 2
	switch {
	case len(ops) == 0:
		return inv.Usage(1, "missing operand")
	case len(ops) == 1 && del && squeeze:
		inv.Errorf("missing operand after %s", inv.Quote(ops[0]))
		_, _ = io.WriteString(inv.Stderr, "Two strings must be given when both deleting and squeezing repeats.\n")
		return inv.Usage(1, "")
	case len(ops) == 1 && !del && !squeeze:
		inv.Errorf("missing operand after %s", inv.Quote(ops[0]))
		_, _ = io.WriteString(inv.Stderr, "Two strings must be given when translating.\n")
		return inv.Usage(1, "")
	case len(ops) >= 2 && del && !squeeze:
		inv.Errorf("extra operand %s", inv.Quote(ops[1]))
		_, _ = io.WriteString(inv.Stderr, "Only one string may be given when deleting without squeezing repeats.\n")
		return inv.Usage(1, "")
	case len(ops) > 2:
		return inv.Usage(1, "extra operand %s", inv.Quote(ops[2]))
	}
	warn := func(s string) { inv.Errorf("%s", s) }
	fail := func(err error) applet.Result {
		inv.Errorf("%s", err.Error())
		return applet.Exit(1)
	}
	set1, err := parseSet(ops[0], warn, inv.Quote)
	if err != nil {
		return fail(err)
	}
	var set2 []part
	if len(ops) == 2 {
		if set2, err = parseSet(ops[1], warn, inv.Quote); err != nil {
			return fail(err)
		}
	}
	t := &translator{}
	if err := t.build(set1, set2, complement, del, squeeze, truncate, translate); err != nil {
		return fail(err)
	}
	out := bufio.NewWriterSize(inv.Stdout, 64*1024)
	buf := make([]byte, 64*1024)
	last := -1
	for {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		n, rerr := inv.Stdin.Read(buf)
		// The output of a block is never longer than its input, so it is
		// written over the input and then written out at once.
		k := 0
		for _, c := range buf[:n] {
			if t.del[c] {
				continue
			}
			c = t.table[c]
			if t.squeeze[c] && int(c) == last {
				continue
			}
			last = int(c)
			buf[k] = c
			k++
		}
		if _, werr := out.Write(buf[:k]); werr != nil {
			return inv.WriteError(werr)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			out.Flush()
			inv.Errorf("read error: %s", applet.ErrorText(rerr))
			return applet.Exit(1)
		}
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// translator holds what tr does to each byte.
type translator struct {
	table   [256]byte
	del     [256]bool
	squeeze [256]bool
}

// build fills t from the sets and the flags.
func (t *translator) build(set1, set2 []part, complement, del, squeeze, truncate, translate bool) error {
	for i := range t.table {
		t.table[i] = byte(i)
	}
	for _, p := range set1 {
		if p.kind == partRepeat && p.count == 0 {
			return &setError{"the [c*] repeat construct may not appear in string1"}
		}
	}
	in1 := members(set1)
	if complement {
		var c [256]bool
		for i := range c {
			c[i] = !in1[i]
		}
		in1 = &c
	}
	if del {
		t.del = *in1
	}
	if translate {
		if err := t.translate(set1, set2, in1, complement, truncate); err != nil {
			return err
		}
	}
	if squeeze {
		if len(set2) > 0 {
			t.squeeze = *members(set2)
		} else if !del {
			t.squeeze = *in1
		}
	}
	return nil
}

// translate fills the table of translation.
func (t *translator) translate(set1, set2 []part, in1 *[256]bool, complement, truncate bool) error {
	repeats := 0
	for _, p := range set2 {
		switch {
		case p.kind == partEquiv:
			return &setError{"[=c=] expressions may not appear in string2 when translating"}
		case p.kind == partRepeat && p.count == 0:
			repeats++
		case p.kind == partClass && p.class != "upper" && p.class != "lower":
			return &setError{"when translating, the only character classes that may appear in\nstring2 are 'upper' and 'lower'"}
		}
	}
	if repeats > 1 {
		return &setError{"only one [c*] repeat construct may appear in string2"}
	}
	// src holds the bytes of set1 in order.
	var src []byte
	if complement {
		for c := 0; c < 256; c++ {
			if in1[c] {
				src = append(src, byte(c))
			}
		}
	} else {
		src = expand(set1, 0, 1<<20)
	}
	n1 := uint64(len(src))
	n2 := size(set2)
	fill := uint64(0)
	if repeats == 1 && n2 < n1 {
		fill = n1 - n2
	}
	if err := checkClasses(set1, set2, complement, fill); err != nil {
		return err
	}
	dst := expand(set2, fill, n1)
	if len(dst) == 0 && !truncate && len(src) > 0 {
		return &setError{"when not truncating set1, string2 must be non-empty"}
	}
	if !truncate && len(dst) < len(src) {
		if last := set2[len(set2)-1]; last.kind == partClass && complement {
			return &setError{"when translating with string1 longer than string2,\nthe latter string must not end with a character class"}
		}
		for len(dst) < len(src) {
			dst = append(dst, dst[len(dst)-1])
		}
	}
	if truncate && len(src) > len(dst) {
		src = src[:len(dst)]
	}
	for i, c := range src {
		t.table[c] = dst[i]
	}
	return nil
}

// checkClasses checks that each [:upper:] or [:lower:] of set2 stands at
// the place of [:lower:] or [:upper:] in set1.
func checkClasses(set1, set2 []part, complement bool, fill uint64) error {
	misaligned := errors.New("misaligned [:upper:] and/or [:lower:] construct")
	starts := func(parts []part, fill uint64) map[uint64]string {
		m := make(map[uint64]string)
		var pos uint64
		for _, p := range parts {
			if p.kind == partClass {
				m[pos] = p.class
			}
			pos += size([]part{p})
			if p.kind == partRepeat && p.count == 0 {
				pos += fill
			}
		}
		return m
	}
	c2 := starts(set2, fill)
	if len(c2) == 0 {
		return nil
	}
	if complement {
		return nil
	}
	c1 := starts(set1, 0)
	for pos, name := range c2 {
		if other, ok := c1[pos]; !ok || other != "upper" && other != "lower" || name == "" {
			return &setError{misaligned.Error()}
		}
	}
	return nil
}
