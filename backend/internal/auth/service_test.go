package auth

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

func init() {
	gin.SetMode(gin.TestMode)
}

// staticKeySet verifies tokens signed with a single test key, replacing the
// remote JWKS fetch.
type staticKeySet struct {
	key *rsa.PublicKey
}

func (s *staticKeySet) VerifySignature(_ context.Context, token string) ([]byte, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, assert.AnError
	}
	signingInput := parts[0] + "." + parts[1]
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, err
	}
	hashed := sha256.Sum256([]byte(signingInput))
	if err := rsa.VerifyPKCS1v15(s.key, crypto.SHA256, hashed[:], sig); err != nil {
		return nil, err
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, err
	}
	return payload, nil
}

// testHarness wraps the service with a token signer for tests.
type testHarness struct {
	svc              *Service
	token            func() string
	tokenWithPayload func(payload map[string]any) string
}

func (h *testHarness) Middleware() gin.HandlerFunc { return h.svc.Middleware() }

func (h *testHarness) SetupRouter(r *gin.Engine) { h.svc.SetupRouter(r) }

// testService builds a service whose verifier checks tokens signed by a
// locally generated key. Discovery is bypassed by seeding the provider cache.
func testService(t *testing.T) *testHarness {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	signPayload := func(payload map[string]any) string {
		hdr, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
		payloadBytes, _ := json.Marshal(payload)
		signingInput := base64.RawURLEncoding.EncodeToString(hdr) + "." + base64.RawURLEncoding.EncodeToString(payloadBytes)
		hashed := sha256.Sum256([]byte(signingInput))
		sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, hashed[:])
		require.NoError(t, err)
		return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
	}

	signedToken := func() string {
		now := time.Now()
		return signPayload(map[string]any{
			"iss": "https://provider.example.com",
			"aud": "test-client",
			"sub": "user1",
			"iat": now.Unix(),
			"exp": now.Add(time.Hour).Unix(),
		})
	}

	s := &Service{
		cfg: &Config{
			Issuer:          "https://provider.example.com",
			ClientID:        "test-client",
			ClientSecret:    "test-secret",
			RedirectBaseURL: "https://app.example.com",
		},
		provider: &provider{
			oauth: &oauth2.Config{
				ClientID:     "test-client",
				ClientSecret: "test-secret",
				Endpoint: oauth2.Endpoint{
					AuthURL:  "https://provider.example.com/authorize",
					TokenURL: "https://provider.example.com/token",
				},
				RedirectURL: "https://app.example.com/auth/callback",
				Scopes:      []string{"openid", "profile", "offline_access"},
			},
			verifier: oidc.NewVerifier("https://provider.example.com",
				&staticKeySet{key: &key.PublicKey},
				&oidc.Config{ClientID: "test-client"}),
		},
		states: map[string]stateEntry{},
	}
	return &testHarness{svc: s, token: signedToken, tokenWithPayload: signPayload}
}

// tokenEndpoint returns a service whose refresh calls hit the given handler.
func testServiceWithTokenEndpoint(t *testing.T, handler http.HandlerFunc) *Service {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	return &Service{
		cfg: &Config{
			Issuer:          "https://provider.example.com",
			ClientID:        "test-client",
			ClientSecret:    "test-secret",
			RedirectBaseURL: "https://app.example.com",
		},
		provider: &provider{
			oauth: &oauth2.Config{
				ClientID:     "test-client",
				ClientSecret: "test-secret",
				Endpoint:     oauth2.Endpoint{TokenURL: srv.URL},
			},
		},
		states: map[string]stateEntry{},
	}
}

