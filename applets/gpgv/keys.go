package gpgv

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"

	"github.com/xo/hail/applets/internal/pgp"
)

// The flags of a key.
const flagSign = 2

// signer is a key that can have made a signature on data, with what its
// self signatures say about it.
type signer struct {
	key, primary *pgp.Key
	// users holds the user IDs that a message names, the main one first.
	// It is empty when the key has none.
	users [][]byte
	// revoked is true for a key, or for a subkey of a key, that its owner
	// revoked.
	revoked bool
	// expires is the time when the key expires, or 0.
	expires int64
	// cross is the error of a subkey whose back signature is missing or
	// bad, or nil.
	cross error
}

// The errors of the back signature of a subkey.
var (
	errNoCross  = errors.New("is not cross-certified")
	errBadCross = errors.New("has an invalid cross-certification")
)

// expired reports whether the time expires is over.
func (g *gpgv) expired(expires int64) bool {
	return expires != 0 && expires <= g.inv.Now().Unix()
}

// lookup finds the key that the signature s names. It returns nil when no
// keyring has it, or when no copy of it can sign data. The keyrings decide
// what gpgv trusts, and nothing else does.
func (g *gpgv) lookup(s *pgp.Signature) *signer {
	print, id := s.Issuer()
	if print == nil && id == nil {
		return nil
	}
	if print != nil {
		id = print[len(print)-8:]
	}
	name := string(print) + "/" + string(id)
	if old, ok := g.cache[name]; ok {
		for _, l := range old.considered {
			g.statusf("%s", l)
		}
		return old.found
	}
	matches := []func(*pgp.Key) bool{func(k *pgp.Key) bool { return bytes.Equal(k.ID(), id) }}
	if print != nil {
		// The end of the fingerprint is the ID of the key. gpgv takes the key
		// with that ID when none has the fingerprint. The signature must
		// still fit that key.
		matches = []func(*pgp.Key) bool{func(k *pgp.Key) bool { return bytes.Equal(k.Fingerprint, print) }, matches[0]}
	}
	var l lookup
	for _, match := range matches {
		if l.found != nil || g.ctx.Err() != nil {
			break
		}
		g.blocks(match, func(b *pgp.Block) bool {
			g.shorts(b)
			l.found = g.candidate(b, match)
			considered := 0
			if l.found == nil {
				// The flag 1 says that no key was selected, and the flag 2
				// that every subkey is out.
				if considered = 1; len(b.Subs) > 0 {
					considered = 3
				}
			}
			line := fmt.Sprintf("KEY_CONSIDERED %X %d", b.Key.Fingerprint, considered)
			l.considered = append(l.considered, line)
			g.statusf("%s", line)
			return l.found == nil
		})
	}
	g.cache[name] = l
	return l.found
}

// lookup is what a search for a key gave.
type lookup struct {
	found *signer
	// considered holds the status lines of the keys that the search met.
	considered []string
}

// candidate returns the key of the block b for which match is true, when it
// can sign data, or nil.
func (g *gpgv) candidate(b *pgp.Block, match func(*pgp.Key) bool) *signer {
	if b.Key.Fingerprint == nil {
		return nil
	}
	p := b.Key
	if p.Err() != nil && match(p) {
		// hail cannot check the self signatures of this key. It gives the
		// key back, so that the message can say why no signature of it is
		// good.
		return &signer{key: p, primary: p}
	}
	if age := int64(p.Created) - g.inv.Now().Unix(); age > 0 && !g.opts.ignoreTime {
		g.logf("key %X was created %s in the future (time warp or clock problem)", p.ID(), span(age))
		return nil
	}
	direct := either(g.newest(b.Direct, func(s *pgp.Signature) bool {
		return s.Type == pgp.SigDirect && g.own(p, p, s, p)
	}))
	users, ok := g.usersOf(b)
	if direct == nil && !ok {
		return nil
	}
	flags, expires := users.flags, users.expires
	if direct != nil {
		if d := direct.Find(pgp.SubKeyFlags); d != nil {
			flags = d
		}
		if e := direct.Seconds(pgp.SubKeyExpires); e != 0 {
			expires = int64(p.Created) + int64(e)
		}
	}
	revoked, ok := g.keyRevoked(b)
	if !ok {
		g.unchecked(p)
		return nil
	}
	primary := &signer{key: p, primary: p, users: users.names, expires: expires, revoked: revoked}
	if match(p) && p.CanSign() && signs(flags) {
		return primary
	}
	var found *signer
	for i, sub := range b.Subs {
		if g.ctx.Err() != nil {
			return nil
		}
		// A subkey that is a copy of the primary key gives it no right.
		if bytes.Equal(sub.Key.Fingerprint, p.Fingerprint) {
			continue
		}
		s := g.subkey(primary, sub)
		if s == nil {
			continue
		}
		// gpgv says what is wrong with every key that it met.
		if i == 0 {
			g.expiry(primary)
		}
		g.expiry(s)
		if found == nil && match(s.key) {
			found = s
		}
	}
	if found == nil {
		return nil
	}
	if g.opts.verbose {
		g.logf("using subkey %X instead of primary key %X", found.key.ID(), p.ID())
	}
	// A subkey ends with its primary key.
	found.revoked = found.revoked || primary.revoked
	if e := primary.expires; e != 0 && (found.expires == 0 || e < found.expires) {
		found.expires = e
	}
	return found
}

