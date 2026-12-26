package iana

import (
	"testing"
	"time"
)

func TestRead(t *testing.T) {
	list := Read()
	if len(list) < 10000 {
		t.Fatalf("the registry has %d names", len(list))
	}
	names := make(map[string]int)
	for _, s := range list {
		if s.Port < 0 || s.Port > 65535 || len(s.Names) != 1 || s.Proto == "" {
			t.Errorf("a broken line: %+v", s)
		}
		names[s.Names[0]+"/"+s.Proto] = s.Port
	}
	for name, port := range map[string]int{"ssh/tcp": 22, "domain/udp": 53, "https/tcp": 443} {
		if names[name] != port {
			t.Errorf("%s has the port %d, and want %d", name, names[name], port)
		}
	}
	if _, err := time.Parse(time.DateOnly, Updated); err != nil {
		t.Error(err)
	}
}