func TestMiddlewareDisabled(t *testing.T) {
	var s *Service
	router := gin.New()
	router.Group("/api/v1", s.Middleware()).GET("/indexers", func(c *gin.Context) { c.Status(http.StatusOK) })

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/indexers", nil)
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestMiddlewareUnauthenticated(t *testing.T) {
	s := testService(t)
	router := gin.New()
	s.SetupRouter(router)
	router.Group("/api/v1", s.Middleware()).GET("/indexers", func(c *gin.Context) { c.Status(http.StatusOK) })

	// Even a browser-style request gets 401: the SPA shell is served publicly
	// and the frontend drives the login redirect itself.
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/indexers", nil)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestMiddlewareValidToken(t *testing.T) {
	s := testService(t)
	router := gin.New()
	s.SetupRouter(router)
	router.Group("/api/v1", s.Middleware()).GET("/indexers", func(c *gin.Context) { c.Status(http.StatusOK) })

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/indexers", nil)
	req.Header.Set("Authorization", "Bearer "+s.token())
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestMiddlewareGarbageToken(t *testing.T) {
	s := testService(t)
	router := gin.New()
	router.Group("/api/v1", s.Middleware()).GET("/indexers", func(c *gin.Context) { c.Status(http.StatusOK) })

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/indexers", nil)
	req.Header.Set("Authorization", "Bearer not-a-jwt")
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestMiddlewareRequiredRole(t *testing.T) {
	s := testService(t)
	s.svc.cfg.RequiredRole = "autoget"

	router := gin.New()
	router.Group("/api/v1", s.Middleware()).GET("/indexers", func(c *gin.Context) { c.Status(http.StatusOK) })

	now := time.Now()
	baseClaims := func(roles any) map[string]any {
		m := map[string]any{
			"iss": "https://provider.example.com",
			"aud": "test-client",
			"sub": "user1",
			"iat": now.Unix(),
			"exp": now.Add(time.Hour).Unix(),
		}
		if roles != nil {
			m["roles"] = roles
		}
		return m
	}

	// Token without roles claim -> 403 (authenticated but not authorized)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/indexers", nil)
	req.Header.Set("Authorization", "Bearer "+s.tokenWithPayload(baseClaims(nil)))
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusForbidden, w.Code)

	// Token with wrong role -> 403
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/indexers", nil)
	req.Header.Set("Authorization", "Bearer "+s.tokenWithPayload(baseClaims("admin editor")))
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusForbidden, w.Code)

	// Token with substring matching but not exact role -> 403
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/indexers", nil)
	req.Header.Set("Authorization", "Bearer "+s.tokenWithPayload(baseClaims("autoget-admin notautoget")))
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusForbidden, w.Code)

	// Token with exact role among space-separated roles -> 200
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/indexers", nil)
	req.Header.Set("Authorization", "Bearer "+s.tokenWithPayload(baseClaims("admin autoget editor")))
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	// Token with only required role -> 200
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/indexers", nil)
	req.Header.Set("Authorization", "Bearer "+s.tokenWithPayload(baseClaims("autoget")))
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	// A required_role with surrounding whitespace still matches the trimmed role
	s.svc.cfg.RequiredRole = "  autoget  "
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/indexers", nil)
	req.Header.Set("Authorization", "Bearer "+s.tokenWithPayload(baseClaims("autoget")))
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
}

// An unset (or blank) required role disables role validation entirely, even
// for tokens that carry no roles claim.
func TestMiddlewareRequiredRoleDisabled(t *testing.T) {
	for _, role := range []string{"", "   "} {
		s := testService(t)
		s.svc.cfg.RequiredRole = role

		router := gin.New()
		router.Group("/api/v1", s.Middleware()).GET("/indexers", func(c *gin.Context) { c.Status(http.StatusOK) })

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/indexers", nil)
		req.Header.Set("Authorization", "Bearer "+s.token())
		router.ServeHTTP(w, req)
		assert.Equal(t, http.StatusOK, w.Code)
	}
}

func TestHasRole(t *testing.T) {
	assert.True(t, hasRole("admin autoget user", "autoget"))
	assert.True(t, hasRole("autoget", "autoget"))
	assert.True(t, hasRole("  autoget   user  ", "autoget"))
	assert.False(t, hasRole("admin user", "autoget"))
	assert.False(t, hasRole("autoget-admin", "autoget"))
	assert.False(t, hasRole("", "autoget"))
}

