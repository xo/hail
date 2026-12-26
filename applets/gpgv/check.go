package gpgv

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/xo/hail/applets/internal/pgp"
)

// failure is why gpgv cannot say whether a signature is good. Its number is
// that of the status line ERRSIG.
type failure struct {
	code int
	text string
}

// The failures of gpgv.
var (
	failGeneral = &failure{1, "General error"}
	failAlgo    = &failure{4, "Invalid public key algorithm"}
	failHash    = &failure{5, "Invalid digest algorithm"}
	failPublic  = &failure{6, "Bad public key"}
	failNoKey   = &failure{9, "No public key"}
	failClass   = &failure{32, "Invalid signature class"}
	failTime    = &failure{39, "Time conflict"}
	failRevoke  = &failure{52, ""}
	failCurve   = &failure{188, "Unknown elliptic curve"}
)

// check checks the signature s on the data that h hashed, and writes what it
// finds. conflict is true when the message did not name the hash of s, and
// otherType is true when it named another type of signature. check returns
// errStop when the run must end, because a signature is bad or has expired.
func (g *gpgv) check(s *pgp.Signature, h hashes, conflict, otherType bool) error {
	if err := g.ctx.Err(); err != nil {
		return err
	}
	print, id := s.Issuer()
	if print != nil {
		id = print[len(print)-8:]
	}
	if id == nil {
		id = make([]byte, 8)
	}
	g.header(s, print, id)
	sg, good, fail := g.decide(s, h, conflict, otherType)
	if g.ctx.Err() != nil {
		return g.ctx.Err()
	}
	if fail != nil {
		g.fault = true
		name := "-"
		if print != nil {
			name = fmt.Sprintf("%X", print)
		}
		g.statusf("ERRSIG %X %d %d %02x %d %d %s", id, s.KeyAlgo, s.HashAlgo, s.Type, s.Created, fail.code, name)
		if fail == failNoKey {
			g.statusf("NO_PUBKEY %X", id)
		}
		if fail.text != "" {
			g.logf("Can't check signature: %s", fail.text)
		}
		return nil
	}
	return g.answer(s, sg, good)
}

// header writes the lines that name the signature s.
func (g *gpgv) header(s *pgp.Signature, print, id []byte) {
	mail := mailOf(s.Find(pgp.SubSigner))
	if len(mail) == 0 {
		g.statusf("NEWSIG")
	} else {
		g.statusf("NEWSIG %s", field(mail, true))
	}
	key := id
	if print != nil {
		key = print
	}
	if s.Type != pgp.SigBinary && s.Type != pgp.SigText {
		g.logf("standalone signature of class 0x%02x", s.Type)
	}
	g.logf("Signature made %s", g.moment(int64(s.Created)))
	g.logf("               using %s key %X", pgp.KeyAlgoName(s.KeyAlgo), key)
	if len(mail) > 0 {
		g.logf(`               issuer "%s"`, g.userText(mail))
	}
}

// mailOf returns the mail address in the user ID id in lower case, or the
// whole of id when it has none.
func mailOf(id []byte) []byte {
	s := string(id)
	if i := strings.IndexByte(s, '<'); i >= 0 {
		if j := strings.IndexByte(s[i:], '>'); j > 0 {
			s = s[i+1 : i+j]
		}
	}
	if !strings.Contains(s, "@") || strings.ContainsAny(s, " <>") {
		return id
	}
	return []byte(lowerASCII(s))
}

// lowerASCII returns s with the letters A to Z in lower case.
func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// decide finds the key of the signature s and compares the two. It returns
// the key and whether the signature fits, or why it cannot say. good is true
// only when the key made the signature on this data.
func (g *gpgv) decide(s *pgp.Signature, h hashes, conflict, otherType bool) (sg *signer, good bool, fail *failure) {
	switch s.KeyAlgo {
	case pgp.RSA, pgp.RSASignOnly, pgp.DSA, pgp.ECDSA, pgp.EdDSA, pgp.Ed25519:
	default:
		return nil, false, failAlgo
	}
	if s.Type != pgp.SigBinary && s.Type != pgp.SigText {
		if s.Type == pgp.SigRevokeKey {
			g.logf(`standalone revocation - use "gpg --import" to apply`)
			return nil, false, failRevoke
		}
		return nil, false, failClass
	}
	if conflict {
		g.logf("WARNING: signature digest conflict in message")
		return nil, false, failGeneral
	}
	if sg = g.lookup(s); sg == nil {
		return nil, false, failNoKey
	}
	if g.isWeak(s.HashAlgo) || h[s.HashAlgo] == nil {
		return nil, false, failHash
	}
	if sg.cross != nil {
		g.logf("WARNING: signing subkey %X %s", sg.key.ID(), sg.cross)
		if errors.Is(sg.cross, errNoCross) {
			g.logf("please see https://gnupg.org/faq/subkey-cross-certify.html for more information")
		}
		return nil, false, failGeneral
	}
	if !g.inTime(sg.key, s) {
		return nil, false, failTime
	}
	g.expiry(sg)
	if g.isCritical(s, sg.key) || otherType {
		return sg, false, nil
	}
	err := sg.key.Verify(s, s.Sum(pgp.Clone(h[s.HashAlgo])))
	var short pgp.ShortHashError
	switch {
	case err == nil:
		return sg, true, nil
	case errors.As(err, &short):
		g.logf("%s key %X %s (hash is %s)", pgp.KeyAlgoName(sg.key.Algo), sg.key.ID(), short, pgp.HashName(s.HashAlgo))
		return nil, false, failGeneral
	case errors.Is(err, pgp.ErrCurve):
		return nil, false, failCurve
	case errors.Is(err, pgp.ErrKey):
		return nil, false, failPublic
	case errors.Is(err, pgp.ErrAlgorithm):
		return nil, false, failAlgo
	}
	return sg, false, nil
}

