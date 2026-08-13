// Package credential implements Argon2id password hashing as
// specified by ADR 0004 and the `Password` schema in
// contracts/openapi/identity.yaml.
//
// Parameters are intentionally pinned.
//
// WARNING: changing any of these values is a breaking change because
// hashes are stored verbatim. When we need to roll parameters, add a
// new row to the `credential_versions` table and migrate by
// re-hashing on next successful login.
package credential

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Parameters pinned for slice 1. See README for the breaking-change
// plan when these change.
const (
	MemoryKB     = 64 * 1024 // 64 MiB
	Iterations   = 3
	Parallelism  = 4
	SaltBytes    = 16
	KeyBytes     = 32
	HashEncoding = "argon2id"
)

// MinPasswordLength matches the contract's Password.minLength.
const MinPasswordLength = 12

// Hash is the stored form of a password. It is self-describing so the
// hashtype can be selected at Verify time without a separate column.
type Hash struct {
	memory     uint32
	iterations uint32
	parallelism uint8
	salt       []byte
	key        []byte
}

// Encode serialises the hash to the canonical Argon2 encoded form:
//
//	$argon2id$v=19$m=65536,t=3,p=4$<salt-b64>$<key-b64>
func (h *Hash) Encode() string {
	salt := base64.RawStdEncoding.EncodeToString(h.salt)
	key := base64.RawStdEncoding.EncodeToString(h.key)
	return fmt.Sprintf("$%s$v=%d$m=%d,t=%d,p=%d$%s$%s",
		HashEncoding, argon2.Version, h.memory, h.iterations, h.parallelism, salt, key)
}

// HashPassword validates a plaintext password and returns its
// Argon2id hash. The plaintext is never persisted.
func HashPassword(plain string) (*Hash, error) {
	if err := ValidatePassword(plain); err != nil {
		return nil, err
	}
	salt := make([]byte, SaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("read random salt: %w", err)
	}
	key := argon2.IDKey([]byte(plain), salt, Iterations, MemoryKB, Parallelism, KeyBytes)
	return &Hash{
		memory:      MemoryKB,
		iterations:  Iterations,
		parallelism: Parallelism,
		salt:        salt,
		key:         key,
	}, nil
}

// VerifyPassword compares a plaintext password against an encoded
// hash. It is constant-time over the lengths of the two derived
// keys to defeat timing attacks.
func VerifyPassword(plain, encoded string) (bool, error) {
	h, err := Decode(encoded)
	if err != nil {
		return false, err
	}
	want := argon2.IDKey([]byte(plain), h.salt, h.iterations, h.memory, h.parallelism, uint32(len(h.key)))
	return subtle.ConstantTimeCompare(want, h.key) == 1, nil
}

// Decode parses an encoded Argon2 hash string.
func Decode(encoded string) (*Hash, error) {
	if encoded == "" {
		return nil, errors.New("empty hash")
	}
	parts := strings.Split(encoded, "$")
	// Expected layout: ["", "argon2id", "v=19", "m=65536,t=3,p=4", "<salt>", "<key>"]
	if len(parts) != 6 {
		return nil, errors.New("invalid hash format")
	}
	if parts[1] != HashEncoding {
		return nil, errors.New("unsupported hash type")
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil {
		return nil, fmt.Errorf("parse version: %w", err)
	}
	if version != argon2.Version {
		return nil, errors.New("unsupported argon2 version")
	}
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return nil, fmt.Errorf("parse parameters: %w", err)
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return nil, fmt.Errorf("decode salt: %w", err)
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return nil, fmt.Errorf("decode key: %w", err)
	}
	return &Hash{
		memory:      m,
		iterations:  t,
		parallelism: p,
		salt:        salt,
		key:         key,
	}, nil
}

// ValidatePassword implements the contract's Password constraints:
// minimum 12 chars, require at least one lowercase, one uppercase,
// one digit. The contract makes this a non-relaxable schema, so
// relaxing validation here is a breaking change.
func ValidatePassword(p string) error {
	if len(p) < MinPasswordLength {
		return fmt.Errorf("password must be at least %d characters", MinPasswordLength)
	}
	if len(p) > 256 {
		return errors.New("password too long")
	}
	var lower, upper, digit bool
	for _, r := range p {
		switch {
		case r >= 'a' && r <= 'z':
			lower = true
		case r >= 'A' && r <= 'Z':
			upper = true
		case r >= '0' && r <= '9':
			digit = true
		}
	}
	if !(lower && upper && digit) {
		return errors.New("password must contain a lowercase, uppercase, and digit")
	}
	return nil
}
