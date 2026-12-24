package applet

import (
	"fmt"
	"runtime"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// uname returns the fields that uname(2) gives on Unix, from the version of
// Windows. [windowsUname] chooses the names.
func uname() (Uname, error) {
	info := windows.RtlGetVersion()
	v := windowsVersion{major: info.MajorVersion, minor: info.MinorVersion, build: info.BuildNumber}
	if key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`,
		registry.QUERY_VALUE|registry.WOW64_64KEY); err == nil {
		// Without the value, the version has no revision.
		v.revision, _, _ = key.GetIntegerValue("UBR")
		_ = key.Close()
	}
	node, err := computerName()
	if err != nil {
		return Uname{}, fmt.Errorf("the name of the computer: %w", err)
	}
	return windowsUname(v, node, runtime.GOARCH), nil
}

// computerName returns the name of the host in DNS, as hostname of Windows
// prints it.
func computerName() (string, error) {
	n := uint32(64)
	for {
		buf := make([]uint16, n)
		err := windows.GetComputerNameEx(windows.ComputerNamePhysicalDnsHostname, &buf[0], &n)
		if err == nil {
			return windows.UTF16ToString(buf[:n]), nil
		}
		if err != windows.ERROR_MORE_DATA || int(n) <= len(buf) || n > 1<<16 {
			return "", err
		}
	}
}
