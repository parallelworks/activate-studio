package pwcode

import (
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

// TestTheBridgeNamesThePlatformWithItsPort: the bridge's pw ssh names the
// Studio's platform with its port where it is https and not on 443.
func TestTheBridgeNamesThePlatformWithItsPort(t *testing.T) {
	for _, c := range []struct{ base, want string }{
		{"https://platform.test:8443/api/openai/v1", "platform.test:8443"},
		{"https://platform.test/api/openai/v1", "platform.test"},
		{"http://platform.test:8080/api/openai/v1", "platform.test"},
	} {
		env := map[string]string{"PW_GATEWAY_URL": c.base}
		p := platform.New(platform.Options{IndexBase: t.TempDir(), Home: t.TempDir(), LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }})
		if got := New(p).platformHost(); got != c.want {
			t.Errorf("%s: %q, want %q", c.base, got, c.want)
		}
	}
}
