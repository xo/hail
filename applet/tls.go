package applet

// CertProblem is a fault that a client of TLS finds in the certificate of a
// server.
type CertProblem int

// The faults of a certificate.
const (
	// CertUnknownIssuer is a certificate that no trusted authority
	// issued.
	CertUnknownIssuer CertProblem = iota + 1
	// CertExpired is a certificate whose time has passed.
	CertExpired
	// CertNotYetValid is a certificate whose time has not come.
	CertNotYetValid
	// CertHostname is a certificate of another name.
	CertHostname
	// CertInvalid is a certificate that is wrong in another way.
	CertInvalid
)

// TLSOptions says how a client starts TLS.
type TLSOptions struct {
	// ServerName is the name of the server, which the client sends and
	// which the certificate must name.
	ServerName string
	// Roots holds the certificates in PEM of the authorities to trust in
	// place of those of the system, when it is not nil. When it is nil,
	// SSL_CERT_FILE and SSL_CERT_DIR name them, and hail has a list of its
	// own for a system with none (D83).
	Roots []byte
}
