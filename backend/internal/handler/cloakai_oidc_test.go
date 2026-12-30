package handler

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
)

func TestCloakDelegateDisabled(t *testing.T) {
	t.Setenv("CLOAKAI_DELEGATE_CLIENT_ID", "")
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/v1/auth/oidc/delegate", nil)
	c.Request.Header.Set("Authorization", "Bearer a.b.c")
	(&AuthHandler{}).CloakAIDelegate(c)
	require.Equal(t, 403, w.Code)
	require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	require.Empty(t, w.Result().Cookies())
}

func TestCloakDelegateUser(t *testing.T) {
	u := &service.User{Status: service.StatusActive, Role: service.RoleUser}
	require.True(t, cloakDelegateAllowed(u))
	u.TotpEnabled = true
	require.False(t, cloakDelegateAllowed(u))
	u.TotpEnabled = false
	u.Role = service.RoleAdmin
	require.False(t, cloakDelegateAllowed(u))
	u.Role = service.RoleUser
	u.Status = "disabled"
	require.False(t, cloakDelegateAllowed(u))
	require.False(t, cloakDelegateAllowed(nil))
}

func TestCloakGrant(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	const client = "sub2api-01"
	for _, tc := range []string{"valid", "wrong-node", "multiple", "expired", "wrong-client", "revoked", "subject-mismatch"} {
		t.Run(tc, func(t *testing.T) {
			exp := time.Now().Add(time.Minute).Unix()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/protocol/openid-connect/certs":
					_ = json.NewEncoder(w).Encode(oidcJWKSet{Keys: []oidcJWK{buildRSAJWK("node", &key.PublicKey)}})
				case "/protocol/openid-connect/token/introspect":
					id, secret, ok := r.BasicAuth()
					if !ok || id != client || secret != "test-secret" || r.Method != "POST" || r.FormValue("token") == "" {
						w.WriteHeader(401)
						return
					}
					subject := "alice"
					if tc == "subject-mismatch" {
						subject = "bob"
					}
					_ = json.NewEncoder(w).Encode(jwt.MapClaims{"iss": "http://" + r.Host, "aud": []string{client, "other"}, "sub": subject, "active": tc != "revoked", "exp": exp, "client_id": "cloakai-server", "typ": "Bearer"})
				default:
					w.WriteHeader(404)
				}
			}))
			defer srv.Close()
			claims := jwt.MapClaims{"iss": srv.URL, "aud": client, "sub": "alice", "azp": "cloakai-server", "typ": "Bearer", "exp": exp}
			switch tc {
			case "wrong-node":
				claims["aud"] = "sub2api-02"
			case "multiple":
				claims["aud"] = []string{client, "other"}
			case "expired":
				claims["exp"] = time.Now().Add(-time.Minute).Unix()
			case "wrong-client":
				claims["azp"] = "other"
			}
			token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
			token.Header["kid"] = "node"
			signed, err := token.SignedString(key)
			require.NoError(t, err)
			subject, status := verifyCloakGrant(context.Background(), srv.URL, client, "test-secret", signed)
			if tc == "valid" {
				require.Equal(t, 200, status)
				require.Equal(t, "alice", subject)
			} else {
				require.Equal(t, 403, status)
				require.Empty(t, subject)
			}
		})
	}
}
