//go:build !tinygo && !js && !wasip1

package drill

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"codeberg.org/miekg/dns"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/dnsclient"
)

// trusted is a key that the user trusts.
type trusted = dnsclient.Anchor

// defaultKeys is the file with the keys that the system trusts.
const defaultKeys = "/etc/trusted-key.key"

// statusNoRecord is the status of ldns for an answer without a signature.
const statusNoRecord = 28

var errNoKey = errors.New("no key of DNSSEC")

// sigFaults holds the words and the statuses of ldns for the faults of a
// signature.
var sigFaults = []struct {
	err    error
	status int
	text   string
}{
	{dnsclient.ErrSigAlgo, 26, "Unknown cryptographic algorithm"},
	{errNoKey, 29, "No DNSSEC public key(s)"},
	{dnsclient.ErrSigKey, 33, "No keys with the keytag and algorithm from the RRSIG found"},
	{dnsclient.ErrSigBogus, 35, "Bogus DNSSEC signature"},
	{dnsclient.ErrSigExpired, 36, "DNSSEC signature has expired"},
	{dnsclient.ErrSigEarly, 37, "DNSSEC signature is not valid yet"},
	{dnsclient.ErrSigSpan, 40, "DNSSEC signature has expiration date earlier than inception date"},
}

// sigFault returns the words and the status for err.
func sigFault(err error) (string, int) {
	for _, f := range sigFaults {
		if errors.Is(err, f.err) {
			return f.text, f.status
		}
	}
	return err.Error(), statusError
}

// readKeys reads the keys of the file name.
func (d *drill) readKeys(name string) error {
	const bad = "Error: Could not parse the key file %s: General LDNS error"
	b, err := d.readFile(name)
	if err != nil {
		return fatalf("Error opening %s: %s\n"+bad, name, applet.ErrorText(err), name)
	}
	found := false
	n := 0
	for l := range strings.Lines(string(b)) {
		n++
		if l = strings.TrimSpace(l); l == "" || l[0] == ';' {
			continue
		}
		a, ok, err := dnsclient.ParseAnchor(l)
		if err != nil {
			_, _ = fmt.Fprintf(d.inv.Stderr, "Error parsing DNSKEY RR in line %d: %s\n", n, dnsclient.Printable(err.Error()))
			continue
		}
		if ok {
			d.keys = append(d.keys, a)
			found = true
		}
	}
	if !found {
		return fatalf(bad, name)
	}
	return nil
}

// verify checks the records of the answer m for the name n with the keys that
// the user trusts, for -k. It returns the status.
func (d *drill) verify(m *dnsclient.Message, n dnsclient.Name) int {
	say := func(format string, args ...any) {
		if d.verbose != quiet {
			d.printf(format, args...)
		}
	}
	say("; ")
	set, sigs := dnsclient.Set(m.Answer, n, d.typ), dnsclient.Signatures(m.Answer, n, d.typ)
	if len(sigs) > 0 || len(set) > 0 {
		d.step(set)
	}
	if len(set) == 0 || len(sigs) == 0 {
		say("Bad data; RR for name and type not found or failed to verify, and denial of existence failed.\n")
		return statusNoRecord
	}
	var faults strings.Builder
	worst, left := dnsclient.ErrSigKey, maxChecks
	for _, sig := range sigs {
		for _, a := range d.keys {
			// ldns has the tag 0 for a record DS, which makes no signature.
			tag, owner, err := uint16(0), "", dnsclient.ErrSigKey
			if a.Key == nil {
				owner = a.DS.Hdr.Name
			} else {
				tag, owner = a.Key.KeyTag(), a.Key.Hdr.Name
				if dnsclient.MadeBy(sig, a.Key) && left > 0 {
					left--
					err = dnsclient.Verify(sig, set, a.Key, d.inv.Now())
				}
			}
			if err == nil {
				say("; VALIDATED by id = %d, owner = %s\n", tag, dnsclient.Printable(owner))
				return 0
			}
			if !errors.Is(err, dnsclient.ErrSigKey) {
				worst = err
			}
			text, _ := sigFault(err)
			fmt.Fprintf(&faults, "; %s for id = %d, owner = %s\n", text, tag, dnsclient.Printable(owner))
		}
	}
	say("%s", faults.String())
	_, status := sigFault(worst)
	return status
}

