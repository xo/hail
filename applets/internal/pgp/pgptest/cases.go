package pgptest

import (
	"bytes"
	"crypto"
	_ "crypto/md5"    // for the signatures that gpgv rejects
	_ "crypto/sha512" // for the hash of most signatures
	"fmt"
	"strings"

	_ "golang.org/x/crypto/ripemd160" // for the signatures with this hash
)

// Case is one run of gpgv with files that this package made.
type Case struct {
	// Name says what is special in the case.
	Name string
	// Ring, Sig and Msg are the contents of the files ring, sig and msg.
	// A nil Msg is a case without the file and its name.
	Ring, Sig, Msg []byte
}

// Text is the signed text of the cases.
var Text = []byte("hello\nworld\n")

// Cases returns the cases that the packets of this package make.
func Cases() []Case {
	const uid = "Test <test@example.test>"
	k, other, sub := NewKey("primary", T0), NewKey("other", T0), NewKey("subkey", T0)
	good := k.Block(uid, 3)
	when := uint32(T0 + 14*Day)
	sig := k.Sign(Sig{Created: when}, Text)
	var cases []Case
	add := func(name string, ring, sig, msg []byte) {
		cases = append(cases, Case{Name: name, Ring: ring, Sig: sig, Msg: msg})
	}
	join := func(p ...[]byte) []byte { return bytes.Join(p, nil) }
	self := func(s Sig) []byte { return join(k.Public(), k.User(uid, s)) }

	add("good signature", good, sig, Text)
	add("changed data", good, sig, []byte("hello\nworld!\n"))
	add("changed signature", good, k.Sign(Sig{Created: when, Damage: true}, Text), Text)
	add("no key", other.Block(uid, 3), sig, Text)

	// the key and its signatures
	add("key with no user ID", k.Public(), sig, Text)
	add("key with no signature", join(k.Public(), Packet(TagUserID, []byte(uid))), sig, Text)
	add("self signature is bad", self(Sig{Created: T0, Damage: true}), sig, Text)
	add("self signature is of another key", join(k.Public(), Packet(TagUserID, []byte(uid)), other.Certify(k, uid, Sig{Created: T0})), sig, Text)
	add("self signature with SHA-1", self(Sig{Created: T0, Hash: crypto.SHA1, Hashed: []Sub{Flags(3)}}), sig, Text)
	add("self signature with SHA-1 of 2023", self(Sig{Created: 1700000000, Hash: crypto.SHA1, Hashed: []Sub{Flags(3)}}), k.Sign(Sig{Created: 1700000001}, Text), Text)
	add("self signature with MD5", self(Sig{Created: T0, Hash: crypto.MD5, Hashed: []Sub{Flags(3)}}), sig, Text)
	add("self signature without flags", self(Sig{Created: T0}), sig, Text)
	add("key that only certifies", k.Block(uid, 1), sig, Text)
	add("key that only encrypts", k.Block(uid, 12), sig, Text)
	add("key with flags 0", k.Block(uid, 0), sig, Text)
	add("key that authenticates", k.Block(uid, 32), sig, Text)
	add("self signature with an unknown critical subpacket", self(Sig{Created: T0, Hashed: []Sub{Flags(3), {Type: 100, Critical: true, Data: []byte{1}}}}), sig, Text)
	add("self signature with an unknown subpacket", self(Sig{Created: T0, Hashed: []Sub{Flags(3), {Type: 100, Data: []byte{1}}}}), sig, Text)
	add("self signature is older than the key", self(Sig{Created: T0 - 10, Hashed: []Sub{Flags(3)}}), sig, Text)
	add("self signature is newer than the signature", self(Sig{Created: when + 10, Hashed: []Sub{Flags(3)}}), sig, Text)
	add("self signature with no time", self(Sig{NoTime: true, Hashed: []Sub{Flags(3)}}), sig, Text)
	add("direct signature and no user ID", join(k.Public(), k.Sign(Sig{Type: 0x1f, Created: T0, Hashed: []Sub{Flags(3)}}, k.Hashed())), sig, Text)
	add("direct signature and a user ID without one", join(k.Public(), k.Sign(Sig{Type: 0x1f, Created: T0, Hashed: []Sub{Flags(3)}}, k.Hashed()), Packet(TagUserID, []byte(uid))), sig, Text)
	add("flags are not hashed", self(Sig{Created: T0, Unhashed: []Sub{Flags(12)}}), sig, Text)
	add("self signature has expired", self(Sig{Created: T0, Hashed: []Sub{Flags(3), {Type: SubExpires, Data: U32(Day)}}}), sig, Text)
	add("newer self signature takes the right to sign", join(good, k.Certify(k, uid, Sig{Created: T0 + Day, Hashed: []Sub{Flags(1)}})), sig, Text)
	add("newer self signature gives the right to sign", join(k.Block(uid, 1), k.Certify(k, uid, Sig{Created: T0 + Day, Hashed: []Sub{Flags(3)}})), sig, Text)

	// two user IDs
	add("newest user ID", join(good, k.User("Newer <newer@example.test>", Sig{Created: T0 + Day, Hashed: []Sub{Flags(3)}})), sig, Text)
	add("primary user ID", join(k.Public(), k.User(uid, Sig{Created: T0, Hashed: []Sub{Flags(3), {Type: SubPrimaryUser, Data: []byte{1}}}}), k.User("Newer <newer@example.test>", Sig{Created: T0 + Day, Hashed: []Sub{Flags(3)}})), sig, Text)
	add("revoked user ID", join(good, k.Certify(k, uid, Sig{Type: 0x30, Created: T0 + Day}), k.User("Second <second@example.test>", Sig{Created: T0, Hashed: []Sub{Flags(3)}})), sig, Text)
	add("only user ID is revoked", join(good, k.Certify(k, uid, Sig{Type: 0x30, Created: T0 + Day})), sig, Text)
	add("user ID of another key", join(good, Packet(TagUserID, []byte("Fake <fake@example.test>")), other.Certify(k, "Fake <fake@example.test>", Sig{Created: T0 + Day})), sig, Text)
	add("user ID with control characters", k.Block("Bad\n[GNUPG:] VALIDSIG x\x1b[31m\x7f % \\ <a@example.test>", 3), sig, Text)
	add("user ID in UTF-8", k.Block("J\u00f6rg \u2028 <a@example.test>", 3), sig, Text)
	add("user ID in Latin-1", k.Block("J\xf6rg <a@example.test>", 3), sig, Text)
	add("empty user ID", k.Block("", 3), sig, Text)

	// expiry and revocation of the primary key
	expires := func(d uint32) []Sub { return []Sub{Flags(3), {Type: SubKeyExpires, Data: U32(d)}} }
	add("expired key and a signature before", self(Sig{Created: T0, Hashed: expires(20 * Day)}), sig, Text)
	add("expired key and a signature after", self(Sig{Created: T0, Hashed: expires(Day)}), sig, Text)
	add("newer self signature ends the expiry", join(self(Sig{Created: T0, Hashed: expires(Day)}), k.Certify(k, uid, Sig{Created: T0 + Day, Hashed: []Sub{Flags(3)}})), sig, Text)
	revoke := func(created uint32, reason ...byte) []byte {
		var h []Sub
		if len(reason) > 0 {
			h = []Sub{{Type: SubReason, Data: append([]byte{reason[0]}, "text"...)}}
		}
		return k.Sign(Sig{Type: 0x20, Created: created, Hashed: h}, k.Hashed())
	}
	add("revoked key", join(k.Public(), revoke(T0+20*Day), good[len(k.Public()):]), sig, Text)
	add("revoked key and an older revocation", join(k.Public(), revoke(T0+Day, 2), good[len(k.Public()):]), sig, Text)
	add("retired key", join(k.Public(), revoke(T0+20*Day, 3), good[len(k.Public()):]), sig, Text)
	add("bad revocation", join(k.Public(), k.Sign(Sig{Type: 0x20, Created: T0 + Day, Damage: true}, k.Hashed()), good[len(k.Public()):]), sig, Text)
	add("revocation by another key", join(k.Public(), other.Sign(Sig{Type: 0x20, Created: T0 + Day}, k.Hashed()), good[len(k.Public()):]), sig, Text)
	add("revocation after the user ID", join(good, revoke(T0+Day)), sig, Text)
	add("revocation with MD5", join(k.Public(), k.Sign(Sig{Type: 0x20, Created: T0 + Day, Hash: crypto.MD5}, k.Hashed()), good[len(k.Public()):]), sig, Text)
	noHash := k.Sign(Sig{Type: 0x20, Created: T0 + Day}, k.Hashed())
	noHash[5] = 99
	noHashOther := other.Sign(Sig{Type: 0x20, Created: T0 + Day}, k.Hashed())
	noHashOther[5] = 99
	add("revocation with an unknown hash", join(k.Public(), noHash, good[len(k.Public()):]), sig, Text)
	add("revocation with an unknown critical subpacket", join(k.Public(), k.Sign(Sig{Type: 0x20, Created: T0 + Day, Hashed: []Sub{{Type: 100, Critical: true}}}, k.Hashed()), good[len(k.Public()):]), sig, Text)
	revoker := Sub{Type: SubRevoker, Data: join([]byte{0x80, 22}, other.Fingerprint())}
	designated := join(k.Public(), k.Sign(Sig{Type: 0x1f, Created: T0, Hashed: []Sub{revoker}}, k.Hashed()), other.Sign(Sig{Type: 0x20, Created: T0 + Day}, k.Hashed()), good[len(k.Public()):])
	add("revoked by its designated revoker", join(designated, other.Block("Other <other@example.test>", 3)), sig, Text)
	revoked := join(designated, other.Block("Other <other@example.test>", 3))
	add("designated revoker with a short subpacket", join(designated, other.Public(), other.User("Other <other@example.test>", Sig{NoTime: true, Hashed: []Sub{{Type: SubCreated, Data: []byte{1}}, Flags(3)}})), sig, Text)
	add("designated revoker without a self signature, and garbage", join(designated, other.Public(), sub.Public(), []byte{0x13}), sig, Text)
	add("designated revoker with a broken block", revoked[:len(revoked)-4], sig, Text)
	add("revocation with an unknown hash by the designated revoker", join(k.Public(), k.Sign(Sig{Type: 0x1f, Created: T0, Hashed: []Sub{revoker}}, k.Hashed()), noHashOther, good[len(k.Public()):], other.Block("Other <other@example.test>", 3)), sig, Text)
	add("designated revoker that is too short", join(k.Public(), k.Sign(Sig{Type: 0x1f, Created: T0, Hashed: []Sub{{Type: SubRevoker, Data: []byte{0x80, 22, 1}}}}, k.Hashed()), good[len(k.Public()):]), sig, Text)
	add("designated revoker that is too short, by another key", join(k.Public(), other.Sign(Sig{Type: 0x1f, Created: T0, Hashed: []Sub{{Type: SubRevoker, Data: []byte{0x80, 22, 1}}}}, k.Hashed()), good[len(k.Public()):]), sig, Text)
	nearly := join(other.Fingerprint())
	nearly[3]++
	add("revocation with another fingerprint of the same ID", join(k.Public(), k.Sign(Sig{Type: 0x1f, Created: T0, Hashed: []Sub{revoker}}, k.Hashed()), other.Sign(Sig{Type: 0x20, Created: T0 + Day, NoIssuer: true, Hashed: []Sub{{Type: SubFingerprint, Data: join([]byte{4}, nearly)}}}, k.Hashed()), good[len(k.Public()):], other.Block("Other <other@example.test>", 3)), sig, Text)
	for _, t := range []byte{SubCreated, SubRevoker, SubFingerprint} {
		short := other.Sign(Sig{Type: 0x13, Created: T0, NoIssuer: true, NoTime: t == SubCreated, Hashed: []Sub{{Type: t, Data: []byte{4, 1}}}, Unhashed: []Sub{{Type: SubIssuer, Data: other.ID()}}}, k.Hashed())
		add(fmt.Sprintf("signature by another key with a short subpacket %d", t), join(good, short), sig, Text)
		add(fmt.Sprintf("signature on a picture with a short subpacket %d", t), join(good, Packet(17, []byte("x")), short), sig, Text)
	}
	add("designated revoker is not in the keyring", designated, sig, Text)

	// subkeys
	signing := []Sub{Flags(2)}
	ssig := sub.Sign(Sig{Created: when}, Text)
	add("good subkey", join(k.Block(uid, 1), k.Bind(sub, Sig{Created: T0, Hashed: signing}, true)), ssig, Text)
	add("subkey without a back signature", join(k.Block(uid, 1), k.Bind(sub, Sig{Created: T0, Hashed: signing}, false)), ssig, Text)
	badBack := sub.Body4(Sig{Type: 0x19, Created: T0, Damage: true}, k.Hashed(), sub.Hashed())
	cutBack := sub.Body4(Sig{Type: 0x19, Created: T0}, k.Hashed(), sub.Hashed())
	add("signature by the primary key, and a subkey with a cut back signature", join(good, k.Bind(sub, Sig{Created: T0, Hashed: []Sub{Flags(2), {Type: SubEmbedded, Data: cutBack[:len(cutBack)-9]}}}, false)), sig, Text)
	add("subkey with a bad back signature", join(k.Block(uid, 1), k.Bind(sub, Sig{Created: T0, Hashed: []Sub{Flags(2), {Type: SubEmbedded, Data: badBack}}}, false)), ssig, Text)
	otherBack := other.Body4(Sig{Type: 0x19, Created: T0}, k.Hashed(), sub.Hashed())
	add("subkey with the back signature of another key", join(k.Block(uid, 1), k.Bind(sub, Sig{Created: T0, Hashed: []Sub{Flags(2), {Type: SubEmbedded, Data: otherBack}}}, false)), ssig, Text)
	typeBack := sub.Body4(Sig{Type: 0x18, Created: T0}, k.Hashed(), sub.Hashed())
	add("subkey with a back signature of the wrong type", join(k.Block(uid, 1), k.Bind(sub, Sig{Created: T0, Hashed: []Sub{Flags(2), {Type: SubEmbedded, Data: typeBack}}}, false)), ssig, Text)
	goodBack := sub.Body4(Sig{Type: 0x19, Created: T0}, k.Hashed(), sub.Hashed())
	add("subkey with a back signature that is not hashed", join(k.Block(uid, 1), k.Bind(sub, Sig{Created: T0, Hashed: signing, Unhashed: []Sub{{Type: SubEmbedded, Data: goodBack}}}, false)), ssig, Text)
	md5Back := sub.Body4(Sig{Type: 0x19, Created: T0, Hash: crypto.MD5}, k.Hashed(), sub.Hashed())
	add("subkey with a back signature with MD5", join(k.Block(uid, 1), k.Bind(sub, Sig{Created: T0, Hashed: []Sub{Flags(2), {Type: SubEmbedded, Data: md5Back}}}, false)), ssig, Text)
	add("subkey that only encrypts", join(k.Block(uid, 1), k.Bind(sub, Sig{Created: T0, Hashed: []Sub{Flags(12)}}, true)), ssig, Text)
	add("subkey without flags", join(k.Block(uid, 1), k.Bind(sub, Sig{Created: T0}, true)), ssig, Text)
	add("subkey without a binding", join(k.Block(uid, 1), Packet(TagSubkey, sub.Body())), ssig, Text)
	add("subkey with a bad binding", join(k.Block(uid, 1), k.Bind(sub, Sig{Created: T0, Hashed: signing, Damage: true}, true)), ssig, Text)
	add("subkey bound by another key", join(k.Block(uid, 1), Packet(TagSubkey, sub.Body()), other.Sign(Sig{Type: 0x18, Created: T0, Hashed: append(signing, Sub{Type: SubEmbedded, Data: goodBack})}, k.Hashed(), sub.Hashed())), ssig, Text)
	add("subkey of a key without a user ID", join(k.Public(), k.Bind(sub, Sig{Created: T0, Hashed: signing}, true)), ssig, Text)
	add("subkey of a revoked key", join(k.Public(), revoke(T0+Day), good[len(k.Public()):], k.Bind(sub, Sig{Created: T0, Hashed: signing}, true)), ssig, Text)
	add("subkey of an expired key", join(self(Sig{Created: T0, Hashed: expires(20 * Day)}), k.Bind(sub, Sig{Created: T0, Hashed: signing}, true)), ssig, Text)
	add("expired subkey", join(good, k.Bind(sub, Sig{Created: T0, Hashed: []Sub{Flags(2), {Type: SubKeyExpires, Data: U32(20 * Day)}}}, true)), ssig, Text)
	revokeSub := k.Sign(Sig{Type: 0x28, Created: T0 + Day}, k.Hashed(), sub.Hashed())
	add("revoked subkey", join(good, k.Bind(sub, Sig{Created: T0, Hashed: signing}, true), revokeSub), ssig, Text)
	add("subkey is revoked by another key", join(good, k.Bind(sub, Sig{Created: T0, Hashed: signing}, true), other.Sign(Sig{Type: 0x28, Created: T0 + Day}, k.Hashed(), sub.Hashed())), ssig, Text)
	add("revoked subkey with a newer binding", join(good, k.Bind(sub, Sig{Created: T0, Hashed: signing}, true), revokeSub, k.Bind(sub, Sig{Created: T0 + 2*Day, Hashed: signing}, true)[len(Packet(TagSubkey, sub.Body())):]), ssig, Text)
	add("subkey is older than the key", join(good, k.Bind(NewKey("subkey", T0-Day), Sig{Created: T0, Hashed: signing}, true)), NewKey("subkey", T0-Day).Sign(Sig{Created: when}, Text), Text)
	add("binding is newer than the signature", join(good, k.Bind(sub, Sig{Created: when + Day, Hashed: signing}, true)), ssig, Text)
	add("signature of the primary key beside a revoked subkey", join(good, k.Bind(sub, Sig{Created: T0, Hashed: signing}, true), revokeSub), sig, Text)
	add("subkey in the place of a primary key", sub.Block("Sub <sub@example.test>", 3), ssig, Text)
	add("data signed by an encryption subkey as the primary", join(good, k.Bind(sub, Sig{Created: T0, Hashed: []Sub{Flags(12)}}, false)), join(ssig, sig), Text)

	// the signature
	s := func(name string, x Sig) { add(name, good, k.Sign(x, Text), Text) }
	s("signature is older than the key", Sig{Created: T0 - Day})
	s("signature is one second older than the key", Sig{Created: T0 - 1})
	s("signature has no time", Sig{NoTime: true})
	s("signature has expired", Sig{Created: when, Hashed: []Sub{{Type: SubExpires, Data: U32(Day)}}})
	s("signature expires late", Sig{Created: when, Hashed: []Sub{{Type: SubExpires, Data: U32(0x90000000)}}})
	s("signature never expires", Sig{Created: when, Hashed: []Sub{{Type: SubExpires, Data: U32(0)}}})
	s("expiry is not hashed", Sig{Created: when, Unhashed: []Sub{{Type: SubExpires, Data: U32(Day)}}})
	s("time is not hashed", Sig{NoTime: true, Unhashed: []Sub{{Type: SubCreated, Data: U32(when)}}})
	s("signature with an unknown critical subpacket", Sig{Created: when, Hashed: []Sub{{Type: 100, Critical: true, Data: []byte{1}}}})
	s("signature with an unknown critical subpacket that is not hashed", Sig{Created: when, Unhashed: []Sub{{Type: 100, Critical: true, Data: []byte{1}}}})
	s("signature with an unknown subpacket", Sig{Created: when, Hashed: []Sub{{Type: 100, Data: []byte{1}}}})
	for _, t := range []byte{4, 5, 6, 7, 9, 10, 11, 12, 16, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 38, 39} {
		s("critical subpacket "+itoa(int(t)), Sig{Created: when, Hashed: []Sub{{Type: t, Critical: true, Data: criticalData(k, t)}}})
	}
	notation := func(name, value string) []byte {
		return join([]byte{0x80, 0, 0, 0, 0, byte(len(name)), 0, byte(len(value))}, []byte(name+value))
	}
	s("notation", Sig{Created: when, Hashed: []Sub{{Type: SubNotation, Data: notation("a@example.test", "x y%\n")}}})
	s("critical notation", Sig{Created: when, Hashed: []Sub{{Type: SubNotation, Critical: true, Data: notation("a@example.test", "x")}}})
	s("critical notation preferred-email-encoding", Sig{Created: when, Hashed: []Sub{{Type: SubNotation, Critical: true, Data: notation("preferred-email-encoding@pgp.com", "pgpmime")}}})
	s("critical notation pka-address", Sig{Created: when, Hashed: []Sub{{Type: SubNotation, Critical: true, Data: notation("pka-address@gnupg.org", "x")}}})
	s("notation that is too short", Sig{Created: when, Hashed: []Sub{{Type: SubNotation, Data: []byte{0x80, 0, 0, 0, 0, 200, 0, 3, 'a'}}}})
	s("signer", Sig{Created: when, Hashed: []Sub{{Type: SubSigner, Data: []byte("a b%\n<x@example.test>")}}})
	s("signer is another address", Sig{Created: when, Hashed: []Sub{{Type: SubSigner, Data: []byte("other@example.test")}}})
	s("policy", Sig{Created: when, Hashed: []Sub{{Type: SubPolicy, Data: []byte("http://example.test/a b")}}})
	s("no issuer", Sig{Created: when, NoIssuer: true})
	s("issuer only by its ID", Sig{Created: when, NoIssuer: true, Unhashed: []Sub{{Type: SubIssuer, Data: k.ID()}}})
	s("issuer only by its hashed ID", Sig{Created: when, NoIssuer: true, Hashed: []Sub{{Type: SubIssuer, Data: k.ID()}}})
	s("issuer only by its fingerprint", Sig{Created: when, NoIssuer: true, Hashed: []Sub{{Type: SubFingerprint, Data: join([]byte{4}, k.Fingerprint())}}})
	s("issuer only by its fingerprint that is not hashed", Sig{Created: when, NoIssuer: true, Unhashed: []Sub{{Type: SubFingerprint, Data: join([]byte{4}, k.Fingerprint())}}})
	s("issuer ID 0", Sig{Created: when, NoIssuer: true, Unhashed: []Sub{{Type: SubIssuer, Data: make([]byte, 8)}}})
	s("fingerprint of another key", Sig{Created: when, NoIssuer: true, Hashed: []Sub{{Type: SubFingerprint, Data: join([]byte{4}, other.Fingerprint())}}, Unhashed: []Sub{{Type: SubIssuer, Data: k.ID()}}})
	s("ID of another key", Sig{Created: when, NoIssuer: true, Hashed: []Sub{{Type: SubFingerprint, Data: join([]byte{4}, k.Fingerprint())}}, Unhashed: []Sub{{Type: SubIssuer, Data: other.ID()}}})
	for _, h := range []crypto.Hash{crypto.MD5, crypto.SHA1, crypto.RIPEMD160, crypto.SHA224, crypto.SHA256, crypto.SHA384} {
		s("hash "+h.String(), Sig{Created: when, Hash: h})
	}
	for _, t := range []byte{1, 2, 3, 0x10, 0x13, 0x18, 0x1f, 0x20, 0x40, 0x50, 0x60} {
		s("signature of the type "+itoa(int(t)), Sig{Type: t, Created: when})
	}
	s("signature of version 5", Sig{Version: 5, Created: when})
	s("signature of version 6", Sig{Version: 6, Created: when})
	s("signature of version 3 with the form of 4", Sig{Version: 3, Created: when})
	v3body := join([]byte{0}, U32(when))
	add("signature of version 3", good, k.version3(v3body, Text), Text)
	new27 := NewKey("new", T0)
	new27.New = true
	add("Ed25519 of RFC 9580", new27.Block(uid, 3), new27.Sign(Sig{Created: when}, Text), Text)
	add("text signature with carriage returns", good, k.Sign(Sig{Type: 1, Created: when}, []byte("a\r\nb\r\n")), []byte("a\nb\n"))
	add("text signature with other ends of lines", good, k.Sign(Sig{Type: 1, Created: when}, []byte("a \t\r\nb\r\n")), []byte("a \t\nb\r\n"))
	add("text signature on a carriage return", good, k.Sign(Sig{Type: 1, Created: when}, []byte("a\r\nb")), []byte("a\rb"))
	add("text signature on two carriage returns", good, k.Sign(Sig{Type: 1, Created: when}, []byte("a\r\r\nb")), []byte("a\r\r\nb"))
	add("text signature on a last carriage return", good, k.Sign(Sig{Type: 1, Created: when}, []byte("a\r")), []byte("a\r"))
	add("text signature without a last newline", good, k.Sign(Sig{Type: 1, Created: when}, []byte("a\r\nb")), []byte("a\nb"))

	// several signatures
	osig := other.Sign(Sig{Created: when}, Text)
	bad := k.Sign(Sig{Created: when, Damage: true}, Text)
	exp := k.Sign(Sig{Created: when, Hashed: []Sub{{Type: SubExpires, Data: U32(Day)}}}, Text)
	add("good and no key", good, join(sig, osig), Text)
	add("no key and good", good, join(osig, sig), Text)
	add("good and bad", good, join(sig, bad), Text)
	add("bad and good", good, join(bad, sig), Text)
	add("bad and no key", good, join(bad, osig), Text)
	add("no key and bad", good, join(osig, bad), Text)
	add("good and expired", good, join(sig, exp), Text)
	add("expired and good", good, join(exp, sig), Text)
	add("expired and no key", good, join(exp, osig), Text)
	add("the same twice", good, join(sig, sig), Text)
	add("good and text", good, join(sig, k.Sign(Sig{Type: 1, Created: when}, []byte("hello\r\nworld\r\n"))), Text)
	add("text and good", good, join(k.Sign(Sig{Type: 1, Created: when}, []byte("hello\r\nworld\r\n")), sig), Text)
	add("good and MD5", good, join(sig, k.Sign(Sig{Created: when, Hash: crypto.MD5}, Text)), Text)
	add("two hashes", good, join(sig, k.Sign(Sig{Created: when, Hash: crypto.SHA256}, Text)), Text)
	add("good and version 6", good, join(sig, k.Sign(Sig{Version: 6, Created: when}, Text)), Text)
	add("version 6 and good", good, join(k.Sign(Sig{Version: 6, Created: when}, Text), sig), Text)

	// what else a detached signature can hold
	add("marker and good", good, join(Packet(TagMarker, []byte("PGP")), sig), Text)
	add("good and marker", good, join(sig, Packet(TagMarker, []byte("PGP"))), Text)
	add("key and good", good, join(k.Public(), sig), Text)
	add("good and key", good, join(sig, k.Public()), Text)
	add("good and user ID", good, join(sig, Packet(TagUserID, []byte("x"))), Text)
	add("good and unknown packet", good, join(sig, Packet(60, []byte("x"))), Text)
	add("unknown packet and good", good, join(Packet(60, []byte("x")), sig), Text)
	add("good and garbage", good, join(sig, []byte("garbage")), Text)
	add("good and a cut packet", good, join(sig, sig[:40]), Text)
	add("cut signature", good, sig[:len(sig)-1], Text)
	add("old form of the header", good, OldPacket(TagSignature, k.Body4(Sig{Created: when}, Text)), Text)
	add("more bytes in the signature", good, Packet(TagSignature, k.Body4(Sig{Created: when}, Text), []byte{0, 0}), Text)
	add("signature that holds a message", good, join(k.OnePass(0, crypto.SHA512, 1), Literal('b', "", 0, Text), sig), Text)

	// messages in one file
	lit := Literal('b', "name", when, Text)
	one := k.OnePass(0, crypto.SHA512, 1)
	add("message", good, join(one, lit, sig), nil)
	add("message in the old order", good, join(sig, lit), nil)
	add("message in the old order of two", good, join(sig, osig, lit), nil)
	elgamal := join(osig)
	elgamal[4], elgamal[len(elgamal)-34] = 20, 9
	add("message in the old order and a cut signature of Elgamal", good, join(sig, elgamal, lit), nil)
	add("message with changed data", good, join(one, Literal('b', "", 0, []byte("x")), sig), nil)
	add("message without the first packet", good, join(lit, sig), nil)
	add("message without a signature", good, join(one, lit), nil)
	add("only data", good, lit, nil)
	add("message with two data packets", good, join(one, lit, lit, sig), nil)
	add("message and more data", good, join(one, lit, sig, lit), nil)
	add("data and message", good, join(lit, one, lit, sig), nil)
	add("two messages", good, join(one, lit, sig, one, lit, sig), nil)
	add("message with a hash that does not fit", good, join(k.OnePass(0, crypto.SHA256, 1), lit, sig), nil)
	add("message with a type that does not fit", good, join(k.OnePass(1, crypto.SHA512, 1), lit, sig), nil)
	add("message with two signatures", good, join(k.OnePass(0, crypto.SHA512, 0), one, lit, sig, sig), nil)
	add("message with a signature too much", good, join(one, lit, sig, sig), nil)
	add("message with a signature too few", good, join(k.OnePass(0, crypto.SHA512, 0), one, lit, sig), nil)
	add("message with the ID of another key", good, join(other.OnePass(0, crypto.SHA512, 1), lit, sig), nil)
	add("message with one good signature and one of no key", good, join(k.OnePass(0, crypto.SHA512, 0), other.OnePass(0, crypto.SHA512, 1), lit, osig, sig), nil)
	add("nested message", good, join(k.OnePass(0, crypto.SHA512, 0), Packet(TagData, []byte{0}, one, lit, sig), sig), nil)
	add("message in a packet that is not compressed", good, Packet(TagData, []byte{0}, one, lit, sig), nil)
	add("message in packets of the compression 0", good, Packet(TagData, []byte{0}, Packet(TagData, []byte{0}, one, lit, sig)), nil)
	add("message with an unknown compression", good, Packet(TagData, []byte{9}, one, lit, sig), nil)
	add("message and garbage", good, join(one, lit, sig, []byte("garbage")), nil)
	add("cut message", good, join(one, lit, sig)[:len(one)+len(lit)+20], nil)
	add("cut data", good, join(one, lit)[:len(one)+len(lit)-3], nil)
	add("message in text", good, join(k.OnePass(1, crypto.SHA512, 1), Literal('t', "", 0, []byte("a\nb\n")), k.Sign(Sig{Type: 1, Created: when}, []byte("a\r\nb\r\n"))), nil)
	add("message with data in parts", good, join(one, []byte{0xc0 | TagLiteral, 0xe0 + 3}, []byte{'b', 0, 0, 0, 0, 0, 'h', 'e', byte(len(Text) - 2)}, Text[2:], sig), nil)
	add("message with a signature in parts", good, join(one, lit, []byte{0xc0 | TagSignature, 0xe0 + 4}, k.Body4(Sig{Created: when}, Text)[:16], Length(len(k.Body4(Sig{Created: when}, Text))-16), k.Body4(Sig{Created: when}, Text)[16:]), nil)
	add("signature alone", good, sig, nil)
	add("encrypted message", good, Packet(18, []byte{1}, make([]byte, 40)), nil)
	add("key in place of a message", good, good, nil)

	// the armor
	arm := func(b []byte) []byte { return []byte(Armor("PGP SIGNATURE", b)) }
	rep := func(b []byte, old, new string) []byte { return []byte(strings.Replace(string(b), old, new, 1)) }
	a := arm(sig)
	add("armor", good, a, Text)
	add("armor with carriage returns", good, []byte(strings.ReplaceAll(string(a), "\n", "\r\n")), Text)
	add("armor with text before", good, join([]byte("text\nmore\n"), a), Text)
	add("armor with text after", good, join(a, []byte("text\n")), Text)
	add("armor with headers", good, rep(a, "\n\n", "\nVersion: x\nComment: y\n\n"), Text)
	add("armor with more on its first line", good, rep(a, "SIGNATURE-----\n\n", "SIGNATURE-----\x00x\n\n"), Text)
	add("armor with two colons in a header", good, rep(a, "\n\n", "\nComment:: x\n\n"), Text)
	add("armor with a bad header", good, rep(a, "\n\n", "\nno header\n\n"), Text)
	add("armor without an empty line", good, rep(a, "\n\n", "\n"), Text)
	add("armor without a checksum", good, []byte(string(a[:bytes.LastIndex(a, []byte("\n="))+1])+"-----END PGP SIGNATURE-----\n"), Text)
	add("armor with a bad checksum", good, rep(a, "\n=", "\n=AAAA\n="), Text)
	badSum := append([]byte(nil), a...)
	copy(badSum[bytes.LastIndex(a, []byte("\n="))+2:], "AAAA")
	add("armor with another checksum", good, badSum, Text)
	at := bytes.LastIndex(a, []byte("\n=")) + 4
	add("armor with a carriage return in the checksum", good, join(a[:at], []byte("\r"), a[at:]), Text)
	add("armor without an end", good, a[:bytes.LastIndex(a, []byte("-----END"))], Text)
	add("armor that is cut", good, a[:100], Text)
	add("armor with an empty line inside", good, []byte(string(a[:120])+"\n\n"+string(a[120:])), Text)
	add("armor with a bad character", good, []byte(string(a[:120])+"*"+string(a[120:])), Text)
	add("armor of the kind message", good, []byte(Armor("PGP MESSAGE", sig)), Text)
	add("armor of the kind public key", good, []byte(Armor("PGP PUBLIC KEY BLOCK", sig)), Text)
	add("armor of an unknown kind", good, []byte(Armor("PGP FOO", sig)), Text)
	add("armor in two blocks", good, join(a, arm(osig)), Text)
	add("armor in two blocks, bad first", good, join(arm(bad), a), Text)
	add("armor with spaces at the ends", good, []byte(strings.ReplaceAll(string(a), "\n", " \t\n")), Text)
	add("armor that starts after a space", good, join([]byte(" "), a), Text)
	add("message in armor", good, []byte(Armor("PGP MESSAGE", join(one, lit, sig))), nil)
	add("keyring in armor", []byte(Armor("PGP PUBLIC KEY BLOCK", good)), sig, Text)

	// cleartext messages
	c := k.Cleartext("hello\n- dash\n-----x\nFrom me\ntrailing \t\n\nend\n", Sig{Created: when})
	cs := func(name, text string) { add(name, good, []byte(text), nil) }
	cs("cleartext", c)
	cs("cleartext with carriage returns", strings.ReplaceAll(c, "\n", "\r\n"))
	cs("cleartext with changed text", strings.Replace(c, "hello", "hallo", 1))
	cs("cleartext with other white space at an end", strings.Replace(c, "hello", "hello  \t", 1))
	cs("cleartext with white space at a start", strings.Replace(c, "hello", " hello", 1))
	cs("cleartext with a line less", strings.Replace(c, "\n\nend", "\nend", 1))
	cs("cleartext with a line more", strings.Replace(c, "end\n", "end\n\n", 1))
	cs("cleartext with text before", "evil text\n"+c)
	cs("cleartext with text after", c+"evil text\n")
	cs("cleartext with text in the headers", strings.Replace(c, "\n\n", "\nevil text\n\n", 1))
	cs("cleartext with an unknown header", strings.Replace(c, "\n\n", "\nComment: evil text\n\n", 1))
	cs("cleartext without a header", strings.Replace(c, "Hash: SHA512\n", "", 1))
	cs("cleartext with the header of another hash", strings.Replace(c, "SHA512", "SHA256", 1))
	cs("cleartext with two hashes", strings.Replace(c, "SHA512", "SHA256, SHA512", 1))
	cs("cleartext with two lines of hashes", strings.Replace(c, "Hash: SHA512", "Hash: SHA256\nHash: SHA512", 1))
	cs("cleartext with an unknown hash", strings.Replace(c, "SHA512", "FOO", 1))
	cs("cleartext with the hash MD5", strings.Replace(c, "SHA512", "MD5", 1))
	cs("cleartext without the empty line", strings.Replace(c, "\n\n", "\n", 1))
	cs("cleartext with a line of spaces for the empty line", strings.Replace(c, "\n\n", "\n \t\n", 1))
	cs("cleartext with text on the line of the start", strings.Replace(c, "MESSAGE-----\n", "MESSAGE----- evil\n", 1))
	cs("cleartext with a line that needs an escape", strings.Replace(c, "- -----x", "-----x", 1))
	cs("cleartext with a line that starts with a dash", strings.Replace(c, "- - dash", "- dash", 1))
	cs("cleartext with an escape too much", strings.Replace(c, "hello", "- hello", 1))
	cs("cleartext with text before the armor of the signature", strings.Replace(c, "-----BEGIN PGP SIGNATURE", "x\n-----BEGIN PGP SIGNATURE", 1))
	cs("cleartext with a carriage return in a header", strings.Replace(c, "Hash: ", "Hash: \r ", 1))
	cs("cleartext with text in the armor of the signature", strings.Replace(c, "PGP SIGNATURE-----\n\n", "PGP SIGNATURE-----\nComment: x\n\n", 1))
	cs("two cleartext messages", c+c)
	cs("two cleartext messages, bad second", c+strings.Replace(c, "hello", "hallo", 1))
	cs("two cleartext messages, bad first", strings.Replace(c, "hello", "hallo", 1)+c)
	cs("two cleartext messages with text between", c+"evil text\n"+c)
	cs("cleartext in a cleartext", strings.Replace(c, "hello\n", "hello\n"+c, 1))
	cs("cleartext without a signature", c[:strings.Index(c, "-----BEGIN PGP SIGNATURE")])
	cs("cleartext that is cut in the text", c[:80])
	cs("cleartext that is cut in the signature", c[:len(c)-90])
	cs("cleartext with a signature of the type 0", strings.Replace(c, c[strings.Index(c, "-----BEGIN PGP SIGNATURE"):], string(arm(k.Sign(Sig{Created: when}, []byte("hello\r\n- dash\r\n-----x\r\nFrom me\r\ntrailing\r\n\r\nend")))), 1))
	cs("cleartext with a key in place of a signature", strings.Replace(c, c[strings.Index(c, "-----BEGIN PGP SIGNATURE"):], Armor("PGP PUBLIC KEY BLOCK", good), 1))
	cs("cleartext with a message in place of a signature", strings.Replace(c, c[strings.Index(c, "-----BEGIN PGP SIGNATURE"):], Armor("PGP MESSAGE", join(one, lit, sig)), 1))
	cs("cleartext with more on its first line and a message", strings.Replace(c, "MESSAGE-----\nHash", "MESSAGE-----\x00Hash", 1)[:strings.Index(c, "-----BEGIN PGP SIGNATURE")]+Armor("PGP MESSAGE", join(one, lit, sig)))
	cs("cleartext and a signed message", c+Armor("PGP MESSAGE", join(one, lit, sig)))
	cs("empty cleartext", k.Cleartext("\n", Sig{Created: when}))
	cs("cleartext with a last empty line", k.Cleartext("a\n\n", Sig{Created: when}))
	cs("cleartext with a carriage return in a line", k.Cleartext("a\rb\n", Sig{Created: when}))
	cs("cleartext with a NUL", k.Cleartext("a\x00b\n", Sig{Created: when}))
	cs("cleartext with a form feed at an end", k.Cleartext("a\f\n", Sig{Created: when}))
	cs("cleartext with SHA-1", k.Cleartext("a\n", Sig{Created: when, Hash: crypto.SHA1}))
	cs("cleartext with a long line", k.Cleartext(strings.Repeat("a", 30000)+"\nb\n", Sig{Created: when}))
	add("cleartext with a file of data", good, []byte(c), Text)

	// the keyring
	add("empty keyring", nil, sig, Text)
	add("keyring of garbage", []byte("garbage that is not a keyring"), sig, Text)
	add("keyring that starts with a user ID", join(Packet(TagUserID, []byte("x")), good), sig, Text)
	add("keyring with garbage after the key", join(good, []byte("garbage")), sig, Text)
	add("keyring with garbage before the key", join([]byte{0x99, 0, 1, 4}, good), sig, Text)
	add("keyring with a compressed packet of no length", join(good, []byte{0xa3}, other.Public()), sig, Text)
	add("keyring that is cut", good[:len(good)-5], sig, Text)
	add("keyring that is cut after the key", join(good, other.Public()[:20]), sig, Text)
	add("keyring with an unknown packet", join(k.Public(), Packet(60, []byte("x")), good[len(k.Public()):]), sig, Text)
	for tag := range byte(64) {
		add(fmt.Sprintf("keyring with a packet of the type %d", tag), join(good, Packet(tag, []byte("x"))), sig, Text)
		add(fmt.Sprintf("key and a packet of the type %d", tag), join(k.Public(), Packet(tag, []byte("x")), good[len(k.Public()):]), sig, Text)
		add(fmt.Sprintf("message and a packet of the type %d", tag), good, join(one, lit, sig, Packet(tag, []byte("x"))), nil)
	}
	add("keyring with a key of the version 5 that is cut", join(Packet(TagKey, []byte{5, 0, 0, 0, 1, 22, 0, 0, 0, 7, 3, 0x2b, 0x65, 0x71, 1, 0xc7, 1}), good), sig, Text)
	add("keyring with a marker", join(Packet(TagMarker, []byte("PGP")), good), sig, Text)
	add("keyring with a trust packet", join(k.Public(), OldPacket(12, []byte{0, 0}), good[len(k.Public()):]), sig, Text)
	add("two copies of a key, first without the right", join(k.Block(uid, 1), good), sig, Text)
	add("two copies of a key, second without the right", join(good, k.Block(uid, 1)), sig, Text)
	add("two copies of a key, second revoked", join(good, k.Public(), revoke(T0+Day), good[len(k.Public()):]), sig, Text)
	add("two copies of a key, first revoked", join(k.Public(), revoke(T0+Day), good[len(k.Public()):], good), sig, Text)
	short := k.Public()
	short[len(short)-34]--
	add("two copies of a key, first revoked and with a wrong length in bits", join(short, revoke(T0+Day), good[len(k.Public()):], good), sig, Text)
	add("two copies of a key, first without a signature", join(k.Public(), good), sig, Text)
	add("secret key in the keyring", join(Packet(5, k.Body(), []byte{0}, MPI(k.Private.Seed()), []byte{0, 0}), good[len(k.Public()):]), sig, Text)
	add("key with more bytes", join(Packet(TagKey, k.Body(), []byte{0}), good[len(k.Public()):]), sig, Text)
	add("two keys", join(other.Block(uid, 3), good), sig, Text)
	// which self signature gives the facts of the key
	u2 := "Second <second@example.test>"
	direct := func(s Sig) []byte { s.Type = 0x1f; return k.Sign(s, k.Hashed()) }
	fl := func(created uint32, flags byte, more ...Sub) Sig {
		return Sig{Created: created, Hashed: append([]Sub{Flags(flags)}, more...)}
	}
	ends := func(d uint32) Sub { return Sub{Type: SubKeyExpires, Data: U32(d)} }
	prim := Sub{Type: SubPrimaryUser, Data: []byte{1}}
	add("direct signature takes the right, older", join(k.Public(), direct(fl(T0, 1)), k.User(uid, fl(T0+Day, 3))), sig, Text)
	add("direct signature takes the right, newer", join(k.Public(), direct(fl(T0+Day, 1)), k.User(uid, fl(T0, 3))), sig, Text)
	add("direct signature gives the right, older", join(k.Public(), direct(fl(T0, 3)), k.User(uid, fl(T0+Day, 1))), sig, Text)
	add("direct signature gives the right, newer", join(k.Public(), direct(fl(T0+Day, 3)), k.User(uid, fl(T0, 1))), sig, Text)
	add("direct signature without flags", join(k.Public(), direct(Sig{Created: T0 + Day}), k.User(uid, fl(T0, 1))), sig, Text)
	add("direct signature with an expiry, older", join(k.Public(), direct(fl(T0, 3, ends(Day))), k.User(uid, fl(T0+Day, 3))), sig, Text)
	add("direct signature with an expiry, newer", join(k.Public(), direct(fl(T0+Day, 3, ends(Day))), k.User(uid, fl(T0, 3))), sig, Text)
	add("user ID with an expiry and a direct signature", join(k.Public(), direct(fl(T0+Day, 3)), k.User(uid, fl(T0, 3, ends(Day)))), sig, Text)
	add("user ID with an expiry and an older direct signature", join(k.Public(), direct(fl(T0, 3)), k.User(uid, fl(T0+Day, 3, ends(Day)))), sig, Text)
	add("two direct signatures, last without the right", join(k.Public(), direct(fl(T0, 3)), direct(fl(T0+Day, 1))), sig, Text)
	add("two direct signatures, last older", join(k.Public(), direct(fl(T0+Day, 1)), direct(fl(T0, 3))), sig, Text)
	add("two user IDs, newer without the right", join(k.Public(), k.User(uid, fl(T0, 3)), k.User(u2, fl(T0+Day, 1))), sig, Text)
	add("two user IDs, older without the right", join(k.Public(), k.User(uid, fl(T0, 1)), k.User(u2, fl(T0+Day, 3))), sig, Text)
	add("two user IDs, primary without the right", join(k.Public(), k.User(uid, fl(T0, 1, prim)), k.User(u2, fl(T0+Day, 3))), sig, Text)
	add("two user IDs, only primary has the right", join(k.Public(), k.User(uid, fl(T0, 3, prim)), k.User(u2, fl(T0+Day, 1))), sig, Text)
	add("two user IDs, newer with an expiry", join(k.Public(), k.User(uid, fl(T0, 3)), k.User(u2, fl(T0+Day, 3, ends(Day)))), sig, Text)
	add("two user IDs, older with an expiry", join(k.Public(), k.User(uid, fl(T0, 3, ends(Day))), k.User(u2, fl(T0+Day, 3))), sig, Text)
	add("two user IDs, primary with an expiry", join(k.Public(), k.User(uid, fl(T0, 3, prim, ends(Day))), k.User(u2, fl(T0+Day, 3))), sig, Text)
	add("two user IDs, two primary", join(k.Public(), k.User(uid, fl(T0+Day, 3, prim)), k.User(u2, fl(T0, 3, prim))), sig, Text)
	add("two user IDs of the same time", join(k.Public(), k.User(uid, fl(T0, 3)), k.User(u2, fl(T0, 3))), sig, Text)
	add("two user IDs of the same time, longest first", join(k.Public(), k.User(u2, fl(T0, 3)), k.User(uid, fl(T0, 3))), sig, Text)
	add("two user IDs of the same time and length", join(k.Public(), k.User("b", fl(T0, 3)), k.User("a", fl(T0, 3))), sig, Text)
	add("two primary user IDs of the same time", join(k.Public(), k.User("bb", fl(T0, 3, prim)), k.User("c", fl(T0, 3, prim)), k.User("aa", fl(T0, 3, prim))), sig, Text)
	add("two user IDs of the same time, second without the right", join(k.Public(), k.User(uid, fl(T0, 3)), k.User(u2, fl(T0, 1))), sig, Text)
	add("two user IDs of the same time, first without the right", join(k.Public(), k.User(uid, fl(T0, 1)), k.User(u2, fl(T0, 3))), sig, Text)
	add("two self signatures of the same time, second without the right", join(k.Block(uid, 3), k.Certify(k, uid, Sig{Created: T0, Hashed: []Sub{Flags(1)}})), sig, Text)
	add("two self signatures of the same time, first without the right", join(k.Block(uid, 1), k.Certify(k, uid, Sig{Created: T0, Hashed: []Sub{Flags(3)}})), sig, Text)
	add("newer self signature is bad", join(k.Block(uid, 3), k.Certify(k, uid, Sig{Created: T0 + Day, Hashed: []Sub{Flags(1)}, Damage: true})), sig, Text)
	add("newer self signature has expired", join(k.Block(uid, 1), k.Certify(k, uid, Sig{Created: T0 + Day, Hashed: []Sub{Flags(3), {Type: SubExpires, Data: U32(Day)}}})), sig, Text)
	add("older self signature after one that has expired", join(k.Block(uid, 3), k.Certify(k, uid, Sig{Created: T0 + Day, Hashed: []Sub{Flags(1), {Type: SubExpires, Data: U32(Day)}}})), sig, Text)
	add("newest user ID is revoked and has the right", join(k.Block(uid, 1), k.User(u2, fl(T0+Day, 3)), k.Certify(k, u2, Sig{Type: 0x30, Created: T0 + 2*Day})), sig, Text)
	add("newest user ID has no right and a revocation with a critical subpacket", join(k.Block(uid, 3), k.User(u2, fl(T0+Day, 1)), k.Certify(k, u2, Sig{Type: 0x30, Created: T0 + 2*Day, Hashed: []Sub{{Type: 100, Critical: true}}})), sig, Text)
	add("newest user ID is revoked and has no right", join(k.Block(uid, 3), k.User(u2, fl(T0+Day, 1)), k.Certify(k, u2, Sig{Type: 0x30, Created: T0 + 2*Day})), sig, Text)
	add("user ID with a self signature after its revocation", join(good, k.Certify(k, uid, Sig{Type: 0x30, Created: T0 + Day}), k.Certify(k, uid, fl(T0+2*Day, 3)), k.User(u2, fl(T0, 3))), sig, Text)
	add("user ID with a revocation of the same time", join(good, k.Certify(k, uid, Sig{Type: 0x30, Created: T0}), k.User(u2, fl(T0-0, 3))), sig, Text)
	add("only user ID is revoked, without the right", join(k.Block(uid, 1), k.Certify(k, uid, Sig{Type: 0x30, Created: T0 + Day})), sig, Text)
	add("user ID of no key and one with a signature", join(k.Public(), Packet(TagUserID, []byte("First <first@example.test>")), k.User(uid, fl(T0, 3))), sig, Text)
	for _, t := range []byte{0x10, 0x11, 0x12} {
		add("self signature of the type "+itoa(int(t)), self(Sig{Type: t, Created: T0, Hashed: []Sub{Flags(3)}}), sig, Text)
	}
	add("self signature of the type 0", self(Sig{Type: 0x14, Created: T0, Hashed: []Sub{Flags(3)}}), sig, Text)
	add("two bindings, newer without the right", join(good, k.Bind(sub, Sig{Created: T0, Hashed: signing}, true), k.Bind(sub, Sig{Created: T0 + Day, Hashed: []Sub{Flags(12)}}, true)[len(Packet(TagSubkey, sub.Body())):]), ssig, Text)
	add("two bindings, older without the right", join(good, k.Bind(sub, Sig{Created: T0, Hashed: []Sub{Flags(12)}}, true), k.Bind(sub, Sig{Created: T0 + Day, Hashed: signing}, true)[len(Packet(TagSubkey, sub.Body())):]), ssig, Text)
	add("two bindings, newer without a back signature", join(good, k.Bind(sub, Sig{Created: T0, Hashed: signing}, true), k.Bind(sub, Sig{Created: T0 + Day, Hashed: signing}, false)[len(Packet(TagSubkey, sub.Body())):]), ssig, Text)
	add("two bindings, older without a back signature", join(good, k.Bind(sub, Sig{Created: T0, Hashed: signing}, false), k.Bind(sub, Sig{Created: T0 + Day, Hashed: signing}, true)[len(Packet(TagSubkey, sub.Body())):]), ssig, Text)
	add("two bindings, newer has expired", join(good, k.Bind(sub, Sig{Created: T0, Hashed: signing}, true), k.Bind(sub, Sig{Created: T0 + Day, Hashed: append(signing, Sub{Type: SubExpires, Data: U32(Day)})}, true)[len(Packet(TagSubkey, sub.Body())):]), ssig, Text)
	noHashSub := k.Sign(Sig{Type: 0x28, Created: T0 + Day}, k.Hashed(), sub.Hashed())
	noHashSub[5] = 99
	add("subkey with a revocation with an unknown hash", join(good, k.Bind(sub, Sig{Created: T0, Hashed: signing}, true), noHashSub), ssig, Text)
	add("subkey revoked by MD5", join(good, k.Bind(sub, Sig{Created: T0, Hashed: signing}, true), k.Sign(Sig{Type: 0x28, Created: T0 + Day, Hash: crypto.MD5}, k.Hashed(), sub.Hashed())), ssig, Text)
	add("subkey with its revocation before the binding", join(good, Packet(TagSubkey, sub.Body()), revokeSub, k.Bind(sub, Sig{Created: T0, Hashed: signing}, true)[len(Packet(TagSubkey, sub.Body())):]), ssig, Text)
	add("subkey that expires after its key", join(self(fl(T0, 3, ends(20*Day))), k.Bind(sub, Sig{Created: T0, Hashed: []Sub{Flags(2), ends(30 * Day)}}, true)), ssig, Text)
	add("two back signatures, first is bad", join(good, k.Bind(sub, Sig{Created: T0, Hashed: []Sub{Flags(2), {Type: SubEmbedded, Data: badBack}, {Type: SubEmbedded, Data: goodBack}}}, false)), ssig, Text)
	add("subkey is a copy of the primary key", join(good, k.Bind(k, Sig{Created: T0, Hashed: signing}, true)), sig, Text)
	add("subkey is a copy of the primary key that only certifies", join(k.Block(uid, 1), k.Bind(k, Sig{Created: T0, Hashed: signing}, true)), sig, Text)
	add("subkey of two keys", join(other.Block("Other <other@example.test>", 3), other.Bind(sub, Sig{Created: T0, Hashed: signing}, true), good, k.Bind(sub, Sig{Created: T0, Hashed: signing}, true)), ssig, Text)
	add("subkey that another key claims without a back signature", join(other.Block("Other <other@example.test>", 3), other.Bind(sub, Sig{Created: T0, Hashed: signing}, false), good, k.Bind(sub, Sig{Created: T0, Hashed: signing}, true)), ssig, Text)
	future := NewKey("future", 4000000000)
	add("key and signature of the future", future.Block(uid, 3), future.Sign(Sig{Created: 4000000000}, Text), Text)
	add("self signature of the future takes the right", join(good, k.Certify(k, uid, fl(4000000000, 1))), sig, Text)
	add("revocation of the future", join(k.Public(), revoke(4000000000), good[len(k.Public()):]), sig, Text)
	add("text signature first and data", good, join(k.Sign(Sig{Type: 1, Created: when}, []byte("hello\r\nworld\r\n")), lit), nil)
	add("text signature of raw text first and data", good, join(k.Sign(Sig{Type: 1, Created: when}, Text), lit), nil)
	add("binary and text signature first and data", good, join(sig, k.Sign(Sig{Type: 1, Created: when}, Text), lit), nil)
	add("text message", good, join(k.OnePass(1, crypto.SHA512, 1), Literal('t', "", 0, []byte("a\r\nb\r\n")), k.Sign(Sig{Type: 1, Created: when}, []byte("a\r\nb\r\n"))), nil)
	add("issuer only by its ID and no right", k.Block(uid, 1), k.Sign(Sig{Created: when, NoIssuer: true, Unhashed: []Sub{{Type: SubIssuer, Data: k.ID()}}}, Text), Text)
	add("one packet for the first of two signatures", good, join(k.OnePass(0, crypto.SHA512, 1), one, lit, sig, sig), nil)
	add("message with a marker before the signature", good, join(one, lit, Packet(TagMarker, []byte("PGP")), sig), nil)
	add("message with a marker before the data", good, join(one, Packet(TagMarker, []byte("PGP")), lit, sig), nil)
	add("message with an unknown packet", good, join(one, lit, Packet(60, []byte("x")), sig), nil)
	add("message with a user ID before the signature", good, join(one, lit, Packet(TagUserID, []byte("x")), sig), nil)
	add("message with a key before the signature", good, join(one, lit, k.Public(), sig), nil)
	add("message with a trust packet", good, join(one, lit, OldPacket(12, []byte{0, 0}), sig), nil)
	add("signature with the bits of the hash wrong", good, Packet(TagSignature, wrongBits(k.Body4(Sig{Created: when}, Text))), Text)
	add("two times of the signature", good, k.Sign(Sig{Created: when, Hashed: []Sub{{Type: SubCreated, Data: U32(when + Day)}}}, Text), Text)
	add("two expiries of the signature", good, k.Sign(Sig{Created: when, Hashed: []Sub{{Type: SubExpires, Data: U32(0)}, {Type: SubExpires, Data: U32(Day)}}}, Text), Text)
	add("two expiries of the signature, first ends", good, k.Sign(Sig{Created: when, Hashed: []Sub{{Type: SubExpires, Data: U32(Day)}, {Type: SubExpires, Data: U32(0)}}}, Text), Text)
	add("two flags of the key, first signs", self(Sig{Created: T0, Hashed: []Sub{Flags(3), Flags(1)}}), sig, Text)
	add("two flags of the key, second signs", self(Sig{Created: T0, Hashed: []Sub{Flags(1), Flags(3)}}), sig, Text)
	add("two expiries of the key", self(Sig{Created: T0, Hashed: []Sub{Flags(3), ends(0), ends(Day)}}), sig, Text)
	add("two expiries of the key, first ends", self(Sig{Created: T0, Hashed: []Sub{Flags(3), ends(Day), ends(0)}}), sig, Text)
	add("empty flags", self(Sig{Created: T0, Hashed: []Sub{{Type: SubFlags}}}), sig, Text)
	add("subpacket that is too long", good, k.Sign(Sig{Created: when, Hashed: []Sub{{Type: 200, Data: nil}}, Unhashed: []Sub{{Type: 100, Data: []byte{1}}}}, Text), Text)
	add("two notations and a policy", good, k.Sign(Sig{Created: when, Hashed: []Sub{{Type: SubNotation, Data: notation("a@x", "1")}, {Type: SubPolicy, Data: []byte("p")}, {Type: SubNotation, Data: notation("b@x", strings.Repeat("y", 200))}}}, Text), Text)
	add("notation that is not text", good, k.Sign(Sig{Created: when, Hashed: []Sub{{Type: SubNotation, Data: []byte{0, 0, 0, 0, 0, 1, 0, 2, 'a', 0, 255}}}}, Text), Text)
	add("notation that is not hashed", good, k.Sign(Sig{Created: when, Unhashed: []Sub{{Type: SubNotation, Data: notation("a@x", "1")}, {Type: SubPolicy, Data: []byte("p")}}}, Text), Text)
	add("signer that is not hashed", good, k.Sign(Sig{Created: when, Unhashed: []Sub{{Type: SubSigner, Data: []byte("a@example.test")}}}, Text), Text)
	cs("cleartext with CR CR LF", strings.ReplaceAll(c, "\n", "\r\r\n"))
	cs("cleartext of raw spaces in the hash line", strings.Replace(c, "Hash: SHA512", "Hash:   SHA512  ", 1))
	cs("cleartext with a hash in lower case", strings.Replace(c, "SHA512", "sha512", 1))
	cs("cleartext with the hash name in lower case", strings.Replace(c, "Hash:", "hash:", 1))
	cs("cleartext with an empty hash", strings.Replace(c, "SHA512", "", 1))
	cs("cleartext with a comma", strings.Replace(c, "SHA512", "SHA512,", 1))
	cs("cleartext and the header of the end", strings.Replace(c, "-----END PGP SIGNATURE-----\n", "", 1))
	cs("cleartext and a text block", strings.Replace(c, "-----BEGIN PGP SIGNATURE", "-----BEGIN PGP FOO", 1))
	cs("cleartext after another block", string(arm(sig))+c)
	cs("signature block after a cleartext", c+string(arm(sig)))
	cs("cleartext with two signature blocks", c+c[strings.Index(c, "-----BEGIN PGP SIGNATURE"):])
	cs("cleartext with two signature blocks and text", c+"text\n"+c[strings.Index(c, "-----BEGIN PGP SIGNATURE"):])
	return cases
}

