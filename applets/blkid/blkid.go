// Package blkid is the applet blkid, which follows blkid of util-linux 2.42.4
// (D51). It shows the label, the UUID and the type of what a device or a file
// holds. The package applets/internal/superblock reads the content, and
// applets/internal/disks the devices of the system.
//
// blkid keeps no cache file, so it takes --cache-file and --garbage-collect
// and does nothing with them. "blkid, findfs and losetup" in docs/APPLETS.md
// says what else differs.
package blkid

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/disks"
	"github.com/xo/hail/applets/internal/mounts"
	"github.com/xo/hail/applets/internal/smartcols"
	"github.com/xo/hail/applets/internal/superblock"
	"github.com/xo/hail/applets/internal/sysdev"
	"github.com/xo/hail/applets/internal/ulopt"
	"github.com/xo/ox"
)

// Blkid is the applet blkid.
var Blkid = &applet.Command{Name: "blkid", Run: run}

// The statuses of blkid.
const (
	// exitNotFound says that no device has the token, or that blkid does not
	// know what a device holds.
	exitNotFound = 2
	exitError    = 4
	// exitAmbiguous says that -p found more than one content.
	exitAmbiguous = 8
)

// formats holds the values of --output.
var formats = []string{"value", "device", "export", "full", "json", "list", "udev"}

// usages holds the words of --usages.
var usages = []string{superblock.FileSystem, superblock.RAID, superblock.Crypto, superblock.Other}

// hidden holds the tags that only --probe shows.
var hidden = map[string]bool{
	"APPLICATION_ID": true, "BOOT_SYSTEM_ID": true, "DATA_PREPARER_ID": true, "ENDIANNESS": true,
	"FSBLOCKSIZE": true, "FSLASTBLOCK": true, "FSSIZE": true, "LOGICAL_VOLUME_ID": true, "PUBLISHER_ID": true,
	"SYSTEM_ID": true, "USAGE": true, "VERSION": true, "VOLUME_ID": true, "VOLUME_SET_ID": true,
}

// options holds the flags of blkid.
type options struct {
	format                string
	tags                  []string
	label, uuid           string
	hasLabel, hasUUID     bool
	tokenName, tokenValue string
	hasToken, first       bool
	probe, limits         bool
	offset, size, session uint64
	noEncoding, garbage   bool
	noParts               bool
	usages, types         []string
	notUsages, notTypes   bool
	hasUsages, hasTypes   bool
	badHint               string
}

// finder is one run of blkid.
type finder struct {
	*options
	inv   *applet.Invocation
	disks *disks.Reader
	out   *bufio.Writer
	tty   bool
	// shown counts the devices in the output.
	shown int
	// table and swaps hold the mounts and the swaps for the format list.
	table []mounts.Entry
	swaps []string
}

func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o options
	operands, res, ok := ulopt.Parse(inv, applet.Spec{
		Usage:    "show the label, the UUID and the type of what devices hold",
		Operands: "[DEVICE]...",
		Flags:    o.flags(inv),
		LongOptions: []string{
			"cache-file", "no-encoding", "garbage-collect", "output", "list-filesystems", "match-tag", "match-token",
			"list-one", "label", "uuid", "probe", "info", "hint", "size", "offset", "usages", "match-types",
			"no-part-details", "help", "version",
		},
	})
	if !ok {
		return res
	}
	if o.garbage {
		return applet.Exit(0)
	}
	f := &finder{options: &o, inv: inv, disks: disks.New(inv), out: sysdev.NewWriter(inv), tty: inv.IsTerminal(1)}
	status := f.run(ctx, operands)
	if ctx.Err() != nil {
		return applet.Canceled(ctx)
	}
	if err := f.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}

// stop writes a message, and returns the error that ends the parse.
func stop(inv *applet.Invocation, usage bool, format string, args ...any) error {
	if usage {
		ulopt.Usage(inv, format, args...)
	} else {
		inv.Errorf(format, args...)
	}
	return &applet.Stop{Status: exitError}
}

