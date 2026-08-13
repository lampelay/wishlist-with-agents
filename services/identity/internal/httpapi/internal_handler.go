// Package httpapi — internal handlers.
package httpapi

import (
	"net/http"
	"strings"

	"github.com/wishlist/identity/internal/app"
	"github.com/wishlist/identity/internal/domain/apperrors"
	"github.com/wishlist/identity/internal/domain/identifier"
	"github.com/wishlist/identity/internal/jwt"
)

// InternalHandler bundles the deps for /internal/*.
type InternalHandler struct {
	Users               *app.UserService
	Auth                *app.AuthService
	Verifier            jwt.Verifier
	AllowedContactAudiences []string
}

// JWKS handles GET /internal/jwks.json.
func (h *InternalHandler) JWKS(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// Fetch the active key from the auth path. For slice 1 the key
	// is loaded via the verifier's key store.
	keys, err := h.currentKeys(r)
	if err != nil {
		writeError(r.Context(), w, r, err)
		return
	}
	writeJSONOK(w, http.StatusOK, map[string]any{"keys": keys})
}

// GetUserByID handles GET /internal/users/{id} (JWT required).
func (h *InternalHandler) GetUserByID(w http.ResponseWriter, r *http.Request, userID string) {
	uid, err := identifier.ParseUserID(userID)
	if err != nil {
		writeError(r.Context(), w, r, apperrors.New(apperrors.KindValidation, "invalid_user_id", "userId is not a valid id"))
		return
	}
	u, err := h.Users.GetByID(r.Context(), uid)
	if err != nil {
		writeError(r.Context(), w, r, err)
		return
	}
	writeJSONOK(w, http.StatusOK, toUserPublic(u))
}

// GetUserContact handles GET /internal/users/{id}/contact.
func (h *InternalHandler) GetUserContact(w http.ResponseWriter, r *http.Request, userID string, audience string) {
	if !h.audienceAllowed(audience) {
		writeError(r.Context(), w, r, apperrors.New(apperrors.KindForbidden, "audience_not_allowed", "audience is not allowed for contact lookup"))
		return
	}
	uid, err := identifier.ParseUserID(userID)
	if err != nil {
		writeError(r.Context(), w, r, apperrors.New(apperrors.KindValidation, "invalid_user_id", "userId is not a valid id"))
		return
	}
	email, err := h.Users.GetContact(r.Context(), uid)
	if err != nil {
		writeError(r.Context(), w, r, err)
		return
	}
	include := r.URL.Query().Get("include")
	contact := UserContact{UserID: uid.String()}
	if include == "" || strings.Contains(include, "email") {
		contact.Email = email.String()
	}
	writeJSONOK(w, http.StatusOK, contact)
}

// audienceAllowed checks the audience against the allow-list.
func (h *InternalHandler) audienceAllowed(audience string) bool {
	for _, a := range h.AllowedContactAudiences {
		if a == audience {
			return true
		}
	}
	return false
}

// currentKeys returns the active JWKs. For slice 1 we have at most
// one active key; this will expand to handle key rotation.
func (h *InternalHandler) currentKeys(r *http.Request) ([]jwt.JSONWebKey, error) {
	// The verifier is the JWT service; it exposes
	// ActivePublicKeys for the JWKS endpoint.
	if s, ok := h.Verifier.(*jwt.Service); ok {
		return s.ActivePublicKeys(r.Context())
	}
	return nil, nil
}
