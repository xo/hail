//go:build (!linux && !darwin && !freebsd && !netbsd && !openbsd) || wasip2

package applet

import "fmt"

// systemIPC is the part IPC where hail does not reach System V IPC.
type systemIPC struct{}

func (systemIPC) Remove(IPCKind, int) error {
	return fmt.Errorf("IPC_RMID: %w", unsupported)
}

func (systemIPC) Semaphore(int, int) (Semaphore, error) {
	return Semaphore{}, fmt.Errorf("semctl: %w", unsupported)
}

func (systemIPC) UnlinkQueue(string) error {
	return fmt.Errorf("mq_unlink: %w", unsupported)
}

func (systemIPC) QueueBytes(int) (uint64, error) {
	return 0, fmt.Errorf("msgctl: %w", unsupported)
}
