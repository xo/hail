//go:build !tinygo && !js

package applet

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/xo/hail/vfs"
)

// testCert is a certificate with its key.
type testCert struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

// newTestCert returns a certificate that is valid from from to to, counted
// from now. parent signs it, or its own key when parent is nil.
func newTestCert(t *testing.T, name string, parent *testCert, from, to time.Duration, authority bool) *testCert {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	c := &x509.Certificate{
		SerialNumber:          big.NewInt(now.UnixNano()),
		Subject:               pkix.Name{CommonName: name},
		NotBefore:             now.Add(from),
		NotAfter:              now.Add(to),
		BasicConstraintsValid: true,
		IsCA:                  authority,
	}
	if authority {
		c.KeyUsage = x509.KeyUsageCertSign
	} else {
		c.DNSNames = []string{name}
	}
	signer := &testCert{c, key}
	if parent != nil {
		signer = parent
	}
	der, err := x509.CreateCertificate(rand.Reader, c, signer.cert, &key.PublicKey, signer.key)
	if err != nil {
		t.Fatal(err)
	}
	if c, err = x509.ParseCertificate(der); err != nil {
		t.Fatal(err)
	}
	return &testCert{c, key}
}

// TestTLSClientChain checks that TLSClient reports a fault for each chain
// that does not lead to a trusted authority through valid certificates.
func TestTLSClientChain(t *testing.T) {
	const day = 24 * time.Hour
	root := newTestCert(t, "root", nil, -9*day, 9*day, true)
	oldRoot := newTestCert(t, "old root", nil, -9*day, -day, true)
	good := newTestCert(t, "good", root, -9*day, 9*day, true)
	old := newTestCert(t, "old", root, -9*day, -day, true)
	early := newTestCert(t, "early", root, day, 9*day, true)
	forged := newTestCert(t, "forged", nil, -9*day, 9*day, true)
	oldForged := newTestCert(t, "old forged", nil, -9*day, -day, true)
	earlyForged := newTestCert(t, "early forged", nil, day, 9*day, true)
	tests := []struct {
		name     string
		signer   *testCert
		from, to time.Duration
		exp      []CertProblem
	}{
		{"good", good, -day, day, nil},
		{"signed by the root", root, -day, day, nil},
		{"expired", good, -2 * day, -day, []CertProblem{CertExpired}},
		{"not yet valid", good, day, 2 * day, []CertProblem{CertNotYetValid}},
		{"expired authority", old, -day, day, []CertProblem{CertUnknownIssuer}},
		{"authority not yet valid", early, -day, day, []CertProblem{CertUnknownIssuer}},
		{"expired root", oldRoot, -day, day, []CertProblem{CertUnknownIssuer}},
		{"forged authority", forged, -day, day, []CertProblem{CertUnknownIssuer}},
		{"expired forged authority", oldForged, -day, day, []CertProblem{CertUnknownIssuer}},
		{"forged authority not yet valid", earlyForged, -day, day, []CertProblem{CertUnknownIssuer}},
	}
	roots := slices.Concat(
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: root.cert.Raw}),
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: oldRoot.cert.Raw}),
	)
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			leaf := newTestCert(t, "example.com", test.signer, test.from, test.to, false)
			client, server := net.Pipe()
			defer client.Close()
			defer server.Close()
			s := tls.Server(server, &tls.Config{Certificates: []tls.Certificate{{
				Certificate: [][]byte{leaf.cert.Raw, test.signer.cert.Raw}, PrivateKey: leaf.key,
			}}})
			go func() { _ = s.Handshake() }()
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			_, problems, err := new(Invocation).TLSClient(ctx, client, TLSOptions{ServerName: "example.com", Roots: roots})
			if err != nil {
				t.Fatalf("expected no error, got: %v", err)
			}
			if !slices.Equal(problems, test.exp) {
				t.Errorf("expected the faults %v, got: %v", test.exp, problems)
			}
		})
	}
}

