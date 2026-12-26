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
	"io/fs"
	"os"

	"github.com/xo/hail/guests/tmux/internal/cerr"
	"github.com/xo/hail/guests/tmux/internal/cmdlang"
)

// configuration is the state of the files that the server reads at its start.
type configuration struct {
	started, done bool
	// client is the first client. Its command waits for the end of the files,
	// with waiting.
	client  *client
	waiting *item
	// causes are the errors that no user saw yet.
	causes []string
}

// startConfig reads the files of the configuration. When the first client is
// lost before their end, the next one comes here and waits.
func (s *server) startConfig() {
	cf := &s.configured
	cf.client = nil
	if len(s.clients) > 0 {
		c := s.clients[0]
		cf.client = c
		// The queue of the client is empty, so this runs before its command.
		cf.waiting = c.queue.append(s.callback("wait for the configuration", func(it *item) result {
			if it.client.flags&clientDead != 0 || cf.done {
				return resultNormal
			}
			return resultWait
		}))
	}
	if cf.started {
		return
	}
	cf.started = true
	var flags cmdlang.ParseFlags
	if s.config.ConfigQuiet {
		flags = cmdlang.ParseQuiet
	}
	for _, path := range s.config.ConfigFiles {
		_, _ = s.loadConfig(path, nil, nil, flags) // the error is a cause
	}
	s.queue.append(s.callback("end of the configuration", func(*item) result {
		if !cf.done {
			cf.done = true
			s.showCauses(nil)
			s.releaseConfigClient()
			s.loadHistory()
		}
		return resultNormal
	}))
}

func (s *server) releaseConfigClient() {
	if it := s.configured.waiting; it != nil {
		s.configured.waiting = nil
		it.proceed()
	}
}

func (s *server) configClientLost(c *client) {
	if c == s.configured.client {
		s.configured.client = nil
		s.releaseConfigClient()
	}
}

// loadConfig queues the commands of a file after an item, or in the queue of
// the server. It returns the last item, or nil when there is nothing to wait
// for. An error is a cause too.
func (s *server) loadConfig(path string, it *item, current *target, flags cmdlang.ParseFlags) (*item, error) {
	s.log.Printf("loading %s", path)
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) && flags&cmdlang.ParseQuiet != 0 {
			return nil, nil //nolint:nilnil // there is nothing to do
		}
		return nil, s.addCause("%s: %s", path, cerr.Text(err))
	}
	in := &cmdlang.Input{Flags: flags, File: path, Line: 1}
	list, err := s.parserFor(s.configured.client, it).File(in, b)
	return s.queueConfig(list, err, in, it, current)
}

// loadConfigText is loadConfig for the content of a file that a client read. The
// client can be nil.
func (s *server) loadConfigText(c *client, text []byte, path string, it *item, current *target, flags cmdlang.ParseFlags) (*item, error) {
	in := &cmdlang.Input{Flags: flags, File: path, Line: 1}
	list, err := s.parserFor(c, it).Buffer(in, text)
	return s.queueConfig(list, err, in, it, current)
}

func (s *server) queueConfig(list *cmdlang.List, err error, in *cmdlang.Input, it *item, current *target) (*item, error) {
	if err != nil {
		return nil, s.addCause("%v", err)
	}
	if in.Flags&cmdlang.ParseOnly != 0 {
		return nil, nil //nolint:nilnil // there is nothing to wait for
	}
	st := newState(noTarget(0), noEvent(), 0)
	if it != nil {
		t := it.state.current
		if current != nil {
			t = *current
		}
		st = it.state.withTarget(t)
	}
	st.addFormat(s, "current_file", in.File)
	items := s.commandItems(list, st)
	if it != nil {
		return it.insertAfter(items), nil
	}
	return s.queue.append(items), nil
}

// addCause keeps an error of the configuration for the user.
func (s *server) addCause(format string, args ...any) error {
	err := fmt.Errorf(format, args...)
	s.configured.causes = append(s.configured.causes, err.Error())
	return err
}

func (s *server) takeCauses() []string {
	causes := s.configured.causes
	s.configured.causes = nil
	return causes
}

// printCauses shows the errors to the client of a command.
func (it *item) printCauses() {
	for _, cause := range it.srv.takeCauses() {
		if c := it.client; c != nil && c.flags&clientControl != 0 {
			c.control.notify("%config-error " + cause)
		} else {
			it.printf("%s", cause)
		}
	}
}

// showCauses shows the errors in a session, or in the first one when ses is
// nil. Without an attached session they wait for one.
func (s *server) showCauses(ses *session) {
	if len(s.configured.causes) == 0 {
		return
	}
	if len(s.clients) > 0 {
		c := s.clients[0]
		if c.flags&clientControl != 0 {
			for _, cause := range s.takeCauses() {
				c.control.notify("%config-error " + cause)
			}
			return
		}
		if ses == nil {
			ses = c.session
		}
	}
	if ses == nil && len(s.sessions) > 0 {
		ses = s.sessions[0]
	}
	if ses == nil || ses.attached == 0 {
		return
	}
	v := ses.current.window.active.openView()
	if v == nil {
		return
	}
	for _, cause := range s.takeCauses() {
		v.add(cause, false)
	}
}
