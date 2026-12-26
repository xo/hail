package lsscsi

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// showHosts writes the hosts of SCSI.
func (l *lister) showHosts(ctx context.Context) {
	names, _ := l.sys.Names("/class/scsi_host")
	var hosts []int
	for _, name := range names[:min(len(names), maxDevices)] {
		digits, ok := strings.CutPrefix(name, "host")
		n, err := strconv.ParseUint(digits, 10, 31)
		if ok && err == nil && (l.filter.host == nil || *l.filter.host == n) {
			hosts = append(hosts, int(n))
		}
	}
	slices.Sort(hosts)
	for _, n := range hosts {
		if ctx.Err() != nil {
			return
		}
		host := fmt.Sprintf("host%d", n)
		dir := "/class/scsi_host/" + host
		l.printf("[%d]    ", n)
		if driver, ok := l.sys.Text(dir + "/proc_name"); ok {
			l.printf("%-12s  ", driver)
		} else {
			l.printf("proc_name=????  ")
		}
		var k link
		if l.transport {
			k = l.hostLink(host)
			l.printf("%s", k.text)
		}
		l.printf("\n")
		l.hostDetails(dir, k)
		if l.verbose > 0 {
			l.printf("  dir: %s\n  device dir: %s\n", l.sys.At(dir), l.sys.Real(dir+"/device"))
		}
	}
}

// hostLink returns how a host is connected.
func (l *lister) hostLink(host string) link {
	dir := "/class/scsi_host/" + host
	switch {
	case l.sys.Exists("/class/spi_host/" + host):
		return link{kind: linkSPI, text: "spi:", dir: "/class/spi_host/" + host}
	case l.sys.Exists("/class/fc_host/" + host):
		at := "/class/fc_host/" + host
		kind := l.fcPrefix(host)
		return link{kind: kind, text: kind + l.value(at+"/port_name") + "," + l.value(at+"/port_id"), dir: at}
	case l.sys.Exists("/class/srp_host/" + host):
		k := link{kind: linkSRP, text: "srp:"}
		device, port := l.value(dir+"/local_ib_device"), l.value(dir+"/local_ib_port")
		if device != "" && port != "" && !strings.Contains(device+port, "/") {
			k.text += guid(l.value("/class/infiniband/" + device + "/ports/" + port + "/gids/0"))
		}
		return k
	case l.sys.Exists("/class/sas_host/" + host):
		k := link{kind: linkSAS, text: "sas:", dir: dir + "/device"}
		if phys := l.namesWith(k.dir, "phy-"); len(phys) > 0 {
			k.text += l.value("/class/sas_phy/" + phys[0] + "/sas_address")
		}
		return k
	case l.sys.Exists("/class/iscsi_host/" + host):
		return link{kind: linkISCSI, text: "iscsi:"}
	}
	if name := usbName(l.sys.Real(dir+"/device"), host); name != "" {
		return link{kind: linkUSB, text: "usb:" + name, dir: name}
	}
	return ataLink(l.value(dir + "/proc_name"))
}

// namesWith returns the names in a folder of sysfs that start with prefix.
func (l *lister) namesWith(dir, prefix string) []string {
	names, _ := l.sys.Names(dir)
	return slices.DeleteFunc(names, func(s string) bool { return !strings.HasPrefix(s, prefix) })
}

// hostDetails writes what -l and -L add to a host.
func (l *lister) hostDetails(dir string, k link) {
	switch {
	case l.long == 0:
	case l.transport:
		l.hostLinkDetails(k)
	case l.long >= 3:
		l.attributes("  ", dir, "can_queue", "cmd_per_lun", "host_busy", "nr_hw_queues", "sg_tablesize", "state",
			"unchecked_isa_dma", "unique_id")
	default:
		l.printf("  cmd_per_lun=%-4s host_busy=%-4s sg_tablesize=%-4s unchecked_isa_dma=%-2s \n",
			l.valueOr(dir+"/cmd_per_lun", "????"), l.valueOr(dir+"/host_busy", "????"),
			l.valueOr(dir+"/sg_tablesize", "????"), l.valueOr(dir+"/unchecked_isa_dma", "??"))
		if l.long == 2 {
			some := false
			for _, a := range []struct {
				name  string
				width int
			}{{"can_queue", 4}, {"state", 8}, {"unique_id", 2}} {
				if s, ok := l.sys.Text(dir + "/" + a.name); ok {
					l.printf("  %s=%-*s ", a.name, a.width, s)
					some = true
				}
			}
			if some {
				l.printf("\n")
			}
		}
	}
}

// hostLinkDetails writes what -L adds to a host after -t. The reference looks
// for the details in the wrong folder and finds none.
func (l *lister) hostLinkDetails(k link) {
	if k.kind == "" {
		return
	}
	l.printf("  transport=%s\n", k.kind)
	switch k.kind {
	case linkSPI:
		l.attributes("  ", k.dir, "signalling")
	case linkFC, linkFCoE:
		l.attributes("  ", k.dir, "active_fc4s", "supported_fc4s", "fabric_name", "maxframe_size", "max_npiv_vports",
			"npiv_vports_inuse", "node_name", "port_name", "port_id", "port_state", "port_type", "speed", "supported_speeds",
			"supported_classes", "tgtid_bind_type")
	case linkUSB:
		l.printf("  device_name=%s\n", k.dir)
	case linkSAS:
		l.sasPorts(k.dir)
	}
}

// sasPorts writes the ports of a host of SAS and the lanes of each.
func (l *lister) sasPorts(dir string) {
	ports := l.namesWith(dir, "port-")
	if len(ports) == 0 {
		l.printf("  no configured ports\n")
	}
	for _, port := range ports {
		phys := l.namesWith(dir+"/"+port, "phy-")
		l.printf("  %s: num_phys=%s,", port, l.valueOr("/class/sas_port/"+port+"/num_phys", "?"))
		for _, phy := range phys {
			l.printf(" %s", phy)
		}
		l.printf("\n")
		if len(phys) == 0 {
			l.printf("  %s: phy list not available\n", port)
			continue
		}
		l.attributes("    ", "/class/sas_phy/"+phys[0], "device_type", "initiator_port_protocols", "invalid_dword_count",
			"loss_of_dword_sync_count", "minimum_linkrate", "minimum_linkrate_hw", "maximum_linkrate", "maximum_linkrate_hw",
			"negotiated_linkrate", "phy_identifier", "phy_reset_problem_count", "running_disparity_error_count", "sas_address",
			"target_port_protocols")
	}
}
