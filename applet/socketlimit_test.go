package applet

import "testing"

// limited is the part Sockets of a process that can hold open n files, or
// any number when n is negative.
type limited struct {
	noSockets
	n int
}

func (l limited) OpenFiles() (int, bool) { return l.n, l.n >= 0 }

func TestMaxSockets(t *testing.T) {
	for _, tt := range []struct {
		sockets Sockets
		want    int
	}{
		{nil, defaultSockets},
		{limited{n: 0}, 1},
		{limited{n: 256}, min(64, socketsAtOnce)},
		{limited{n: 1 << 30}, min(mostSockets, socketsAtOnce)},
		{limited{n: -1}, min(socketsWithoutLimit, socketsAtOnce)},
	} {
		inv := &Invocation{Host: Host{Sockets: tt.sockets}}
		if got := inv.MaxSockets(); got != tt.want {
			t.Errorf("%+v gives %d sockets, and want %d", tt.sockets, got, tt.want)
		}
	}
	inv := &Invocation{Host: SystemHost()}
	if n := inv.MaxSockets(); n < 1 || n > mostSockets {
		t.Errorf("this system gives %d sockets", n)
	}
}
