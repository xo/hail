package server

import (
	"runtime"
	"testing"

	"github.com/xo/hail/guests/tmux/internal/proto"
	"github.com/xo/hail/guests/tmux/internal/tty"
)

// TestRemoteTerminalFaults sends messages that no client of ours sends.
func TestRemoteTerminalFaults(t *testing.T) {
	size := proto.ConsoleSize{Cols: 80, Rows: 24}.Append(nil)
	for _, test := range []struct {
		name   string
		typ    proto.Type
		data   []byte
		wanted bool
	}{
		{"size", proto.TypeConsoleSize, size, true},
		{"short size", proto.TypeConsoleSize, size[1:], false},
		{"large size", proto.TypeConsoleSize, proto.ConsoleSize{Cols: 1 << 16}.Append(nil), false},
		{"written", proto.TypeConsoleWritten, proto.Int(10), true},
		{"written too much", proto.TypeConsoleWritten, proto.Int(11), false},
		{"written nothing", proto.TypeConsoleWritten, proto.Int(0), false},
		{"written less than nothing", proto.TypeConsoleWritten, proto.Int(-1), false},
		{"written without a number", proto.TypeConsoleWritten, nil, false},
		{"input", proto.TypeConsoleInput, []byte("a"), true},
		{"message of the server", proto.TypeConsoleStart, nil, false},
	} {
		// The input that waits is at its limit, less one byte.
		r := &remoteTerminal{client: &client{tty: &clientTTY{tty: tty.New(tty.Config{}, tty.Features{})}}, waiting: 10, input: make([]byte, maxRemoteInput-1)}
		if err := r.receive(proto.Message{Type: test.typ, Data: test.data}); (err == nil) != test.wanted {
			t.Errorf("%s: %v", test.name, err)
		}
	}
	r := &remoteTerminal{client: &client{tty: &clientTTY{tty: tty.New(tty.Config{}, tty.Features{})}}, input: make([]byte, maxRemoteInput)}
	if err := r.receive(proto.Message{Type: proto.TypeConsoleInput, Data: []byte("a")}); err == nil {
		t.Error("the input has no limit")
	}
}

// TestRemoteTerminalNeedsPermission makes sure that a normal server on Unix
// takes none of the messages.
func TestRemoteTerminalNeedsPermission(t *testing.T) {
	m := proto.Message{Type: proto.TypeIdentifyConsole, Data: proto.ConsoleSize{Cols: 80, Rows: 24}.Append(nil)}
	for _, allowed := range []bool{false, true} {
		c := &client{srv: &server{config: Config{RemoteTerminals: allowed}}}
		if err := c.receiveConsole(m); (err == nil) != (allowed || runtime.GOOS == "windows") {
			t.Errorf("with RemoteTerminals %t: %v", allowed, err)
		}
	}
}
