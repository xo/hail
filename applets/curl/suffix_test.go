//go:build !tinygo && !js

package curl

import (
	"testing"
	"time"
)

// TestPublicSuffix checks which cookies a server can set for a domain over
// its host. The answers are those of curl 8.24.0 with libpsl.
func TestPublicSuffix(t *testing.T) {
	for _, tt := range []struct {
		host, domain, want string
	}{
		{"a.co.uk", "co.uk", ""},
		{"a.co.uk", "uk", ""},
		{"a.co.uk", "a.co.uk", ".a.co.uk"},
		{"x.a.co.uk", ".a.co.uk", ".a.co.uk"},
		{"a.co.uk.", "co.uk.", ""},
		{"x.a.co.uk.", "a.co.uk.", ".a.co.uk."},
		{"a.github.io", "github.io", ""},
		{"a.b.ck", "b.ck", ""},
		{"x.www.ck", "www.ck", ".www.ck"},
		{"a.localhost", "localhost", ""},
		{"a.local", "local", ""},
		// a host that is a public suffix sets a cookie for itself only
		{"github.io", "github.io", "github.io"},
		{"localhost", "localhost", "localhost"},
		{"127.0.0.1", "127.0.0.1", "127.0.0.1"},
		{"127.0.0.1", "0.0.1", ""},
	} {
		u, ue := parseTarget("http://"+tt.host+"/", false)
		if ue != nil {
			t.Fatal(ue.msg)
		}
		got := ""
		if c := parseSetCookie("k=v; domain="+tt.domain, u, time.Unix(1797663600, 0), false); c != nil {
			got = c.domain
			if c.tail {
				got = "." + got
			}
		}
		if got != tt.want {
			t.Errorf("%s sets a cookie for %s: %q, want %q", tt.host, tt.domain, got, tt.want)
		}
	}
}
