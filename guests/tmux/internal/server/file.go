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
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/xo/hail/guests/tmux/internal/cerr"
	"github.com/xo/hail/guests/tmux/internal/imsg"
	"github.com/xo/hail/guests/tmux/internal/proto"
)

// maxFileData is the most data of one message for a file.
const maxFileData = imsg.MaxData - 4

// firstStream is the number of the first file. The ones below are the output
// and the error output of the client.
const firstStream = 3

var (
	errInterrupted = errors.New("the client is gone")
	errBadFile     = errors.New("bad file")
	errTooLong     = errors.New("the path is too long")
)

// file is a file that a command reads or writes. A client that is not attached
// does the work, because it has the rights and the directory of the user.
type file struct {
	srv *server
	// client is nil for a file that the server itself opens.
	client *client
	stream int32
	path   string
	// data waits for the client to be ready, or is what was read.
	data         []byte
	done, closed bool
	// read gets data as it comes, and finished the end. Both can be nil.
	read     func(f *file)
	finished func(f *file, err error)
}

// filePath returns the path of a file for a command of the client.
func (s *server) filePath(c *client, name string) string {
	if rest, ok := strings.CutPrefix(name, "~/"); ok {
		name = s.config.Home + "/" + rest
	}
	if filepath.IsAbs(name) {
		return name
	}
	return s.cwdOf(c, nil) + "/" + name
}

func (s *server) newFile(c *client, path string) *file {
	f := &file{srv: s, client: c, stream: s.nextStream, path: path}
	s.nextStream++
	if c != nil {
		c.files = append(c.files, f)
	}
	return f
}

func (c *client) findFile(stream int32) *file {
	if i := slices.IndexFunc(c.files, func(f *file) bool { return f.stream == stream }); i >= 0 {
		return c.files[i]
	}
	return nil
}

// finish ends the file. The command hears of it after the work that is going on.
func (f *file) finish(err error) {
	if f.done {
		return
	}
	f.done = true
	c := f.client
	end := func() {
		if c != nil {
			c.files = slices.DeleteFunc(slices.Clone(c.files), func(o *file) bool { return o == f })
		}
		if f.finished != nil {
			f.finished(f, err)
		}
	}
	f.srv.after(0, end)
}

// canPrint reports whether the client shows text on its own terminal.
func (c *client) canPrint() bool { return c.flags&(clientAttached|clientDead|clientControl) == 0 }

// writeOutput writes to the output of the client.
func (c *client) writeOutput(b []byte) { c.print(1, b) }

func (c *client) writeError(text string) { c.print(2, []byte(text)) }

func (c *client) print(stream int32, b []byte) {
	if !c.canPrint() {
		return
	}
	f := c.findFile(stream)
	if f != nil {
		f.data = append(f.data, b...)
		f.push()
		return
	}
	f = &file{srv: c.srv, client: c, stream: stream, path: "-", data: slices.Clone(b)}
	c.files = append(c.files, f)
	c.send(proto.TypeWriteOpen, proto.Open{Stream: stream, FD: stream}.AppendWrite(nil))
}

// writeFile writes a file. The path - is the output of the client. add is set
// to write at the end of the file.
func (s *server) writeFile(c *client, name string, add bool, b []byte, finished func(*file, error)) {
	flags := os.O_TRUNC
	if add {
		flags = os.O_APPEND
	}
	fd := int32(-1)
	f := s.newFile(c, "-")
	f.finished = finished
	if name == "-" {
		if fd = 1; c == nil || c.flags&(clientAttached|clientControl) != 0 {
			f.finish(syscall.EBADF)
			return
		}
	} else {
		f.path = s.filePath(c, name)
		if c == nil || c.flags&clientAttached != 0 {
			f.finish(writeHere(f.path, flags, b))
			return
		}
	}
	f.data = slices.Clone(b)
	open := proto.Open{Stream: f.stream, FD: fd, Flags: int32(flags), Path: f.path}.AppendWrite(nil)
	if len(open) > imsg.MaxData {
		f.data = nil
		f.finish(syscall.E2BIG)
		return
	}
	c.send(proto.TypeWriteOpen, open)
}