// flags returns the flags of blkid, which fill o.
func (o *options) flags(inv *applet.Invocation) *ox.FlagSet {
	value := func(f func(string) error) ox.Option {
		return ox.Default(func(_ *ox.Context, s string) error { return f(s) })
	}
	size := func(name string, to *uint64) ox.Option {
		return value(func(s string) error {
			n, err := ulopt.Size(inv.Numbers().Swap(s))
			if err != nil {
				return stop(inv, false, "invalid %s: '%s': %s", name, s, applet.ErrorText(err))
			}
			*to = n
			return nil
		})
	}
	words := func(list *[]string, not, has *bool, known []string) ox.Option {
		return value(func(s string) error {
			rest, no := strings.CutPrefix(s, "no")
			if rest == "" {
				if known != nil {
					return stop(inv, false, "unknown keyword in -u <list> argument: '%s'", s)
				}
				return stop(inv, false, "invalid argument: %s", s)
			}
			parts := strings.Split(rest, ",")
			for _, p := range parts {
				if known != nil && !slices.Contains(known, p) {
					return stop(inv, false, "unknown keyword in -u <list> argument: '%s'", p)
				}
			}
			*list, *not, *has = parts, no, true
			if o.hasUsages && o.hasTypes {
				return stop(inv, false, "options --usages and --match-types cannot be combined")
			}
			return nil
		})
	}
	return ox.Flags().
		Var("cache-file", "take the path of a cache, which hail does not keep", ox.HookT, ox.Short("c"), ox.Spec("FILE"), value(func(string) error { return nil })).
		Bool("no-encoding", "write a character that does not print as it is", ox.Short("d"), ox.Bind(&o.noEncoding)).
		Bool("garbage-collect", "do nothing, because hail keeps no cache", ox.Short("g"), ox.Bind(&o.garbage)).
		Var("output", "write in the format value, device, export, json, full, list or udev", ox.HookT, ox.Short("o"), ox.Spec("FORMAT"), value(func(s string) error {
			if !slices.Contains(formats, s) {
				return stop(inv, false, "unsupported output format %s", s)
			}
			o.format = s
			return nil
		})).
		Hook("list-filesystems", "list the types that blkid knows", func(*ox.Context) error {
			for _, t := range superblock.Types() {
				fmt.Fprintln(inv.Stdout, t)
			}
			return &applet.Stop{}
		}, ox.Short("k")).
		Var("match-tag", "show only the tag TAG, such as UUID. You can give this flag again", ox.HookT, ox.Short("s"), ox.Spec("TAG"), value(func(s string) error {
			o.tags = append(o.tags, s)
			return nil
		})).
		Var("match-token", "show only the devices with the tag, as in TYPE=ext4", ox.HookT, ox.Short("t"), ox.Spec("NAME=VALUE"), value(func(s string) error {
			if o.hasToken {
				return stop(inv, true, "Can only search for one NAME=value pair")
			}
			name, v, _ := strings.Cut(s, "=")
			if v == "" {
				return stop(inv, true, "-t needs NAME=value pair")
			}
			o.tokenName, o.tokenValue, o.hasToken = name, unquote(v), true
			return nil
		})).
		Bool("list-one", "show only the first device that --match-token finds", ox.Short("l"), ox.Bind(&o.first)).
		Var("label", "write the name of the device with the label LABEL", ox.HookT, ox.Short("L"), ox.Spec("LABEL"), value(func(s string) error {
			o.label, o.hasLabel = s, true
			return nil
		})).
		Var("uuid", "write the name of the device with the UUID UUID", ox.HookT, ox.Short("U"), ox.Spec("UUID"), value(func(s string) error {
			o.uuid, o.hasUUID = s, true
			return nil
		})).
		Bool("probe", "read the devices only, and show every tag", ox.Short("p"), ox.Bind(&o.probe)).
		Bool("info", "show the sizes of the reads and writes of the devices", ox.Short("i"), ox.Bind(&o.limits)).
		Var("hint", "set session_offset=BYTES, where the last session of a disc starts", ox.HookT, ox.Short("H"), ox.Spec("HINT"), value(func(s string) error {
			if v, ok := strings.CutPrefix(s, "session_offset="); ok {
				n, err := strconv.ParseUint(v, 0, 63)
				if err != nil {
					o.badHint = s
				}
				o.session = n
			}
			return nil
		})).
		Var("size", "read only SIZE bytes, with --probe", ox.HookT, ox.Short("S"), ox.Spec("SIZE"), size("size", &o.size)).
		Var("offset", "read from the byte OFFSET, with --probe", ox.HookT, ox.Short("O"), ox.Spec("OFFSET"), size("offset", &o.offset)).
		Var("usages", "look only for a content of the usages in LIST: filesystem, raid, crypto or other. The word no before LIST leaves them out", ox.HookT, ox.Short("u"), ox.Spec("LIST"), words(&o.usages, &o.notUsages, &o.hasUsages, usages)).
		Var("match-types", "look only for the types in LIST, such as ext4. The word no before LIST leaves them out", ox.HookT, ox.Short("n"), ox.Spec("LIST"), words(&o.types, &o.notTypes, &o.hasTypes, nil)).
		Bool("no-part-details", "do not show the entry in the table of partitions, with --probe", ox.Short("D"), ox.Bind(&o.noParts))
}

