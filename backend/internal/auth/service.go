package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog/log"
	"golang.org/x/oauth2"
)

const (
	stateLifetime    = 10 * time.Minute
	maxPendingStates = 1000
	// maxRedirectLength bounds the attacker-supplied post-login target that is
	// stored in the pending-state map. The count cap alone would not bound
	// memory: one state could otherwise carry a redirect as large as the
	// request URL allows (up to the 1 MB default header limit).
	maxRedirectLength = 2048
	// discoveryTTL bounds how long a cached OIDC discovery document is reused
	// before it is refreshed proactively.
	discoveryTTL = 1 * time.Hour
	// discoveryMinRefreshInterval throttles reactive discovery refreshes when
	// token verification fails, so invalid tokens cannot trigger a flood of
	// discovery requests.
	discoveryMinRefreshInterval = 30 * time.Second
	// discoveryRetryInterval throttles retries while the provider is down, so
	// an outage does not turn every request into a discovery call.
	discoveryRetryInterval = 30 * time.Second
	stateCookieName        = "autoget_auth_state"
	// imageCookieName carries the access token for GET /api/v1/image only:
	// <img> requests cannot send an Authorization header.
	imageCookieName = "autoget_image_token"
	// imageRoute is the only route that accepts imageCookieName, and the
	// cookie's Path, so the browser sends it nowhere else.
	imageRoute = "/api/v1/image"
)

// Service provides the optional OAuth/OIDC login flow and bearer-token
// verification. A nil *Service disables auth entirely: the middleware passes
// through and no routes are registered. It is stateless: tokens live in the
// browser's localStorage and are verified against the provider JWKS.
type Service struct {
	cfg        *Config
	httpClient *http.Client
	// cookieSecure mirrors whether redirect_base_url is served over HTTPS.
	cookieSecure bool

	// The provider is discovered lazily so the app still starts when the
	// provider is temporarily unreachable.
	providerMu    sync.Mutex
	provider      *provider
	providerAt    time.Time
	providerErr   error
	providerErrAt time.Time

	// refreshLimit throttles the unauthenticated /auth/refresh endpoint.
	refreshLimit *refreshLimiter

	statesMu sync.Mutex
	states   map[string]stateEntry
}

// provider bundles what OIDC discovery yields.
type provider struct {
	oauth    *oauth2.Config
	verifier *oidc.IDTokenVerifier
}

type stateEntry struct {
	redirect string
	exp      time.Time
}

// disabledWarning is logged at startup when auth.disabled is set.
const disabledWarning = "auth is DISABLED (auth.disabled: true): the whole /api/v1 API " +
	"(downloads, torrent deletion, file moves) is open to anyone who can reach this port; " +
	"only run like this behind an authenticating reverse proxy or on a trusted network"

