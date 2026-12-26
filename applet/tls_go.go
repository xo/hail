//go:build !tinygo && !js

package applet

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"time"
)

// TLSClient starts TLS as a client on conn. It finishes the handshake even
// when the certificate of the server has a fault, and returns each fault
// that it found, so that the caller chooses whether a fault ends the
// connection, as wget does for --no-check-certificate. The caller must not
// send data on a connection whose faults it does not accept.
func (inv *Invocation) TLSClient(ctx context.Context, conn net.Conn, o TLSOptions) (net.Conn, []CertProblem, error) {
	var roots *x509.CertPool
	if o.Roots == nil {
		roots = inv.roots()
	} else {
		roots = x509.NewCertPool()
		if !roots.AppendCertsFromPEM(o.Roots) {
			return nil, nil, errors.New("no certificate in PEM")
		}
	}
	// The check of the certificate follows the handshake, so that every
	// fault is found and named.
	c := tls.Client(conn, &tls.Config{ServerName: o.ServerName, InsecureSkipVerify: true})
	if err := c.HandshakeContext(ctx); err != nil {
		return nil, nil, err
	}
	certs := c.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return c, []CertProblem{CertInvalid}, nil
	}
	inter := x509.NewCertPool()
	for _, cert := range certs[1:] {
		inter.AddCert(cert)
	}
	now := inv.Now()
	var problems []CertProblem
	switch {
	case now.After(certs[0].NotAfter):
		problems = append(problems, CertExpired)
	case now.Before(certs[0].NotBefore):
		problems = append(problems, CertNotYetValid)
	}
	_, err := certs[0].Verify(x509.VerifyOptions{Roots: roots, Intermediates: inter, CurrentTime: now})
	var unknown x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	switch {
	case err == nil:
	case errors.As(err, &unknown):
		problems = append(problems, CertUnknownIssuer)
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		// Verify gives this error for the certificate of an authority too,
		// and then it did not check who signed that one. The server chooses
		// the certificates that it sends, so such a chain proves nothing.
		if len(problems) == 0 {
			problems = append(problems, CertUnknownIssuer)
		}
	case roots == nil && unknownIssuer(certs[0], inter, now):
		problems = append(problems, CertUnknownIssuer)
	default:
		problems = append(problems, CertInvalid)
	}
	if err := certs[0].VerifyHostname(o.ServerName); err != nil {
		problems = append(problems, CertHostname)
	}
	return c, problems, nil
}

// unknownIssuer reports whether the certificate cert has no fault but its
// authority. macOS checks a certificate itself when the roots are those of the
// system, and Go gives most of its faults as a text with no type. Without any
// root, Go checks the rest of the chain itself.
func unknownIssuer(cert *x509.Certificate, inter *x509.CertPool, now time.Time) bool {
	_, err := cert.Verify(x509.VerifyOptions{Roots: x509.NewCertPool(), Intermediates: inter, CurrentTime: now})
	var unknown x509.UnknownAuthorityError
	return errors.As(err, &unknown)
}
