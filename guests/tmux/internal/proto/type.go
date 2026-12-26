/*
 * Copyright (c) 2021 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file has the names, the numbers and the layouts of the messages from
// tmux-protocol.h of tmux (D107).

// Package proto holds the messages that a client and a server of tmux
// exchange (D103). Package imsg carries them.
package proto

import "fmt"

// Version is the version of the protocol. Each message carries it.
const Version = 8

// Type is the type of a message.
type Type uint32

// The types of the messages that start a connection.
const (
	TypeVersion Type = iota + 12
	TypeHello
)

// The types of the messages with which a client says who it is.
const (
	TypeIdentifyFlags Type = iota + 100
	TypeIdentifyTerm
	TypeIdentifyTTYName
	_ // MSG_IDENTIFY_OLDCWD is not used.
	TypeIdentifyStdin
	TypeIdentifyEnviron
	TypeIdentifyDone
	TypeIdentifyClientPID
	TypeIdentifyCwd
	TypeIdentifyFeatures
	TypeIdentifyStdout
	TypeIdentifyLongFlags
	TypeIdentifyTerminfo
)

// The types of the messages of a session.
const (
	TypeCommand Type = iota + 200
	TypeDetach
	TypeDetachKill
	TypeExit
	TypeExited
	TypeExiting
	TypeLock
	TypeReady
	TypeResize
	TypeShell
	TypeShutdown
	_ // MSG_OLDSTDERR is not used.
	_ // MSG_OLDSTDIN is not used.
	_ // MSG_OLDSTDOUT is not used.
	TypeSuspend
	TypeUnlock
	TypeWakeup
	TypeExec
	TypeFlags
)

// The types of the messages that read and write a file in the client.
const (
	TypeReadOpen Type = iota + 300
	TypeRead
	TypeReadDone
	TypeWriteOpen
	TypeWrite
	TypeWriteReady
	TypeWriteClose
	TypeReadCancel
	TypeWriteDone
)

var typeNames = map[Type]string{
	TypeVersion: "VERSION", TypeHello: "HELLO",
	TypeIdentifyFlags: "IDENTIFY_FLAGS", TypeIdentifyTerm: "IDENTIFY_TERM",
	TypeIdentifyTTYName: "IDENTIFY_TTYNAME", TypeIdentifyStdin: "IDENTIFY_STDIN",
	TypeIdentifyEnviron: "IDENTIFY_ENVIRON", TypeIdentifyDone: "IDENTIFY_DONE",
	TypeIdentifyClientPID: "IDENTIFY_CLIENTPID", TypeIdentifyCwd: "IDENTIFY_CWD",
	TypeIdentifyFeatures: "IDENTIFY_FEATURES", TypeIdentifyStdout: "IDENTIFY_STDOUT",
	TypeIdentifyLongFlags: "IDENTIFY_LONGFLAGS", TypeIdentifyTerminfo: "IDENTIFY_TERMINFO",
	TypeCommand: "COMMAND", TypeDetach: "DETACH", TypeDetachKill: "DETACHKILL",
	TypeExit: "EXIT", TypeExited: "EXITED", TypeExiting: "EXITING", TypeLock: "LOCK",
	TypeReady: "READY", TypeResize: "RESIZE", TypeShell: "SHELL", TypeShutdown: "SHUTDOWN",
	TypeSuspend: "SUSPEND", TypeUnlock: "UNLOCK", TypeWakeup: "WAKEUP", TypeExec: "EXEC",
	TypeFlags: "FLAGS", TypeReadOpen: "READ_OPEN", TypeRead: "READ", TypeReadDone: "READ_DONE",
	TypeWriteOpen: "WRITE_OPEN", TypeWrite: "WRITE", TypeWriteReady: "WRITE_READY",
	TypeWriteClose: "WRITE_CLOSE", TypeReadCancel: "READ_CANCEL", TypeWriteDone: "WRITE_DONE",
	TypeIdentifyConsole: "IDENTIFY_CONSOLE", TypeConsoleSize: "CONSOLE_SIZE", TypeConsoleInput: "CONSOLE_INPUT",
	TypeConsoleWritten: "CONSOLE_WRITTEN", TypeConsoleStart: "CONSOLE_START", TypeConsoleStop: "CONSOLE_STOP",
	TypeConsoleOutput: "CONSOLE_OUTPUT",
}

// String returns the name of the type in tmux-protocol.h, without MSG_.
func (t Type) String() string {
	if s, ok := typeNames[t]; ok {
		return s
	}
	return fmt.Sprintf("type %d", uint32(t))
}