// New creates the auth service. Discovery is attempted eagerly so
// misconfiguration surfaces at startup, but a provider that is down only logs
// a warning; the service retries on first use. The returned service is
// nil-safe.
func New(ctx context.Context, cfg *Config) (*Service, error) {
	if cfg == nil || cfg.Disabled {
		log.Warn().Msg(disabledWarning)
		return nil, nil
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	base, _ := url.Parse(cfg.RedirectBaseURL)
	s := &Service{
		cfg:          cfg,
		httpClient:   &http.Client{Timeout: 10 * time.Second},
		cookieSecure: base.Scheme == "https",
		states:       map[string]stateEntry{},
	}

	if _, err := s.ensureProvider(ctx); err != nil {
		log.Warn().Err(err).Str("issuer", cfg.Issuer).
			Msg("auth provider discovery failed at startup; will retry on first use")
	} else {
		log.Info().Str("issuer", cfg.Issuer).Msg("auth enabled")
	}
	return s, nil
}

// ensureProvider discovers the OIDC provider once and caches the result until
// discoveryTTL elapses.
func (s *Service) ensureProvider(ctx context.Context) (*provider, error) {
	s.providerMu.Lock()
	defer s.providerMu.Unlock()

	if s.provider != nil && (s.providerAt.IsZero() || time.Since(s.providerAt) < discoveryTTL) {
		return s.provider, nil
	}
	if s.providerErr != nil && time.Since(s.providerErrAt) < discoveryRetryInterval {
		if s.provider != nil {
			return s.provider, nil
		}
		return nil, s.providerErr
	}

	p, err := s.discoverProviderLocked(ctx)
	if err != nil {
		if s.provider != nil {
			log.Warn().Err(err).Str("issuer", s.cfg.Issuer).
				Msg("OIDC discovery refresh failed; continuing with cached provider")
			return s.provider, nil
		}
		return nil, err
	}
	return p, nil
}

// discoverProviderLocked fetches the OIDC discovery document and updates the
// cached provider. The caller must hold providerMu. On error any existing
// s.provider is preserved so transient outages do not knock out verification.
func (s *Service) discoverProviderLocked(ctx context.Context) (*provider, error) {
	discoveryCtx := oidc.ClientContext(ctx, s.httpClient)
	p, err := oidc.NewProvider(discoveryCtx, s.cfg.Issuer)
	if err != nil {
		s.providerErr = fmt.Errorf("discover provider: %w", err)
		s.providerErrAt = time.Now()
		return nil, s.providerErr
	}

	s.provider = &provider{
		oauth: &oauth2.Config{
			ClientID:     s.cfg.ClientID,
			ClientSecret: s.cfg.ClientSecret,
			Endpoint:     p.Endpoint(),
			RedirectURL:  strings.TrimRight(s.cfg.RedirectBaseURL, "/") + "/auth/callback",
			Scopes:       []string{"openid", "profile", "offline_access"},
		},
		// The access token is verified as an ID token, so the provider must
		// issue JWT access tokens whose aud includes client_id. Opaque
		// tokens or other audiences are rejected (see backend/README.md,
		// "OIDC provider requirements").
		verifier: p.Verifier(&oidc.Config{ClientID: s.cfg.ClientID}),
	}
	s.providerAt = time.Now()
	s.providerErr = nil
	return s.provider, nil
}

// refreshProvider re-runs OIDC discovery when verification fails with a
// non-expiry error (for example after the issuer rotates signing algorithms).
// It returns (provider, true) if a newer provider is available, or (prev, false)
// when refresh is skipped (injected test provider, throttled) or fails.
func (s *Service) refreshProvider(ctx context.Context, prev *provider) (*provider, bool) {
	s.providerMu.Lock()
	defer s.providerMu.Unlock()

	if s.provider != nil && s.provider != prev {
		return s.provider, true
	}
	if s.cfg == nil || s.cfg.Issuer == "" || s.providerAt.IsZero() {
		return prev, false
	}
	if time.Since(s.providerAt) < discoveryMinRefreshInterval ||
		(s.providerErr != nil && time.Since(s.providerErrAt) < discoveryRetryInterval) {
		return prev, false
	}

	p, err := s.discoverProviderLocked(ctx)
	if err != nil {
		log.Warn().Err(err).Str("issuer", s.cfg.Issuer).
			Msg("OIDC discovery refresh failed")
		return prev, false
	}
	return p, true
}

// SetupRouter registers the auth routes. It is a no-op when auth is disabled.
func (s *Service) SetupRouter(router *gin.Engine) {
	if s == nil {
		return
	}
	router.GET("/auth/login", s.login)
	router.GET("/auth/callback", s.callback)
	router.GET("/auth/callback.js", s.callbackScript)
	router.GET("/auth/denied", s.denied)
	router.GET("/auth/denied.js", s.deniedScript)
	if s.refreshLimit == nil {
		s.refreshLimit = newRefreshLimiter(time.Now)
	}
	router.POST("/auth/refresh", s.limitRefresh, s.refresh)
}

// tokenStatus is the outcome of verifying a bearer token.
type tokenStatus int

const (
	// tokenValid: the token is authentic and satisfies the role requirement.
	tokenValid tokenStatus = iota
	// tokenInvalid: the token is missing, malformed or expired. The client
	// recovers by logging in again.
	tokenInvalid
	// tokenForbidden: the token is authentic but does not carry the required
	// role. Logging in again cannot help, so the client must not be pushed back
	// through the login flow.
	tokenForbidden
)

// Middleware guards the API and is a pass-through when auth is disabled. A
// request carrying a valid Bearer token passes (GET /api/v1/image alone also
// accepts the image cookie instead); a missing or invalid token
// gets 401, a valid token without the required role gets 403, and an
// unreachable provider gets 503 so clients keep their session instead of being
// pushed through the login flow.
func (s *Service) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if s == nil {
			c.Next()
			return
		}

		token := bearerToken(c.Request)
		if token == "" && c.Request.Method == http.MethodGet && c.FullPath() == imageRoute {
			token, _ = c.Cookie(imageCookieName)
		}
		if token == "" {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}

		status, err := s.verifyAccessToken(c.Request.Context(), token)
		if err != nil {
			log.Error().Err(err).Msg("access token verification failed")
			c.AbortWithStatus(http.StatusServiceUnavailable)
			return
		}
		switch status {
		case tokenValid:
			c.Next()
		case tokenForbidden:
			c.AbortWithStatus(http.StatusForbidden)
		default:
			c.AbortWithStatus(http.StatusUnauthorized)
		}
	}
}

