package chat

import (
	"strings"
	"testing"
)

// useCurl has the scripts the Studio runs on a machine take path as the
// system's curl (/usr/bin/curl) for the test: a path that is not there
// sends them to the curl on the PATH, such as a test's stand-in.
func useCurl(t *testing.T, path string) {
	t.Helper()
	vars := []*string{&bridgeShim, &bridgeFetchScript, &bridgeReachProbe, &bridgeLook, &setupCurlCheck}
	was := make([]string, len(vars))
	for i, v := range vars {
		was[i] = *v
		*v = strings.ReplaceAll(*v, "/usr/bin/curl", path)
	}
	t.Cleanup(func() {
		for i, v := range vars {
			*v = was[i]
		}
	})
}

// noSystemCurl: the machine has no /usr/bin/curl, so the curl on the PATH
// is used, as before the Studio preferred the system's.
func noSystemCurl(t *testing.T) { useCurl(t, "/nonexistent/usr/bin/curl") }

// curlUsed's words for each case.
func TestCurlUsed(t *testing.T) {
	for _, c := range []struct{ used, tls, onPath, want string }{
		{"/usr/bin/curl", "OpenSSL/3.5.8", "/usr/bin/curl", "The curl used: /usr/bin/curl, OpenSSL/3.5.8."},
		{"/usr/bin/curl", "OpenSSL/3.5.8", "/opt/conda/bin/curl", "The curl used: /usr/bin/curl, OpenSSL/3.5.8; /opt/conda/bin/curl, first on the PATH, was passed over."},
		{"/opt/conda/bin/curl", "OpenSSL/1.1.1k", "/opt/conda/bin/curl", "The curl used: /opt/conda/bin/curl, OpenSSL/1.1.1k, as there is no /usr/bin/curl."},
		{"/usr/bin/curl", "", "", "The curl used: /usr/bin/curl, its TLS library unknown."},
		{"", "", "", ""},
	} {
		if got := curlUsed(c.used, c.tls, c.onPath); got != c.want {
			t.Errorf("%q", got)
		}
	}
}
