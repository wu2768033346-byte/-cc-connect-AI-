package sessiongateway

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"
)

var ErrTokenRequired = errors.New("sessiongateway: token must not be empty")

// Authenticator validates bearer tokens for WebSocket connections.
type Authenticator struct {
	token string
}

// NewAuthenticator creates a token validator. Returns error if token is empty.
func NewAuthenticator(token string) (*Authenticator, error) {
	if strings.TrimSpace(token) == "" {
		return nil, ErrTokenRequired
	}
	return &Authenticator{token: token}, nil
}

// AuthenticateRequest checks the Authorization header for a Bearer token.
// Uses constant-time comparison. Token is never logged.
func (a *Authenticator) AuthenticateRequest(r *http.Request) bool {
	auth := r.Header.Get("Authorization")
	if auth == "" {
		return false
	}
	token, ok := strings.CutPrefix(auth, "Bearer ")
	if !ok {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(strings.TrimSpace(token)), []byte(a.token)) == 1
}

// TokenPresent returns true for logging without revealing the token.
func (a *Authenticator) TokenPresent() bool {
	return a.token != ""
}
