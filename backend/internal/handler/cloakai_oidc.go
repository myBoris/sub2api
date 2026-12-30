package handler

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

// Delegation is independent of the browser OIDC provider and never auto-links users.
const cloakIssuer = "https://auth.cloakai.cc/realms/cloakai"

func (h *AuthHandler) CloakAIDelegate(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	token, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
	if !ok || len(token) > 32768 || strings.Count(token, ".") != 2 {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	clientID, configured := os.LookupEnv("CLOAKAI_DELEGATE_CLIENT_ID")
	if !configured {
		// Existing dedicated deployments mount only this client's secret.
		clientID = "sub2api-04"
	}
	raw, err := os.ReadFile("/run/secrets/cloakai-delegate")
	secret := strings.TrimSpace(string(raw))
	if err != nil || secret == "" || strings.TrimSpace(clientID) == "" {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	ctx := c.Request.Context()
	subject, status := verifyCloakGrant(ctx, cloakIssuer, clientID, secret, token)
	if status != http.StatusOK {
		c.AbortWithStatus(status)
		return
	}
	owner, err := h.findOAuthIdentityUser(ctx, service.PendingAuthIdentityKey{ProviderType: "oidc", ProviderKey: cloakIssuer, ProviderSubject: subject})
	if err != nil || owner == nil {
		c.AbortWithStatus(403)
		return
	}
	user, err := h.userService.GetByID(ctx, owner.ID)
	// A full node session must never grant administrator access or bypass a local MFA challenge.
	if err != nil || !cloakDelegateAllowed(user) || h.ensureBackendModeAllowsUser(ctx, user) != nil {
		c.AbortWithStatus(403)
		return
	}
	pair, err := h.authService.GenerateTokenPair(ctx, user, "")
	if err != nil {
		c.AbortWithStatus(503)
		return
	}
	c.JSON(200, gin.H{"code": 0, "data": gin.H{"access_token": pair.AccessToken, "refresh_token": pair.RefreshToken, "expires_in": pair.ExpiresIn, "subject": subject, "issuer": cloakIssuer, "id": user.ID}})
}

func cloakDelegateAllowed(user *service.User) bool {
	return user != nil && user.IsActive() && user.Role == service.RoleUser && !user.TotpEnabled
}

// The signed token must target exactly this node. Keycloak introspection may
// expand the audience, so introspection alone cannot enforce that restriction.
func verifyCloakGrant(ctx context.Context, issuer, clientID, secret, token string) (string, int) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var signed struct {
		jwt.RegisteredClaims
		Client string `json:"azp"`
		Type   string `json:"typ"`
	}
	keyUnavailable := false
	parsed, err := jwt.ParseWithClaims(token, &signed, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		keys, err := oidcFetchJWKSet(ctx, issuer+"/protocol/openid-connect/certs")
		if err != nil {
			keyUnavailable = true
			return nil, err
		}
		return oidcFindPublicKey(keys, kid, "RS256")
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(issuer), jwt.WithAudience(clientID), jwt.WithExpirationRequired())
	if keyUnavailable {
		return "", http.StatusServiceUnavailable
	}
	if err != nil || !parsed.Valid || len(signed.Audience) != 1 || strings.TrimSpace(signed.Subject) == "" || signed.Subject != strings.TrimSpace(signed.Subject) || signed.Type != "Bearer" || signed.Client != "cloakai-server" {
		return "", 403
	}
	form := url.Values{"token": {token}, "token_type_hint": {"access_token"}}
	req, err := http.NewRequestWithContext(ctx, "POST", issuer+"/protocol/openid-connect/token/introspect", strings.NewReader(form.Encode()))
	if err != nil {
		return "", 503
	}
	req.SetBasicAuth(clientID, secret)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return "", 503
	}
	defer resp.Body.Close()
	var grant struct {
		jwt.RegisteredClaims
		Active          bool   `json:"active"`
		Client          string `json:"client_id"`
		AuthorizedParty string `json:"azp"`
		Type            string `json:"typ"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&grant) != nil ||
		!grant.Active || grant.Issuer != issuer || grant.Client != "cloakai-server" ||
		grant.AuthorizedParty != "" && grant.AuthorizedParty != "cloakai-server" || grant.Type != "Bearer" ||
		!slices.Contains(grant.Audience, clientID) || grant.Subject != signed.Subject || grant.ExpiresAt == nil || !time.Now().Before(grant.ExpiresAt.Time) {
		return "", 403
	}
	return signed.Subject, http.StatusOK
}
