package curl

import (
	"context"
	"errors"
	"net"

	"github.com/xo/hail/applet"
)

// startTLS starts TLS on nc for the URL t, through the part of TLS of the
// invocation. A build without TLS, such as a build of TinyGo, fails as a
// curl without TLS fails for HTTPS.
func (s *state) startTLS(ctx context.Context, r *result, nc net.Conn, t *target) (net.Conn, *failure) {
	tc, problems, err := s.inv.TLSClient(ctx, nc, applet.TLSOptions{ServerName: t.host, Roots: s.roots})
	switch {
	case errors.Is(err, errors.ErrUnsupported):
		return nil, fail(1, `Protocol "https" not supported`)
	case err != nil && ctx.Err() != nil:
		return nil, fail(28, "SSL connection timeout")
	case err != nil:
		return nil, fail(35, "TLS connect error: %s", err)
	}
	if len(problems) > 0 {
		r.sslVerify = verifyCode(problems[0])
		if !s.c.insecure {
			tc.Close()
			return nil, fail(60, "%s", problemText(problems[0], t.host))
		}
	}
	return tc, nil
}

// verifyCode returns the code of OpenSSL for the fault p, as
// ssl_verify_result gives it.
func verifyCode(p applet.CertProblem) int {
	switch p {
	case applet.CertUnknownIssuer:
		return 20
	case applet.CertExpired:
		return 10
	case applet.CertNotYetValid:
		return 9
	case applet.CertHostname:
		return 62
	}
	return 1
}

// problemText returns the message of curl for the fault p.
func problemText(p applet.CertProblem, host string) string {
	switch p {
	case applet.CertUnknownIssuer:
		return "SSL certificate problem: unable to get local issuer certificate"
	case applet.CertExpired:
		return "SSL certificate problem: certificate has expired"
	case applet.CertNotYetValid:
		return "SSL certificate problem: certificate is not yet valid"
	case applet.CertHostname:
		return "SSL: no alternative certificate subject name matches target host name '" + host + "'"
	}
	return "SSL certificate problem: the certificate is not valid"
}
