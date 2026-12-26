//go:build linux && !wasip2

/*
 * Copyright (c) 2022 Nicholas Marriott <nicholas.marriott@gmail.com>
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

package systemd

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"
	"time"
)

// timeout is how long the port waits for systemd, as C tmux does.
const timeout = time.Second

const (
	manager     = "org.freedesktop.systemd1"
	managerPath = "/org/freedesktop/systemd1"
	managerType = "org.freedesktop.systemd1.Manager"
)

// NewScope moves the process pid, which is the child of a pane, to a scope of
// its own. Then the end of one pane for lack of memory ends no other one. The
// function getenv finds the bus. It fails on a system without systemd.
func NewScope(pid int, getenv func(string) string) error {
	deadline := time.Now().Add(timeout)
	b, err := dial(getenv, deadline)
	if err != nil {
		return err
	}
	defer b.close()

	match := &encoder{}
	match.string("type='signal',sender='" + manager + "',path='" + managerPath + "',interface='" + managerType + "',member='JobRemoved'")
	const dbus = "org.freedesktop.DBus"
	if _, err := b.call(dbus, "/org/freedesktop/DBus", dbus, "AddMatch", "s", match.b, nil); err != nil {
		return err
	}

	// The signal can arrive before the answer that names the job.
	var removed []string
	note := func(m message) {
		if m.member == "JobRemoved" {
			d := decoder{b: m.body}
			d.uint32()
			removed = append(removed, d.string())
		}
	}
	name := scopeName()
	start := func(oomPolicy bool) (message, error) {
		return b.call(manager, managerPath, managerType, "StartTransientUnit", "ssa(sv)a(sa(sv))", scope(name, pid, oomPolicy), note)
	}
	m, err := start(true)
	var ce *callError
	if errors.As(err, &ce) && ce.name == "org.freedesktop.DBus.Error.PropertyReadOnly" {
		// systemd before 253 has no OOMPolicy for a scope.
		m, err = start(false)
	}
	if err != nil {
		return err
	}
	d := decoder{b: m.body}
	job := d.string()
	if d.err != nil {
		return d.err
	}
	for {
		for _, r := range removed {
			if r == job {
				return nil
			}
		}
		m, err := b.read()
		if err != nil {
			return fmt.Errorf("waiting for the scope: %w", err)
		}
		note(m)
	}
}

func scopeName() string {
	var id [16]byte
	_, _ = rand.Read(id[:])
	id[6], id[8] = id[6]&0x0f|0x40, id[8]&0x3f|0x80
	return fmt.Sprintf("tmux-spawn-%x-%x-%x-%x-%x.scope", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}

// scope returns the arguments of StartTransientUnit.
func scope(name string, pid int, oomPolicy bool) []byte {
	e := &encoder{}
	e.string(name)
	e.string("fail")
	property := func(name, signature string, value func()) {
		e.align(8)
		e.string(name)
		e.signature(signature)
		value()
	}
	text := func(name, value string) { property(name, "s", func() { e.string(value) }) }
	server := os.Getpid()
	unit, slice := cgroupUnits(readCgroup(server))
	e.array(8, func() {
		text("Description", fmt.Sprintf("tmux child pane %d launched by process %d", pid, server))
		// A shell can ignore SIGTERM.
		property("SendSIGHUP", "b", func() { e.uint32(1) })
		text("Slice", slice)
		property("PIDs", "au", func() { e.array(4, func() { e.uint32(uint32(pid)) }) })
		if oomPolicy {
			text("OOMPolicy", "continue")
		}
		text("CollectMode", "inactive-or-failed")
		if unit != "" {
			for _, name := range []string{"Before", "PartOf"} {
				property(name, "as", func() { e.array(4, func() { e.string(unit) }) })
			}
		}
	})
	e.array(8, func() {})
	return e.b
}

func readCgroup(pid int) string {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		return ""
	}
	for line := range strings.SplitSeq(string(b), "\n") {
		// Version 1 has one line for each controller, and systemd has its own.
		for _, prefix := range []string{"0::", "1:name=systemd:"} {
			if p, ok := strings.CutPrefix(line, prefix); ok {
				return p
			}
		}
	}
	return ""
}

// cgroupUnits returns the unit and the slice of the user manager that a path of
// a control group names. The unit is empty when the user manager does not
// hold the process, as in a login session.
func cgroupUnits(p string) (unit, slice string) {
	slice = "app-tmux.slice"
	_, inside, ok := strings.Cut(p, "/user@")
	if !ok {
		return "", slice
	}
	_, inside, _ = strings.Cut(inside, "/")
	slice = "-.slice"
	for part := range strings.SplitSeq(inside, "/") {
		switch path.Ext(part) {
		case ".slice":
			slice = part
		case ".service", ".scope":
			return part, slice
		}
	}
	return "", slice
}