// A provider that cannot be discovered must not push clients into the login
// flow; they get 503 instead of 401.
func TestMiddlewareProviderUnavailable(t *testing.T) {
	s := &Service{
		cfg:    &Config{Issuer: "http://127.0.0.1:1", ClientID: "c", ClientSecret: "s", RedirectBaseURL: "http://app"},
		states: map[string]stateEntry{},
	}
	router := gin.New()
	router.Group("/api/v1", s.Middleware()).GET("/indexers", func(c *gin.Context) { c.Status(http.StatusOK) })

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/indexers", nil)
	req.Header.Set("Authorization", "Bearer whatever")
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
}

func TestLoginRedirectsToProviderAndSetsCookie(t *testing.T) {
	s := testService(t)
	router := gin.New()
	s.SetupRouter(router)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/auth/login?redirect=%2Fsearch%3Fq%3Dfoo", nil)
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusFound, w.Code)
	loc := w.Header().Get("Location")
	assert.True(t, strings.HasPrefix(loc, s.svc.provider.oauth.Endpoint.AuthURL), loc)
	assert.Contains(t, loc, "state=")

	cookie := findCookie(w, stateCookieName)
	require.NotNil(t, cookie, "state cookie must be set")
	assert.True(t, cookie.HttpOnly)
	assert.Contains(t, loc, "state="+cookie.Value)
}

func TestLoginSanitizesBackslashRedirect(t *testing.T) {
	s := testService(t)
	router := gin.New()
	s.SetupRouter(router)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/auth/login?redirect=%2F%5Cevil.com", nil)
	router.ServeHTTP(w, req)
	require.Equal(t, http.StatusFound, w.Code)

	s.svc.statesMu.Lock()
	defer s.svc.statesMu.Unlock()
	require.Len(t, s.svc.states, 1)
	for _, e := range s.svc.states {
		assert.Equal(t, "/", e.redirect)
	}
}

