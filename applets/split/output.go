package split

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/signame"
	"github.com/xo/hail/vfs"
)

// namer makes the names of the files: the prefix, the suffix and the
// additional suffix.
type namer struct {
	prefix, additional, alphabet string
	// idx holds the place of each character of the suffix in alphabet.
	idx []int
	// widen makes the suffix longer when its first character becomes the
	// last of the alphabet, as GNU split does when -a and FROM are not
	// given: "yz" is followed by "zaaa".
	widen bool
	// started is true after the first name.
	started bool
}

// newNamer returns the namer of the prefix prefix for the options o.
func newNamer(prefix string, o *options) *namer {
	n := &namer{
		prefix:     prefix,
		additional: o.additional,
		alphabet:   o.alphabet,
		idx:        make([]int, o.suffixLen),
		widen:      !o.suffixSet && !o.fromSet && o.mode != byChunks && o.mode != byLineChunks && o.mode != byRoundRobin,
	}
	from := strings.TrimLeft(o.from, "0")
	for i := range len(from) {
		n.idx[len(n.idx)-len(from)+i] = strings.IndexByte(o.alphabet, from[i])
	}
	return n
}

// next returns the next name, or false when the suffixes are exhausted.
func (n *namer) next() (string, bool) {
	if n.started && !n.increment() {
		return "", false
	}
	n.started = true
	var b strings.Builder
	b.WriteString(n.prefix)
	for _, i := range n.idx {
		b.WriteByte(n.alphabet[i])
	}
	b.WriteString(n.additional)
	return b.String(), true
}

// increment moves the suffix to the next one.
func (n *namer) increment() bool {
	last := len(n.alphabet) - 1
	i := len(n.idx) - 1
	for ; i >= 0; i-- {
		if n.idx[i] < last {
			n.idx[i]++
			break
		}
		n.idx[i] = 0
	}
	if i < 0 {
		return false
	}
	if n.widen && n.idx[0] == last {
		n.prefix += n.alphabet[last : last+1]
		n.idx = make([]int, len(n.idx)+1)
	}
	return true
}

// output is one output file, or the standard input of a filter.
type output struct {
	name string
	f    vfs.File
	w    *bufio.Writer
	// direct is the writer under w.
	direct io.Writer
	// The filter: the pipe to it, the task that runs it, and what it
	// gave.
	pipe   *io.PipeWriter
	task   *applet.Task
	res    applet.Result
	runErr error
	// gone is true when the filter no longer reads.
	gone bool
}

// errGone is the error of the pipe of a filter that ended.
var errGone = errors.New("filter ended")

// splitter holds the state of one run.
type splitter struct {
	inv   *applet.Invocation
	o     *options
	out   *bufio.Writer
	names *namer
	// info is the information of the input file, or nil.
	info fs.FileInfo
	// open holds the outputs that are open.
	open []*output
	// result is set when split must end with it.
	result *applet.Result
}

// fatal makes split end with the status status, and returns errReported.
func (s *splitter) fatal(status int) error {
	if s.result == nil {
		r := applet.Exit(status)
		s.result = &r
	}
	return errReported
}

// create opens the next output.
func (s *splitter) create(ctx context.Context) (*output, error) {
	name, ok := s.names.next()
	if !ok {
		s.inv.Errorf("output file suffixes exhausted")
		return nil, s.fatal(1)
	}
	size := 64 * 1024
	if s.o.mode == byRoundRobin {
		size = 4096
	}
	if s.o.filter != "" {
		return s.startFilter(ctx, name, size)
	}
	if s.o.verbose {
		fmt.Fprintf(s.out, "creating file %s\n", s.inv.QuoteAlways(name))
	}
	if s.info != nil {
		if fi, err := s.inv.Stat(name); err == nil && sameFile(fi, s.info) {
			s.inv.Errorf("%s would overwrite input; aborting", s.inv.QuoteAlways(name))
			return nil, s.fatal(1)
		}
	}
	f, err := s.inv.OpenFile(name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o666)
	if err != nil {
		s.inv.Error(err)
		return nil, s.fatal(1)
	}
	o := &output{name: name, f: f, direct: f}
	if !s.o.unbuffered {
		o.w = bufio.NewWriterSize(f, size)
	}
	s.open = append(s.open, o)
	return o, nil
}

