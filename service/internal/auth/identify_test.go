package auth

import (
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/lestrrat-go/jwx/v2/jwt"
)

const spa = "encounter-builder-web-test"

func identifier(t *testing.T) (Identifier, *testProvider, func(func(*jwt.Builder) *jwt.Builder) string) {
	tp := newTestProvider(t)
	t.Cleanup(tp.close)
	mint := func(with func(*jwt.Builder) *jwt.Builder) string {
		return tp.mint(t, func(b *jwt.Builder) *jwt.Builder {
			return with(b.Audience([]string{spa}).JwtID("ab12").Expiration(time.Now().Add(5 * time.Minute)))
		})
	}
	return Identifier{Verifier: tp.verifier(t), UserAudiences: []string{spa}, ServiceAudience: "report-test-svc"}, tp, mint
}

func TestUser(t *testing.T) {
	t.Parallel()
	id, tp, mint := identifier(t)
	claim := func(kv ...any) string {
		return mint(func(b *jwt.Builder) *jwt.Builder {
			for i := 0; i < len(kv); i += 2 {
				b = b.Claim(kv[i].(string), kv[i+1])
			}
			return b
		})
	}
	actor := map[string]any{"sub": "7"}
	for _, tc := range []struct {
		name, token string
		want        User // zero = refused
	}{
		{"user", claim(), User{Sub: "42"}},
		{"admin", claim("roles", []string{"impersonator", "admin"}), User{Sub: "42", Admin: true}},
		{"another role", claim("roles", []string{"administrator"}), User{Sub: "42"}},
		{"impersonating: the actor, never an admin", claim("act", actor, "amr", []string{"impersonate"}, "roles", []string{"admin"}), User{Sub: "7"}},
		{"act without amr", claim("act", actor, "roles", []string{"admin"}), User{Sub: "7"}},
		{"amr without act", claim("amr", []string{"impersonate"}), User{}},
		{"act without sub", claim("act", map[string]any{}), User{}},
		{"personal token", claim("amr", []string{"pat"}, "roles", []string{"admin"}), User{}},
		{"personal token's own audience", mint(func(b *jwt.Builder) *jwt.Builder { return b.Audience([]string{"encounter-builder-test-api"}) }), User{}},
		{"ID token", claim("azp", spa), User{}},
		{"no jti", claim("jti", ""), User{}},
		{"service token in a user header", mint(func(b *jwt.Builder) *jwt.Builder { return b.Audience([]string{"report-test-svc"}) }), User{}},
		{"no sub", mint(func(b *jwt.Builder) *jwt.Builder { return b.Subject("") }), User{}},
		{"expired", mint(func(b *jwt.Builder) *jwt.Builder { return b.Expiration(time.Now().Add(-time.Hour)) }), User{}},
		{"no exp", tp.mintNoExp(t, spa, ""), User{}},
		{"garbage", "nope", User{}},
		{"none", "", User{}},
	} {
		for _, header := range []string{"Authorization", "X-Access-Token"} {
			r := httptest.NewRequest("GET", "/", nil)
			value := tc.token
			if header == "Authorization" {
				value = "Bearer " + value
			}
			r.Header.Set(header, value)
			got, err := id.User(r)
			if got != tc.want || (err != nil) != (tc.want == User{}) || err != nil && !errors.Is(err, ErrUnauthorized) {
				t.Errorf("%s in %s: %+v %v, want %+v", tc.name, header, got, err, tc.want)
			}
		}
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("X-Access-Token", claim())
	r.Header.Set(ServiceTokenHeader, "x")
	if _, err := id.User(r); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("two credentials: %v", err)
	}
}

func TestService(t *testing.T) {
	t.Parallel()
	id, tp, mint := identifier(t)
	svc := func(aud, scope string, ttl time.Duration) string {
		return mint(func(b *jwt.Builder) *jwt.Builder {
			return b.Audience([]string{aud}).Claim("scope", scope).Expiration(time.Now().Add(ttl))
		})
	}
	const ok, scoped, refused = "ok", "scoped", "refused"
	for _, tc := range []struct{ name, token, want string }{
		{"submit", svc("report-test-svc", "rpt:submit", 5*time.Minute), ok},
		{"triage isn't submit", svc("report-test-svc", "rpt:triage", 5*time.Minute), scoped},
		{"a whole word", svc("report-test-svc", "rpt:submitter xrpt:submit", 5*time.Minute), scoped},
		{"other service", svc("membership-test-svc", "rpt:submit", 5*time.Minute), refused},
		{"a user's token", svc(spa, "rpt:submit", 5*time.Minute), refused},
		{"lives too long", svc("report-test-svc", "rpt:submit", 6*time.Minute), refused},
		{"expired", svc("report-test-svc", "rpt:submit", -time.Hour), refused},
		{"no exp", tp.mintNoExp(t, "report-test-svc", "rpt:submit"), refused},
		{"none", "", refused},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set(ServiceTokenHeader, tc.token)
		err := id.Service(r, "rpt:submit")
		var se *ScopeError
		got := ok
		if errors.As(err, &se) {
			got = scoped
		} else if errors.Is(err, ErrUnauthorized) {
			got = refused
		} else if err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
		if got != tc.want {
			t.Errorf("%s: %v, want %s", tc.name, err, tc.want)
		}
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set(ServiceTokenHeader, svc("report-test-svc", "rpt:submit", time.Minute))
	r.Header.Set("X-Access-Token", "x")
	if err := id.Service(r, "rpt:submit"); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("two credentials: %v", err)
	}
}

// An issuer that won't hand out keys leaves the token unjudged: a 500, not a 401.
func TestIssuerDown(t *testing.T) {
	t.Parallel()
	tp := newTestProvider(t)
	defer tp.close()
	tp.refuseKeys.Store(1000)
	id := Identifier{Verifier: tp.verifier(t), UserAudiences: []string{spa}, ServiceAudience: "report-test-svc"}
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("X-Access-Token", tp.mint(t, nil))
	if _, err := id.User(r); !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrUnauthorized) {
		t.Errorf("got %v, want ErrUnavailable only", err)
	}
}
