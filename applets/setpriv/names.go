package setpriv

import (
	"fmt"
	"strings"
)

// capNames holds the names of the capabilities of Linux, by number.
var capNames = [...]string{
	"chown", "dac_override", "dac_read_search", "fowner", "fsetid", "kill",
	"setgid", "setuid", "setpcap", "linux_immutable", "net_bind_service",
	"net_broadcast", "net_admin", "net_raw", "ipc_lock", "ipc_owner",
	"sys_module", "sys_rawio", "sys_chroot", "sys_ptrace", "sys_pacct",
	"sys_admin", "sys_boot", "sys_nice", "sys_resource", "sys_time",
	"sys_tty_config", "mknod", "lease", "audit_write", "audit_control",
	"setfcap", "mac_override", "mac_admin", "syslog", "wake_alarm",
	"block_suspend", "audit_read", "perfmon", "bpf", "checkpoint_restore",
}

// capName returns the name of the capability n.
func capName(n int) string {
	if n >= 0 && n < len(capNames) {
		return capNames[n]
	}
	return fmt.Sprintf("<0x%02x>", n)
}

// capNumber returns the number of the capability name, in any case, or -1.
func capNumber(name string) int {
	for n, c := range capNames {
		if strings.EqualFold(c, name) {
			return n
		}
	}
	return -1
}