// TestTLSClientSystemRoots checks the faults that TLSClient reports when the
// system holds the authorities. macOS and Windows check the chain themselves
// then.
func TestTLSClientSystemRoots(t *testing.T) {
	const day = 24 * time.Hour
	forged := newTestCert(t, "forged", nil, -9*day, 9*day, true)
	for _, test := range []struct {
		name   string
		server string
		exp    []CertProblem
	}{
		{"an authority that the system does not know", "example.com", []CertProblem{CertUnknownIssuer}},
		{"another name", "other.example", []CertProblem{CertUnknownIssuer, CertHostname}},
	} {
		t.Run(test.name, func(t *testing.T) {
			leaf := newTestCert(t, test.server, forged, -day, day, false)
			client, server := net.Pipe()
			defer client.Close()
			defer server.Close()
			s := tls.Server(server, &tls.Config{Certificates: []tls.Certificate{{
				Certificate: [][]byte{leaf.cert.Raw, forged.cert.Raw}, PrivateKey: leaf.key,
			}}})
			go func() { _ = s.Handshake() }()
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			inv := &Invocation{Host: SystemHost(), FS: vfs.OS(), Dir: "/"}
			_, problems, err := inv.TLSClient(ctx, client, TLSOptions{ServerName: "example.com"})
			if err != nil {
				t.Fatalf("expected no error, got: %v", err)
			}
			if !slices.Equal(problems, test.exp) {
				t.Errorf("expected the faults %v, got: %v", test.exp, problems)
			}
		})
	}
}

// negativeSerial is a certificate for example.com with the serial number
// -1234567 and its key, from openssl req with -set_serial. Go makes none. It
// is valid until the year 2126, and nothing else uses the key.
const negativeSerial = `-----BEGIN CERTIFICATE-----
MIIBajCCAQ+gAwIBAgID7Sl5MAoGCCqGSM49BAMCMBYxFDASBgNVBAMMC2V4YW1w
bGUuY29tMCAXDTI2MTIyNTE0NTA1MVoYDzIxMjYxMjAxMTQ1MDUxWjAWMRQwEgYD
VQQDDAtleGFtcGxlLmNvbTBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABNSKZIFa
A4nyLLvvCdiVmNGHHV0U1U1XbrUPFMY/AMuwGd9p2cGUk9yNDYlM7QdiyK67SsDg
BcKg/MvZvOAfHM6jSjBIMB0GA1UdDgQWBBTgGegHiqeOx8V9EZ9Oq/++VQOhmTAP
BgNVHRMBAf8EBTADAQH/MBYGA1UdEQQPMA2CC2V4YW1wbGUuY29tMAoGCCqGSM49
BAMCA0kAMEYCIQCiiJQVoR7G9puPGH0lWK+Gsh963Z2xlxZJwGIxIgxmiAIhAIEo
dcB90dfe8gCNQ+sV4Jj0HtDtLBOj0spxf6kmyS/b
-----END CERTIFICATE-----
-----BEGIN PRIVATE KEY-----
MIGHAgEAMBMGByqGSM49AgEGCCqGSM49AwEHBG0wawIBAQQgeJm9r0p23Y1YcleQ
UmFozFm/N9o6tyxqBfg4jI5upTyhRANCAATUimSBWgOJ8iy77wnYlZjRhx1dFNVN
V261DxTGPwDLsBnfadnBlJPcjQ2JTO0HYsiuu0rA4AXCoPzL2bzgHxzO
-----END PRIVATE KEY-----
`

// TestTLSClientNegativeSerial checks that a negative serial number of a
// certificate is no fault, as for curl and GNU wget. The setting
// x509negativeserial in go.mod allows it.
func TestTLSClientNegativeSerial(t *testing.T) {
	pair, err := tls.X509KeyPair([]byte(negativeSerial), []byte(negativeSerial))
	if err != nil {
		t.Fatal(err)
	}
	other := newTestCert(t, "other", nil, -time.Hour, time.Hour, true)
	for _, test := range []struct {
		name  string
		roots []byte
		exp   []CertProblem
	}{
		{"trusted", []byte(negativeSerial), nil},
		{"not trusted", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: other.cert.Raw}), []CertProblem{CertUnknownIssuer}},
	} {
		client, server := net.Pipe()
		s := tls.Server(server, &tls.Config{Certificates: []tls.Certificate{pair}})
		go func() { _ = s.Handshake() }()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		_, problems, err := new(Invocation).TLSClient(ctx, client, TLSOptions{ServerName: "example.com", Roots: test.roots})
		cancel()
		_ = client.Close()
		_ = server.Close()
		if err != nil || !slices.Equal(problems, test.exp) {
			t.Errorf("%s: the faults are %v, %v, want %v", test.name, problems, err, test.exp)
		}
	}
}