// shorts calls short for each signature of the block b.
func (g *gpgv) shorts(b *pgp.Block) {
	for _, s := range b.Odd {
		g.short(s, false)
	}
	for s := range b.Signatures() {
		g.short(s, true)
	}
}

// short makes the run end with a fault when s has a subpacket of a wrong
// length. gpgv leaves out what such a subpacket says. self is true for a
// signature that a key made on itself.
func (g *gpgv) short(s *pgp.Signature, self bool) {
	for _, t := range s.Faults(self) {
		g.errorf("subpacket of type %d too short", t)
	}
}

// expiry says that the key of sg has expired or is revoked.
func (g *gpgv) expiry(sg *signer) {
	if g.expired(sg.expires) {
		if g.opts.verbose {
			g.logf("Note: signature key %X expired %s", sg.key.ID(), stamp(sg.expires))
		}
		g.statusf("KEYEXPIRED %d", sg.expires)
	}
	if sg.revoked && g.opts.verbose {
		g.logf("Note: signature key %X has been revoked", sg.key.ID())
	}
}

// answer writes whether the signature s of the key sg is good, and who made
// it.
func (g *gpgv) answer(s *pgp.Signature, sg *signer, good bool) error {
	name := []byte("[?]")
	if len(sg.users) > 0 {
		name = sg.users[0]
	}
	if !good {
		g.statusf("BADSIG %X %s", sg.key.ID(), field(name, false))
		g.logf(`BAD signature from "%s"`, g.userText(name))
		g.kind(s, sg)
		return errStop
	}
	var ends int64
	if e := s.Seconds(pgp.SubExpires); e != 0 {
		ends = int64(s.Created) + int64(e)
	}
	over := g.expired(ends)
	g.statusf("SIG_ID %s %s %d", base64.RawStdEncoding.EncodeToString(s.ID()), day(int64(s.Created)), s.Created)
	word, status := "Good", "GOODSIG"
	switch {
	case over:
		word, status = "Expired", "EXPSIG"
	case sg.revoked:
		status = "REVKEYSIG"
	case g.expired(sg.expires):
		status = "EXPKEYSIG"
	}
	g.statusf("%s %X %s", status, sg.key.ID(), field(name, false))
	g.logf(`%s signature from "%s"`, word, g.userText(name))
	for i, u := range sg.users {
		if i > 0 {
			g.logf(`                aka "%s"`, g.userText(u))
		}
	}
	g.facts(s)
	g.statusf("VALIDSIG %X %s %d %d %d 0 %d %d %02x %X", sg.key.Fingerprint, day(int64(s.Created)), s.Created,
		ends, s.Version, s.KeyAlgo, s.HashAlgo, s.Type, sg.primary.Fingerprint)
	g.verified++
	if ends != 0 {
		verb := "expires"
		if over {
			verb = "expired"
		}
		g.logf("Signature %s %s", verb, g.moment(ends))
	}
	g.kind(s, sg)
	g.assert(sg.key)
	if over {
		return errStop
	}
	return nil
}

// kind writes the algorithms of the signature s of the key sg, with
// --verbose.
func (g *gpgv) kind(s *pgp.Signature, sg *signer) {
	if !g.opts.verbose {
		return
	}
	kind := "binary"
	if s.Type == pgp.SigText {
		kind = "textmode"
	}
	g.logf("%s signature, digest algorithm %s, key algorithm %s", kind, pgp.HashName(s.HashAlgo), sg.key.Name())
}

// subKeyserver is the subpacket with the address of a server of keys.
const subKeyserver = 24

// human is the flag of a notation whose value is text.
const human = 1 << 31

// facts writes the status lines of what the signature s says beside its
// data. Only the part that the signature covers counts.
func (g *gpgv) facts(s *pgp.Signature) {
	for _, p := range s.Subpackets {
		if p.Hashed && p.Type == pgp.SubPolicy {
			g.statusf("POLICY_URL %s", field(p.Data, true))
		}
	}
	for _, p := range s.Subpackets {
		if p.Hashed && p.Type == subKeyserver {
			// The flags say that the signature covers the subpacket, and
			// that it is critical.
			g.statusf("SIG_SUBPACKET %d %d %d %s", p.Type, 1+2*bit(p.Critical), len(p.Data), field(p.Data, true))
		}
	}
	for i := len(s.Subpackets) - 1; i >= 0; i-- {
		p := s.Subpackets[i]
		if !p.Hashed || p.Type != pgp.SubNotation {
			continue
		}
		n, ok := pgp.ParseNotation(p)
		if !ok {
			continue
		}
		g.statusf("NOTATION_NAME %s", field([]byte(n.Name), true))
		text := n.Flags&human != 0
		if p.Critical || text {
			g.statusf("NOTATION_FLAGS %d %d", bit(p.Critical), bit(text))
		}
		for v := n.Value; len(v) > 0; {
			// One line holds 50 bytes of the value.
			size := min(50, len(v))
			for size < len(v) && size > 47 && !utf8.RuneStart(v[size]) {
				size--
			}
			g.statusf("NOTATION_DATA %s", field(v[:size], true))
			v = v[size:]
		}
	}
}

// bit returns 1 for true.
func bit(b bool) int {
	if b {
		return 1
	}
	return 0
}
