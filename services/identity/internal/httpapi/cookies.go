// Package httpapi — cookie helpers.
package httpapi

import (
	"fmt"
	"net/http"
	"time"
)

// Cookie names. The `__Host-` prefix forces Secure + Path=/ + no
// Domain attribute, per the contract.
const (
	SessionCookieName = "__Host-session"
	CSRFCookieName    = "__Host-csrf"
)

// SetSessionCookies writes both `__Host-session` (HttpOnly) and
// `__Host-csrf` (non-HttpOnly) cookies. The CSRF token is exposed
// to the JS so the browser can echo it in X-CSRF-Token.
func SetSessionCookies(w http.ResponseWriter, sessionID, csrfToken string, ttl time.Duration) {
	exp := time.Now().Add(ttl).UTC()
	// __Host-session: HttpOnly, Secure, SameSite=Lax.
	w.Header().Add("Set-Cookie", buildCookie(SessionCookieName, sessionID, exp, true, true))
	// __Host-csrf: NOT HttpOnly, Secure, SameSite=Lax.
	w.Header().Add("Set-Cookie", buildCookie(CSRFCookieName, csrfToken, exp, false, true))
}

// ClearSessionCookies expires both cookies.
func ClearSessionCookies(w http.ResponseWriter) {
	exp := time.Unix(0, 0).UTC()
	w.Header().Add("Set-Cookie", buildCookie(SessionCookieName, "", exp, true, true))
	w.Header().Add("Set-Cookie", buildCookie(CSRFCookieName, "", exp, false, true))
}

func buildCookie(name, value string, exp time.Time, httpOnly, secure bool) string {
	// RFC 1123 date format for the expires attribute.
	expires := exp.Format(http.TimeFormat)
	parts := []string{
		fmt.Sprintf("%s=%s", name, value),
		fmt.Sprintf("Path=/"),
		fmt.Sprintf("Expires=%s", expires),
		"SameSite=Lax",
	}
	if httpOnly {
		parts = append(parts, "HttpOnly")
	}
	if secure {
		parts = append(parts, "Secure")
	}
	return joinAttr(parts)
}

func joinAttr(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += "; "
		}
		out += p
	}
	return out
}
