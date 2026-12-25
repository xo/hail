//go:build !tinygo && !js

package applet

import (
	"crypto/x509"
	"encoding/pem"
	"runtime"
	"testing"
	"time"

	"github.com/xo/hail/vfs"
)

// TestRoots checks that SSL_CERT_FILE and SSL_CERT_DIR of the invocation name
// the authorities, and that neither of them brings in others.
func TestRoots(t *testing.T) {
	const day = 24 * time.Hour
	a := newTestCert(t, "a", nil, -day, day, true)
	b := newTestCert(t, "b", nil, -day, day, true)
	mem := vfs.NewMem()
	for name, c := range map[string]*testCert{"a.pem": a, "certs/b.pem": b} {
		if name == "certs/b.pem" {
			if err := vfs.Mkdir(mem, "certs", 0o755); err != nil {
				t.Fatal(err)
			}
		}
		f, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if err := pem.Encode(f, &pem.Block{Type: "CERTIFICATE", Bytes: c.cert.Raw}); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct {
		env  Environ
		want []*testCert
	}{
		{Environ{"SSL_CERT_FILE=/a.pem"}, []*testCert{a}},
		{Environ{"SSL_CERT_FILE=a.pem"}, []*testCert{a}},
		{Environ{"SSL_CERT_DIR=/certs"}, []*testCert{b}},
		{Environ{"SSL_CERT_FILE=/a.pem", "SSL_CERT_DIR=/certs"}, []*testCert{a, b}},
		{Environ{"SSL_CERT_FILE=/missing"}, nil},
		{Environ{"SSL_CERT_DIR=/missing"}, nil},
	} {
		want := x509.NewCertPool()
		for _, c := range tt.want {
			want.AddCert(c.cert)
		}
		inv := &Invocation{FS: mem, Dir: "/", Env: tt.env}
		if !inv.roots().Equal(want) {
			t.Errorf("roots with %q are not the %d expected", tt.env, len(tt.want))
		}
	}
}

// TestSystemRoots checks the order of D83 on the files of a system: its own
// authorities, which can change while a shell runs, and those of hail only
// when it has none.
func TestSystemRoots(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		t.Skip("the system checks the certificate itself")
	}
	const day = 24 * time.Hour
	a := newTestCert(t, "a", nil, -day, day, true)
	b := newTestCert(t, "b", nil, -day, day, true)
	mem := vfs.NewMem()
	for _, dir := range []string{"etc", "etc/ssl", "etc/ssl/certs"} {
		if err := vfs.Mkdir(mem, dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name string, certs ...*testCert) {
		t.Helper()
		f, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range certs {
			if err := pem.Encode(f, &pem.Block{Type: "CERTIFICATE", Bytes: c.cert.Raw}); err != nil {
				t.Fatal(err)
			}
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	inv := &Invocation{FS: mem, Dir: "/"}
	check := func(state string, want *x509.CertPool) {
		t.Helper()
		if !inv.roots().Equal(want) {
			t.Errorf("%s: the authorities are not those expected", state)
		}
	}
	pool := func(certs ...*testCert) *x509.CertPool {
		p := x509.NewCertPool()
		for _, c := range certs {
			p.AddCert(c.cert)
		}
		return p
	}
	if builtInRoots().Equal(pool()) {
		t.Fatal("hail has no authorities")
	}
	check("a bare system", builtInRoots())
	write("etc/ssl/certs/ca-certificates.crt")
	check("a system with an empty list", builtInRoots())
	write("etc/ssl/certs/ca-certificates.crt", a)
	check("a system with a list", pool(a))
	write("etc/ssl/certs/mine.pem", b)
	check("a file that the user added", pool(a, b))
	write("etc/ssl/certs/ca-certificates.crt", b)
	check("a system after an update", pool(b))
}
