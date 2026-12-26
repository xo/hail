package lsscsi

import (
	"fmt"
	"strings"
)

// link is how a device or a host is connected.
type link struct {
	// kind is the name of the transport, or "" when nobody knows it.
	kind string
	// text is what a line shows.
	text string
	// dir is the folder of sysfs with the details, or "".
	dir string
}

// The kinds of transports.
const (
	linkSAS   = "sas"
	linkSPI   = "spi"
	linkFC    = "fc:"
	linkFCoE  = "fcoe:"
	linkSRP   = "srp"
	linkSBP   = "sbp"
	linkISCSI = "iSCSI"
	linkUSB   = "usb"
	linkATA   = "ata"
	linkSATA  = "sata"
)

// value returns the first line of a file, or "".
func (l *lister) value(name string) string {
	return l.valueOr(name, "")
}

// above returns the name of the part of the path p before the part that
// starts with prefix, for a device below a hub or a session.
func above(p, prefix string) string {
	parts := strings.Split(p, "/")
	for i := len(parts) - 1; i > 0; i-- {
		if strings.HasPrefix(parts[i], prefix) {
			return parts[i-1]
		}
	}
	return ""
}

// partWith returns the part of the path p that starts with prefix, or "".
func partWith(p, prefix string) string {
	for part := range strings.SplitSeq(p, "/") {
		if strings.HasPrefix(part, prefix) {
			return part
		}
	}
	return ""
}

// fcPrefix returns the kind of the host of Fibre Channel. The driver of FCoE
// writes its name into the symbolic name.
func (l *lister) fcPrefix(host string) string {
	if strings.Contains(l.value("/class/fc_host/"+host+"/symbolic_name"), " over ") {
		return linkFCoE
	}
	return linkFC
}

// usbName returns the interface of USB that has the host in the path p, or
// "".
func usbName(p, host string) string {
	name := above(p, host)
	if partWith(p, "usb") == "" || !strings.Contains(name, ":") || !strings.Contains(name, "-") {
		return ""
	}
	return name
}

// ataLink returns the link of a host whose driver has a name of ATA.
func ataLink(driver string) link {
	switch {
	case strings.HasPrefix(driver, "ahci"), strings.HasPrefix(driver, "sata"):
		return link{kind: linkSATA, text: "sata:"}
	case strings.Contains(driver, "ata"):
		return link{kind: linkATA, text: "ata:"}
	}
	return link{}
}

// link returns how the device d is connected.
func (l *lister) link(d *device) link {
	host := fmt.Sprintf("host%d", d.host)
	real := l.sys.Real(d.dir)
	target := d.targetName()
	switch {
	case l.sys.Exists("/class/sas_host/" + host):
		end := partWith(real, "end_device-")
		if end == "" {
			return link{kind: linkSAS, text: "sas:"}
		}
		return link{kind: linkSAS, text: "sas:" + l.value("/class/sas_device/"+end+"/sas_address"), dir: "/class/sas_end_device/" + end}
	case l.sys.Exists("/class/spi_host/" + host):
		return link{kind: linkSPI, text: fmt.Sprintf("spi:%d", d.target), dir: "/class/spi_transport/" + target}
	case l.sys.Exists("/class/fc_host/" + host):
		kind, dir := l.fcPrefix(host), "/class/fc_transport/"+target
		return link{kind: kind, text: kind + l.value(dir+"/port_name") + "," + l.value(dir+"/port_id"), dir: partWith(real, "rport-")}
	case l.sys.Exists("/class/srp_host/" + host):
		return link{kind: linkSRP, text: "srp:", dir: "/class/scsi_host/" + host}
	}
	if id, ok := l.text(d, "ieee1394_id"); ok {
		return link{kind: linkSBP, text: "sbp:" + id + ":", dir: d.dir}
	}
	if session := partWith(real, "session"); session != "" && l.sys.Exists("/class/iscsi_session/"+session) {
		dir := "/class/iscsi_session/" + session
		n, _ := l.sys.Uint(dir+"/tpgt", 10)
		return link{kind: linkISCSI, text: fmt.Sprintf("%s,t,%#x", l.value(dir+"/targetname"), n), dir: dir}
	}
	if name := usbName(real, host); name != "" {
		return link{kind: linkUSB, text: "usb:" + name, dir: name}
	}
	k := ataLink(l.value("/class/scsi_host/" + host + "/proc_name"))
	if k.kind == linkSATA || k.kind == linkATA {
		if id := l.unitName(d); id.text != "" {
			k.text += id.text
			k.dir = id.text
		}
	}
	return k
}

// linkDetails writes what -L adds to the line of a device after -t.
func (l *lister) linkDetails(d *device) {
	k := l.link(d)
	if k.kind == "" {
		return
	}
	l.printf("  transport=%s\n", k.kind)
	switch k.kind {
	case linkSAS:
		l.attributes("  ", d.dir, "vendor", "model")
		own := d.dir + "/scsi_device/" + d.String()
		l.attributes("  ", own, "bay_identifier", "enclosure_identifier", "initiator_port_protocols")
		l.attributes("  ", k.dir, "initiator_response_timeout", "I_T_nexus_loss_timeout")
		l.attributes("  ", own, "phy_identifier")
		l.attributes("  ", k.dir, "ready_led_meaning")
		l.attributes("  ", own, "sas_address", "target_port_protocols")
		l.attributes("  ", k.dir, "tlr_enabled", "tlr_supported")
	case linkSPI:
		l.printf("  target_id=%d\n", d.target)
		l.attributes("  ", k.dir, "dt", "max_offset", "max_width", "min_period", "offset", "period", "width")
	case linkFC, linkFCoE:
		l.attributes("  ", d.dir, "vendor", "model")
		if k.dir == "" {
			return
		}
		l.printf("  %s\n", k.dir)
		l.attributes("  ", "/class/fc_remote_ports/"+k.dir, "node_name", "port_name", "port_id", "port_state", "roles", "scsi_target_id",
			"supported_classes", "fast_io_fail_tmo", "dev_loss_tmo")
	case linkSRP:
		for _, name := range []string{"orig_dgid", "dgid"} {
			if s, ok := l.sys.Text(k.dir + "/" + name); ok {
				l.printf("  %s=%s\n", name, guid(s))
			}
		}
	case linkSBP:
		l.attributes("  ", d.dir, "ieee1394_id")
	case linkISCSI:
		l.attributes("  ", k.dir, "targetname", "tpgt", "data_pdu_in_order", "data_seq_in_order", "erl", "first_burst_len",
			"initial_r2t", "max_burst_len", "max_outstanding_r2t", "recovery_tmo")
	case linkUSB:
		l.printf("  device_name=%s\n", k.dir)
	case linkSATA, linkATA:
		if k.dir != "" {
			l.printf("  wwn=%s\n", k.dir)
		}
	}
}

// guid returns the second half of a GID of InfiniBand, which names the port.
func guid(gid string) string {
	parts := strings.Split(gid, ":")
	if len(parts) != 8 {
		return gid
	}
	return strings.Join(parts[4:], ":")
}