func (s *Service) verifyAccessToken(ctx context.Context, raw string) (tokenStatus, error) {
	p, err := s.ensureProvider(ctx)
	if err != nil {
		return tokenInvalid, err
	}
	idToken, err := p.verifier.Verify(ctx, raw)
	if err != nil {
		if !errors.As(err, new(*oidc.TokenExpiredError)) {
			if refreshed, ok := s.refreshProvider(ctx, p); ok {
				idToken, err = refreshed.verifier.Verify(ctx, raw)
			}
		}
		if err != nil {
			return tokenInvalid, nil
		}
	}

	requiredRole := s.requiredRole()
	if requiredRole == "" {
		return tokenValid, nil
	}

	var claims struct {
		Roles string `json:"roles"`
	}
	if err := idToken.Claims(&claims); err != nil {
		// The roles claim is absent or not the expected space-separated string;
		// either way the token does not carry the required role.
		return tokenForbidden, nil
	}
	if !hasRole(claims.Roles, requiredRole) {
		return tokenForbidden, nil
	}
	return tokenValid, nil
}

// requiredRole returns the configured role, ignoring surrounding whitespace so
// a stray space in the config cannot lock every user out.
func (s *Service) requiredRole() string {
	return strings.TrimSpace(s.cfg.RequiredRole)
}

func hasRole(roles, required string) bool {
	for _, r := range strings.Fields(roles) {
		if r == required {
			return true
		}
	}
	return false
}

func (s *Service) login(c *gin.Context) {
	p, err := s.ensureProvider(c.Request.Context())
	if err != nil {
		log.Error().Err(err).Msg("auth provider unavailable")
		c.String(http.StatusServiceUnavailable, "auth provider unavailable")
		return
	}

	state, err := randomToken()
	if err != nil {
		log.Error().Err(err).Msg("generate state failed")
		c.String(http.StatusInternalServerError, "login failed")
		return
	}
	s.addState(state, sanitizeRedirect(c.Query("redirect")))

	// Bind the state to this browser: a callback URL captured by an attacker
	// cannot then be replayed against another user's session (login CSRF).
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(stateCookieName, state, int(stateLifetime.Seconds()), "/auth", "", s.cookieSecure, true)

	c.Redirect(http.StatusFound, p.oauth.AuthCodeURL(state))
}

var callbackTpl = template.Must(template.New("callback").Parse(`<!DOCTYPE html>
<html>
<head><meta charset="utf-8"><title>Logging in…</title></head>
<body>
<p>Logging in…</p>
<div id="tokens" data-redirect="{{.Redirect}}" data-tokens="{{.Tokens}}"></div>
<script src="/auth/callback.js"></script>
</body>
</html>`))

//go:embed callback.js
var callbackScriptJS string

type callbackPage struct {
	Redirect string
	Tokens   string
}

func (s *Service) callbackScript(c *gin.Context) {
	c.Header("Cache-Control", "no-cache")
	c.Data(http.StatusOK, "text/javascript; charset=utf-8", []byte(callbackScriptJS))
}

var deniedTpl = template.Must(template.New("denied").Parse(`<!DOCTYPE html>
<html>
<head><meta charset="utf-8"><title>Access denied</title></head>
<body>
<h1>Access denied</h1>
<p>Your account is missing the required role "{{.Role}}".</p>
<p>Ask an administrator to grant it, then log in again.</p>
<script src="/auth/denied.js"></script>
</body>
</html>`))

//go:embed denied.js
var deniedScriptJS string

// renderDenied shows the access-denied page. It is served instead of the SPA so
// an unprivileged session never reaches the app, which would otherwise fail
// every API call.
func (s *Service) renderDenied(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Status(http.StatusForbidden)
	if err := deniedTpl.Execute(c.Writer, struct{ Role string }{Role: s.requiredRole()}); err != nil {
		log.Error().Err(err).Msg("render denied page failed")
	}
}

