package remote

import (
	"slices"
	"testing"
)

// TestPwSshNamesThePlatformWithItsPort: pw ssh is pointed at the Studio's
// platform with its port where it is https and not on 443, and by its
// host name alone where it is not https, as before.
func TestPwSshNamesThePlatformWithItsPort(t *testing.T) {
	for _, c := range []struct{ base, want string }{
		{"https://platform.test:8443/api/openai/v1", "platform.test:8443"},
		{"https://platform.test/api/openai/v1", "platform.test"},
		{"https://platform.test:443/api/openai/v1", "platform.test"},
		{"http://platform.test:8080/api/openai/v1", "platform.test"},
	} {
		p := New(Options{Getenv: func(string) string { return "" }, GatewayBase: func() string { return c.base }, PwCLI: func() string { return "pw" }})
		if got := p.pwTarget("user-key"); !slices.Equal(got, []string{"--platform-host", c.want}) {
			t.Errorf("%s: pwTarget %v, want --platform-host %s", c.base, got, c.want)
		}
		cmd, err := p.InteractiveCommand("cluster-a", "user-key", "")
		if err != nil {
			t.Fatal(err)
		}
		if i := slices.Index(cmd.Args, "--platform-host"); i < 0 || i+1 >= len(cmd.Args) || cmd.Args[i+1] != c.want {
			t.Errorf("%s: the terminal's pw ssh %v, want --platform-host %s", c.base, cmd.Args, c.want)
		}
	}
}
