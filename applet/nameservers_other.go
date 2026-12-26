//go:build !windows

package applet

// systemNameServers returns nil, because every other system has the file
// /etc/resolv.conf. macOS writes it for such programs.
func systemNameServers() NameServers {
	return nil
}
