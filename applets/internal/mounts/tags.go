package mounts

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/disks"
	"github.com/xo/hail/applets/realpath"
	"github.com/xo/hail/vfs"
)

// tagFolders holds the folder in /dev/disk of the links of each tag. udev
// makes the links.
var tagFolders = map[string]string{
	"LABEL":     "by-label",
	"UUID":      "by-uuid",
	"PARTLABEL": "by-partlabel",
	"PARTUUID":  "by-partuuid",
	"ID":        "by-id",
}

// ErrNoTag is the error of a tag that no device has.
var ErrNoTag = errors.New("no device has the tag")

// SplitTag returns the parts of a source such as LABEL=root or
// UUID="1234-ABCD", and false for another source. The value is not empty.
func SplitTag(s string) (tag, value string, ok bool) {
	tag, value, _ = strings.Cut(s, "=")
	for _, q := range [...]string{`"`, `'`} {
		if len(value) >= 2 && strings.HasPrefix(value, q) && strings.HasSuffix(value, q) {
			value = value[1 : len(value)-1]
			break
		}
	}
	if tagFolders[tag] == "" || value == "" {
		return "", "", false
	}
	return tag, value, true
}

// udevName returns the name of the link of the value s. udev writes a byte
// that is not safe in a name as \xNN.
func udevName(s string) string {
	var b strings.Builder
	for i := range len(s) {
		c := s[i]
		if c >= 0x80 || c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || strings.IndexByte("#+-.:=@_", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, `\x%02x`, c)
		}
	}
	return b.String()
}

// TagDevice returns the device that has the value of the tag, from the links
// of udev.
func TagDevice(inv *applet.Invocation, tag, value string) (string, error) {
	p, err := Canonical(inv, path.Join("/dev/disk", tagFolders[tag], udevName(value)))
	if err != nil {
		return "", ErrNoTag
	}
	return p, nil
}

// FindTag returns the device that has the value of the tag. It looks for the
// link of udev first, and then reads the devices with r. The case of a UUID
// does not count. The error is ErrNoTag, the one of ctx, or one that wraps
// [errors.ErrUnsupported] on a system that has no list of its devices.
func FindTag(ctx context.Context, inv *applet.Invocation, r *disks.Reader, tag, value string) (string, error) {
	if value == "" || tagFolders[tag] == "" {
		return "", ErrNoTag
	}
	names := []string{value}
	if tag == "UUID" || tag == "PARTUUID" {
		names = append(names, strings.ToLower(value), strings.ToUpper(value))
	}
	for _, name := range names {
		if p, err := TagDevice(inv, tag, name); err == nil {
			return p, nil
		}
	}
	if tag == "ID" {
		// Only udev gives this name.
		return "", ErrNoTag
	}
	p, err := r.Find(ctx, tag, value)
	switch {
	case err == nil, ctx.Err() != nil, errors.Is(err, errors.ErrUnsupported):
		return p, err
	}
	return "", ErrNoTag
}

// Canonical returns the path p with no symbolic link in it. It names a device
// of the device mapper by its name in /dev/mapper, and not as /dev/dm-0. It
// fails when a part of p does not exist.
func Canonical(inv *applet.Invocation, p string) (string, error) {
	p, err := realpath.Canonicalize(inv, p, realpath.Options{Missing: realpath.Existing})
	if err != nil {
		return "", err
	}
	name, ok := strings.CutPrefix(p, "/dev/dm-")
	if !ok || strings.Contains(name, "/") {
		return p, nil
	}
	s, err := readFile(inv, "/sys/block/dm-"+name+"/dm/name")
	if s = strings.TrimSuffix(s, "\n"); err != nil || s == "" || strings.Contains(s, "/") {
		return p, nil
	}
	if _, err := inv.Stat("/dev/mapper/" + s); err != nil {
		return p, nil
	}
	return "/dev/mapper/" + s, nil
}

// Properties holds what udev knows about the content of a device.
type Properties struct {
	Type, UUID, Label, PartUUID, PartLabel string
}

// DeviceProperties returns the properties of the block device p, which are
// empty when udev does not know the device.
func DeviceProperties(inv *applet.Invocation, p string) Properties {
	info, err := inv.Stat(p)
	if err != nil || info.Mode()&(fs.ModeDevice|fs.ModeCharDevice) != fs.ModeDevice {
		return Properties{}
	}
	st, ok := vfs.StatOf(info)
	if !ok {
		return Properties{}
	}
	major := st.Rdev>>8&0xfff | st.Rdev>>32&^0xfff
	minor := st.Rdev&0xff | st.Rdev>>12&^0xff
	data, err := readFile(inv, fmt.Sprintf("/run/udev/data/b%d:%d", major, uint32(minor)))
	if err != nil {
		return Properties{}
	}
	return parseUdev(data)
}

// parseUdev reads the lines E:NAME=VALUE of the file of a device in the
// database of udev.
func parseUdev(data string) (p Properties) {
	for line := range strings.SplitSeq(data, "\n") {
		name, value, _ := strings.Cut(line, "=")
		switch name {
		case "E:ID_FS_TYPE":
			p.Type = value
		case "E:ID_FS_UUID_ENC":
			p.UUID = Unhex(value)
		case "E:ID_FS_LABEL_ENC":
			p.Label = Unhex(value)
		case "E:ID_PART_ENTRY_UUID":
			p.PartUUID = value
		case "E:ID_PART_ENTRY_NAME":
			p.PartLabel = Unhex(value)
		}
	}
	return p
}

// Unhex reads the escapes \xNN that udev writes in a value and in the name of a
// link.
func Unhex(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if i+3 < len(s) && s[i:i+2] == `\x` {
			if v, err := strconv.ParseUint(s[i+2:i+4], 16, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
