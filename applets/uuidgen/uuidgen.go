// Package uuidgen is the applet uuidgen, which follows uuidgen of
// util-linux (D47, D51). It writes UUIDs of RFC 9562: random ones of
// version 4, time ones of versions 1, 6 and 7, and hashed ones of versions
// 3 and 5.
package uuidgen

import (
	"bufio"
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"hash"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// Uuidgen is the applet uuidgen.
var Uuidgen = &applet.Command{Name: "uuidgen", Run: run}

// UUID is a UUID of 16 bytes.
type UUID [16]byte

// String returns the UUID in its form of 36 characters.
func (u UUID) String() string {
	var b [36]byte
	hex.Encode(b[0:8], u[0:4])
	b[8] = '-'
	hex.Encode(b[9:13], u[4:6])
	b[13] = '-'
	hex.Encode(b[14:18], u[6:8])
	b[18] = '-'
	hex.Encode(b[19:23], u[8:10])
	b[23] = '-'
	hex.Encode(b[24:], u[10:])
	return string(b[:])
}

// namespace returns the UUID of an alias of a namespace of RFC 9562.
func namespace(alias string) (string, bool) {
	switch alias {
	case "@dns":
		return "6ba7b810-9dad-11d1-80b4-00c04fd430c8", true
	case "@url":
		return "6ba7b811-9dad-11d1-80b4-00c04fd430c8", true
	case "@oid":
		return "6ba7b812-9dad-11d1-80b4-00c04fd430c8", true
	case "@x500":
		return "6ba7b814-9dad-11d1-80b4-00c04fd430c8", true
	}
	return "", false
}

// options holds the options of uuidgen.
type options struct {
	kind      byte
	namespace string
	name      string
	nameSet   bool
	hexName   bool
	count     uint64
	countSet  bool
	seen      []string
}

// exclusive returns the groups of options that cannot be combined.
func exclusive() [][]string {
	return [][]string{
		{"md5", "random", "sha1", "time", "time-v6", "time-v7"},
		{"count", "md5", "sha1"},
	}
}

// see records the option name and stops the parse when an option seen
// before cannot be combined with it.
func (o *options) see(inv *applet.Invocation, name string) error {
	for _, g := range exclusive() {
		if !contains(g, name) {
			continue
		}
		for _, prev := range o.seen {
			if prev != name && contains(g, prev) {
				inv.Errorf("options --%s and --%s cannot be combined", prev, name)
				return &applet.Stop{Status: 1}
			}
		}
	}
	if !contains(o.seen, name) {
		o.seen = append(o.seen, name)
	}
	return nil
}

// contains reports whether list holds s.
func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// run runs uuidgen.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := &options{count: 1}
	kind := func(name string, k byte) func(*ox.Context) error {
		return func(*ox.Context) error {
			if err := o.see(inv, name); err != nil {
				return err
			}
			o.kind = k
			return nil
		}
	}
	value := func(name string, f func(string) error) func(*ox.Context, string) error {
		return func(_ *ox.Context, s string) error {
			if err := o.see(inv, name); err != nil {
				return err
			}
			return f(s)
		}
	}
	_, res, ok := inv.Parse(applet.Spec{
		Usage:        "write a new UUID",
		LongOptions:  []string{"random", "time", "version", "help", "namespace", "name", "md5", "count", "sha1", "time-v6", "time-v7", "hex"},
		HelpShort:    "h",
		VersionShort: "V",
		Flags: ox.Flags().
			Hook("random", "write a random UUID, of version 4", kind("random", 'r'), ox.Short("r")).
			Hook("time", "write a UUID of the time, of version 1", kind("time", 't'), ox.Short("t")).
			Var("namespace", "hash the name in the namespace NS: a UUID, or @dns, @url, @oid or @x500", ox.HookT, ox.Short("n"), ox.Spec("NS"),
				ox.Default(value("namespace", func(s string) error { o.namespace = s; return nil }))).
			Var("name", "the name to hash", ox.HookT, ox.Short("N"), ox.Spec("NAME"),
				ox.Default(value("name", func(s string) error { o.name, o.nameSet = s, true; return nil }))).
			Hook("md5", "hash with MD5, for version 3", kind("md5", 'm'), ox.Short("m")).
			Var("count", "write NUM UUIDs", ox.HookT, ox.Short("C"), ox.Spec("NUM"),
				ox.Default(value("count", func(s string) error {
					n, ok, tail := parseCount(s)
					if !ok {
						inv.Errorf("invalid count: %s%s", "'"+s+"'", tail)
						return &applet.Stop{Status: 1}
					}
					o.count, o.countSet = n, true
					return nil
				}))).
			Hook("sha1", "hash with SHA-1, for version 5", kind("sha1", 's'), ox.Short("s")).
			Hook("time-v6", "write a UUID of the time, of version 6", kind("time-v6", '6'), ox.Short("6")).
			Hook("time-v7", "write a UUID of the time, of version 7", kind("time-v7", '7'), ox.Short("7")).
			Hook("hex", "read the name as a string of hexadecimal digits", func(*ox.Context) { o.hexName = true }, ox.Short("x")),
	})
	if !ok {
		return res
	}
	hashed := o.kind == 'm' || o.kind == 's'
	switch {
	case o.nameSet && o.namespace == "":
		return inv.Usage(1, "--name requires --namespace argument")
	case o.namespace != "" && !o.nameSet:
		return inv.Usage(1, "--namespace requires --name argument")
	case o.namespace != "" && !hashed:
		return inv.Usage(1, "--namespace requires --md5 or --sha1")
	case hashed && o.namespace == "":
		return inv.Usage(1, "--md5 or --sha1 requires --namespace argument")
	}
	out := bufio.NewWriter(inv.Stdout)
	if hashed {
		name := []byte(o.name)
		if o.hexName {
			var err error
			if name, err = hex.DecodeString(o.name); err != nil {
				return inv.Usage(1, "not a valid hex string")
			}
		}
		s := o.namespace
		if strings.HasPrefix(s, "@") {
			v, ok := namespace(s)
			if !ok {
				return inv.Usage(1, "unknown namespace alias: %s", "'"+s+"'")
			}
			s = v
		}
		ns, ok := Parse(s)
		if !ok {
			return inv.Usage(1, "invalid uuid for namespace: %s", "'"+s+"'")
		}
		var u UUID
		if o.kind == 'm' {
			u = Hashed(md5.New(), 3, ns, name)
		} else {
			u = Hashed(sha1.New(), 5, ns, name)
		}
		out.WriteString(u.String() + "\n")
	} else {
		g := &Generator{Rand: rand.Reader}
		for i := uint64(0); i < o.count; i++ {
			if err := ctx.Err(); err != nil {
				return applet.Canceled(ctx)
			}
			u, err := g.New(o.kind, inv.Now())
			if err != nil {
				inv.Errorf("%s", applet.ErrorText(err))
				return applet.Exit(1)
			}
			if _, err := out.WriteString(u.String() + "\n"); err != nil {
				return inv.WriteError(err)
			}
		}
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// parseCount reads a count as strtoul does, with leading spaces and a
// sign, up to the largest number of 32 bits. When s is not valid, tail is
// the text that follows s in the message of the error.
func parseCount(s string) (n uint64, ok bool, tail string) {
	t := strings.TrimLeft(s, " \t\n\v\f\r")
	neg := strings.HasPrefix(t, "-")
	t = strings.TrimPrefix(strings.TrimPrefix(t, "+"), "-")
	if t == "" || strings.TrimLeft(t, "0123456789") != "" {
		return 0, false, ""
	}
	n, err := strconv.ParseUint(t, 10, 32)
	if err != nil || neg {
		return 0, false, ": Numerical result out of range"
	}
	return n, true, ""
}

// Parse reads a UUID in its form of 36 characters, in either case.
func Parse(s string) (UUID, bool) {
	var u UUID
	if len(s) != 36 || s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return u, false
	}
	h := s[0:8] + s[9:13] + s[14:18] + s[19:23] + s[24:]
	if _, err := hex.Decode(u[:], []byte(h)); err != nil {
		return u, false
	}
	return u, true
}

// Hashed returns the UUID of version version, 3 or 5, of the name in the
// namespace ns, hashed with h.
func Hashed(h hash.Hash, version byte, ns UUID, name []byte) UUID {
	h.Write(ns[:])
	h.Write(name)
	var u UUID
	copy(u[:], h.Sum(nil))
	return stamp(u, version)
}

// stamp sets the version and the variant of RFC 9562 in u.
func stamp(u UUID, version byte) UUID {
	u[6] = u[6]&0x0f | version<<4
	u[8] = u[8]&0x3f | 0x80
	return u
}

// gregorian is the start of the time of the UUIDs of versions 1 and 6,
// 1582-10-15, in units of 100 ns before the Unix epoch.
const gregorian = 122192928000000000

// Generator makes UUIDs that are random or hold the time. It keeps the
// last time, so that the UUIDs that it makes in the same tick of the clock
// differ.
type Generator struct {
	Rand io.Reader

	last  int64
	seq   uint16
	node  [6]byte
	ready bool
}

// New returns a UUID of the kind kind: 't' for version 1, '6' for
// version 6, '7' for version 7, and any other for version 4. now is the
// time of a UUID that holds the time.
func (g *Generator) New(kind byte, now time.Time) (UUID, error) {
	var u UUID
	if _, err := io.ReadFull(g.Rand, u[:]); err != nil {
		return u, err
	}
	switch kind {
	case 't', '6':
		if err := g.init(); err != nil {
			return u, err
		}
		ts := now.UnixNano()/100 + gregorian
		if ts <= g.last {
			ts = g.last + 1
		}
		g.last = ts
		if kind == 't' {
			binary.BigEndian.PutUint32(u[0:4], uint32(ts))
			binary.BigEndian.PutUint16(u[4:6], uint16(ts>>32))
			binary.BigEndian.PutUint16(u[6:8], uint16(ts>>48))
			binary.BigEndian.PutUint16(u[8:10], g.seq)
			copy(u[10:], g.node[:])
			return stamp(u, 1), nil
		}
		binary.BigEndian.PutUint32(u[0:4], uint32(ts>>28))
		binary.BigEndian.PutUint16(u[4:6], uint16(ts>>12))
		binary.BigEndian.PutUint16(u[6:8], uint16(ts&0xfff))
		return stamp(u, 6), nil
	case '7':
		ms := now.UnixMilli()
		u[0], u[1], u[2] = byte(ms>>40), byte(ms>>32), byte(ms>>24)
		u[3], u[4], u[5] = byte(ms>>16), byte(ms>>8), byte(ms)
		return stamp(u, 7), nil
	}
	return stamp(u, 4), nil
}

// init picks a random clock sequence and a random node, with the bit of
// multicast set, as RFC 9562 asks of a node that is not a MAC address.
func (g *Generator) init() error {
	if g.ready {
		return nil
	}
	var b [8]byte
	if _, err := io.ReadFull(g.Rand, b[:]); err != nil {
		return err
	}
	g.seq = binary.BigEndian.Uint16(b[0:2])
	copy(g.node[:], b[2:])
	g.node[0] |= 0x01
	g.ready = true
	return nil
}
