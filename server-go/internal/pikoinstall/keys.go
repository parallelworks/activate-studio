// Package pikoinstall puts pw, which carries piko, on this computer from
// the platform's signed CLI manifest, the way the platform's install.sh
// does, without a shell: the manifest is checked against the release
// key, the file against the manifest's size and SHA-256, and only then is
// it moved into place, in one rename.
package pikoinstall

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
)

// releaseKey is the public key the platform's CLI releases are signed with;
// every pw binary carries it too.
const releaseKey = "iLVAEbxEfTOVPYgI3ddeWWgsNxEUlpUX/0V/lqHVFvg="

// trustedKeys replaces the release key in a build made for a test bed, set
// with -ldflags "-X <this package>.trustedKeys=<base64 key>[,<key>...]".
// A release build leaves it empty, and no environment variable can set it.
var trustedKeys string

// TrustedKeys are the keys a manifest may be signed with: the release key,
// or in a test bed's build only the keys it was built with.
func TrustedKeys() []ed25519.PublicKey {
	from := releaseKey
	if strings.TrimSpace(trustedKeys) != "" {
		from = trustedKeys
	}
	var keys []ed25519.PublicKey
	for _, k := range strings.Split(from, ",") {
		b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(k))
		if err == nil && len(b) == ed25519.PublicKeySize {
			keys = append(keys, ed25519.PublicKey(b))
		}
	}
	return keys
}

// keyID is how a manifest names its key: the first 8 bytes of the key's
// SHA-256, in hex.
func keyID(k ed25519.PublicKey) string {
	sum := sha256.Sum256(k)
	return hex.EncodeToString(sum[:8])
}
