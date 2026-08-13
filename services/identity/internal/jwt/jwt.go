// Package jwt implements the internal-jwt issuer and verifier.
// The token is RS256, 5-minute TTL, audience-bound. The keypair
// is loaded from the database (the keys table) on startup so all
// instances of identity in a cluster share the same `kid`.
package jwt

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/wishlist/identity/internal/domain/identifier"
)

// Claims is the canonical JWT body. The "aud" field is a string
// and matches the target service per ADR 0004.
type Claims struct {
	Subject string `json:"sub"`
	Audience string `json:"aud"`
	ExpiresAt int64 `json:"exp"`
	IssuedAt  int64 `json:"iat"`
	Issuer    string `json:"iss"`
}

// Issuer is the port used by the application layer to mint tokens.
type Issuer interface {
	IssueToken(ctx context.Context, subject identifier.UserID, audience string, ttl time.Duration) (string, time.Time, error)
}

// Verifier is the port used by the HTTP layer to check tokens.
type Verifier interface {
	Verify(ctx context.Context, token string, expectedAudience string) (*Claims, error)
}

// KeyStore is the persistence port for the JWKS keypair.
type KeyStore interface {
	// LoadOrCreate returns the active signing key. If the table is
	// empty, a new key is generated and persisted.
	LoadOrCreate(ctx context.Context) (*StoredKey, error)
	// FindByKID returns the key for the given kid (used for verify).
	FindByKID(ctx context.Context, kid string) (*StoredKey, error)
}

// StoredKey is the persisted key row.
type StoredKey struct {
	KID         string
	Algorithm   string
	PublicKey   *rsa.PublicKey
	PrivateKey  *rsa.PrivateKey
	CreatedAt   time.Time
}

// JSONWebKey is the public projection of a stored key, used in
// the JWKS endpoint.
type JSONWebKey struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	N   string `json:"n"`
	E   string `json:"e"`
}

// PublicJWK returns the public JWK form.
func (s *StoredKey) PublicJWK() JSONWebKey {
	return JSONWebKey{
		Kty: "RSA",
		Kid: s.KID,
		Use: "sig",
		Alg: s.Algorithm,
		N:   base64.RawURLEncoding.EncodeToString(s.PublicKey.N.Bytes()),
		E:   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(s.PublicKey.E)).Bytes()),
	}
}

// HS256NotAllowed is a sentinel returned when the token header
// declares an unsupported algorithm.
var ErrUnsupportedAlgorithm = errors.New("unsupported algorithm")

// ErrTokenInvalid is the generic error returned for any verify-time
// failure. We do not leak which check failed to the client.
var ErrTokenInvalid = errors.New("invalid token")

// Service is the public jwt service. It implements Issuer and Verifier.
type Service struct {
	Keys       KeyStore
	Issuer     string
}

// IssueToken mints a JWT signed by the active key.
func (s *Service) IssueToken(ctx context.Context, subject identifier.UserID, audience string, ttl time.Duration) (string, time.Time, error) {
	if subject.String() == "" {
		return "", time.Time{}, errors.New("subject is required")
	}
	if audience == "" {
		return "", time.Time{}, errors.New("audience is required")
	}
	if ttl <= 0 || ttl > 10*time.Minute {
		return "", time.Time{}, errors.New("ttl out of range")
	}
	key, err := s.Keys.LoadOrCreate(ctx)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("load signing key: %w", err)
	}
	now := time.Now().UTC()
	exp := now.Add(ttl)
	claims := Claims{
		Subject:   subject.String(),
		Audience:  audience,
		ExpiresAt: exp.Unix(),
		IssuedAt:  now.Unix(),
		Issuer:    s.Issuer,
	}
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"sub": claims.Subject,
		"aud": claims.Audience,
		"exp": claims.ExpiresAt,
		"iat": claims.IssuedAt,
		"iss": claims.Issuer,
	})
	token.Header["kid"] = key.KID
	signed, err := token.SignedString(key.PrivateKey)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("sign token: %w", err)
	}
	return signed, exp, nil
}

// Verify checks the token signature, expiry, and audience.
func (s *Service) Verify(ctx context.Context, raw string, expectedAudience string) (*Claims, error) {
	if raw == "" {
		return nil, ErrTokenInvalid
	}
	parsed, err := jwt.Parse(raw, func(t *jwt.Token) (interface{}, error) {
		if t.Method.Alg() != "RS256" {
			return nil, ErrUnsupportedAlgorithm
		}
		kid, ok := t.Header["kid"].(string)
		if !ok || kid == "" {
			return nil, ErrTokenInvalid
		}
		key, err := s.Keys.FindByKID(ctx, kid)
		if err != nil {
			return nil, ErrTokenInvalid
		}
		return &key.PublicKey, nil
	}, jwt.WithExpirationRequired(), jwt.WithValidMethods([]string{"RS256"}))
	if err != nil || !parsed.Valid {
		return nil, ErrTokenInvalid
	}
	mc, ok := parsed.Claims.(jwt.MapClaims)
	if !ok {
		return nil, ErrTokenInvalid
	}
	aud, _ := mc["aud"].(string)
	if aud != expectedAudience {
		return nil, ErrTokenInvalid
	}
	sub, _ := mc["sub"].(string)
	expFloat, _ := mc["exp"].(float64)
	iatFloat, _ := mc["iat"].(float64)
	iss, _ := mc["iss"].(string)
	return &Claims{
		Subject:   sub,
		Audience:  aud,
		ExpiresAt: int64(expFloat),
		IssuedAt:  int64(iatFloat),
		Issuer:    iss,
	}, nil
}

