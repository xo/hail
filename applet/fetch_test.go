package applet

import "testing"

// TestFetchError checks the likely cause that a failed request names.
func TestFetchError(t *testing.T) {
	const text = ": Failed to fetch"
	const cors = ". The likely cause is that the site does not allow requests from other sites (CORS). Otherwise the host is out of reach"
	for _, tt := range []struct {
		name, page string
		req        FetchRequest
		want       string
	}{
		{"no page", "", FetchRequest{Method: "GET", URL: "http://a.test/x"}, "No answer from http://a.test" + text},
		{"the site of the page", "http://a.test", FetchRequest{Method: "PUT", URL: "http://A.test:80/x"}, "No answer from http://a.test" + text},
		{"another site", "http://p.test", FetchRequest{Method: "GET", URL: "https://a.test:8443/x"}, "No answer from https://a.test:8443" + text + cors},
		{"a simple form", "http://p.test", FetchRequest{Method: "POST", URL: "http://a.test/", Header: []FetchField{{"Accept", "*/*"}, {"content-type", "text/plain; charset=utf-8"}}}, "No answer from http://a.test" + text + cors},
		{"a method and headers", "http://p.test", FetchRequest{Method: "PUT", URL: "http://a.test/", Header: []FetchField{{"Content-Type", "application/json"}, {"X-A", "1"}}}, "No answer from http://a.test" + text + cors + ". The site must also allow the method PUT, the header Content-Type, the header X-A"},
		{"HTTP from HTTPS", "https://p.test", FetchRequest{Method: "GET", URL: "http://a.test/"}, "No answer from http://a.test" + text + ". A browser refuses HTTP to a page that came over HTTPS"},
		{"this machine from HTTPS", "https://p.test", FetchRequest{Method: "GET", URL: "http://localhost:8080/"}, "No answer from http://localhost:8080" + text + cors},
	} {
		if got := (&FetchError{Page: tt.page, Request: &tt.req, Text: "Failed to fetch"}).Error(); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}

// TestFetchLength checks when the length of a body is known.
func TestFetchLength(t *testing.T) {
	length := FetchField{"content-length", "12"}
	for _, tt := range []struct {
		name string
		resp FetchResponse
		want int64
	}{
		{"plain", FetchResponse{Header: []FetchField{length}}, 12},
		{"compressed", FetchResponse{Header: []FetchField{length, {"content-encoding", "br"}}}, -1},
		{"another site", FetchResponse{Header: []FetchField{length}, CrossOrigin: true}, -1},
		{"no header", FetchResponse{}, -1},
	} {
		if got := tt.resp.Length(); got != tt.want {
			t.Errorf("%s: %d, want %d", tt.name, got, tt.want)
		}
	}
}