// startFilter starts the filter for the file name, with the shell of
// SHELL or /bin/sh.
func (s *splitter) startFilter(ctx context.Context, name string, size int) (*output, error) {
	if s.o.verbose {
		fmt.Fprintf(s.out, "executing with FILE=%s\n", s.inv.QuoteFile(name))
	}
	if err := s.out.Flush(); err != nil {
		res := s.inv.WriteError(err)
		s.result = &res
		return nil, errReported
	}
	shell := s.inv.Env.Get("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	argv := []string{shell, "-c", s.o.filter}
	if s.inv.Runner == nil {
		s.inv.Errorf("failed to run command: \"%s -c %s\": %s", shell, s.o.filter, "Function not implemented")
		return nil, s.fatal(1)
	}
	pr, pw := io.Pipe()
	child := *s.inv
	child.Stdin = pr
	child.Env = append(append(applet.Environ(nil), s.inv.Env...), "FILE="+name)
	o := &output{name: name, pipe: pw, direct: pw}
	if !s.o.unbuffered {
		o.w = bufio.NewWriterSize(pw, size)
	}
	o.task = applet.Go(func() {
		o.res, o.runErr = s.inv.Runner.Run(ctx, &child, argv)
		_ = pr.CloseWithError(errGone)
	})
	s.open = append(s.open, o)
	return o, nil
}

// write writes p to the output o.
func (s *splitter) write(o *output, p []byte) error {
	if o.gone || len(p) == 0 {
		return nil
	}
	var err error
	if o.w != nil {
		_, err = o.w.Write(p)
	} else {
		_, err = o.direct.Write(p)
	}
	return s.writeErr(o, err)
}

// writeErr handles the error err of a write to the output o.
func (s *splitter) writeErr(o *output, err error) error {
	switch {
	case err == nil:
		return nil
	case o.pipe != nil:
		// A filter that ends before its input does is not an error.
		o.gone = true
		return nil
	}
	s.inv.Error(&fs.PathError{Op: "write", Path: o.name, Err: err})
	return s.fatal(1)
}

// finish closes the output o, and waits for its filter.
func (s *splitter) finish(o *output) error {
	for i, p := range s.open {
		if p == o {
			s.open = append(s.open[:i], s.open[i+1:]...)
			break
		}
	}
	var err error
	if o.w != nil && !o.gone {
		err = o.w.Flush()
	}
	if o.pipe == nil {
		cerr := o.f.Close()
		if err == nil {
			err = cerr
		}
		if err != nil {
			s.inv.Error(&fs.PathError{Op: "close", Path: o.name, Err: err})
			return s.fatal(1)
		}
		return nil
	}
	_ = s.writeErr(o, err)
	_ = o.pipe.Close()
	if err := o.task.Wait(); err != nil {
		s.inv.Errorf("%v", err)
		return s.fatal(1)
	}
	switch {
	case o.runErr != nil:
		shell := s.inv.Env.Get("SHELL")
		if shell == "" {
			shell = "/bin/sh"
		}
		s.inv.Errorf("failed to run command: \"%s -c %s\": %s", shell, s.o.filter, applet.ErrorText(o.runErr))
		return s.fatal(1)
	case o.res.Signal != 0 && o.res.Signal != applet.SIGPIPE:
		s.inv.Errorf("with FILE=%s, signal %s from command: %s", s.inv.QuoteFile(o.name), signame.Name(o.res.Signal), s.o.filter)
		return s.fatal(o.res.Status)
	case o.res.Signal == 0 && o.res.Status != 0:
		s.inv.Errorf("with FILE=%s, exit %d from command: %s", s.inv.QuoteFile(o.name), o.res.Status, s.o.filter)
		return s.fatal(o.res.Status)
	}
	return nil
}

// closeAll closes every output that is still open, after an error.
func (s *splitter) closeAll() {
	for len(s.open) > 0 {
		_ = s.finish(s.open[0])
	}
}