// unquote returns s without the quotes around it.
func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}

func (f *finder) run(ctx context.Context, operands []string) int {
	switch {
	case f.first && !f.hasToken:
		f.inv.Errorf("The lookup option requires a search type specified using -t")
		return exitError
	case f.probe || f.limits:
		return f.runProbe(ctx, operands)
	case f.hasLabel:
		return f.lookup(ctx, "LABEL", f.label)
	case f.hasUUID:
		return f.lookup(ctx, "UUID", f.uuid)
	}
	return f.runList(ctx, operands)
}

// lookup writes the name of the device whose tag has the value.
func (f *finder) lookup(ctx context.Context, tag, value string) int {
	p, err := mounts.FindTag(ctx, f.inv, f.disks, tag, value)
	if err != nil {
		f.unsupported(err)
		return exitNotFound
	}
	f.out.WriteString(f.show(p) + "\n")
	return 0
}

// unsupported writes the error err when the system cannot list its devices.
func (f *finder) unsupported(err error) {
	if errors.Is(err, errors.ErrUnsupported) {
		f.inv.Errorf("%s", err)
	}
}

// runList shows the devices of the system, or those that the operands name.
func (f *finder) runList(ctx context.Context, operands []string) int {
	list, named := operands, len(operands) > 0
	if !named {
		var err error
		if list, err = f.disks.List(); err != nil {
			f.unsupported(err)
			if !errors.Is(err, errors.ErrUnsupported) {
				f.inv.Errorf("%s", applet.ErrorText(applet.Unwrap(err)))
			}
			return exitNotFound
		}
	}
	if f.format == "list" {
		f.readMounts()
		f.out.WriteString("device     fs_type label    mount point    UUID\n\n")
	}
	found, denied := false, error(nil)
	for _, p := range list {
		if ctx.Err() != nil {
			return exitNotFound
		}
		tags, err := f.disks.Tags(p)
		if errors.Is(err, fs.ErrPermission) {
			// util-linux says nothing here, and its status is 0.
			if denied = err; named {
				f.inv.Errorf("%s: %s", f.showErr(p), applet.ErrorText(applet.Unwrap(err)))
			}
		} else if err != nil {
			continue
		}
		tags = slices.DeleteFunc(tags, func(t superblock.Tag) bool { return hidden[t.Name] })
		if f.hasToken && superblock.Get(tags, f.tokenName) != f.tokenValue {
			continue
		}
		found = true
		if len(tags) == 0 && f.format != "list" {
			continue
		}
		if tags = f.wanted(tags); len(tags) > 0 || f.format == "json" || f.format == "list" || f.format == "device" {
			f.write(p, tags)
		}
		if f.first {
			break
		}
	}
	if denied != nil && !named && f.shown == 0 {
		f.inv.Errorf("the devices of the system cannot be read: %s", applet.ErrorText(applet.Unwrap(denied)))
	}
	f.end()
	if !found {
		return exitNotFound
	}
	return 0
}

// wanted returns the tags that --match-tag names.
func (f *finder) wanted(tags []superblock.Tag) []superblock.Tag {
	if len(f.tags) == 0 {
		return tags
	}
	var list []superblock.Tag
	for _, t := range tags {
		if slices.Contains(f.tags, t.Name) {
			list = append(list, t)
		}
	}
	return list
}

// skip reports whether --usages or --match-types leaves out a content.
func (f *finder) skip(fstype, usage string) bool {
	if f.hasUsages {
		return slices.Contains(f.usages, usage) == f.notUsages
	}
	return slices.Contains(f.types, fstype) == f.notTypes
}

// runProbe reads the devices that the operands name for --probe and --info. It
// ends at the first device that it cannot read or whose content it does not
// know.
func (f *finder) runProbe(ctx context.Context, operands []string) int {
	switch {
	case f.format == "list":
		f.inv.Errorf("The low-level probing mode does not support 'list' output format")
		return exitError
	case len(operands) == 0:
		f.inv.Errorf("The low-level probing mode requires a device")
		return exitError
	case f.badHint != "":
		f.inv.Errorf("Failed to use probing hint: %s", f.badHint)
		return exitNotFound
	}
	if f.format == "" && !f.probe {
		f.format = "export"
	}
	status, opened := 0, 0
	for _, p := range operands {
		if ctx.Err() != nil {
			return exitNotFound
		}
		d, err := f.disks.Open(p)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, disks.ErrNotDisk) {
			// util-linux passes over a path that is no device and no file.
			continue
		}
		opened++
		if err == nil {
			var tags []superblock.Tag
			if tags, err = f.probeDisk(p, d); err == nil {
				f.write(p, f.wanted(tags))
			}
			d.Close()
		}
		if status = f.probeStatus(p, err); status != 0 {
			break
		}
	}
	f.end()
	if opened == 0 {
		return exitNotFound
	}
	return status
}

