//go:build integration

package testkit

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
)

// Do runs a single request through the test handler. Cookies set
// on the response are stored in `jar`; tests inspect them by name.
func Do(t *testing.T, h http.Handler, req *http.Request, jar *CookieJar) *http.Response {
	t.Helper()
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	resp := rr.Result()
	if jar != nil {
		for _, c := range resp.Cookies() {
			jar.Set(c)
		}
	}
	return resp
}

// CookieJar is a minimal in-memory jar that survives a single test.
// Tests build it once per test; NewServer does not own it.
type CookieJar struct {
	cookies map[string]*http.Cookie
}

// NewCookieJar returns an empty jar.
func NewCookieJar() *CookieJar {
	return &CookieJar{cookies: map[string]*http.Cookie{}}
}

// Set stores a cookie by name. Later Set wins.
func (j *CookieJar) Set(c *http.Cookie) { j.cookies[c.Name] = c }

// Get returns the cookie with the given name, or nil.
func (j *CookieJar) Get(name string) *http.Cookie {
	if j == nil {
		return nil
	}
	return j.cookies[name]
}

// AddCookiesTo attaches every cookie in the jar to req.
func (j *CookieJar) AddCookiesTo(req *http.Request) {
	if j == nil {
		return
	}
	for _, c := range j.cookies {
		req.AddCookie(c)
	}
}

// JSONBody marshals body as JSON. Tests use it to build POST payloads.
func JSONBody(t *testing.T, body any) io.Reader {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("JSONBody marshal: %v", err)
	}
	return bytes.NewReader(b)
}

// ReadJSON decodes the response body into v. Closes the body.
func ReadJSON(t *testing.T, resp *http.Response, v any) {
	t.Helper()
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if v != nil {
		if err := json.Unmarshal(b, v); err != nil {
			t.Fatalf("decode body %q: %v", string(b), err)
		}
	}
}
