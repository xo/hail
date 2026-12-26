// Package services reads the names of ports, as /etc/services gives them,
// for nc and nmap.
package services

import (
	"bufio"
	"io"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
)

// Service is a line of /etc/services: the names of a port of a protocol.
type Service struct {
	// Names holds the name of the service and then its other names.
	Names []string
	Port  int
	// Proto is the protocol, such as "tcp".
	Proto string
}

// maxSize is the most bytes that Parse reads.
const maxSize = 16 << 20

// Read reads /etc/services through the files of inv. A system without the
// file has no names of ports.
func Read(inv *applet.Invocation) []Service {
	f, err := inv.Open("/etc/services")
	if err != nil {
		return nil
	}
	defer f.Close()
	return Parse(f)
}

// Parse reads lines of the form of /etc/services. It leaves out a line that
// it cannot read.
func Parse(r io.Reader) []Service {
	var list []Service
	sc := bufio.NewScanner(io.LimitReader(r, maxSize))
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		num, proto, ok := strings.Cut(fields[1], "/")
		if !ok {
			continue
		}
		p, err := strconv.Atoi(num)
		if err != nil {
			continue
		}
		names := append([]string{fields[0]}, fields[2:]...)
		list = append(list, Service{Names: names, Port: p, Proto: proto})
	}
	return list
}