func TestCallbackWithoutCookieIsRejected(t *testing.T) {
	s := testService(t)
	s.svc.addState("known-state", "/")
	router := gin.New()
	s.SetupRouter(router)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/auth/callback?state=known-state&code=x", nil)
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestCallbackProviderError(t *testing.T) {
	s := testService(t)
	router := gin.New()
	s.SetupRouter(router)

	get := func(q string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/auth/callback?"+q, nil))
		return w
	}

	w := get("error=access_denied")
	assert.Equal(t, http.StatusBadGateway, w.Code)
	assert.Contains(t, w.Body.String(), "access_denied")

	w = get("error=" + url.QueryEscape("<script>x"))
	assert.Equal(t, http.StatusBadGateway, w.Code)
	assert.Equal(t, "auth error", w.Body.String())
	assert.NotContains(t, w.Body.String(), "<script>")

	long := strings.Repeat("d", 500)
	w = get("error=server_error&error_description=" + long)
	assert.Contains(t, w.Body.String(), "server_error")
	assert.NotContains(t, w.Body.String(), "ddd")
}

func TestCallbackInvalidState(t *testing.T) {
	s := testService(t)
	router := gin.New()
	s.SetupRouter(router)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/auth/callback?state=bogus&code=x", nil)
	req.AddCookie(&http.Cookie{Name: stateCookieName, Value: "bogus"})
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestAddStateCapacityEviction(t *testing.T) {
	s := testService(t)
	for i := 0; i < maxPendingStates+50; i++ {
		s.svc.addState(fmt.Sprintf("state-%d", i), "/")
	}
	s.svc.statesMu.Lock()
	count := len(s.svc.states)
	s.svc.statesMu.Unlock()
	assert.LessOrEqual(t, count, maxPendingStates)
}

// The count cap is only meaningful if the per-entry payload is also bounded:
// otherwise one state can carry a 1 MB redirect and the map holds ~1 GiB.
func TestAddStateRedirectSizeIsBounded(t *testing.T) {
	s := testService(t)

	// sanitizeRedirect is the only gate on the stored value.
	assert.Equal(t, "/", sanitizeRedirect("/"+strings.Repeat("A", 1<<20)))

	big := "/" + strings.Repeat("A", 1<<20)
	for i := 0; i < maxPendingStates; i++ {
		s.svc.addState(fmt.Sprintf("state-%d", i), sanitizeRedirect(big))
	}

	s.svc.statesMu.Lock()
	count, bytes := len(s.svc.states), 0
	for _, e := range s.svc.states {
		bytes += len(e.redirect)
	}
	s.svc.statesMu.Unlock()

	assert.LessOrEqual(t, count, maxPendingStates)
	assert.Less(t, bytes, maxPendingStates*maxRedirectLength, "retained redirect bytes must stay bounded")
}

// Under pressure the oldest state is dropped, so a user who just started a
// login is not the one evicted.
func TestAddStateEvictsOldestFirst(t *testing.T) {
	s := testService(t)
	base := time.Now()

	s.svc.statesMu.Lock()
	for i := 0; i < maxPendingStates; i++ {
		s.svc.states[fmt.Sprintf("state-%d", i)] = stateEntry{
			redirect: "/",
			exp:      base.Add(time.Duration(i) * time.Second), // state-0 is oldest
		}
	}
	s.svc.statesMu.Unlock()

	s.svc.addState("newest", "/new")

	_, ok := s.svc.checkState("state-0")
	assert.False(t, ok, "the oldest state must be evicted")
	_, ok = s.svc.checkState("state-1")
	assert.True(t, ok, "a newer state must survive")
	_, ok = s.svc.checkState("newest")
	assert.True(t, ok, "the state being created must survive")
}

func TestCallbackSuccess(t *testing.T) {
	s := testServiceWithTokenEndpoint(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at","refresh_token":"rt","id_token":"it","token_type":"Bearer","expires_in":3600}`))
	})
	s.addState("state-1", "/search?q=foo")
	router := gin.New()
	s.SetupRouter(router)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/auth/callback?state=state-1&code=abc", nil)
	req.AddCookie(&http.Cookie{Name: stateCookieName, Value: "state-1"})
	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, `data-redirect="/search?q=foo"`)
	assert.Contains(t, body, `&#34;access_token&#34;:&#34;at&#34;`)
	assertImageCookie(t, w, "at", 3600, false)

	// state is single-use
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/auth/callback?state=state-1&code=abc", nil)
	req.AddCookie(&http.Cookie{Name: stateCookieName, Value: "state-1"})
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

// callbackTokenService wires the test verifier to a stub token endpoint that
// returns a token signed by the same test key, so the callback's own verifier
// runs against it.
func callbackTokenService(t *testing.T, claims map[string]any) *testHarness {
	t.Helper()
	s := testService(t)
	accessToken := s.tokenWithPayload(claims)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		body, _ := json.Marshal(map[string]any{
			"access_token":  accessToken,
			"refresh_token": "rt",
			"token_type":    "Bearer",
			"expires_in":    3600,
		})
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	s.svc.provider.oauth.Endpoint.TokenURL = srv.URL
	return s
}

func testClaims(roles string) map[string]any {
	now := time.Now()
	return map[string]any{
		"iss":   "https://provider.example.com",
		"aud":   "test-client",
		"sub":   "user1",
		"iat":   now.Unix(),
		"exp":   now.Add(time.Hour).Unix(),
		"roles": roles,
	}
}

// A user who authenticates but lacks the required role must be denied at the
// callback, before any token is handed to the client. Otherwise every API call
// fails and the browser is bounced through the login flow again.
func TestCallbackDeniesMissingRole(t *testing.T) {
	s := callbackTokenService(t, testClaims("admin editor"))
	s.svc.cfg.RequiredRole = "autoget"
	s.svc.addState("state-role", "/")

	router := gin.New()
	s.SetupRouter(router)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/auth/callback?state=state-role&code=abc", nil)
	req.AddCookie(&http.Cookie{Name: stateCookieName, Value: "state-role"})
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Contains(t, w.Body.String(), "autoget", "the denied page names the missing role")
	assert.NotContains(t, w.Body.String(), "data-tokens", "no session is handed to the client")
}

func TestCallbackAllowsRequiredRole(t *testing.T) {
	s := callbackTokenService(t, testClaims("admin autoget"))
	s.svc.cfg.RequiredRole = "autoget"
	s.svc.addState("state-role", "/")

	router := gin.New()
	s.SetupRouter(router)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/auth/callback?state=state-role&code=abc", nil)
	req.AddCookie(&http.Cookie{Name: stateCookieName, Value: "state-role"})
	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "data-tokens")
}

