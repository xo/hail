package services

import (
	"reflect"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	got := Parse(strings.NewReader("# names\nssh\t22/tcp # shell\nhttp 80/tcp www  www-http\r\n\nbad\nbad 80\nbad x/tcp\n" +
		"domain 53/udp"))
	want := []Service{
		{Names: []string{"ssh"}, Port: 22, Proto: "tcp"},
		{Names: []string{"http", "www", "www-http"}, Port: 80, Proto: "tcp"},
		{Names: []string{"domain"}, Port: 53, Proto: "udp"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, and want %v", got, want)
	}
}