// probeStatus writes the message of the error err of the device p, and returns
// its status.
func (f *finder) probeStatus(p string, err error) int {
	many, isMany := errors.AsType[*superblock.AmbiguousError](err)
	switch {
	case err == nil:
		return 0
	case isMany && f.format == "udev":
		list := make([]string, 0, len(many.Contents))
		for _, c := range many.Contents {
			list = append(list, strings.TrimSuffix(c.Usage+":"+c.Type+":"+encode(c.Get("VERSION")), ":"))
		}
		f.out.WriteString("ID_FS_AMBIVALENT=" + strings.Join(list, " ") + "\n")
		return exitAmbiguous
	case isMany:
		f.inv.Errorf("%s: ambivalent result (%s)", f.showErr(p), err)
		return exitAmbiguous
	case !errors.Is(err, superblock.ErrNone):
		f.inv.Errorf("error: %s: %s", f.showErr(p), applet.ErrorText(applet.Unwrap(err)))
	}
	return exitNotFound
}

// probeDisk returns the tags of the device for --probe and --info.
func (f *finder) probeDisk(p string, d *disks.Disk) ([]superblock.Tag, error) {
	var tags []superblock.Tag
	if f.limits {
		tags = d.Limits()
	}
	if !f.probe {
		if len(tags) == 0 {
			return nil, superblock.ErrNone
		}
		return tags, nil
	}
	const most = 1<<63 - 1
	if f.offset > most || f.size > most {
		return nil, superblock.ErrNone
	}
	o := superblock.Options{Offset: int64(f.offset), Size: int64(f.size), Session: int64(f.session)}
	if f.hasUsages || f.hasTypes {
		o.Skip = f.skip
	}
	res, err := d.Probe(o)
	if err != nil && !errors.Is(err, superblock.ErrNone) {
		return nil, err
	}
	var list []superblock.Tag
	if err == nil {
		list = res.Tags()
	}
	list = append(list, tags...)
	if !f.noParts && f.offset == 0 && f.size == 0 {
		if e, ok := d.Entry(); ok {
			list = append(list, entryTags(e)...)
		}
	}
	if len(list) == 0 {
		return nil, err
	}
	return list, nil
}

// entryTags returns the tags of the entry of a partition.
func entryTags(e disks.Entry) []superblock.Tag {
	var tags []superblock.Tag
	add := func(name, value string) {
		if value != "" {
			tags = append(tags, superblock.Tag{Name: "PART_ENTRY_" + name, Value: value})
		}
	}
	add("SCHEME", e.Scheme)
	add("NAME", e.Name)
	add("UUID", e.UUID)
	add("TYPE", e.Type)
	if e.Flags != 0 {
		add("FLAGS", fmt.Sprintf("0x%x", e.Flags))
	}
	add("NUMBER", strconv.Itoa(e.Number))
	add("OFFSET", strconv.FormatUint(e.Start, 10))
	add("SIZE", strconv.FormatUint(e.Size, 10))
	add("DISK", e.Disk)
	return tags
}

// readMounts reads the mounts and the swaps of the system for the format list.
func (f *finder) readMounts() {
	f.table, _ = mounts.Read(f.inv)
	file, err := f.inv.Open("/proc/swaps")
	if err != nil {
		return
	}
	defer file.Close()
	s := bufio.NewScanner(file)
	for s.Scan() {
		if fields := bytes.Fields(s.Bytes()); len(fields) > 1 {
			f.swaps = append(f.swaps, mounts.Unescape(string(fields[0])))
		}
	}
}

// mountPoint returns what the format list shows for the device p.
func (f *finder) mountPoint(p string) string {
	if full, err := mounts.Canonical(f.inv, p); err == nil {
		p = full
	}
	for _, e := range f.table {
		if e.Source == p {
			return e.Target
		}
	}
	if slices.Contains(f.swaps, p) {
		return "<swap>"
	}
	return "(not mounted)"
}

// show returns the value s for the standard output. On a terminal, no
// control character of it stays (D82).
func (f *finder) show(s string) string {
	if f.tty {
		return sysdev.Clean(s, "")
	}
	return s
}

func (f *finder) showErr(s string) string {
	if f.inv.IsTerminal(2) {
		return sysdev.Clean(s, "")
	}
	return s
}

// jsonString returns s as a string of JSON.
func (f *finder) jsonString(s string) string {
	return f.show(smartcols.JSONString(s))
}
