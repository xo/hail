package applet

import (
	"context"
	"fmt"
	"strings"
)

// NameResolver is an optional part of a [Resolver]. It finds the name of an
// address, and the real name of a host, for ping and mtr.
type NameResolver interface {
	// LookupAddr returns the first name of the address addr, without a dot
	// at its end, from /etc/hosts or DNS.
	LookupAddr(ctx context.Context, addr string) (string, error)
	// LookupCNAME returns the name that the host host stands for in the
	// end, without a dot at its end.
	LookupCNAME(ctx context.Context, host string) (string, error)
}

// TXTResolver is an optional part of a [Resolver]. It reads the records TXT
// of a name, for mtr.
type TXTResolver interface {
	// LookupTXT returns the text of each record TXT of name, which is a
	// whole name with a dot at its end. The strings of one record come as
	// one text.
	LookupTXT(ctx context.Context, name string) ([]string, error)
}

// The most records TXT of a name that [Invocation.LookupTXT] returns, and
// the most bytes of each one.
const (
	maxTXT     = 16
	maxTXTSize = 1024
)

// LookupTXT returns the records TXT of name. It cuts what is too long, and
// makes each text safe with [SafeText]. It fails with an error that wraps
// errors.ErrUnsupported when the host has no such part.
func (inv *Invocation) LookupTXT(ctx context.Context, name string) ([]string, error) {
	r, ok := inv.ResolverOf().(TXTResolver)
	if !ok {
		return nil, fmt.Errorf("the text of a name: %w", unsupported)
	}
	texts, err := r.LookupTXT(ctx, name)
	if err != nil {
		return nil, err
	}
	texts = texts[:min(len(texts), maxTXT)]
	safe := make([]string, len(texts))
	for i, s := range texts {
		safe[i] = SafeText(s[:min(len(s), maxTXTSize)])
	}
	return safe, nil
}

// LookupAddr returns the name of the address addr. It fails with an error
// that wraps errors.ErrUnsupported when the host has no such part.
func (inv *Invocation) LookupAddr(ctx context.Context, addr string) (string, error) {
	r, ok := inv.ResolverOf().(NameResolver)
	if !ok {
		return "", fmt.Errorf("the name of an address: %w", unsupported)
	}
	name, err := r.LookupAddr(ctx, addr)
	return SafeName(name), err
}

// LookupCNAME returns the name that the host host stands for in the end. It
// fails with an error that wraps errors.ErrUnsupported when the host has no
// such part.
func (inv *Invocation) LookupCNAME(ctx context.Context, host string) (string, error) {
	r, ok := inv.ResolverOf().(NameResolver)
	if !ok {
		return "", fmt.Errorf("the real name of a host: %w", unsupported)
	}
	name, err := r.LookupCNAME(ctx, host)
	return SafeName(name), err
}

// SafeName returns the name name, which came from the network, with each
// byte that is not a printable character of ASCII written as an escape, such
// as \033, so that it cannot change a terminal (D82).
func SafeName(name string) string { return escapeFrom(name, '!') }

// SafeText returns the text s, which came from the network, as [SafeName]
// does, but keeps its spaces.
func SafeText(s string) string { return escapeFrom(s, ' ') }

// escapeFrom writes each byte of s that is not from first to ~ as an escape.
func escapeFrom(s string, first byte) string {
	clean := func(c byte) bool { return c >= first && c < 0x7f }
	ok := true
	for i := range len(s) {
		ok = ok && clean(s[i])
	}
	if ok {
		return s
	}
	var b strings.Builder
	for i := range len(s) {
		if c := s[i]; clean(c) {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "\\%03o", c)
		}
	}
	return b.String()
}
