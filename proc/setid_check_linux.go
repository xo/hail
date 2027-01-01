//go:build !wasip2

package proc

// checkDropped does nothing, because setresuid and setresgid of Linux set the
// saved IDs in every case.
func checkDropped(_, _, _, _ int) error {
	return nil
}
