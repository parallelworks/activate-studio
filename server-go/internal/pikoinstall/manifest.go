package pikoinstall

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
)

// MaxManifest is the most of a manifest that is read.
const MaxManifest = 1 << 20

// Envelope is the platform's /cli/manifest.json: a payload and its
// signature by the key keyId names.
type Envelope struct {
	SchemaVersion int    `json:"schemaVersion"`
	KeyID         string `json:"keyId"`
	Payload       []byte `json:"payload"`
	Signature     []byte `json:"signature"`
}

// Manifest is a verified payload: the release and each binary's digest.
type Manifest struct {
	SchemaVersion  int               `json:"schemaVersion"`
	CreatedAt      string            `json:"createdAt"`
	BuildVersion   string            `json:"buildVersion"`
	ReleaseVersion string            `json:"releaseVersion"`
	Commit         string            `json:"commit"`
	Binaries       map[string]Binary `json:"binaries"`
}

// Binary is one file of a release as the manifest lists it.
type Binary struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

var (
	hexDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)
	versionRe = regexp.MustCompile(`^v\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`)
)

// ErrUnsigned is a manifest no trusted key signed.
var ErrUnsigned = errors.New("the platform's CLI manifest is not signed by a key this Studio trusts")

// Verify reads raw as an envelope and returns its payload where one of keys
// signed it, and only then.
func Verify(raw []byte, keys []ed25519.PublicKey) (*Manifest, error) {
	if len(raw) > MaxManifest {
		return nil, errors.New("the platform's CLI manifest is too large")
	}
	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("the platform's CLI manifest could not be read: %w", err)
	}
	if env.SchemaVersion != 1 {
		return nil, fmt.Errorf("the platform's CLI manifest is of schema %d, which this Studio does not read", env.SchemaVersion)
	}
	if len(env.Signature) != ed25519.SignatureSize {
		return nil, ErrUnsigned
	}
	signed := false
	for _, k := range keys {
		if keyID(k) == env.KeyID && ed25519.Verify(k, env.Payload, env.Signature) {
			signed = true
			break
		}
	}
	if !signed {
		return nil, ErrUnsigned
	}
	var m Manifest
	if err := json.Unmarshal(env.Payload, &m); err != nil {
		return nil, fmt.Errorf("the platform's CLI manifest could not be read: %w", err)
	}
	if !versionRe.MatchString(m.ReleaseVersion) {
		return nil, fmt.Errorf("the platform's CLI manifest names no release version")
	}
	return &m, nil
}

// BinaryName is pw's file for goos and goarch as the manifest names it;
// "" where the platform builds none.
func BinaryName(goos, goarch string) string {
	switch goos {
	case "darwin", "linux":
	case "windows":
		if goarch == "amd64" || goarch == "arm64" {
			return "pw-windows-" + goarch + ".exe"
		}
		return ""
	default:
		return ""
	}
	if goarch != "amd64" && goarch != "arm64" {
		return ""
	}
	return "pw-" + goos + "-" + goarch
}

// For is this computer's file in m, checked to be well formed.
func (m *Manifest) For(name string) (Binary, error) {
	b, ok := m.Binaries[name]
	if !ok || name == "" {
		return Binary{}, fmt.Errorf("the platform's CLI release %s has no %s", m.ReleaseVersion, nameOr(name))
	}
	if !hexDigest.MatchString(b.SHA256) || b.Size <= 0 || b.Size > MaxBinary {
		return Binary{}, fmt.Errorf("the platform's CLI manifest lists %s wrongly", name)
	}
	return b, nil
}

func nameOr(n string) string {
	if n == "" {
		return "file for this computer"
	}
	return n
}
