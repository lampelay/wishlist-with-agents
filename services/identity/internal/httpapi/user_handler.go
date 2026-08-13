// Package httpapi — user handler.
package httpapi

import (
	"net/http"
	"strings"
	"time"

	"github.com/wishlist/identity/internal/app"
	"github.com/wishlist/identity/internal/domain/apperrors"
	"github.com/wishlist/identity/internal/domain/identifier"
)

// UserHandler bundles the deps for /v1/users/me and the cookie
// resolution middleware.
type UserHandler struct {
	Users    *app.UserService
	Auth     *app.AuthService
	Resolver SessionResolver
}

// SessionResolver resolves the cookie-shaped session to a user AND
// the underlying session id. Implementations MUST enforce the CSRF
// check on non-GET verbs and reject callers accordingly.
type SessionResolver interface {
	Resolve(r *http.Request) (identifier.UserID, identifier.SessionID, error)
}

// Me handles GET /v1/users/me.
func (h *UserHandler) Me(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	uid, _, err := h.Resolver.Resolve(r)
	if err != nil {
		writeError(r.Context(), w, r, err)
		return
	}
	u, err := h.Users.GetByID(r.Context(), uid)
	if err != nil {
		writeError(r.Context(), w, r, err)
		return
	}
	writeJSONOK(w, http.StatusOK, toUserPublic(u))
}

// GetUserByID handles GET /internal/users/{id}.
func (h *UserHandler) GetUserByID(w http.ResponseWriter, r *http.Request, userID string) {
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
func (h *UserHandler) GetUserContact(w http.ResponseWriter, r *http.Request, userID string, allowedAudiences []string) {
	// Audience gating is done by the auth middleware; this handler
	// only renders the body.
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
	if strings.Contains(include, "phone") {
		// Phone is reserved for future use; the contract says
		// the field is reserved but MVP never returns it.
		contact.Phone = ""
	}
	_ = allowedAudiences
	writeJSONOK(w, http.StatusOK, contact)
}

// ValidateSession handles POST /internal/sessions/validate.
func (h *UserHandler) ValidateSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SessionID string `json:"sessionId"`
	}
	if err := DecodeJSON(r, &req); err != nil {
		writeError(r.Context(), w, r, apperrors.New(apperrors.KindValidation, "invalid_envelope", "Body is not valid JSON"))
		return
	}
	sid, err := identifier.ParseSessionID(req.SessionID)
	if err != nil {
		writeError(r.Context(), w, r, apperrors.New(apperrors.KindUnauthorized, "invalid_session", "Session is invalid"))
		return
	}
	sess, err := h.Auth.Sessions.FindSessionByID(r.Context(), sid)
	if err != nil {
		writeError(r.Context(), w, r, apperrors.New(apperrors.KindUnauthorized, "invalid_session", "Session is invalid"))
		return
	}
	if !sess.IsActive(time.Now().UTC()) {
		writeError(r.Context(), w, r, apperrors.New(apperrors.KindUnauthorized, "invalid_session", "Session is invalid"))
		return
	}
	writeJSONOK(w, http.StatusOK, struct {
		UserID    string `json:"userId"`
		ExpiresAt string `json:"expiresAt"`
	}{
		UserID:    sess.UserID().String(),
		ExpiresAt: sess.ExpiresAt().UTC().Format(time.RFC3339),
	})
}
