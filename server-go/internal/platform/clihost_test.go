package platform

import "testing"

func TestCLIHost(t *testing.T) {
	for _, c := range []struct{ base, want string }{
		{"https://platform.example/api/openai/v1", "platform.example"},
		{"https://platform.example:443/api/openai/v1", "platform.example"},
		{"https://Platform.Example.:8443/api/openai/v1", "platform.example:8443"},
		{"https://user@platform.example:8443/x", "platform.example:8443"},
		{"https://[2001:db8::1]:8443/x", "[2001:db8::1]:8443"},
		{"http://platform.example:8080/api/openai/v1", "platform.example"},
		{"http://127.0.0.1:9000/v1", "127.0.0.1"},
		{"", ""},
		{"not an address", ""},
	} {
		if got := CLIHost(c.base); got != c.want {
			t.Errorf("CLIHost(%q) = %q, want %q", c.base, got, c.want)
		}
	}
}