// ActivePublicKeys returns the JWKs of every active key. For slice 1
// there is exactly one active key; the slice-2 rotation will introduce
// a secondary key during a grace period.
func (s *Service) ActivePublicKeys(ctx context.Context) ([]JSONWebKey, error) {
	k, err := s.Keys.LoadOrCreate(ctx)
	if err != nil {
		return nil, err
	}
	return []JSONWebKey{k.PublicJWK()}, nil
}

// BootstrapKey ensures the signing key exists. It is called at
// startup so the JWKS endpoint is immediately ready and the issuer
// has a valid key.
func (s *Service) BootstrapKey(ctx context.Context) error {
	_, err := s.Keys.LoadOrCreate(ctx)
	return err
}

// PostgresKeyStore is the standard implementation backed by a
// Postgres connection.
type PostgresKeyStore struct {
	DB *sql.DB
}

// LoadOrCreate returns the active signing key. If no key exists,
// a new RSA-2048 key is generated and persisted. The key is the
// SINGLE source of truth for the cluster; rotating it requires a
// new row and a separate `kid` activation step (slice 2).
func (p *PostgresKeyStore) LoadOrCreate(ctx context.Context) (*StoredKey, error) {
	row := p.DB.QueryRowContext(ctx, `SELECT kid, algorithm, public_pem, private_pem, created_at FROM jwt_keys WHERE active = TRUE ORDER BY created_at DESC LIMIT 1`)
	var kid, alg, pubPEM, privPEM string
	var createdAt time.Time
	if err := row.Scan(&kid, &alg, &pubPEM, &privPEM, &createdAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return p.createKey(ctx)
		}
		return nil, fmt.Errorf("query signing key: %w", err)
	}
	pubKey, err := decodePublicKey(pubPEM)
	if err != nil {
		return nil, fmt.Errorf("decode public key: %w", err)
	}
	privKey, err := decodePrivateKey(privPEM)
	if err != nil {
		return nil, fmt.Errorf("decode private key: %w", err)
	}
	return &StoredKey{
		KID:        kid,
		Algorithm:  alg,
		PublicKey:  pubKey,
		PrivateKey: privKey,
		CreatedAt:  createdAt,
	}, nil
}

// FindByKID returns the key for a given kid.
func (p *PostgresKeyStore) FindByKID(ctx context.Context, kid string) (*StoredKey, error) {
	row := p.DB.QueryRowContext(ctx, `SELECT kid, algorithm, public_pem, private_pem, created_at FROM jwt_keys WHERE kid = $1`, kid)
	var kidOut, alg, pubPEM, privPEM string
	var createdAt time.Time
	if err := row.Scan(&kidOut, &alg, &pubPEM, &privPEM, &createdAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrTokenInvalid
		}
		return nil, fmt.Errorf("query key by kid: %w", err)
	}
	pubKey, err := decodePublicKey(pubPEM)
	if err != nil {
		return nil, fmt.Errorf("decode public key: %w", err)
	}
	return &StoredKey{
		KID:        kidOut,
		Algorithm:  alg,
		PublicKey:  pubKey,
		CreatedAt:  createdAt,
	}, nil
}

func (p *PostgresKeyStore) createKey(ctx context.Context) (*StoredKey, error) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, fmt.Errorf("generate rsa key: %w", err)
	}
	privPEM, err := encodePrivateKey(priv)
	if err != nil {
		return nil, err
	}
	pubPEM, err := encodePublicKey(&priv.PublicKey)
	if err != nil {
		return nil, err
	}
	kid := computeKID(&priv.PublicKey)
	now := time.Now().UTC()
	_, err = p.DB.ExecContext(ctx, `
		INSERT INTO jwt_keys (kid, algorithm, public_pem, private_pem, active, created_at)
		VALUES ($1, 'RS256', $2, $3, TRUE, $4)
	`, kid, pubPEM, privPEM, now)
	if err != nil {
		return nil, fmt.Errorf("insert signing key: %w", err)
	}
	return &StoredKey{
		KID:        kid,
		Algorithm:  "RS256",
		PublicKey:  &priv.PublicKey,
		PrivateKey: priv,
		CreatedAt:  now,
	}, nil
}

// computeKID returns a stable kid from the public key. The first
// 16 bytes of SHA-256 over the DER-encoded public key, base64url
// without padding. 22 chars; matches the active signing key length.
func computeKID(pub *rsa.PublicKey) string {
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return "kid-unknown"
	}
	sum := sha256.Sum256(der)
	return base64.RawURLEncoding.EncodeToString(sum[:8])
}

// decodePublicKey, decodePrivateKey, encodePublicKey, encodePrivateKey
// are the PEM ↔ key bridges. We use PEM for human-readability in the
// jwt_keys table.

func encodePublicKey(pub *rsa.PublicKey) (string, error) {
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return "", err
	}
	return string(pemEncode("PUBLIC KEY", der)), nil
}

func encodePrivateKey(priv *rsa.PrivateKey) (string, error) {
	der := x509.MarshalPKCS1PrivateKey(priv)
	return string(pemEncode("RSA PRIVATE KEY", der)), nil
}

func decodePublicKey(pem string) (*rsa.PublicKey, error) {
	der, err := pemDecode(pem)
	if err != nil {
		return nil, err
	}
	pub, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, err
	}
	rsaPub, ok := pub.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("not an rsa key")
	}
	return rsaPub, nil
}

func decodePrivateKey(pem string) (*rsa.PrivateKey, error) {
	der, err := pemDecode(pem)
	if err != nil {
		return nil, err
	}
	priv, err := x509.ParsePKCS1PrivateKey(der)
	if err != nil {
		return nil, err
	}
	return priv, nil
}
