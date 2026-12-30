package pv

import (
	"bytes"
	"context"
	"errors"
	"io"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/quotestyle"
)

// limitStep is how often the copy goes on under a limit of the rate.
const limitStep = 100 * time.Millisecond

// copier copies the inputs of one command line.
type copier struct {
	ctx context.Context
	inv *applet.Invocation
	o   *options
	m   *meter
	out io.Writer
	// status is the exit status.
	status int
	// budget is how much the limit of the rate still allows, at the time
	// budgetAt.
	budget   float64
	budgetAt time.Time
}

// copyAll copies the inputs, while a task writes the updates.
func (c *copier) copyAll(inputs []input) {
	c.m.start(!c.o.wait)
	ctx, stop := context.WithCancel(c.ctx)
	defer stop()
	var ticker *applet.Task
	if !c.m.hidden {
		ticker = applet.Go(func() { c.tick(ctx) })
	}
	size := int(c.o.buffer)
	if c.o.buffer == 0 {
		size = defaultBuffer
	}
	buf := make([]byte, min(max(size, 1), maxBuffer))
	c.budgetAt = c.inv.Now()
	for _, in := range inputs {
		if !c.copyOne(in, buf) {
			break
		}
	}
	if ticker != nil {
		stop()
		if err := ticker.Wait(); err != nil {
			c.inv.Errorf("%s", err)
			c.status |= statusTransfer
		}
	}
	c.m.finish()
}

// tick writes an update after each interval, until ctx ends.
func (c *copier) tick(ctx context.Context) {
	for c.inv.Sleep(ctx, c.o.interval) == nil {
		c.m.update(false)
	}
}

// copyOne copies the input in. It returns false when the copy has to end.
func (c *copier) copyOne(in input, buf []byte) bool {
	for c.ctx.Err() == nil {
		p := buf
		if c.o.stopAtSize && !c.o.lines {
			left := c.o.size - min(c.m.count(), c.o.size)
			if left == 0 {
				return false
			}
			p = p[:min(uint64(len(p)), left)]
		}
		if c.o.limit > 0 && !c.o.lines {
			// A small read keeps the rate even.
			p = p[:min(uint64(len(p)), max(c.o.limit/10, 1))]
		}
		n, err := in.r.Read(p)
		if n > 0 && !c.write(p[:n]) {
			return false
		}
		switch {
		case errors.Is(err, io.EOF):
			return true
		case err != nil:
			name := in.name
			if name == "-" {
				name = "(stdin)"
			}
			c.m.message(func() { quotestyle.Errorf(c.inv, "%s: %s", name, applet.ErrorText(err)) })
			c.status |= statusTransfer
			return true
		}
	}
	return false
}

// write writes p, in parts when the rate or the number of lines has a limit. It
// returns false when the copy has to end.
func (c *copier) write(p []byte) bool {
	for len(p) > 0 {
		part, last := p, false
		if c.o.lines && (c.o.limit > 0 || c.o.stopAtSize) {
			// One line at a time.
			if i := bytes.IndexByte(p, c.end()); i >= 0 {
				part = p[:i+1]
			}
			last = c.o.stopAtSize && c.m.count()+c.count(part) >= c.o.size
		}
		n := uint64(len(part))
		if c.o.lines {
			n = c.count(part)
		}
		if !c.wait(n) {
			return false
		}
		if !c.o.discard {
			if _, err := c.out.Write(part); err != nil {
				if !applet.IsPipe(err) {
					name := c.o.output
					if name == "" {
						name = "(stdout)"
					}
					c.m.message(func() { quotestyle.Errorf(c.inv, "%s: write error: %s", name, applet.ErrorText(err)) })
					c.status |= statusTransfer
				}
				return false
			}
		}
		c.m.add(n)
		if p = p[len(part):]; last {
			return false
		}
	}
	return true
}

// wait waits until the limit of the rate allows n more. It returns false when
// the applet has to end.
func (c *copier) wait(n uint64) bool {
	if c.o.limit == 0 || n == 0 {
		return true
	}
	rate := float64(c.o.limit)
	for {
		now := c.inv.Now()
		// What the limit allowed in a time without data does not add up.
		c.budget = min(c.budget+rate*now.Sub(c.budgetAt).Seconds(), max(rate/2, float64(n)))
		c.budgetAt = now
		// The error of a sum of parts is far below this.
		if c.budget+1e-6 >= float64(n) {
			c.budget -= float64(n)
			return true
		}
		left := time.Duration((float64(n) - c.budget) / rate * float64(time.Second))
		if c.inv.Sleep(c.ctx, min(max(left, time.Millisecond), limitStep)) != nil {
			return false
		}
	}
}

// end returns the byte that ends a line.
func (c *copier) end() byte {
	if c.o.null {
		return 0
	}
	return '\n'
}

// count counts the ends of lines in p.
func (c *copier) count(p []byte) uint64 {
	return uint64(bytes.Count(p, []byte{c.end()}))
}