// wrongBits returns the signature b with other bits of the hash before the
// numbers.
func wrongBits(b []byte) []byte {
	b = append([]byte(nil), b...)
	n := 6 + int(b[4])<<8 + int(b[5])
	n += 2 + int(b[n])<<8 + int(b[n+1])
	b[n] ^= 1
	return b
}

// criticalData returns the content of a subpacket of the type t that its
// type allows.
func criticalData(k *Key, t byte) []byte {
	switch t {
	case 16:
		return k.ID()
	case 9:
		return U32(0)
	case 20:
		return append([]byte{0x80, 0, 0, 0, 0, 1, 0, 1}, "ab"...)
	case 33, 35:
		return append([]byte{4}, k.Fingerprint()...)
	case 32:
		return k.Body4(Sig{Type: 0x19, Created: T0}, k.Hashed())
	}
	return []byte{1}
}

// itoa returns the number n, which is not negative.
func itoa(n int) string {
	const digits = "0123456789"
	if n < 10 {
		return digits[n : n+1]
	}
	return itoa(n/10) + digits[n%10:n%10+1]
}

// version3 returns a signature of the version 3 with the hashed bytes head.
func (k *Key) version3(head, data []byte) []byte {
	h := crypto.SHA512.New()
	h.Write(data)
	h.Write(head)
	sum := h.Sum(nil)
	return Packet(TagSignature, []byte{3, 5}, head, k.ID(), []byte{k.Algorithm(), 10, sum[0], sum[1]}, k.signMPIs(sum))
}
