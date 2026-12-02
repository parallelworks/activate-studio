package ragendpoint

import (
	"slices"
	"testing"
)

// The platform the endpoint registers on is named outright: PW_CONTEXT as
// an explicit --context, else PW_PLATFORM_HOST, which the CLI honors by
// itself; neither, and nothing is registered.
func TestExplicitPlatformTarget(t *testing.T) {
	for _, c := range []struct {
		env    map[string]string
		args   []string
		detail string
		ok     bool
	}{
		{map[string]string{}, nil, "", false},
		{map[string]string{"PW_CONTEXT": "activate"}, []string{"--context", "activate"}, "context activate", true},
		{map[string]string{"PW_PLATFORM_HOST": "activate.example.org"}, nil, "platform activate.example.org", true},
	} {
		_, e, _ := setup(t, c.env, `{"ragProxyEnabled":false}`)
		args, detail, ok := e.target()
		if !slices.Equal(args, c.args) || detail != c.detail || ok != c.ok {
			t.Errorf("%v: %q %q %v", c.env, args, detail, ok)
		}
	}
}
