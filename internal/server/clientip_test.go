package server

import (
	"net/http/httptest"
	"testing"
)

func TestParsePrefixes(t *testing.T) {
	tests := []struct {
		list    string
		want    int
		wantErr bool
	}{
		{"", 0, false},
		{" , ", 0, false},
		{"203.0.113.7, 10.0.0.0/8,2001:db8::/32", 3, false},
		{"nope", 0, true},
		{"10.0.0.0/99", 0, true},
		{"::ffff:203.0.113.0/120", 0, true}, // would never match
	}
	for _, tt := range tests {
		got, err := ParsePrefixes(tt.list)
		if len(got) != tt.want || (err != nil) != tt.wantErr {
			t.Errorf("%q: got %v, %v", tt.list, got, err)
		}
	}
	if got, _ := ParsePrefixes("203.0.113.7"); len(got) != 1 || got[0].String() != "203.0.113.7/32" {
		t.Errorf("single IP: got %v", got)
	}
}

func TestClientIP(t *testing.T) {
	trusted, err := ParsePrefixes("172.18.0.1, 10.0.0.0/8")
	if err != nil {
		t.Fatal(err)
	}
	const proxy = "172.18.0.1:1"
	tests := []struct {
		name, peer string
		forwarded  []string
		want       string // empty: error
	}{
		{"direct", "203.0.113.7:1", nil, "203.0.113.7"},
		{"IPv4-mapped peer", "[::ffff:203.0.113.7]:1", nil, "203.0.113.7"},
		{"header from untrusted peer", "198.51.100.9:1", []string{"203.0.113.7"}, "198.51.100.9"},
		{"through proxy", proxy, []string{"203.0.113.7"}, "203.0.113.7"},
		{"spoofed entry", proxy, []string{"203.0.113.7, 198.51.100.9"}, "198.51.100.9"},
		{"spoofed header", proxy, []string{"203.0.113.7", "198.51.100.9"}, "198.51.100.9"},
		{"two proxies", proxy, []string{"203.0.113.7, 10.0.0.5"}, "203.0.113.7"},
		{"only proxies", proxy, []string{"10.0.0.6, 10.0.0.5"}, "10.0.0.6"},
		{"entry with port", proxy, []string{"203.0.113.7:5000"}, "203.0.113.7"},
		{"no header", proxy, nil, "172.18.0.1"},
		{"malformed header", proxy, []string{"nope"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = tt.peer
			for _, f := range tt.forwarded {
				r.Header.Add("X-Forwarded-For", f)
			}
			got, err := clientIP(r, trusted)
			if tt.want == "" {
				if err == nil {
					t.Errorf("got %v, want an error", got)
				}
				return
			}
			if err != nil || got.String() != tt.want {
				t.Errorf("got %v, %v, want %s", got, err, tt.want)
			}
		})
	}
}
