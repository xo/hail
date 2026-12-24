//go:build unix

package main

import (
	"os"
	"sync"
	"testing"
)

// TestMakeFolders checks that the umask of a child does not reach the folders
// of another run.
func TestMakeFolders(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			umaskLock.Lock()
			old := setUmask(0o777)
			setUmask(old)
			umaskLock.Unlock()
		}
	})
	defer wg.Wait()
	defer close(stop)
	for range 2000 {
		tmp, _, err := makeFolders()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(tmp); err != nil {
			t.Fatal(err)
		}
	}
}
