package netx

import "testing"

func TestKeepsCredential(t *testing.T) {
	for _, c := range []struct {
		from, to string
		keep     bool
	}{
		{"https://h.example/mcp", "https://h.example/other", true},
		{"https://h.example/mcp", "https://h.example:443/x", true},
		{"http://h.example/mcp", "http://h.example:80/x", true},
		{"https://h.example/mcp", "https://H.EXAMPLE/x", true},
		{"https://H.Example./mcp", "https://h.example/x", true},
		{"http://h.example/mcp", "https://h.example/x", true},
		{"http://h.example:80/mcp", "https://h.example:443/x", true},
		{"https://[::1]:8443/mcp", "https://[::1]:8443/x", true},

		{"https://h.example/mcp", "http://h.example/x", false},
		{"https://h.example/mcp", "http://h.example:443/x", false},
		{"http://h.example:8080/mcp", "https://h.example/x", false},
		{"http://h.example/mcp", "https://h.example:8443/x", false},
		{"https://h.example/mcp", "https://h.example:8443/x", false},
		{"https://h.example/mcp", "https://api.h.example/x", false},
		{"https://api.h.example/mcp", "https://h.example/x", false},
		{"https://h.example/mcp", "https://other.example/x", false},
		{"https://[::1]:8443/mcp", "https://[::1]:9443/x", false},
		{"https://[::1]:8443/mcp", "https://127.0.0.1:8443/x", false},
		{"https://h.example/mcp", "https://user@h.example/x", false},
		{"https://user@h.example/mcp", "https://h.example/x", false},
		{"https://h.example/mcp", "ftp://h.example/x", false},
		{"https://h.example/mcp", "", false},
		{"", "https://h.example/x", false},
	} {
		if got := KeepsCredential(c.from, c.to); got != c.keep {
			t.Errorf("KeepsCredential(%q, %q) = %v, want %v", c.from, c.to, got, c.keep)
		}
	}
}

func TestSameOrigin(t *testing.T) {
	for _, c := range []struct {
		addr, origin string
		same         bool
	}{
		{"https://p.example/a", "https://p.example", true},
		{"https://P.example.:443/a", "https://p.example", true},
		{"http://p.example/a", "https://p.example", false},
		{"https://p.example:8443/a", "https://p.example", false},
		{"https://p.example/a", "", false},
		{"https://u@p.example/a", "https://p.example", false},
	} {
		if got := SameOrigin(c.addr, c.origin); got != c.same {
			t.Errorf("SameOrigin(%q, %q) = %v, want %v", c.addr, c.origin, got, c.same)
		}
	}
}
