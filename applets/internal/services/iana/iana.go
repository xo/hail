// Package iana holds the names of ports of the registry of IANA, "Service
// Name and Transport Protocol Port Number Registry", for a system without
// /etc/services (D93).
//
// The registry is at
// https://www.iana.org/assignments/service-names-port-numbers. IANA puts it
// under CC0 1.0 (https://www.iana.org/help/licensing-terms).
// internal/cmd/ianaports writes ports.gz from it, and [Updated] is its date.
package iana

import (
	"compress/gzip"
	_ "embed" // for ports.gz
	"strings"

	"github.com/xo/hail/applets/internal/services"
)

// data holds lines of the form of /etc/services, which gzip compressed.
//
//go:embed ports.gz
var data string

// Read unpacks the names. An applet calls it only when it needs them.
func Read() []services.Service {
	r, err := gzip.NewReader(strings.NewReader(data))
	if err != nil {
		return nil
	}
	return services.Parse(r)
}
