//go:build !tinygo && !js

package applet

import (
	"crypto/x509"
	"io/fs"
	"runtime"
	"strings"
	"sync"

	"golang.org/x/crypto/x509roots/fallback/bundle"
)

// rootFiles names the files where systems keep the authorities that they
// trust, as crypto/x509 lists them. The first one with a certificate counts.
var rootFiles = [...]string{
	"/etc/ssl/certs/ca-certificates.crt",                // Debian, Arch Linux, Gentoo
	"/etc/pki/tls/certs/ca-bundle.crt",                  // Fedora
	"/etc/ssl/ca-bundle.pem",                            // openSUSE
	"/etc/pki/tls/cacert.pem",                           // OpenELEC
	"/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem", // RHEL
	"/usr/local/etc/ssl/cert.pem",                       // FreeBSD
	"/etc/ssl/cert.pem",                                 // Alpine Linux, OpenBSD
	"/usr/local/share/certs/ca-root-nss.crt",            // DragonFly BSD
	"/etc/openssl/certs/ca-certificates.crt",            // NetBSD
}

// rootDirs names the folders where systems keep an authority in each file.
// Every one of them counts, because a user can add a file to one of them.
var rootDirs = [...]string{
	"/etc/ssl/certs",                  // SUSE, FreeBSD
	"/etc/pki/tls/certs",              // Fedora
	"/usr/local/share/certs",          // FreeBSD
	"/etc/openssl/certs",              // NetBSD
	"/system/etc/security/cacerts",    // Android
	"/data/misc/keychain/certs-added", // Android, those of the user
}

// roots returns the authorities that a server must lead to (D83). It returns
// nil for those that Windows and macOS check themselves.
//
// SSL_CERT_FILE names a file of PEM, and SSL_CERT_DIR a list of folders of
// them, as for OpenSSL. One of them alone takes the place of the authorities
// of the system. A file that cannot be read gives no authority, and never
// those of hail, because the user chose whom to trust.
//
// Each connection reads the files again through the file system of the
// invocation. So a shell that runs for days uses the list that the last
// update of the system brought. The package crypto/x509 reads the files and
// the two variables once for the life of the process.
func (inv *Invocation) roots() *x509.CertPool {
	pool := &rootPool{CertPool: x509.NewCertPool(), seen: make(map[string]bool)}
	file, dirs := inv.Env.Get("SSL_CERT_FILE"), inv.Env.Get("SSL_CERT_DIR")
	if file != "" || dirs != "" {
		sep := ":"
		if runtime.GOOS == "windows" {
			sep = ";"
		}
		if file != "" {
			inv.addRoots(pool, file)
		}
		for dir := range strings.SplitSeq(dirs, sep) {
			if dir != "" {
				inv.addRootDir(pool, dir)
			}
		}
		return pool.CertPool
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return nil
	}
	for _, p := range rootFiles {
		if inv.addRoots(pool, p) {
			break
		}
	}
	for _, dir := range rootDirs {
		inv.addRootDir(pool, dir)
	}
	if pool.Equal(x509.NewCertPool()) {
		// A bare system, such as a new container.
		return builtInRoots()
	}
	return pool.CertPool
}

// rootPool is a pool of authorities, with the text of each file that is in it.
// A folder of authorities often holds each file under two names, the second a
// link named by a hash for OpenSSL, and a second parse takes time.
type rootPool struct {
	*x509.CertPool
	seen map[string]bool
}

// addRoots adds the certificates of the file p to pool, and reports whether
// the file holds one. A file that is not there holds none.
func (inv *Invocation) addRoots(pool *rootPool, p string) bool {
	fsys, name, err := inv.Resolve(p)
	if err != nil {
		return false
	}
	// A pipe or a device can hold the read without end.
	if fi, err := fs.Stat(fsys, name); err != nil || !fi.Mode().IsRegular() {
		return false
	}
	buf, err := fs.ReadFile(fsys, name)
	if err != nil {
		return false
	}
	ok, seen := pool.seen[string(buf)]
	if !seen {
		ok = pool.AppendCertsFromPEM(buf)
		pool.seen[string(buf)] = ok
	}
	return ok
}

// addRootDir adds the certificates of each file of the folder dir to pool.
func (inv *Invocation) addRootDir(pool *rootPool, dir string) {
	fsys, name, err := inv.Resolve(dir)
	if err != nil {
		return
	}
	entries, err := fs.ReadDir(fsys, name)
	if err != nil {
		return
	}
	for _, e := range entries {
		inv.addRoots(pool, strings.TrimSuffix(dir, "/")+"/"+e.Name())
	}
}

// builtInRoots returns the authorities that Mozilla trusts, from the list
// that the project of Go publishes. For some of them, Mozilla trusts only the
// certificates made before a date, and the pool keeps that rule.
var builtInRoots = sync.OnceValue(func() *x509.CertPool {
	pool := x509.NewCertPool()
	for root := range bundle.Roots() {
		cert, err := x509.ParseCertificate(root.Certificate)
		if err != nil {
			continue
		}
		if root.Constraint == nil {
			pool.AddCert(cert)
		} else {
			pool.AddCertWithConstraint(cert, root.Constraint)
		}
	}
	return pool
})