// signs reports whether the flags of a key allow signatures on data. A key
// without flags can do what its algorithm can.
func signs(flags []byte) bool {
	return flags == nil || len(flags) > 0 && flags[0]&flagSign != 0
}

// subkey returns the subkey sub of the key primary, when a signature of
// primary binds it and it can sign data, or nil.
func (g *gpgv) subkey(primary *signer, sub pgp.Subkey) *signer {
	p := primary.primary
	bind, _ := g.newest(sub.Sigs, func(s *pgp.Signature) bool {
		return s.Type == pgp.SigSubkey && g.own(p, p, s, p, sub.Key)
	})
	if bind == nil || !sub.Key.CanSign() || !signs(bind.Find(pgp.SubKeyFlags)) {
		return nil
	}
	s := &signer{key: sub.Key, primary: p, users: primary.users}
	if e := bind.Seconds(pgp.SubKeyExpires); e != 0 {
		s.expires = int64(sub.Key.Created) + int64(e)
	}
	for _, r := range sub.Sigs {
		if r.Type != pgp.SigRevokeSubkey {
			continue
		}
		if !canCheck(r) {
			g.unchecked(sub.Key)
			return nil
		}
		s.revoked = s.revoked || g.verifies(p, r, p, sub.Key)
	}
	// A subkey that can sign must sign its primary key in turn, so that
	// nobody can claim the subkey of another key (RFC 9580, section 5.2.1).
	switch back := bind.Embedded(); {
	case back == nil || back.Type != pgp.SigBack:
		s.cross = errNoCross
	case !g.own(p, sub.Key, back, p, sub.Key):
		s.cross = errBadCross
	}
	return s
}

// userFacts is what the user IDs of a key say.
type userFacts struct {
	// names holds the user IDs, the main one first.
	names [][]byte
	// flags are the flags of the key, or nil when no user ID gives them.
	flags []byte
	// expires is the time when the key expires, or 0.
	expires int64
}

// usersOf reads the user IDs of the block b. ok is false when no user ID has
// a self signature that is good.
func (g *gpgv) usersOf(b *pgp.Block) (f userFacts, ok bool) {
	var (
		p                     = b.Key
		main, flagged, ending *pgp.Signature
		mainName              []byte
		mainIndex             = -1
	)
	for _, u := range b.Users {
		id := pgp.UserID(u.ID)
		cert := either(g.newest(u.Sigs, func(s *pgp.Signature) bool {
			return s.Type >= pgp.SigGeneric && s.Type <= pgp.SigPositive && g.own(p, p, s, p, id)
		}))
		var revoked *pgp.Signature
		for _, s := range u.Sigs {
			// This revocation can also end a user ID that takes a right
			// away. So it must be one that gpgv takes.
			if s.Type == pgp.SigRevokeUser && g.own(p, p, s, p, id) && (revoked == nil || s.Created >= revoked.Created) {
				revoked = s
			}
		}
		if cert != nil {
			ok = true
			// The end of the key counts also from a user ID that is
			// revoked. That can only end the key earlier.
			if cert.Seconds(pgp.SubKeyExpires) != 0 && (ending == nil || cert.Created > ending.Created) {
				ending = cert
			}
		}
		if revoked != nil && (cert == nil || revoked.Created >= cert.Created) {
			if mainName == nil {
				mainName = u.ID
			}
			continue
		}
		f.names = append(f.names, u.ID)
		if cert == nil {
			continue
		}
		if flagged == nil || cert.Created > flagged.Created {
			flagged = cert
		}
		if main == nil || better(u.ID, cert, f.names[mainIndex], main) {
			main, mainIndex = cert, len(f.names)-1
		}
	}
	if flagged != nil {
		f.flags = flagged.Find(pgp.SubKeyFlags)
	}
	if ending != nil {
		f.expires = int64(p.Created) + int64(ending.Seconds(pgp.SubKeyExpires))
	}
	switch {
	case mainIndex > 0:
		m := f.names[mainIndex]
		copy(f.names[1:mainIndex+1], f.names[:mainIndex])
		f.names[0] = m
	case mainIndex < 0 && mainName != nil:
		f.names = append([][]byte{mainName}, f.names...)
	}
	return f, ok
}

