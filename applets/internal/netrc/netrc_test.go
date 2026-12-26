package netrc

import "testing"

// TestNetrc checks the entries of a .netrc file.
func TestNetrc(t *testing.T) {
	text := "machine a.example login la password pa\nmachine b.example\n  login lb\n  password pb\ndefault login ld password pd\n"
	for host, want := range map[string]string{"a.example": "la:pa", "b.example": "lb:pb", "c.example": "ld:pd"} {
		l, p, ok, err := Login(text, host, "")
		if err != nil || !ok || l+":"+p != want {
			t.Errorf("%s: %q %q %v, want %q", host, l, p, ok, want)
		}
	}
	if _, _, ok, _ := Login("machine a login b password c\n", "x", ""); ok {
		t.Errorf("x: found an entry")
	}
}

// TestNoProxy checks the list of --noproxy and NO_PROXY.
func TestNoProxy(t *testing.T) {
	for _, tt := range []struct {
		list, host string
		want       bool
	}{
		{"*", "a.b", true},
		{"example.com", "example.com", true},
		{"example.com", "www.example.com", true},
		{".example.com", "www.example.com", true},
		{"example.com", "badexample.com", false},
		{"10.0.0.0/8", "10.1.2.3", true},
		{"10.0.0.0/8", "11.1.2.3", false},
		{"a, ::1", "::1", true},
		{"", "a", false},
	} {
		if got := NoProxy(tt.list, tt.host); got != tt.want {
			t.Errorf("NoProxy(%q, %q) = %v", tt.list, tt.host, got)
		}
	}
}