func writeHere(path string, flags int, b []byte) (err error) {
	f, err := os.OpenFile(path, flags|os.O_WRONLY|os.O_CREATE, 0o666)
	if err != nil {
		return err //nolint:wrapcheck // errno takes it
	}
	defer func() {
		if e := f.Close(); err == nil {
			err = e
		}
	}()
	_, err = f.Write(b)
	return err //nolint:wrapcheck // errno takes it
}

// readFile reads a file. read can be nil, and finished gets all that read did
// not take.
func (s *server) readFile(c *client, name string, read func(*file), finished func(*file, error)) *file {
	fd := int32(-1)
	f := s.newFile(c, "-")
	f.read, f.finished = read, finished
	if name == "-" {
		if fd = 0; c == nil || c.flags&(clientAttached|clientControl) != 0 {
			f.finish(syscall.EBADF)
			return nil
		}
	} else {
		f.path = s.filePath(c, name)
		if c == nil || c.flags&clientAttached != 0 {
			b, err := readHere(f.path)
			f.data = b
			f.finish(err)
			return nil
		}
	}
	open := proto.Open{Stream: f.stream, FD: fd, Path: f.path}.AppendRead(nil)
	if len(open) > imsg.MaxData {
		f.finish(syscall.E2BIG)
		return nil
	}
	c.send(proto.TypeReadOpen, open)
	return f
}

func readHere(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err //nolint:wrapcheck // errno takes it
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(f)
	return b, err //nolint:wrapcheck // errno takes it
}

// cancel ends the reading of a file.
func (f *file) cancel() {
	if !f.closed {
		f.closed = true
		f.client.send(proto.TypeReadCancel, proto.Stream(f.stream, nil))
	}
}

// push sends the data to the client.
func (f *file) push() {
	c := f.client
	for part := range slices.Chunk(f.data, maxFileData) {
		c.send(proto.TypeWrite, proto.Stream(f.stream, part))
	}
	f.data = nil
	if f.stream >= firstStream {
		c.send(proto.TypeWriteClose, proto.Stream(f.stream, nil))
		if c.flags&clientWriteAck == 0 {
			f.finish(nil)
		}
	}
}

// receiveFile handles what a client says about a file.
func (c *client) receiveFile(m proto.Message) error {
	if m.Type == proto.TypeRead {
		stream, b, err := proto.ParseStream(m.Data)
		if err != nil {
			return fmt.Errorf("reading data of a file: %w", err)
		}
		f := c.findFile(stream)
		if f == nil || f.closed || f.done {
			return nil
		}
		f.data = append(f.data, b...)
		if f.read != nil {
			f.read(f)
		}
		return nil
	}
	stream, errno, err := proto.ParseStreamError(m.Data)
	if err != nil {
		return fmt.Errorf("reading the state of a file: %w", err)
	}
	f := c.findFile(stream)
	if f == nil || f.done || m.Type == proto.TypeWriteDone && c.flags&clientWriteAck == 0 {
		return nil
	}
	var end error
	if errno != 0 {
		end = syscall.Errno(errno)
	}
	if m.Type == proto.TypeWriteReady && end == nil {
		f.push()
		return nil
	}
	f.finish(end)
	return nil
}

// fileError returns the text of an error of a file, as C has it.
func fileError(err error) string {
	switch {
	case errors.Is(err, errInterrupted):
		return cerr.Text(syscall.EINTR)
	case errors.Is(err, errBadFile):
		return cerr.Text(syscall.EBADF)
	case errors.Is(err, errTooLong):
		return cerr.Text(syscall.E2BIG)
	}
	return cerr.Text(err)
}