// better reports whether the user ID x with the self signature a is rather
// the main one than y with b: one that says so, else the newest, else the
// longest, and else the one that sorts last.
func better(x []byte, a *pgp.Signature, y []byte, b *pgp.Signature) bool {
	if pa, pb := isPrimary(a), isPrimary(b); pa != pb {
		return pa
	}
	if a.Created != b.Created {
		return a.Created > b.Created
	}
	if len(x) != len(y) {
		return len(x) > len(y)
	}
	return bytes.Compare(x, y) > 0
}

// isPrimary reports whether s says that its user ID is the main one.
func isPrimary(s *pgp.Signature) bool {
	d := s.Find(pgp.SubPrimaryUser)
	return len(d) > 0 && d[0] != 0
}

// keyRevoked reports whether the primary key of b is revoked: by itself, or
// by a key that a signature in the block allows to do so. hail does not check
// that signature, because a false one can only take trust away. ok is false
// when hail cannot check a revocation. Then it does not use the key.
func (g *gpgv) keyRevoked(b *pgp.Block) (revoked, ok bool) {
	p := b.Key
	for _, r := range b.Revocations {
		if !r.CanBeOf(p.Fingerprint) {
			continue
		}
		if !canCheck(r) {
			return false, false
		}
		if g.verifies(p, r, p) {
			return true, true
		}
	}
	tried := 0
	for c := range b.Signatures() {
		for _, s := range c.Subpackets {
			// The first bit of the class is always set.
			if s.Type != pgp.SubRevoker || !s.Hashed || len(s.Data) != 22 || s.Data[0]&0x80 == 0 {
				continue
			}
			revoker := s.Data[2:]
			for _, r := range b.Revocations {
				if !r.CanBeOf(revoker) {
					continue
				}
				if tried++; tried > maxRevokers || !canCheck(r) {
					return false, false
				}
				if g.revokedBy(p, r, revoker) {
					return true, true
				}
			}
		}
	}
	return false, true
}

// maxRevokers is the largest number of revocations by other keys that
// hail checks for one key. It does not use a key with more.
const maxRevokers = 100

// revokedBy reports whether the key with the fingerprint revoker is in a
// keyring and made the revocation r of the key p. When a keyring is broken,
// the revocation counts, because hail cannot check it.
func (g *gpgv) revokedBy(p *pgp.Key, r *pgp.Signature, revoker []byte) (revoked bool) {
	match := func(k *pgp.Key) bool { return bytes.Equal(k.Fingerprint, revoker) }
	whole := g.blocks(match, func(b *pgp.Block) bool {
		g.shorts(b)
		// A key without a good self signature revokes too, but the search
		// goes on after it, as in gpgv.
		_, ok := g.usersOf(b)
		g.statusf("KEY_CONSIDERED %X %d", b.Key.Fingerprint, 1-bit(ok))
		keys := []*pgp.Key{b.Key}
		for _, s := range b.Subs {
			keys = append(keys, s.Key)
		}
		for _, k := range keys {
			revoked = revoked || match(k) && g.verifies(k, r, p)
		}
		return !revoked || !ok
	})
	return revoked || !whole
}

