package rar

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xo/magic/compress/rar"
)

// errTime is the cause of a context that the limit of -limt ended.
var errTime = errors.New("run time limit exceeded")

// limitTime ends the context of the program when it runs for longer than
// -limt allows. As in RAR, only whole seconds count.
func (p *program) limitTime() context.CancelFunc {
	if p.o.timeLimit == 0 {
		return func() {}
	}
	p.started = p.inv.Now()
	ctx, cancel := context.WithTimeoutCause(p.ctx, time.Duration(p.o.timeLimit+1)*time.Second, errTime)
	p.ctx = ctx
	p.in.Reset(&input{ctx, p.inv})
	return cancel
}

// overTime writes the error of a program that ran for too long. It returns
// false when the context ended for another reason.
func (p *program) overTime() bool {
	if context.Cause(p.ctx) != errTime {
		return false
	}
	p.complain("\nRun time limit exceeded. Allowed %d seconds, current %d seconds.", p.o.timeLimit, int64(p.inv.Now().Sub(p.started)/time.Second))
	p.status = statusLimit
	return true
}

// countWrite counts n bytes that the program is about to write to the disk, or
// with the command p to the standard output.
// It returns an error when -limd does not allow them.
func (p *program) countWrite(n int) error {
	p.written += int64(n)
	if limit := p.o.diskLimit; limit > 0 && p.written > limit {
		if !p.overLimit {
			p.overLimit = true
			p.complain("\nDisk write limit exceeded. Allowed %d bytes, current %d bytes.", limit, p.written)
			p.count(statusLimit)
		}
		return errAbort
	}
	return nil
}

// checkMemory returns an error when -limm does not allow the dictionary of
// the file f.
func (p *program) checkMemory(f *rar.File) error {
	if limit := p.o.memoryLimit; limit > 0 && f.Method > 0 && f.Dictionary > limit {
		p.complain("\nMemory usage limit exceeded. Allowed %d bytes, current %d bytes.", limit, f.Dictionary)
		return p.abort(statusLimit)
	}
	return nil
}

const (
	// mostMemory is the most memory that the program takes for the goroutines
	// after the first one, and usualMemory is what it takes when it does not
	// know the memory of the system.
	mostMemory  = 1 << 30
	usualMemory = 128 << 20
	// A goroutine that packs a file takes about packMemory, and packFactor
	// times the data that it looks back at. This was measured on 2026-12-27.
	packMemory = 16 << 20
	packFactor = 8
	// mostWindow is the most data that counts for a goroutine.
	mostWindow = 64 << 20
)

// goroutines returns how many goroutines pack the files with the sizes sizes:
// the number of -mt, or else one for each processor, as far as the memory of
// the system and usualThreads allow it. The archive does not depend on the number.
func (p *program) goroutines(sizes []int64, opts *rar.WriterOptions) int {
	if p.o.threads > 0 {
		return p.o.threads
	}
	if p.inv.Host.System == nil {
		return 1
	}
	cpus, _, err := p.inv.Host.System.NumCPU()
	if err != nil || cpus < 2 {
		return 1
	}
	cpus = min(cpus, usualThreads)
	if opts.Solid || opts.Store {
		// The goroutines share the memory of one stream.
		return cpus
	}
	return fitMemory(cpus, sizes, opts.Dictionary, p.spareMemory())
}

// fitMemory returns how many of the most goroutines most fit in the memory
// spare. Each one can hold one of the largest files.
func fitMemory(most int, sizes []int64, dictionary, spare int64) int {
	if dictionary <= 0 {
		dictionary = mostWindow
	}
	sizes = slices.Clone(sizes)
	slices.SortFunc(sizes, func(a, b int64) int { return int(max(min(b-a, 1), -1)) })
	for n := 1; n < min(most, len(sizes)); n++ {
		if spare -= packMemory + packFactor*min(sizes[n], dictionary, mostWindow); spare < 0 {
			return n
		}
	}
	return most
}

// spareMemory returns the memory that the goroutines after the first one can
// take: a quarter of what the system and the control group have left, and
// never more than -limm.
func (p *program) spareMemory() int64 {
	left := int64(-1)
	if procs := p.inv.Host.Procs; procs != nil {
		if b, err := procs.ReadFile(0, "meminfo"); err == nil {
			for line := range bytes.Lines(b) {
				if f := strings.Fields(string(line)); len(f) > 1 && f[0] == "MemAvailable:" {
					if n, err := strconv.ParseInt(f[1], 10, 53); err == nil {
						left = n << 10
					}
				}
			}
		}
	}
	if n := p.groupMemory(); n >= 0 && (left < 0 || n < left) {
		left = n
	}
	spare := int64(usualMemory)
	if left >= 0 {
		spare = min(left/4, mostMemory)
	}
	if limit := p.o.memoryLimit; limit > 0 {
		spare = min(spare, limit)
	}
	return spare
}

// groupMemory returns the memory that the control groups of the process have
// left on Linux, or -1 when none has a limit.
func (p *program) groupMemory() int64 {
	left := int64(-1)
	for line := range strings.Lines(p.readSmall("/proc/self/cgroup")) {
		dir, ok := strings.CutPrefix(strings.TrimSpace(line), "0::/")
		if !ok {
			continue
		}
		for dir = path.Clean("/" + dir); ; dir = path.Dir(dir) {
			most, err := strconv.ParseInt(strings.TrimSpace(p.readSmall("/sys/fs/cgroup"+dir+"/memory.max")), 10, 64)
			if err == nil {
				used, _ := strconv.ParseInt(strings.TrimSpace(p.readSmall("/sys/fs/cgroup"+dir+"/memory.current")), 10, 64)
				if n := max(most-used, 0); left < 0 || n < left {
					left = n
				}
			}
			if dir == "/" {
				break
			}
		}
	}
	return left
}

// readSmall returns the first bytes of the file name, or "" after an error.
func (p *program) readSmall(name string) string {
	f, err := p.inv.Open(name)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, 64<<10))
	if err != nil {
		return ""
	}
	return string(b)
}
