// Package bridge guards the server's private routes, the ones only its own
// helper processes call (the gufi_vt subcommand's /internal/gufi-vt). One
// secret, made at start or taken from STUDIO_BRIDGE_SECRET, is handed to
// those processes; paths under a registered private prefix are refused to
// any request without it, so a browser can never reach them.
package bridge

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
)

// Header carries the secret on every bridge request.
const Header = "X-Studio-Bridge-Secret"

var (
	mu       sync.Mutex
	secret   string
	prefixes []string
)

// Secret returns the process's bridge secret, made on first use.
func Secret() string {
	mu.Lock()
	defer mu.Unlock()
	if secret == "" {
		if s := os.Getenv("STUDIO_BRIDGE_SECRET"); s != "" {
			secret = s
		} else {
			b := make([]byte, 32)
			if _, err := rand.Read(b); err != nil {
				panic("bridge: no randomness: " + err.Error())
			}
			secret = hex.EncodeToString(b)
		}
	}
	return secret
}

// RegisterPrivatePrefix marks a path prefix as bridge only.
func RegisterPrivatePrefix(p string) {
	mu.Lock()
	defer mu.Unlock()
	if !slices.Contains(prefixes, p) {
		prefixes = append(prefixes, p)
	}
}

// IsPrivate reports whether path is under a bridge-only prefix.
func IsPrivate(path string) bool {
	mu.Lock()
	defer mu.Unlock()
	for _, p := range prefixes {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

// Authorized reports whether r carries the bridge secret.
func Authorized(r *http.Request) bool {
	got := r.Header.Get(Header)
	return got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(Secret())) == 1
}

// Sign adds the secret to an outgoing bridge request.
func Sign(r *http.Request) { r.Header.Set(Header, Secret()) }