// newest returns the newest signature of list for which good is true, or
// nil. Of two with the same time, it is the last one. A signature that has
// expired comes back as old, when there is no other one.
func (g *gpgv) newest(list []*pgp.Signature, good func(*pgp.Signature) bool) (best, old *pgp.Signature) {
	for _, s := range list {
		if !good(s) {
			continue
		}
		to := &best
		if e := s.Seconds(pgp.SubExpires); e != 0 && g.expired(int64(s.Created)+int64(e)) {
			to = &old
		}
		if *to == nil || s.Created >= (*to).Created {
			*to = s
		}
	}
	if best != nil {
		return best, nil
	}
	return nil, old
}

// either returns the first of a and b that is not nil.
func either(a, b *pgp.Signature) *pgp.Signature {
	if a != nil {
		return a
	}
	return b
}

// hashed is a part of a key that a signature covers.
type hashed interface {
	WriteHashed(w io.Writer)
}

// own reports whether the key k made the signature s on the parts of the
// key primary, and gpgv takes such a signature: its hash is not weak, it is
// not older than the primary key, and it has no critical fact that gpgv does
// not know.
func (g *gpgv) own(primary, k *pgp.Key, s *pgp.Signature, parts ...hashed) bool {
	if g.isWeak(s.HashAlgo) || !g.inTime(k, s) || !g.verifies(k, s, parts...) {
		return false
	}
	return !g.isCritical(s, primary)
}

// inTime reports whether the signature s is not older than its key k. With
// --ignore-time-conflict it only says that it is.
func (g *gpgv) inTime(k *pgp.Key, s *pgp.Signature) bool {
	d := int64(k.Created) - int64(s.Created)
	if d <= 0 {
		return true
	}
	g.logf("public key %X is %s newer than the signature", k.ID(), span(d))
	return g.opts.ignoreTime
}

// isCritical reports whether s says something that gpgv does not know and
// that s calls critical, and writes so.
func (g *gpgv) isCritical(s *pgp.Signature, k *pgp.Key) bool {
	if !critical(s) {
		return false
	}
	g.logf("assuming bad signature from key %X due to an unknown critical bit", k.ID())
	return true
}

// verifies reports whether the key k made the signature s on parts.
func (g *gpgv) verifies(k *pgp.Key, s *pgp.Signature, parts ...hashed) bool {
	h, ok := pgp.NewHash(s.HashAlgo)
	if !ok || g.ctx.Err() != nil {
		return false
	}
	for _, p := range parts {
		p.WriteHashed(h)
	}
	return k.Verify(s, s.Sum(h)) == nil
}

// canCheck reports whether hail has the hash of the signature s.
func canCheck(s *pgp.Signature) bool {
	_, ok := pgp.NewHash(s.HashAlgo)
	return ok
}

// unchecked says that hail does not use the key k, because it cannot check
// a revocation.
func (g *gpgv) unchecked(k *pgp.Key) {
	g.logf("key %X has a revocation that cannot be checked", k.ID())
}

// isWeak reports whether gpgv refuses the hash id, and says so once.
func (g *gpgv) isWeak(id byte) bool {
	if !g.weak[id] {
		return false
	}
	if !g.noted[id] {
		g.noted[id] = true
		g.logf("Note: signatures using the %s algorithm are rejected", pgp.HashName(id))
	}
	return true
}

// critical reports whether s has a critical subpacket that gpgv does not
// know, or that it knows and does not take. Such a signature is bad, because
// it says something that the reader must understand.
func critical(s *pgp.Signature) bool {
	for _, p := range s.Subpackets {
		if !p.Critical {
			continue
		}
		switch p.Type {
		case 2, 3, 4, 5, 6, 7, 9, 11, 12, 16, 21, 22, 24, 25, 26, 27, 29, 30, 32, 33, 34:
		case pgp.SubNotation:
			if n, ok := pgp.ParseNotation(p); !ok || n.Name != "preferred-email-encoding@pgp.com" {
				return true
			}
		default:
			return true
		}
	}
	return false
}

// span returns the number of seconds n as gpgv says it.
func span(n int64) string {
	unit, name := int64(1), "second"
	if n >= 86400 {
		unit, name = 86400, "day"
	}
	if n /= unit; n != 1 {
		name += "s"
	}
	return strconv.FormatInt(n, 10) + " " + name
}
