//go:build !(unix && !tinygo) && !(tinygo && linux && !wasip2)

package proc

// WaitUsage waits for the child to end, as Wait does. The platform gives
// no resources, so the Usage is empty.
func (p *Process) WaitUsage() (Status, Usage, error) {
	st, err := p.Wait()
	return st, Usage{}, err
}
