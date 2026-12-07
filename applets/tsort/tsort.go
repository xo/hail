// Package tsort is the applet tsort, which follows tsort of GNU coreutils
// (D47, D51). It reads pairs of tokens, each a partial order, and writes
// the tokens in a total order that keeps every pair.
//
// tsort takes the tokens that have no predecessor in byte order, and then
// the successors of each token as they come free, last added first. When
// every token left is in a loop, it writes the loop to the standard error,
// breaks it at its last pair, and goes on.
package tsort

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"slices"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// Tsort is the applet tsort.
var Tsort = &applet.Command{Name: "tsort", Run: run}

// errOdd is the error of an input with an odd number of tokens.
var errOdd = errors.New("input contains an odd number of tokens")

// item is a token.
type item struct {
	s string
	// count is the number of predecessors not written yet.
	count int
	// succ holds the successors in the order of the input. tsort visits
	// them last first.
	succ []*item
	// link is the next token of a chain while tsort looks for a loop.
	link *item
	done bool
}

// run runs tsort.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var ignored bool
	files, res, ok := inv.Parse(applet.Spec{
		Usage:    "write the tokens of the pairs in FILE in an order that keeps each pair",
		Operands: "[FILE]",
		Flags: ox.Flags().
			Bool("w", "do nothing, for POSIX", ox.Short("w"), ox.ShortOnly(), ox.Hidden(true), ox.Bind(&ignored)),
	})
	if !ok {
		return res
	}
	if len(files) > 1 {
		inv.Usage(1, "extra operand %s", inv.Quote(files[1]))
		return applet.Exit(1)
	}
	name := "-"
	if len(files) == 1 {
		name = files[0]
	}
	items, err := read(ctx, inv, name)
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case errors.Is(err, errOdd):
		inv.Errorf("%s: %s", inv.QuoteFile(name), errOdd)
		return applet.Exit(1)
	case err != nil:
		var pe *fs.PathError
		if errors.As(err, &pe) && pe.Op == "read" {
			inv.Errorf("%s: read error: %s", inv.QuoteFile(name), applet.ErrorText(pe.Err))
		} else {
			inv.Error(err)
		}
		return applet.Exit(1)
	}
	out := bufio.NewWriterSize(inv.Stdout, 64*1024)
	s := &sorter{inv: inv, out: out, name: name, items: items}
	if err := s.sort(ctx); err != nil {
		if ctx.Err() != nil {
			out.Flush()
			return applet.Canceled(ctx)
		}
		return inv.WriteError(err)
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(s.status)
}

// read reads the pairs of the file name, or of the standard input for "-",
// and returns the tokens in byte order.
func read(ctx context.Context, inv *applet.Invocation, name string) ([]*item, error) {
	var r io.Reader = inv.Stdin
	if name != "-" {
		f, err := inv.Open(name)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		if fi, err := f.Stat(); err == nil && fi.IsDir() {
			return nil, &fs.PathError{Op: "read", Path: name, Err: syscall.EISDIR}
		}
		r = f
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1<<30)
	sc.Split(words)
	byName := make(map[string]*item)
	get := func(s string) *item {
		it := byName[s]
		if it == nil {
			it = &item{s: s}
			byName[s] = it
		}
		return it
	}
	var first *item
	for sc.Scan() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// the reference keeps a token as a C string, which ends at a NUL
		tok, _, _ := strings.Cut(sc.Text(), "\x00")
		it := get(tok)
		if first == nil {
			first = it
			continue
		}
		if first != it {
			it.count++
			first.succ = append(first.succ, it)
		}
		first = nil
	}
	if err := sc.Err(); err != nil {
		return nil, &fs.PathError{Op: "read", Path: name, Err: err}
	}
	if first != nil {
		return nil, errOdd
	}
	items := make([]*item, 0, len(byName))
	for _, it := range byName {
		items = append(items, it)
	}
	slices.SortFunc(items, func(a, b *item) int { return strings.Compare(a.s, b.s) })
	return items, nil
}

// words splits tokens at spaces, tabs and newlines.
func words(data []byte, atEOF bool) (int, []byte, error) {
	isSep := func(c byte) bool { return c == ' ' || c == '\t' || c == '\n' }
	start := 0
	for start < len(data) && isSep(data[start]) {
		start++
	}
	for i := start; i < len(data); i++ {
		if isSep(data[i]) {
			return i + 1, data[start:i], nil
		}
	}
	if atEOF && start < len(data) {
		return len(data), data[start:], nil
	}
	return start, nil, nil
}

// sorter writes the tokens in order.
type sorter struct {
	inv    *applet.Invocation
	out    *bufio.Writer
	name   string
	items  []*item
	status int
}

// sort writes the tokens, and breaks each loop that it finds.
func (s *sorter) sort(ctx context.Context) error {
	left := len(s.items)
	for left > 0 {
		var queue []*item
		for _, it := range s.items {
			if !it.done && it.count == 0 {
				queue = append(queue, it)
			}
		}
		for len(queue) > 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			it := queue[0]
			queue = queue[1:]
			it.done = true
			left--
			s.out.WriteString(it.s)
			if err := s.out.WriteByte('\n'); err != nil {
				return err
			}
			for i := len(it.succ) - 1; i >= 0; i-- {
				next := it.succ[i]
				next.count--
				if next.count == 0 {
					queue = append(queue, next)
				}
			}
		}
		if left > 0 {
			s.status = 1
			if err := s.breakLoop(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

// breakLoop finds a loop among the tokens left, writes it, and breaks it.
// It walks the tokens in byte order, and builds a chain back from the
// first of them, each token a predecessor of the one before it. A token
// already in the chain that is a predecessor of the head closes the loop.
func (s *sorter) breakLoop(ctx context.Context) error {
	var head *item
	// each walk that does not close the loop adds a token to the chain
	for range len(s.items) + 2 {
		for _, k := range s.items {
			if err := ctx.Err(); err != nil {
				return err
			}
			if k.done || k.count == 0 {
				continue
			}
			if head == nil {
				head = k
				continue
			}
			for i := len(k.succ) - 1; i >= 0; i-- {
				if k.succ[i] != head {
					continue
				}
				if k.link == nil {
					k.link, head = head, k
					break
				}
				s.out.Flush()
				s.inv.Errorf("%s: input contains a loop:", s.inv.QuoteFile(s.name))
				for p := head; ; p = p.link {
					s.inv.Errorf("%s", p.s)
					if p == k {
						break
					}
				}
				k.succ = slices.Delete(k.succ, i, i+1)
				head.count--
				for p := head; p != nil; {
					next := p.link
					p.link = nil
					p = next
				}
				return nil
			}
		}
	}
	// a loop is always there, so this is not reached
	return errors.New("no loop found")
}