func TestDeniedPageNamesRoleAndHasNoInlineScript(t *testing.T) {
	s := testService(t)
	s.svc.cfg.RequiredRole = "autoget"
	router := gin.New()
	s.SetupRouter(router)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/auth/denied", nil)
	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusForbidden, w.Code)
	assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	assert.Contains(t, w.Body.String(), "autoget")
	assert.NotContains(t, w.Body.String(), "<script>", "the CSP forbids inline scripts")
	assert.Contains(t, w.Body.String(), `<script src="/auth/denied.js"></script>`)
}

// Without a role requirement the landing page is unreachable through normal
// use, so it must not show a denial for a role that is not configured.
func TestDeniedRedirectsHomeWithoutRoleRequirement(t *testing.T) {
	s := testService(t)
	router := gin.New()
	s.SetupRouter(router)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/auth/denied", nil)
	router.ServeHTTP(w, req)

	assert.Equal(t, http.StatusFound, w.Code)
	assert.Equal(t, "/", w.Header().Get("Location"))
}

func TestDeniedScriptClearsSession(t *testing.T) {
	s := testService(t)
	router := gin.New()
	s.SetupRouter(router)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/auth/denied.js", nil)
	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "no-cache", w.Header().Get("Cache-Control"))
	assert.Contains(t, w.Body.String(), "autoget_auth")
}

func TestCallbackPageHasNoInlineScript(t *testing.T) {
	var buf strings.Builder
	require.NoError(t, callbackTpl.Execute(&buf, callbackPage{Redirect: "/", Tokens: `{}`}))

	page := buf.String()
	assert.NotContains(t, page, "<script>", "the CSP forbids inline scripts")
	assert.Contains(t, page, `<script src="/auth/callback.js"></script>`)
}

func TestCallbackScriptIsServed(t *testing.T) {
	s := testService(t)
	router := gin.New()
	s.SetupRouter(router)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/auth/callback.js", nil)
	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "no-cache", w.Header().Get("Cache-Control"))
	assert.Contains(t, w.Header().Get("Content-Type"), "javascript")
	assert.Contains(t, w.Body.String(), "autoget_auth")
	assert.Contains(t, w.Body.String(), "window.location.origin")
}

func TestRefreshSuccessRotating(t *testing.T) {
	s := testServiceWithTokenEndpoint(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"new_at","refresh_token":"new_rt","id_token":"new_it","token_type":"Bearer","expires_in":300}`))
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/auth/refresh", strings.NewReader(`{"refresh_token":"old_rt"}`))
	req.Header.Set("Content-Type", "application/json")
	router := gin.New()
	s.SetupRouter(router)
	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	var got map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	assert.Equal(t, "new_at", got["access_token"])
	assert.Equal(t, "new_rt", got["refresh_token"])
	// expires_in is a lifetime in seconds, not an absolute timestamp
	expiresIn, ok := got["expires_in"].(float64)
	require.True(t, ok)
	assert.Greater(t, expiresIn, float64(0))
	assert.LessOrEqual(t, expiresIn, float64(3600))
	assertImageCookie(t, w, "new_at", 300, false)
}

// A provider that does not rotate the refresh token must not blank out the
// stored value.
func TestRefreshNonRotatingKeepsRefreshToken(t *testing.T) {
	s := testServiceWithTokenEndpoint(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"new_at","token_type":"Bearer","expires_in":300}`))
	})
	router := gin.New()
	s.SetupRouter(router)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/auth/refresh", strings.NewReader(`{"refresh_token":"old_rt"}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	var got map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	assert.Equal(t, "old_rt", got["refresh_token"])
}