// keyDigests prints the records DS of each key in the answer m, for -s.
func (d *drill) keyDigests(m *dnsclient.Message) {
	for i := range m.Answer {
		r := &m.Answer[i]
		key, ok := r.RR.(*dns.DNSKEY)
		if !ok {
			continue
		}
		d.printf(";\n; equivalent DS records for key %d:\n", key.KeyTag())
		sha1, sha256 := dnsclient.Digests(key)
		for _, x := range []struct {
			name string
			ds   *dns.DS
		}{{"sha1", sha1}, {"sha256", sha256}} {
			if x.ds != nil {
				d.printf("; %s: %s\t%d\t%s\tDS\t%d %d %d %s\n", x.name, r.Name.LDNS(), r.TTL, dnsclient.Class(r.Class),
					x.ds.KeyTag, x.ds.Algorithm, x.ds.DigestType, strings.ToLower(x.ds.Digest))
			}
		}
	}
	d.printf("\n")
}

// The bounds of a chase. An answer can hold many keys and signatures, and
// each check of one costs time.
const (
	maxChecks = 64
	maxLines  = 512
)

// errChase says that a chase reached a bound.
var errChase = errors.New("the chain has too many keys and signatures")

// signedZone holds the keys of a zone and the records in its parent that name
// them.
type signedZone struct {
	keys, ds     []dnsclient.Record
	sigs, dsSigs []*dnsclient.Record
}

// chase follows signatures up to a key that the user trusts.
type chase struct {
	d     *drill
	zones map[dnsclient.Name]*signedZone
	// checks and lines count what the bounds limit.
	checks, lines int
	// first is the first fault, and err the fault that ends the chase.
	first, err error
	out        strings.Builder
}

// chaseUp checks the signatures from the name n up, for -S.
func (d *drill) chaseUp(n dnsclient.Name) (int, error) {
	c := &chase{d: d, zones: make(map[dnsclient.Name]*signedZone)}
	d.flags |= dnsclient.FlagCD
	r, err := d.ask(d.servers, d.query(n, d.typ, d.flags))
	if err != nil {
		return 0, sendError(err)
	}
	m := r.m
	if d.verbose >= 5 {
		d.answer(r)
	}
	typ, set := d.typ, dnsclient.Set(m.Answer, n, d.typ)
	if len(set) == 0 {
		// The chain of an alias is the one of its own record.
		if alias := dnsclient.Set(m.Answer, n, dnsclient.TypeCNAME); len(alias) > 0 {
			set, typ = alias, dnsclient.TypeCNAME
		}
	}
	sigs := dnsclient.Signatures(m.Answer, n, typ)
	ok := false
	switch {
	case len(set) > 0 && len(sigs) > 0:
		c.linef(0, "%s (%s)", n.LDNS(), dnsclient.LDNS.Type(typ))
		ok = c.up(0, set, sigs)
	case len(set) == 0 && slices.ContainsFunc(m.Authority, func(r dnsclient.Record) bool { return r.Type == dnsclient.TypeRRSIG }):
		c.linef(0, "%s (%s)", n.LDNS(), dnsclient.LDNS.Type(typ))
	default:
		c.linef(0, "<no data>")
	}
	if c.err != nil {
		return 0, sendError(c.err)
	}
	text, status := "", 0
	if !ok {
		if c.first == nil {
			c.first = errNoKey
		}
		text, status = sigFault(c.first)
	}
	if d.verbose == quiet {
		return status, nil
	}
	d.printf(";; Chasing: %s %s\n\n\nDNSSEC Trust tree:\n%s", n.LDNS(), dnsclient.LDNS.Type(d.typ), c.out.String())
	if ok {
		d.printf(";; Chase successful\n")
	} else {
		d.printf("No trusted keys found in tree: first error was: %s\n;; Chase failed.\n", text)
	}
	return status, nil
}

// linef adds a line of the tree at the depth depth.
func (c *chase) linef(depth int, format string, args ...any) {
	if c.lines++; c.lines > maxLines {
		c.err = errChase
		return
	}
	if depth > 0 {
		c.out.WriteString(strings.Repeat("    ", depth-1) + "|---")
	}
	fmt.Fprintf(&c.out, format+"\n", args...)
}

// check checks the signature sig of set with the key, and adds its fault to
// the tree.
func (c *chase) check(depth int, sig *dnsclient.Record, set []dnsclient.Record, key *dnsclient.Record) bool {
	if c.checks++; c.checks > maxChecks {
		c.err = errChase
		return false
	}
	err := dnsclient.Verify(sig, set, key.RR.(*dns.DNSKEY), c.d.inv.Now())
	if err == nil {
		return true
	}
	c.fail(err)
	text, _ := sigFault(err)
	c.linef(depth, "%s:", text)
	c.out.WriteString(recordText(sig) + "\nFor RRset:\n")
	for i := range set {
		c.out.WriteString(recordText(&set[i]) + "\n")
	}
	c.out.WriteString("With key:\n" + recordText(key) + "\n")
	return false
}

