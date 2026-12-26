# D117. gpgv has a small reader of OpenPGP of its own

Status: Decided.

The maintainer decided this on 2026-12-27.

The applet `gpgv` (W290) needs a reader of packets, of armor and of keyrings, and
a check of signatures. Three bases were possible:

1. `golang.org/x/crypto/openpgp`. It is frozen, and its authors tell people not
   to use it. It is out.
2. `github.com/ProtonMail/go-crypto` 1.5.2, under the BSD license.
3. A small reader in hail, on the cryptography of Go and on RIPEMD-160 of
   `golang.org/x/crypto`, a module that hail has already.

hail takes the third one. It is the package `applets/internal/pgp`. The applet
itself decides which key counts.

| | go-crypto | the reader of hail |
| --- | --- | --- |
| A small program with the code that checks a signature | 4.28 MB | 2.72 MB, without the reader itself |
| Modules | go-crypto and `github.com/cloudflare/circl` | none that is new |
| Brainpool, secp256k1 and Ed448 | yes | no |
| Keybox, the format of `trustedkeys.kbx` | no | yes |
| The facts for `--status-fd` | some of them | all of them |
| Code to write in hail | the rules of gpgv, a keybox, the messages | the same, and the packets and the armor |

- **What is trusted.** go-crypto and gpgv 2.4.9 both got 293 files with a
  detached signature, most of them hostile. In 37 of them go-crypto took a
  signature as good, and gpgv ended with a fault or gave no `GOODSIG`. go-crypto
  has rules of its own for the flags and the expiry of a key, for the back
  signature of a subkey and for more than one signature in a file. They can be
  right for other callers. hail promises the answers of gpgv, so the applet
  needs its own rules in any case.
- **The modules are there anyway.** On 2026-12-27 the maintainer accepted go-git
  for the applet `git` (W295), and go-git v6 brings go-crypto and circl into
  hail. So a full build by Go would pay almost nothing for them, and the size and
  the number of modules are no longer reasons there. The builds by TinyGo and
  for a browser leave `git` out. They have `gpgv`, so they would still pay. The
  first reason for the reader of hail is what is trusted, and that stays.
- **Hostile data.** The reader of hail stops at the first fault. It has no code
  for secret keys, for encryption or for making a signature.
- **What is lost.** A keyring with a key on a Brainpool curve or an Ed448 key
  still works for its other keys. A signature by such a key gives an error, and
  never a wrong answer.
- **The cost of another answer.** `Key.Verify` is the only function that checks a
  signature, and `Key.material` the only one that reads the numbers of a key. To
  add Brainpool or Ed448 from another module, change these two.

`applets/gpgv/reference_test.go` compares the applet with gpgv on each hostile
file, and `random_test.go` does it on random changes of good files. Both check
that hail never says that a signature is good where gpgv does not. There are two
exceptions. The algorithm Ed25519 of RFC 9580 has the number 27, and GnuPG 2.4 does
not know it. hail takes it. And the package `compress/bzip2` of Go takes some data
that libbz2 refuses. The signature covers the text that comes out, so nobody gains
trust from this.

The maintainer also decided that a good signature by a revoked or an expired key ends
with the status 0, as in gpgv. The lines of `--status-fd` say `REVKEYSIG` or
`EXPKEYSIG`, and a caller that cares reads them.
