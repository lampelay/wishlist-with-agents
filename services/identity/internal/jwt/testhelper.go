// Package jwt — test helpers.
package jwt

import (
	"crypto/rand"
	"crypto/rsa"
	"time"
)

// GenerateTestKey returns a fresh RSA-2048 keypair tagged with a
// fixed kid, suitable for unit tests. The kid is "test-kid" so the
// test fixtures can target it deterministically.
func GenerateTestKey() (*StoredKey, *rsa.PrivateKey, error) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, nil, err
	}
	return &StoredKey{
		KID:        "test-kid",
		Algorithm:  "RS256",
		PublicKey:  &priv.PublicKey,
		PrivateKey: priv,
		CreatedAt:  time.Now().UTC(),
	}, priv, nil
}