func TestRefreshInvalidGrantReturns401(t *testing.T) {
	s := testServiceWithTokenEndpoint(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"Used refresh token"}`))
	})
	router := gin.New()
	s.SetupRouter(router)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/auth/refresh", strings.NewReader(`{"refresh_token":"used"}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

// A transient provider failure must not log the user out: 503, not 401.
func TestRefreshTransientFailureReturns503(t *testing.T) {
	s := testServiceWithTokenEndpoint(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	router := gin.New()
	s.SetupRouter(router)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/auth/refresh", strings.NewReader(`{"refresh_token":"x"}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
}

func TestRefreshRequiresToken(t *testing.T) {
	s := testService(t)
	router := gin.New()
	s.SetupRouter(router)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/auth/refresh", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestNewTokenResponseExpiresIn(t *testing.T) {
	resp := newTokenResponse(&oauth2.Token{
		AccessToken: "at",
		Expiry:      time.Now().Add(90 * time.Second),
	})
	assert.InDelta(t, 90, resp.ExpiresIn, 2)

	// A token without expiry yields 0 rather than a bogus timestamp.
	assert.Zero(t, newTokenResponse(&oauth2.Token{AccessToken: "at"}).ExpiresIn)
}

func TestStateRoundTrip(t *testing.T) {
	s := testService(t)
	s.svc.addState("v", "/search?q=foo")

	redirect, ok := s.svc.checkState("v")
	require.True(t, ok)
	assert.Equal(t, "/search?q=foo", redirect)

	// consumed: second check fails
	_, ok = s.svc.checkState("v")
	assert.False(t, ok)
}

func TestSanitizeRedirect(t *testing.T) {
	assert.Equal(t, "/", sanitizeRedirect(""))
	assert.Equal(t, "/", sanitizeRedirect("https://evil.example.com"))
	assert.Equal(t, "/", sanitizeRedirect("//evil.example.com"))
	assert.Equal(t, "/search?q=foo", sanitizeRedirect("/search?q=foo"))

	// Oversized paths fall back rather than being stored.
	assert.Equal(t, "/", sanitizeRedirect("/"+strings.Repeat("A", maxRedirectLength)))
	assert.Equal(t, "/search?q=foo", sanitizeRedirect("/search?q=foo"))

	// Backslash, control characters and schemes are open-redirect vectors.
	for _, bad := range []string{
		"/\\evil.com", "/\\\\evil.com", "/\t/evil.com", "/\n/evil.com", "/\r/evil.com",
		"/ok\\path", "/a\x00b", "/\x7f", "javascript:alert(1)",
	} {
		assert.Equal(t, "/", sanitizeRedirect(bad), "%q", bad)
	}
	for _, ok := range []string{"/", "/search?q=foo", "/a/b#frag", "/%5Cevil.com"} {
		assert.Equal(t, ok, sanitizeRedirect(ok))
	}
}

func TestBearerToken(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	assert.Empty(t, bearerToken(req))

	req.Header.Set("Authorization", "Bearer abc")
	assert.Equal(t, "abc", bearerToken(req))

	req.Header.Set("Authorization", "bearer abc")
	assert.Equal(t, "abc", bearerToken(req))
}

func TestRandomToken(t *testing.T) {
	a, err := randomToken()
	require.NoError(t, err)
	b, err := randomToken()
	require.NoError(t, err)
	assert.Len(t, a, 32)
	assert.NotEqual(t, a, b)
}

func TestConfigValidate(t *testing.T) {
	assert.Error(t, (&Config{}).Validate())
	assert.Error(t, (&Config{
		Issuer:          "not-a-url",
		ClientID:        "id",
		ClientSecret:    "secret",
		RedirectBaseURL: "https://app.example.com",
	}).Validate())
	assert.Error(t, (&Config{
		Issuer:          "https://provider.example.com",
		ClientID:        "id",
		ClientSecret:    "secret",
		RedirectBaseURL: "app.example.com",
	}).Validate())

	assert.NoError(t, (&Config{
		Issuer:          "https://provider.example.com",
		ClientID:        "id",
		ClientSecret:    "secret",
		RedirectBaseURL: "https://app.example.com",
	}).Validate())
}

func findCookie(w *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// auth.disabled returns a nil service and logs a loud warning.
func TestNewDisabledWarns(t *testing.T) {
	var buf bytes.Buffer
	old := log.Logger
	log.Logger = zerolog.New(&buf)
	t.Cleanup(func() { log.Logger = old })

	for _, cfg := range []*Config{nil, {Disabled: true}} {
		buf.Reset()
		s, err := New(context.Background(), cfg)
		require.NoError(t, err)
		assert.Nil(t, s)
		assert.Contains(t, buf.String(), "auth is DISABLED")
		assert.Contains(t, buf.String(), `"level":"warn"`)
	}
}

func TestConfigValidateDisabledSkipsFields(t *testing.T) {
	assert.NoError(t, (&Config{Disabled: true}).Validate())
	assert.Error(t, (&Config{}).Validate())
}

// assertImageCookie checks the image cookie set on w: HttpOnly, SameSite=Strict,
// scoped to the image route, Max-Age close to expiresIn.
func assertImageCookie(t *testing.T, w *httptest.ResponseRecorder, value string, expiresIn int, secure bool) {
	t.Helper()
	var got *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == imageCookieName {
			got = c
		}
	}
	require.NotNil(t, got, "image cookie not set")
	assert.Equal(t, value, got.Value)
	assert.Equal(t, "/api/v1/image", got.Path)
	assert.True(t, got.HttpOnly)
	assert.Equal(t, http.SameSiteStrictMode, got.SameSite)
	assert.Equal(t, secure, got.Secure)
	assert.InDelta(t, expiresIn, got.MaxAge, 5)
}

func TestSetImageCookieSecureAndNoLifetime(t *testing.T) {
	s := &Service{cookieSecure: true}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	s.setImageCookie(c, tokenResponse{AccessToken: "at", ExpiresIn: 60})
	assertImageCookie(t, w, "at", 60, true)

	w = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(w)
	s.setImageCookie(c, tokenResponse{AccessToken: "at"})
	assert.Empty(t, w.Result().Cookies())
}

func TestMiddlewareImageCookie(t *testing.T) {
	s := testService(t)
	router := gin.New()
	api := router.Group("/api/v1", s.Middleware())
	ok := func(c *gin.Context) { c.Status(http.StatusOK) }
	api.GET("/image", ok)
	api.POST("/image", ok)
	api.GET("/indexers", ok)

	do := func(method, path string, withCookie bool) int {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, nil)
		if withCookie {
			req.AddCookie(&http.Cookie{Name: imageCookieName, Value: s.token()})
		}
		router.ServeHTTP(w, req)
		return w.Code
	}

	assert.Equal(t, http.StatusOK, do(http.MethodGet, "/api/v1/image", true))
	assert.Equal(t, http.StatusUnauthorized, do(http.MethodGet, "/api/v1/image", false))
	assert.Equal(t, http.StatusUnauthorized, do(http.MethodPost, "/api/v1/image", true))
	assert.Equal(t, http.StatusUnauthorized, do(http.MethodGet, "/api/v1/indexers", true))

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/image", nil)
	req.AddCookie(&http.Cookie{Name: imageCookieName, Value: "garbage"})
	router.ServeHTTP(w, req)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestDiscoveryRefreshOnSigningAlgorithmRotation(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	ecKey, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	require.NoError(t, err)

	rsaJWK := map[string]any{
		"kty": "RSA",
		"kid": "rsa-1",
		"use": "sig",
		"alg": "RS256",
		"n":   base64.RawURLEncoding.EncodeToString(rsaKey.N.Bytes()),
		"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(rsaKey.E)).Bytes()),
	}
	ecX := make([]byte, 48)
	ecY := make([]byte, 48)
	ecKey.X.FillBytes(ecX)
	ecKey.Y.FillBytes(ecY)
	ecJWK := map[string]any{
		"kty": "EC",
		"crv": "P-384",
		"kid": "ec-1",
		"use": "sig",
		"alg": "ES384",
		"x":   base64.RawURLEncoding.EncodeToString(ecX),
		"y":   base64.RawURLEncoding.EncodeToString(ecY),
	}

	var mu sync.Mutex
	rotated := false
	var discoveryCount atomic.Int32

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		isRotated := rotated
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			discoveryCount.Add(1)
			doc := map[string]any{
				"issuer":                 srvURL,
				"authorization_endpoint": srvURL + "/authorize",
				"token_endpoint":         srvURL + "/token",
				"jwks_uri":               srvURL + "/jwks",
			}
			if isRotated {
				doc["id_token_signing_alg_values_supported"] = []string{"ES384", "RS256"}
			}
			_ = json.NewEncoder(w).Encode(doc)
		case "/jwks":
			keys := []map[string]any{rsaJWK}
			if isRotated {
				keys = append(keys, ecJWK)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": keys})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	srvURL = srv.URL

	signRS256 := func(issuer string) string {
		now := time.Now()
		hdr, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "rsa-1", "typ": "JWT"})
		payload, _ := json.Marshal(map[string]any{
			"iss": issuer,
			"aud": "test-client",
			"sub": "user1",
			"iat": now.Unix(),
			"exp": now.Add(time.Hour).Unix(),
		})
		signingInput := base64.RawURLEncoding.EncodeToString(hdr) + "." + base64.RawURLEncoding.EncodeToString(payload)
		hashed := sha256.Sum256([]byte(signingInput))
		sig, err := rsa.SignPKCS1v15(rand.Reader, rsaKey, crypto.SHA256, hashed[:])
		require.NoError(t, err)
		return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
	}

	signES384 := func(issuer string) string {
		now := time.Now()
		hdr, _ := json.Marshal(map[string]string{"alg": "ES384", "kid": "ec-1", "typ": "JWT"})
		payload, _ := json.Marshal(map[string]any{
			"iss": issuer,
			"aud": "test-client",
			"sub": "user1",
			"iat": now.Unix(),
			"exp": now.Add(time.Hour).Unix(),
		})
		signingInput := base64.RawURLEncoding.EncodeToString(hdr) + "." + base64.RawURLEncoding.EncodeToString(payload)
		hashed := sha512.Sum384([]byte(signingInput))
		rVal, sVal, err := ecdsa.Sign(rand.Reader, ecKey, hashed[:])
		require.NoError(t, err)
		sig := make([]byte, 96)
		rVal.FillBytes(sig[:48])
		sVal.FillBytes(sig[48:])
		return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
	}

	s, err := New(context.Background(), &Config{
		Issuer:          srvURL,
		ClientID:        "test-client",
		ClientSecret:    "test-secret",
		RedirectBaseURL: "https://app.example.com",
	})
	require.NoError(t, err)
	require.NotNil(t, s)
	assert.Equal(t, int32(1), discoveryCount.Load())

	// Initial RS256 token verifies cleanly.
	status, err := s.verifyAccessToken(context.Background(), signRS256(srvURL))
	require.NoError(t, err)
	assert.Equal(t, tokenValid, status)

	// Rotate provider to support ES384 + RS256 and expose both keys.
	mu.Lock()
	rotated = true
	mu.Unlock()

	// Backdate providerAt past discoveryMinRefreshInterval so reactive refresh triggers.
	s.providerMu.Lock()
	s.providerAt = time.Now().Add(-discoveryMinRefreshInterval - time.Second)
	s.providerMu.Unlock()

	// ES384 token triggers discovery refresh and verifies automatically.
	status, err = s.verifyAccessToken(context.Background(), signES384(srvURL))
	require.NoError(t, err)
	assert.Equal(t, tokenValid, status)
	assert.Equal(t, int32(2), discoveryCount.Load())

	// RS256 token continues to verify after rotation.
	status, err = s.verifyAccessToken(context.Background(), signRS256(srvURL))
	require.NoError(t, err)
	assert.Equal(t, tokenValid, status)
	assert.Equal(t, int32(2), discoveryCount.Load())

	// Throttling: a bogus token within discoveryMinRefreshInterval does not
	// trigger another discovery request.
	status, err = s.verifyAccessToken(context.Background(), "not-a-valid-jwt")
	require.NoError(t, err)
	assert.Equal(t, tokenInvalid, status)
	assert.Equal(t, int32(2), discoveryCount.Load())
}
