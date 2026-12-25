//go:build !tinygo && !js

package interp

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/cat"
	"github.com/xo/hail/applets/curl"
	"github.com/xo/hail/applets/rm"
	"github.com/xo/hail/applets/wget"
	"github.com/xo/hail/vfs"
)

// testAuthority is a certificate authority that a test makes up.
type testAuthority struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

// newCert makes a certificate for name and 127.0.0.1 that signer signs, or a
// new authority when signer is nil.
func newCert(t *testing.T, name string, signer *testAuthority) *testAuthority {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(time.Now().UnixNano()),
		Subject:               pkix.Name{CommonName: name},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		BasicConstraintsValid: true,
	}
	if signer == nil {
		tmpl.IsCA, tmpl.KeyUsage = true, x509.KeyUsageCertSign
		signer = &testAuthority{cert: tmpl, key: key}
	} else {
		tmpl.IPAddresses = []net.IP{net.IPv4(127, 0, 0, 1)}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, signer.cert, &key.PublicKey, signer.key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return &testAuthority{cert: cert, key: key}
}

// TestRootsChangeInSession changes the list of certificate authorities on the
// disk of a shell that runs, and checks that the next curl and the next wget
// of the same shell use the new list (D83). The disk is in memory, and the
// server of HTTPS is on 127.0.0.1.
func TestRootsChangeInSession(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		t.Skip("the system checks the certificate itself, and not from a file")
	}
	const list = "/etc/ssl/certs/ca-certificates.crt"
	signer, other := newCert(t, "the authority of the server", nil), newCert(t, "another authority", nil)
	leaf := newCert(t, "server", signer)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "hello\n")
	}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{leaf.cert.Raw}, PrivateKey: leaf.key}}}
	srv.StartTLS()
	defer srv.Close()

	mem := vfs.NewMem()
	for _, dir := range []string{"etc", "etc/ssl", "etc/ssl/certs", "root"} {
		if err := vfs.Mkdir(mem, dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// write puts the authority a in the file name of the disk, from outside
	// the shell.
	write := func(name string, a *testAuthority) {
		t.Helper()
		f, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if err := pem.Encode(f, &pem.Block{Type: "CERTIFICATE", Bytes: a.cert.Raw}); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	write("root/signer.pem", signer)
	write("root/other.pem", other)
	write(strings.TrimPrefix(list, "/"), other)

	applets := map[string]*applet.Command{"cat": cat.Cat, "curl": curl.Curl, "rm": rm.Rm, "wget": wget.Wget}
	var stdout, stderr bytes.Buffer
	sh := New(Config{
		Name:      "hail",
		Env:       []string{"HOME=/root", "PATH=/usr/bin", "LC_ALL=C"},
		Dir:       "/root",
		Stdin:     strings.NewReader(""),
		Stdout:    &stdout,
		Stderr:    &stderr,
		Namespace: mem,
		Umask:     0o022,
		Applets:   func(name string) *applet.Command { return applets[name] },
		AsHail:    true,
	})
	t.Cleanup(sh.close)
	// The function and the count n live in the shell, so the output shows
	// that every step runs in the same one.
	sh.RunString(`n=0
		get() {
			n=$((n+1))
			curl -sS "$1"; echo "$n curl $?"
			wget -qO- "$1"; echo "$n wget $?"
		}`)

	const (
		trusted = "hello\nN curl 0\nhello\nN wget 0\n"
		refused = "N curl 60\nN wget 5\n"
	)
	for i, step := range []struct {
		name   string
		change func()
		script string
		want   string
	}{
		{name: "the list has another authority", want: refused},
		{name: "a package replaces the list", want: trusted, change: func() {
			write("etc/ssl/certs/new", signer)
			if err := vfs.Rename(mem, "etc/ssl/certs/new", strings.TrimPrefix(list, "/")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "the shell takes the authority away", want: refused, script: "cat other.pem > " + list},
		{name: "the shell adds it again", want: trusted, script: "cat signer.pem >> " + list},
		{name: "the list is gone, and the list of hail lacks it", want: refused, script: "rm " + list},
		{name: "a user adds a file to the folder", want: trusted, script: "cat signer.pem > /etc/ssl/certs/mine.pem"},
	} {
		if step.change != nil {
			step.change()
		}
		stdout.Reset()
		stderr.Reset()
		sh.RunString(step.script + "\nget " + srv.URL)
		if want := strings.ReplaceAll(step.want, "N", string(rune('1'+i))); stdout.String() != want {
			t.Errorf("%s: the output is %q, want %q, with the errors %q", step.name, stdout.String(), want, stderr.String())
		}
	}
}
