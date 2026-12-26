//go:build tinygo && linux && !wasip2

package applet

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/xo/hail/vfs"
)

// LookupAddr finds the name of an address in /etc/hosts, or asks the first
// server of /etc/resolv.conf. The package net of TinyGo does neither.
func (s systemSockets) LookupAddr(ctx context.Context, addr string) (string, error) {
	a, err := netip.ParseAddr(addr)
	if err != nil {
		return "", err
	}
	a = a.Unmap().WithZone("")
	for _, f := range fileFields("/etc/hosts") {
		if b, err := netip.ParseAddr(f[0]); err == nil && len(f) > 1 && b.Unmap() == a {
			return f[1], nil
		}
	}
	name := reverseName(a)
	answers, err := s.askName(ctx, name, dnsmessage.TypePTR)
	if err != nil {
		return "", err
	}
	for _, r := range answers {
		if p, ok := r.Body.(*dnsmessage.PTRResource); ok {
			return strings.TrimSuffix(p.PTR.String(), "."), nil
		}
	}
	return "", noRecord(name)
}

// LookupTXT asks the first server of /etc/resolv.conf for the records TXT of
// name.
func (s systemSockets) LookupTXT(ctx context.Context, name string) ([]string, error) {
	answers, err := s.askName(ctx, name, dnsmessage.TypeTXT)
	if err != nil {
		return nil, err
	}
	var texts []string
	for _, r := range answers {
		if t, ok := r.Body.(*dnsmessage.TXTResource); ok {
			texts = append(texts, strings.Join(t.TXT, ""))
		}
	}
	if len(texts) == 0 {
		return nil, noRecord(name)
	}
	return texts, nil
}

// noRecord returns the error of a name that has no record.
func noRecord(name string) error {
	return &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

// LookupCNAME fails: TinyGo has no resolver that gives the real name.
func (systemSockets) LookupCNAME(context.Context, string) (string, error) {
	return "", fmt.Errorf("the real name of a host: %w", unsupported)
}

// fileFields returns the fields of each line of the file name, without its
// comments.
func fileFields(name string) [][]string {
	fsys, p, err := vfs.OS().Resolve(name)
	if err != nil {
		return nil
	}
	b, err := fs.ReadFile(fsys, p)
	if err != nil {
		return nil
	}
	var lines [][]string
	for _, l := range strings.Split(string(b), "\n") {
		l, _, _ = strings.Cut(l, "#")
		if f := strings.Fields(l); len(f) > 0 {
			lines = append(lines, f)
		}
	}
	return lines
}

// reverseName returns the name in DNS that holds the name of the address a.
func reverseName(a netip.Addr) string {
	var b strings.Builder
	raw := a.AsSlice()
	for i := len(raw) - 1; i >= 0; i-- {
		if a.Is4() {
			b.WriteString(strconv.Itoa(int(raw[i])) + ".")
			continue
		}
		fmt.Fprintf(&b, "%x.%x.", raw[i]&0xf, raw[i]>>4)
	}
	if a.Is4() {
		return b.String() + "in-addr.arpa."
	}
	return b.String() + "ip6.arpa."
}

// askName asks the first server of /etc/resolv.conf for the records of the
// type kind of name, two times at most.
func (s systemSockets) askName(ctx context.Context, name string, kind dnsmessage.Type) ([]dnsmessage.Resource, error) {
	server := "127.0.0.1"
	for _, f := range fileFields("/etc/resolv.conf") {
		if f[0] == "nameserver" && len(f) > 1 {
			server = f[1]
			break
		}
	}
	n, err := dnsmessage.NewName(name)
	if err != nil {
		return nil, err
	}
	id := uint16(time.Now().UnixNano())
	query := dnsmessage.Message{
		Header:    dnsmessage.Header{ID: id, RecursionDesired: true},
		Questions: []dnsmessage.Question{{Name: n, Type: kind, Class: dnsmessage.ClassINET}},
	}
	req, err := query.Pack()
	if err != nil {
		return nil, err
	}
	for range 2 {
		var answers []dnsmessage.Resource
		answers, err = s.askOnce(ctx, server, req, id)
		if err == nil {
			return answers, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return nil, err
}

// askOnce sends the query req to server, and reads the records of the
// answer.
func (s systemSockets) askOnce(ctx context.Context, server string, req []byte, id uint16) ([]dnsmessage.Resource, error) {
	c, err := s.Dial(ctx, "udp", "", net.JoinHostPort(server, "53"), 0)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return nil, err
	}
	if _, err := c.Write(req); err != nil {
		return nil, err
	}
	buf := make([]byte, 4096)
	for range 16 {
		n, err := c.Read(buf)
		if err != nil {
			return nil, err
		}
		var m dnsmessage.Message
		if m.Unpack(buf[:n]) != nil || m.ID != id || !m.Response {
			continue
		}
		return m.Answers, nil
	}
	return nil, errors.New("no answer of the server")
}
