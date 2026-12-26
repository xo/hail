//go:build !tinygo && !js && !wasip1

package dnstest

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"time"

	"github.com/xo/hail/applet"
)

// Secure holds the ports of a server for DNS over TLS, HTTPS and HTTP, on
// 127.0.0.1.
type Secure struct {
	TLS, HTTPS, HTTP int
	// CA is the certificate of the authority, in PEM. The certificate of the
	// server is for 127.0.0.1 and dns.test.
	CA []byte
}

// StartSecure starts the servers of [Secure]. They end when ctx ends.
func (s *Server) StartSecure(ctx context.Context, sock applet.Sockets) (*Secure, error) {
	cert, ca, err := certificates()
	if err != nil {
		return nil, err
	}
	var ls []net.Listener
	for range 3 {
		l, err := sock.Listen(ctx, "tcp4", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		ls = append(ls, l)
	}
	port := func(l net.Listener) int {
		a, _ := netip.ParseAddrPort(l.Addr().String())
		return int(a.Port())
	}
	conf := &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"dot"}}
	s.wg.Go(func() {
		for {
			c, err := ls[0].Accept()
			if err != nil {
				return
			}
			s.wg.Go(func() {
				defer c.Close()
				s.ServeStream(tls.Server(c, conf))
			})
		}
	})
	for _, l := range ls[1:] {
		h := &http.Server{
			Handler: http.HandlerFunc(s.serveHTTP), ErrorLog: log.New(io.Discard, "", 0),
			TLSConfig:         &tls.Config{Certificates: []tls.Certificate{cert}},
			ReadHeaderTimeout: 20 * time.Second, Protocols: new(http.Protocols),
		}
		h.Protocols.SetHTTP1(true)
		h.Protocols.SetHTTP2(true)
		h.Protocols.SetUnencryptedHTTP2(true)
		s.wg.Go(func() {
			if l == ls[1] {
				_ = h.ServeTLS(l, "", "")
			} else {
				_ = h.Serve(l)
			}
		})
		context.AfterFunc(ctx, func() { _ = h.Close() })
	}
	return &Secure{port(ls[0]), port(ls[1]), port(ls[2]), ca}, nil
}

// serveHTTP answers a request of RFC 8484 at the path /dns-query.
func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/dns-query" {
		http.NotFound(w, r)
		return
	}
	q, err := base64.RawURLEncoding.DecodeString(r.URL.Query().Get("dns"))
	if r.Method == http.MethodPost {
		q, err = io.ReadAll(io.LimitReader(r.Body, 65535))
	}
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.log = append(s.log, r.Method+" "+r.Host+" "+r.Header.Get("Accept"))
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/dns-message")
	for _, m := range s.answer(q, true) {
		_, _ = w.Write(m)
	}
}

// certificates makes an authority and a certificate of the server.
func certificates() (tls.Certificate, []byte, error) {
	var none tls.Certificate
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return none, nil, err
	}
	ca := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test authority"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		return none, nil, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return none, nil, err
	}
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "dns.test"},
		NotBefore: ca.NotBefore, NotAfter: ca.NotAfter,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames: []string{"dns.test"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
	}
	der, err := x509.CreateCertificate(rand.Reader, leaf, ca, &key.PublicKey, caKey)
	if err != nil {
		return none, nil, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key},
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), nil
}
