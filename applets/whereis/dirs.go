package whereis

// dirs holds the folders that a system has for programs, manuals and sources.
// A name whose last part has a star stands for the folders that fit it.
type dirs struct {
	binaries, manuals, sources []string
}

// dirsOf returns the folders of the system goos. A folder that a machine does
// not have stays out of the search, so a list can hold the folders of every
// distribution.
func dirsOf(goos string) dirs {
	switch goos {
	case "darwin":
		return dirs{
			binaries: []string{
				"/usr/bin", "/bin", "/usr/sbin", "/sbin", "/usr/libexec", "/usr/local/bin", "/usr/local/sbin",
				"/opt/homebrew/bin", "/opt/homebrew/sbin", "/opt/local/bin", "/opt/local/sbin",
				"/Library/Developer/CommandLineTools/usr/bin", "/etc",
			},
			manuals: []string{
				"/usr/share/man/man*", "/usr/local/share/man/man*", "/usr/local/man/man*",
				"/opt/homebrew/share/man/man*", "/opt/local/share/man/man*",
				"/Library/Developer/CommandLineTools/usr/share/man/man*", "/usr/share/info", "/usr/local/share/info",
				"/opt/homebrew/share/info", "/opt/local/share/info",
			},
			sources: []string{"/usr/src/*", "/usr/local/src/*"},
		}
	case "freebsd", "netbsd", "openbsd", "dragonfly":
		return dirs{
			binaries: []string{
				"/bin", "/sbin", "/usr/bin", "/usr/sbin", "/usr/libexec", "/rescue", "/usr/games",
				"/usr/local/bin", "/usr/local/sbin", "/usr/local/libexec",
				"/usr/pkg/bin", "/usr/pkg/sbin", "/usr/pkg/libexec",
				"/usr/X11R6/bin", "/usr/X11R7/bin", "/etc", "/usr/local/etc", "/usr/pkg/etc",
			},
			manuals: []string{
				"/usr/share/man/man*", "/usr/local/man/man*", "/usr/local/share/man/man*", "/usr/pkg/man/man*",
				"/usr/pkg/share/man/man*", "/usr/X11R6/man/man*", "/usr/X11R7/man/man*", "/usr/share/openssl/man/man*",
				"/usr/share/info", "/usr/local/info", "/usr/local/share/info", "/usr/pkg/info",
			},
			// The sources of a program are a folder with its name.
			sources: []string{
				"/usr/src/bin", "/usr/src/sbin", "/usr/src/usr.bin", "/usr/src/usr.sbin", "/usr/src/libexec",
				"/usr/src/games", "/usr/src/contrib", "/usr/src/external", "/usr/src/gnu/usr.bin", "/usr/src/lib",
				"/usr/ports/*", "/usr/pkgsrc/*",
			},
		}
	case "windows":
		// Windows has no folders of its own for these. The folders of MSYS2
		// are there in its shell, and PATH gives the others.
		return dirs{
			binaries: []string{"/usr/bin", "/usr/local/bin"},
			manuals:  []string{"/usr/share/man/man*", "/usr/local/share/man/man*", "/usr/share/info"},
			sources:  []string{"/usr/src/*"},
		}
	}
	return dirs{
		binaries: []string{
			"/bin", "/sbin", "/usr/bin", "/usr/sbin", "/lib", "/lib32", "/lib64", "/usr/lib", "/usr/lib32", "/usr/lib64",
			"/usr/libexec", "/etc", "/usr/etc", "/usr/games", "/usr/local/bin", "/usr/local/sbin", "/usr/local/etc",
			"/usr/local/lib", "/usr/local/games", "/usr/include", "/usr/local", "/usr/share",
		},
		manuals: []string{"/usr/man/*", "/usr/share/man/*", "/usr/local/man/*", "/usr/local/share/man/*", "/usr/share/info", "/usr/local/share/info"},
		sources: []string{"/usr/src/*", "/usr/local/src/*"},
	}
}