// fail holds the first fault.
func (c *chase) fail(err error) {
	if c.first == nil {
		c.first = err
	}
}

// zone asks for the keys of the zone n.
func (c *chase) zone(n dnsclient.Name) *signedZone {
	n = n.Lower()
	if z := c.zones[n]; z != nil {
		return z
	}
	z := new(signedZone)
	c.zones[n] = z
	get := func(t uint16) ([]dnsclient.Record, []*dnsclient.Record) {
		r, err := c.d.ask(c.d.servers, c.d.query(n, t, c.d.flags))
		if err != nil {
			c.err = err
			return nil, nil
		}
		return dnsclient.Set(r.m.Answer, n, t), dnsclient.Signatures(r.m.Answer, n, t)
	}
	if z.keys, z.sigs = get(dnsclient.TypeDNSKEY); c.err == nil && n != dnsclient.Root {
		z.ds, z.dsSigs = get(dnsclient.TypeDS)
	}
	return z
}

// up adds the keys of the signatures sigs of set to the tree. It reports
// whether a right signature leads to a key that the user trusts.
func (c *chase) up(depth int, set []dnsclient.Record, sigs []*dnsclient.Record) bool {
	ok := false
	for _, sig := range sigs {
		s, _ := sig.Signature()
		signer, valid := dnsclient.Signer(s)
		// The signer of a record DS is a parent, so the way up has an end.
		if !valid || !sig.Name.Within(signer) || s.TypeCovered == dnsclient.TypeDS && sig.Name.Equal(signer) {
			c.fail(errNoKey)
			continue
		}
		z := c.zone(signer)
		found := false
		for i := range z.keys {
			key, is := z.keys[i].RR.(*dns.DNSKEY)
			if !is || !dnsclient.MadeBy(sig, key) {
				continue
			}
			found = true
			right := c.check(depth+1, sig, set, &z.keys[i])
			// The keys of a zone are one line of the tree.
			below := depth
			if s.TypeCovered != dnsclient.TypeDNSKEY || !sig.Name.Equal(signer) {
				below++
				c.keyLine(below, &z.keys[i])
			}
			led := c.trust(below, z, key)
			ok = ok || right && led
			if c.err != nil {
				return false
			}
		}
		if !found {
			c.fail(errNoKey)
		}
	}
	return ok && c.err == nil
}

// keyLine adds the line of a key.
func (c *chase) keyLine(depth int, r *dnsclient.Record) {
	key := r.RR.(*dns.DNSKEY)
	c.linef(depth, "%s (DNSKEY keytag: %d alg: %d flags: %d)", r.Name.LDNS(), key.KeyTag(), key.Algorithm, key.Flags)
}

// trust adds what stands behind the key of the zone z: the keys that signed
// it, and the records DS in the parent. It reports whether the user trusts
// the key through one of them.
func (c *chase) trust(depth int, z *signedZone, key *dns.DNSKEY) bool {
	// good holds the keys that a right signature binds to the key.
	good := []*dns.DNSKEY{key}
	for _, sig := range z.sigs {
		for i := range z.keys {
			by, is := z.keys[i].RR.(*dns.DNSKEY)
			if !is || !dnsclient.MadeBy(sig, by) || dnsclient.SameKey(by, key) {
				continue
			}
			if c.check(depth+1, sig, z.keys, &z.keys[i]) {
				good = append(good, by)
			}
			if c.keyLine(depth+1, &z.keys[i]); c.err != nil {
				return false
			}
		}
	}
	ok, named, found := false, false, false
	for _, k := range good {
		ok = ok || dnsclient.Trusts(c.d.keys, k)
	}
	for i := range z.ds {
		ds, is := z.ds[i].RR.(*dns.DS)
		if !is {
			continue
		}
		for j := range z.keys {
			if k, is := z.keys[j].RR.(*dns.DNSKEY); is && dnsclient.Matches(ds, k) {
				found = true
				c.linef(depth+1, "%s (DS keytag: %d digest type: %d)", z.ds[i].Name.LDNS(), ds.KeyTag, ds.DigestType)
				break
			}
		}
		for _, k := range good {
			named = named || dnsclient.Matches(ds, k)
		}
	}
	if found && c.err == nil {
		led := c.up(depth+1, z.ds, z.dsSigs)
		ok = ok || named && led
	}
	return ok
}
