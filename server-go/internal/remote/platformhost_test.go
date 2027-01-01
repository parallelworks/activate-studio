package remote

import (
	"errors"
	"slices"
	"strings"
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
		if got, _ := p.pwTarget("user-key"); !slices.Equal(got, []string{"--platform-host", c.want}) {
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

// pw ssh with no key of the person's names the context Options.Context
// gives, the terminal's too; where pw has contexts and none is on the
// Studio's platform, nothing runs; where pw has none at all, it runs as
// before; PW_API_KEY in the Studio's environment, which pw takes, runs it.
func TestPwSshWithNoKeyNamesTheStudiosContext(t *testing.T) {
	refused := errors.New("pw on this computer is signed in to elsewhere.test; this Studio uses platform.test")
	for _, c := range []struct {
		what   string
		ctx    string
		err    error
		envKey string
		want   []string
	}{
		{"no context at all", "", nil, "", []string{"--platform-host", "platform.test"}},
		{"one on the Studio's platform", "mine", nil, "", []string{"--platform-host", "platform.test", "--context", "mine"}},
		{"only elsewhere", "", refused, "", nil},
		{"only elsewhere, PW_API_KEY in the environment", "", refused, "made-up", []string{"--platform-host", "platform.test"}},
	} {
		p := New(Options{
			Getenv:      func(k string) string { return map[string]string{"PW_API_KEY": c.envKey}[k] },
			GatewayBase: func() string { return "https://platform.test/api/openai/v1" },
			PwCLI:       func() string { return "pw" },
			Context:     func() (string, error) { return c.ctx, c.err },
		})
		got, err := p.pwTarget("")
		term, terr := p.InteractiveCommand("cluster-a", "", "")
		_, cerr := p.Command("cluster-a", "", []string{"true"})
		if c.want == nil {
			if err != refused || terr != refused || cerr == nil || !strings.Contains(cerr.Error(), refused.Error()) {
				t.Errorf("%s: %v / %v / %v, want refused", c.what, err, terr, cerr)
			}
			continue
		}
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: %v %v, want %v", c.what, got, err, c.want)
		}
		if terr != nil || !slices.Equal(term.Args[2:len(term.Args)-1], c.want) {
			t.Errorf("%s: the terminal %v %v, want %v", c.what, term, terr, c.want)
		}
		if cerr != nil {
			t.Errorf("%s: Command: %v", c.what, cerr)
		}
	}
	// With the person's key, the context is not asked for.
	p := New(Options{Getenv: func(string) string { return "" }, GatewayBase: func() string { return "https://platform.test/api/openai/v1" },
		PwCLI: func() string { return "pw" }, Context: func() (string, error) { return "", refused }})
	if got, err := p.pwTarget("user-key"); err != nil || !slices.Equal(got, []string{"--platform-host", "platform.test"}) {
		t.Errorf("with a key: %v %v", got, err)
	}
}