// denied is the landing page the frontend falls back to, for example when a
// token that once passed the role check is later rejected with 403.
func (s *Service) denied(c *gin.Context) {
	if s.requiredRole() == "" {
		// Without a role requirement this page is unreachable through normal
		// use, so send the visitor home instead of showing a misleading denial.
		c.Redirect(http.StatusFound, "/")
		return
	}
	s.renderDenied(c)
}

func (s *Service) deniedScript(c *gin.Context) {
	c.Header("Cache-Control", "no-cache")
	c.Data(http.StatusOK, "text/javascript; charset=utf-8", []byte(deniedScriptJS))
}

// allowedOAuthErrors are the standard error codes (RFC 6749, OIDC Core) that
// may be echoed back to the browser; anything else is reported generically.
var allowedOAuthErrors = map[string]bool{
	"access_denied":             true,
	"invalid_request":           true,
	"unauthorized_client":       true,
	"unsupported_response_type": true,
	"invalid_scope":             true,
	"server_error":              true,
	"temporarily_unavailable":   true,
	"login_required":            true,
	"consent_required":          true,
	"interaction_required":      true,
}

// truncateForLog bounds attacker-controlled values written to the log.
func truncateForLog(v string) string {
	const maxLen = 200
	if r := []rune(v); len(r) > maxLen {
		return string(r[:maxLen]) + "..."
	}
	return v
}

func (s *Service) callback(c *gin.Context) {
	if errCode := c.Query("error"); errCode != "" {
		log.Warn().
			Str("error", truncateForLog(errCode)).
			Str("error_description", truncateForLog(c.Query("error_description"))).
			Msg("auth provider returned an error")
		if allowedOAuthErrors[errCode] {
			c.String(http.StatusBadGateway, "auth error: %s", errCode)
		} else {
			c.String(http.StatusBadGateway, "auth error")
		}
		return
	}

	state := c.Query("state")
	cookie, err := c.Cookie(stateCookieName)
	if err != nil || cookie == "" || subtle.ConstantTimeCompare([]byte(cookie), []byte(state)) != 1 {
		c.String(http.StatusBadRequest, "invalid state")
		return
	}
	redirect, ok := s.checkState(state)
	if !ok {
		c.String(http.StatusBadRequest, "invalid state")
		return
	}
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(stateCookieName, "", -1, "/auth", "", s.cookieSecure, true)

	p, err := s.ensureProvider(c.Request.Context())
	if err != nil {
		log.Error().Err(err).Msg("auth provider unavailable")
		c.String(http.StatusServiceUnavailable, "auth provider unavailable")
		return
	}

	tok, err := p.oauth.Exchange(c.Request.Context(), c.Query("code"))
	if err != nil {
		log.Error().Err(err).Msg("code exchange failed")
		c.String(http.StatusBadGateway, "code exchange failed")
		return
	}

	// Refuse the session up front when the roles claim is missing: storing the
	// tokens anyway would only make every API call fail and bounce the browser
	// through the login flow again.
	if s.requiredRole() != "" {
		status, err := s.verifyAccessToken(c.Request.Context(), tok.AccessToken)
		if err != nil {
			log.Error().Err(err).Msg("access token verification failed")
			c.String(http.StatusServiceUnavailable, "auth provider unavailable")
			return
		}
		if status == tokenForbidden {
			log.Warn().Str("required_role", s.requiredRole()).Msg("login denied: role missing")
			s.renderDenied(c)
			return
		}
	}

	resp := newTokenResponse(tok)
	s.setImageCookie(c, resp)
	data, err := json.Marshal(resp)
	if err != nil {
		log.Error().Err(err).Msg("marshal tokens failed")
		c.String(http.StatusInternalServerError, "login failed")
		return
	}

	if err := callbackTpl.Execute(c.Writer, callbackPage{Redirect: redirect, Tokens: string(data)}); err != nil {
		log.Error().Err(err).Msg("render callback page failed")
	}
}

