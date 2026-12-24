package applet

import (
	"fmt"

	"golang.org/x/sys/windows/registry"

	"github.com/xo/hail/vfs"
)

// systemHostID returns the start of the identifier that Windows gives a
// machine when it is installed.
func systemHostID(vfs.Namespace) (uint32, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Cryptography`,
		registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return 0, fmt.Errorf("MachineGuid: %w", err)
	}
	defer key.Close()
	guid, _, err := key.GetStringValue("MachineGuid")
	if err != nil {
		return 0, fmt.Errorf("MachineGuid: %w", err)
	}
	id, ok := guidHostID(guid)
	if !ok {
		return 0, fmt.Errorf("MachineGuid %q: %w", guid, ErrNotFound)
	}
	return id, nil
}
