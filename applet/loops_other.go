//go:build !linux || wasip2

package applet

import "fmt"

// noLoops is the part Loops of a system other than Linux, which has no loop
// device of this kind.
type noLoops struct{}

var errNoLoops = fmt.Errorf("loop device: %w", unsupported)

func hostLoops() Loops {
	return noLoops{}
}

func (noLoops) Free() (string, error)              { return "", errNoLoops }
func (noLoops) Attach(LoopRequest) (Loop, error)   { return Loop{}, errNoLoops }
func (noLoops) Detach(string) error                { return errNoLoops }
func (noLoops) Status(string) (LoopStatus, error)  { return LoopStatus{}, errNoLoops }
func (noLoops) Keep(string) error                  { return errNoLoops }
func (noLoops) SetCapacity(string) error           { return errNoLoops }
func (noLoops) SetSectorSize(string, uint64) error { return errNoLoops }
func (noLoops) SetDirectIO(string, bool) error     { return errNoLoops }
func (noLoops) Remove(string) error                { return errNoLoops }
