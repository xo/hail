//go:build (tinygo && !linux) || wasip1 || js || wasip2

// A build by TinyGo for a platform other than Linux has no spawner yet, and a
// WebAssembly build has no processes (D20, D24).

package proc

// CanStart reports whether this build can start a child. It is false where
// [Start] returns [ErrNotSupported].
const CanStart = false

// sysProcess is empty, because no child starts.
type sysProcess struct{}

// start fails, because the build cannot start a child.
func start(string, []string, *Attr) (*Process, error) {
	return nil, ErrNotSupported
}

// nextChange fails, because no child started.
func (p *Process) nextChange(bool) (Status, bool, error) {
	return Status{}, false, ErrNotSupported
}
