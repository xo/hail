package findmnt

import "strings"

// pseudoTypes holds the types of file systems that have no device and no
// server.
var pseudoTypes = names(`anon_inodefs apparmorfs autofs bdev binder binfmt_misc bpf cgroup cgroup2
	configfs cpuset debugfs devfs devpts devtmpfs dlmfs dmabuf drm efivarfs fuse fuse.archivemount
	fuse.dumpfs fuse.encfs fuse.gvfs-fuse-daemon fuse.gvfsd-fuse fuse.lxcfs fuse.portal
	fuse.rofiles-fuse fuse.vmware-vmblock fuse.xwmfs fusectl hugetlbfs ipathfs mqueue nfsd none nsfs
	overlay pidfs pipefs proc pstore ramfs resctrl rootfs rpc_pipefs securityfs selinuxfs smackfs
	sockfs spufs sysfs tmpfs tracefs vboxsf virtiofs`)

// hostPseudoTypes holds the types of macOS and the BSD systems that have no
// device and no server.
var hostPseudoTypes = names(`fdescfs kernfs linprocfs linsysfs mfs procfs ptyfs tarfs`)

// netTypes holds the types of the file systems of a server. A type that
// starts with "nfs" is one too.
var netTypes = names(`9p afs cifs fuse.sshfs glusterfs ncpfs smb3 smbfs`)

// names returns the set of the words of s.
func names(s string) map[string]bool {
	m := make(map[string]bool)
	for n := range strings.FieldsSeq(s) {
		m[n] = true
	}
	return m
}

// isPseudo reports whether typ has no device and no server. linux is false
// for a mount of another system.
func isPseudo(typ string, linux bool) bool {
	return pseudoTypes[typ] || !linux && hostPseudoTypes[typ]
}

// isNet reports whether typ is a file system of a server.
func isNet(typ string) bool {
	return netTypes[typ] || strings.HasPrefix(typ, "nfs") && typ != "nfsd"
}

// hasSize reports whether -D shows the file systems of the type typ.
func hasSize(typ string, linux bool) bool {
	return typ == "tmpfs" || typ == "devtmpfs" || !isPseudo(typ, linux)
}

// vfsOptions holds the options that the kernel handles for every file system,
// and userOptions those that only mount(8) reads. The other options are those
// of the file system.
var (
	vfsOptions = names(`ro rw exec noexec suid nosuid dev nodev sync async dirsync remount bind rbind
		move silent loud mand nomand atime noatime iversion noiversion diratime nodiratime relatime
		norelatime strictatime nostrictatime lazytime nolazytime symfollow nosymfollow unbindable
		runbindable private rprivate slave rslave shared rshared`)
	userOptions = names(`defaults auto noauto user nouser users nousers owner noowner group nogroup
		_netdev comment loop offset sizelimit encryption nofail uhelper helper`)
)

// splitOptions returns the options of an fstab in three lists: those for
// every file system, those of the file system and those of mount(8). It drops
// the option defaults.
func splitOptions(opts string) (vfs, own, user string) {
	var lists [3][]string
	for o := range strings.SplitSeq(opts, ",") {
		name, _, hasValue := strings.Cut(o, "=")
		i := 1
		switch {
		case o == "" || o == "defaults":
			continue
		case vfsOptions[name] && !hasValue:
			i = 0
		case userOptions[name], strings.HasPrefix(name, "x-"), strings.HasPrefix(name, "X-"), strings.HasPrefix(name, "verity."):
			i = 2
		}
		lists[i] = append(lists[i], o)
	}
	return strings.Join(lists[0], ","), strings.Join(lists[1], ","), strings.Join(lists[2], ",")
}

// hasOption reports whether the option want is in opts.
func hasOption(opts, want string) bool {
	for o := range strings.SplitSeq(opts, ",") {
		if o == want {
			return true
		}
	}
	return false
}

// flagPairs holds the options of --vfs-all in their order: the option that is
// the default and the other one.
var flagPairs = [...][2]string{
	{"rw", "ro"}, {"exec", "noexec"}, {"suid", "nosuid"}, {"dev", "nodev"}, {"async", "sync"},
	{"loud", "silent"}, {"nomand", "mand"}, {"atime", "noatime"}, {"noiversion", "iversion"},
	{"diratime", "nodiratime"}, {"norelatime", "relatime"}, {"nostrictatime", "strictatime"},
	{"nolazytime", "lazytime"}, {"symfollow", "nosymfollow"},
}

// allOptions returns opts with the default of each option that it lacks.
func allOptions(opts string) string {
	list := make([]string, len(flagPairs))
	for i, p := range flagPairs {
		list[i] = p[0]
		if hasOption(opts, p[1]) {
			list[i] = p[1]
		}
	}
	return strings.Join(list, ",")
}
