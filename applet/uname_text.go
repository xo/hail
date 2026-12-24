package applet

import "strconv"

// This file holds the parts of uname that are plain code, so that their
// tests run on every system.

// builtProcessor returns what uname -p prints on a system goos whose
// uname holds the name itself, for a build for goarch: arm or i386 on macOS,
// and the name of the machine on OpenBSD. It returns "" for another system.
func builtProcessor(goos, goarch string) string {
	switch goos {
	case "darwin":
		if goarch == "arm64" {
			return "arm"
		}
		return "i386"
	case "openbsd":
		switch goarch {
		case "arm64":
			return "aarch64"
		case "386":
			return "i386"
		case "ppc64":
			return "powerpc64"
		}
		return goarch
	}
	return ""
}

// windowsVersion is what Windows says about its version.
type windowsVersion struct {
	// major, minor and build are the numbers of RtlGetVersion, such as
	// 10, 0 and 22631 for Windows 11 23H2.
	major, minor, build uint32
	// revision is the number of the last update, which winver shows after
	// the build, or 0 when it is not known.
	revision uint64
}

// windowsUname returns the fields of uname(2) for the version v of Windows,
// the name node of the host and a build of hail for goarch.
//
// The maintainer decided on 2026-12-25 that the name of the kernel is
// MINGW64_NT-10.0-22631, as uname of Git Bash gives it, so that a script that
// tests MINGW64_NT* or MINGW* takes hail for Git Bash. The release is the
// version of Windows, where Git Bash gives the version of MSYS2. This function
// and [UnameOS] hold the whole choice.
func windowsUname(v windowsVersion, node, goarch string) Uname {
	number := func(n uint32) string { return strconv.FormatUint(uint64(n), 10) }
	version := number(v.major) + "." + number(v.minor)
	u := Uname{
		Sysname:  "MINGW64_NT-" + version + "-" + number(v.build),
		Nodename: node,
		Release:  version + "." + number(v.build),
		Version:  "Build " + number(v.build),
		Machine:  goarch,
	}
	if v.revision != 0 {
		u.Version += "." + strconv.FormatUint(v.revision, 10)
	}
	switch goarch {
	case "amd64":
		u.Machine = "x86_64"
	case "arm64":
		u.Machine = "aarch64"
	case "386":
		u.Machine = "i686"
	}
	return u
}

// UnameOS returns the name of the operating system that uname -o prints for
// the name of the kernel sysname.
func UnameOS(sysname string) string {
	switch {
	case sysname == "Linux":
		return "GNU/Linux"
	case len(sysname) > 11 && sysname[:11] == "MINGW64_NT-":
		// As uname of Git Bash. The maintainer decided on 2026-12-25: see
		// windowsUname.
		return "Msys"
	}
	return sysname
}