// refresh exchanges a refresh token for new tokens, keeping the client_secret
// server-side.
func (s *Service) refresh(c *gin.Context) {
	var body struct {
		RefreshToken string `json:"refresh_token"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxRefreshBodyBytes)
	if err := c.ShouldBindJSON(&body); err != nil || body.RefreshToken == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "refresh_token is required"})
		return
	}

	ctx := c.Request.Context()
	p, err := s.ensureProvider(ctx)
	if err != nil {
		log.Error().Err(err).Msg("auth provider unavailable")
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "auth unavailable"})
		return
	}

	tok, err := p.oauth.TokenSource(ctx, &oauth2.Token{RefreshToken: body.RefreshToken}).Token()
	if err != nil {
		var retrieveErr *oauth2.RetrieveError
		if errors.As(err, &retrieveErr) && retrieveErr.ErrorCode == "invalid_grant" {
			// The grant is gone (expired, revoked or already used); the user
			// must authenticate again.
			log.Debug().Err(err).Msg("refresh token rejected")
			c.JSON(http.StatusUnauthorized, gin.H{"error": "refresh failed"})
			return
		}
		// Provider outage or misconfiguration: keep the client's session and
		// let it retry instead of forcing a re-login.
		log.Warn().Err(err).Msg("token refresh failed")
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "auth unavailable"})
		return
	}

	resp := newTokenResponse(tok)
	s.setImageCookie(c, resp)
	c.JSON(http.StatusOK, resp)
}

// setImageCookie stores the access token in an HttpOnly cookie scoped to the
// image proxy route, living as long as the token. It is a no-op when the
// token's lifetime is unknown.
func (s *Service) setImageCookie(c *gin.Context, tok tokenResponse) {
	if tok.AccessToken == "" || tok.ExpiresIn <= 0 {
		return
	}
	c.SetSameSite(http.SameSiteStrictMode)
	c.SetCookie(imageCookieName, tok.AccessToken, int(tok.ExpiresIn), imageRoute, "", s.cookieSecure, true)
}

// newTokenResponse maps an oauth2 token to the wire format, converting the
// absolute expiry to a lifetime in seconds (RFC 6749 §5.1).
func newTokenResponse(tok *oauth2.Token) tokenResponse {
	var expiresIn int64
	if !tok.Expiry.IsZero() {
		if remaining := int64(time.Until(tok.Expiry).Seconds()); remaining > 0 {
			expiresIn = remaining
		}
	}
	idToken, _ := tok.Extra("id_token").(string)
	return tokenResponse{
		AccessToken:  tok.AccessToken,
		RefreshToken: tok.RefreshToken,
		IDToken:      idToken,
		ExpiresIn:    expiresIn,
		TokenType:    tok.TokenType,
	}
}

func (s *Service) addState(state, redirect string) {
	s.statesMu.Lock()
	defer s.statesMu.Unlock()
	now := time.Now()
	// opportunistic cleanup of expired states
	for k, e := range s.states {
		if now.After(e.exp) {
			delete(s.states, k)
		}
	}
	// guard against unbounded growth from automated login attempts
	for len(s.states) >= maxPendingStates {
		s.deleteOldestStateLocked()
	}
	s.states[state] = stateEntry{redirect: redirect, exp: now.Add(stateLifetime)}
}

// deleteOldestStateLocked removes the pending state closest to expiry, which is
// the one created first. Evicting by age rather than at map-iteration random
// keeps a freshly created state (a user mid-login) from being dropped instead.
// The caller must hold statesMu.
func (s *Service) deleteOldestStateLocked() {
	var oldestKey string
	var oldestExp time.Time
	found := false
	for k, e := range s.states {
		if !found || e.exp.Before(oldestExp) {
			oldestKey, oldestExp, found = k, e.exp, true
		}
	}
	delete(s.states, oldestKey)
}

// checkState consumes the state value, returning the redirect target and
// whether the state was valid.
func (s *Service) checkState(v string) (string, bool) {
	s.statesMu.Lock()
	defer s.statesMu.Unlock()
	e, ok := s.states[v]
	delete(s.states, v)
	return e.redirect, ok && time.Now().Before(e.exp)
}

func bearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if len(h) > len(prefix) && strings.EqualFold(h[:len(prefix)], prefix) {
		return h[len(prefix):]
	}
	return ""
}

// sanitizeRedirect only allows same-origin relative paths of a bounded length.
func sanitizeRedirect(v string) string {
	if v == "" || len(v) > maxRedirectLength || v[0] != '/' || (len(v) > 1 && v[1] == '/') {
		return "/"
	}
	// Browsers treat "\" like "/" and strip tabs/newlines, so "/\evil.com" or
	// "/\t/evil.com" would become a protocol-relative URL.
	if strings.IndexFunc(v, func(r rune) bool { return r < 0x20 || r == 0x7f || r == '\\' }) >= 0 {
		return "/"
	}
	u, err := url.Parse(v)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil ||
		!strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") {
		return "/"
	}
	return v
}

// randomToken returns a 128-bit random hex string.
func randomToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
