package pwstand

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net/http"
	"os"
	"time"
)

// The platform's sign-in tokens, for a Studio with sign-in on (AUTH_JWKS_URL,
// AUTH_ISSUER, AUTH_AUDIENCE): a key pair made for the run, the JWKS the
// Studio verifies against, and tokens for each account. Nothing here is
// kept in the repository.

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// Keygen writes a new RSA key pair.
func Keygen(priv, pub string) error {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return err
	}
	if err := os.WriteFile(priv, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}), 0o600); err != nil {
		return err
	}
	pb, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if err != nil {
		return err
	}
	return os.WriteFile(pub, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pb}), 0o644)
}

// ServeJWKS serves the public key at /jwks.
func ServeJWKS(addr, pub string) error {
	b, err := os.ReadFile(pub)
	if err != nil {
		return err
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return errors.New(pub + ": no PEM")
	}
	pk, err := x509.ParsePKIXPublicKey(blk.Bytes)
	if err != nil {
		return err
	}
	rk, ok := pk.(*rsa.PublicKey)
	if !ok {
		return errors.New(pub + ": not RSA")
	}
	doc, _ := json.Marshal(map[string]any{"keys": []any{map[string]any{
		"kty": "RSA", "kid": "stand-1", "use": "sig", "alg": "RS256",
		"n": b64(rk.N.Bytes()), "e": b64(big.NewInt(int64(rk.E)).Bytes()),
	}}})
	mux := http.NewServeMux()
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(doc)
	})
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	return srv.ListenAndServe()
}

// Mint is a signed token for user, issuer iss and audience aud, valid for
// ttl (negative: already expired).
func Mint(priv, user, iss, aud string, ttl time.Duration) (string, error) {
	b, err := os.ReadFile(priv)
	if err != nil {
		return "", err
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return "", errors.New(priv + ": no PEM")
	}
	k, err := x509.ParsePKCS1PrivateKey(blk.Bytes)
	if err != nil {
		return "", err
	}
	h, _ := json.Marshal(map[string]any{"alg": "RS256", "typ": "JWT", "kid": "stand-1"})
	now := time.Now()
	c, _ := json.Marshal(map[string]any{"iss": iss, "aud": aud, "sub": "user:" + user, "preferred_username": user,
		"iat": now.Unix(), "exp": now.Add(ttl).Unix()})
	in := b64(h) + "." + b64(c)
	d := sha256.Sum256([]byte(in))
	s, err := rsa.SignPKCS1v15(rand.Reader, k, crypto.SHA256, d[:])
	if err != nil {
		return "", err
	}
	return in + "." + b64(s), nil
}
