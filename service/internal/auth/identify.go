package auth

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

// ErrUnauthorized wraps every reason a presented credential was refused.
var ErrUnauthorized = errors.New("unauthorized")

// ScopeError is a token that verified but lacks the scope the route needs:
// a 403 insufficient_scope, not a 401. It still wraps ErrUnauthorized.
type ScopeError struct{ Scope string }

func (e *ScopeError) Error() string {
	return fmt.Sprintf("unauthorized: token lacks scope %q", e.Scope)
}
func (e *ScopeError) Unwrap() error { return ErrUnauthorized }

// User is the person behind a sign-in token.
type User struct {
	// Sub is the real person: during impersonation, the actor, never the
	// person they are looking at.
	Sub string
	// Admin is the auth-service admin role. Never set during impersonation.
	Admin bool
}

// Identifier checks tokens for one environment.
type Identifier struct {
	Verifier        *Verifier
	UserAudiences   []string // the 521 SPA client ids
	ServiceAudience string   // report-<env>-svc
}

// HasService says whether the request carries a service token.
func HasService(r *http.Request) bool {
	return strings.TrimSpace(r.Header.Get(ServiceTokenHeader)) != ""
}

// User checks the request's sign-in token. Personal access tokens, ID tokens
// (same issuer, key and audience as an access token) and service tokens are
// refused.
func (id Identifier) User(r *http.Request) (User, error) {
	raw := bearerToken(r)
	if raw == "" {
		return User{}, fmt.Errorf("%w: sign in first", ErrUnauthorized)
	}
	if HasService(r) {
		return User{}, fmt.Errorf("%w: send one credential, not a service token and a user token", ErrUnauthorized)
	}
	tok, err := id.Verifier.verify(r.Context(), raw, "")
	if err != nil {
		return User{}, refused(err)
	}
	claims := tok.PrivateClaims()
	_, isIDToken := claims["azp"]
	amr := stringsOf(claims["amr"])
	switch {
	case !slices.ContainsFunc(tok.Audience(), func(a string) bool { return slices.Contains(id.UserAudiences, a) }):
		err = fmt.Errorf("token audience %v isn't accepted here", tok.Audience())
	case isIDToken || tok.JwtID() == "":
		err = errors.New("an ID token is not a bearer token")
	case slices.Contains(amr, "pat"):
		err = errors.New("personal access tokens aren't accepted here")
	case tok.Expiration().IsZero(): // jwx accepts a token with no exp
		err = errors.New("token has no exp")
	case tok.Subject() == "":
		err = errors.New("token has no sub")
	}
	if err != nil {
		return User{}, refused(err)
	}
	act, impersonating := claims["act"]
	if !impersonating && !slices.Contains(amr, "impersonate") {
		return User{Sub: tok.Subject(), Admin: slices.Contains(stringsOf(claims["roles"]), "admin")}, nil
	}
	m, _ := act.(map[string]any)
	actor, _ := m["sub"].(string)
	if actor == "" {
		return User{}, refused(errors.New("impersonation token names no actor"))
	}
	return User{Sub: actor}, nil
}

// Service checks the request's X-Service-Token for scope. Neither scope
// implies the other: each route names the one it needs.
func (id Identifier) Service(r *http.Request, scope string) error {
	if bearerToken(r) != "" {
		return fmt.Errorf("%w: send one credential, not a service token and a user token", ErrUnauthorized)
	}
	tok, err := id.Verifier.verify(r.Context(), strings.TrimSpace(r.Header.Get(ServiceTokenHeader)), id.ServiceAudience)
	switch {
	case err != nil:
	case tok.Expiration().IsZero():
		err = errors.New("service token has no exp")
	case time.Until(tok.Expiration()) > maxServiceTTL:
		err = errors.New("service token lives longer than 5 minutes")
	case !hasScope(tok, scope):
		err = &ScopeError{Scope: scope}
	}
	if err != nil {
		return refused(err)
	}
	return nil
}

func bearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if len(h) > len(prefix) && strings.EqualFold(h[:len(prefix)], prefix) {
		return strings.TrimSpace(h[len(prefix):])
	}
	return strings.TrimSpace(r.Header.Get("X-Access-Token")) // what the 521 SPAs send
}

func stringsOf(claim any) []string {
	list, _ := claim.([]any)
	var out []string
	for _, v := range list {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// refused is a 401 for a credential that failed its checks. An outage passes
// through as ErrUnavailable: the credential was never judged. So does a
// ScopeError, for a 403.
func refused(err error) error {
	if errors.Is(err, ErrUnavailable) || errors.Is(err, ErrUnauthorized) {
		return err
	}
	return fmt.Errorf("%w: %v", ErrUnauthorized, err)
}
