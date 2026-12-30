package admin

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type delegateRepo struct {
	service.SettingRepository
	sealed string
}

func (r *delegateRepo) GetValue(_ context.Context, key string) (string, error) {
	if r.sealed == "" {
		return "", service.ErrSettingNotFound
	}
	return r.sealed, nil
}
func (r *delegateRepo) CreateCloakBinding(_ context.Context, key, data string) error {
	if r.sealed == "" {
		r.sealed = data
	}
	return nil
}

func TestCloakBinding(t *testing.T) {
	const path = "/api/v1/admin/settings/cloakai-delegate"
	for _, id := range []string{"sub2api-0123456789abcdef12345678", "sub2api-01", "sub2api-04"} {
		t.Run(id, func(t *testing.T) { testCloakBinding(t, id, path) })
	}
}

func testCloakBinding(t *testing.T, id, path string) {
	t.Setenv("CLOAKAI_DELEGATE_CLIENT_ID", "sub2api-02")
	secret := strings.Repeat("a", 40)
	for _, method := range []string{"GET", "PUT"} {
		require.False(t, adminaccess.RouteAllowed(adminaccess.Policy{GlobalPermissions: []string{"users.read"}}, method, path))
		require.True(t, adminaccess.RouteAllowed(adminaccess.Policy{GlobalPermissions: []string{"settings.cloakai.bind"}}, method, path))
	}
	cfg := &config.Config{Totp: config.TotpConfig{EncryptionKeyConfigured: true, EncryptionKey: strings.Repeat("fa", 32)}}
	repo := &delegateRepo{}
	svc := service.NewSettingService(repo, cfg)
	h := &SettingHandler{settingService: svc}
	request := func(method, issuer, client, password string, want int) {
		t.Helper()
		raw, _ := json.Marshal(map[string]string{"client_id": client, "client_secret": password, "issuer": issuer})
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(method, path, strings.NewReader(string(raw)))
		h.CloakAIDelegate(c)
		require.Equal(t, want, w.Code)
		require.NotContains(t, w.Body.String(), secret)
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		if want == 200 && repo.sealed == "" {
			require.Contains(t, w.Body.String(), `"client_id":""`)
		}
		if want == 200 && repo.sealed != "" {
			require.Contains(t, w.Body.String(), `"storage":"database"`)
			require.Contains(t, w.Body.String(), id)
		}
	}
	request("GET", "", "", "", 200)
	request("PUT", "https://wrong", id, secret, 400)
	cfg.Totp.EncryptionKeyConfigured = false
	request("GET", "", "", "", 503)
	request("PUT", service.CloakIssuer, id, secret, 503)
	require.Empty(t, repo.sealed)
	cfg.Totp.EncryptionKeyConfigured = true
	request("PUT", service.CloakIssuer, id, secret, 200)
	require.NotContains(t, repo.sealed, secret)
	saved := repo.sealed
	request("PUT", service.CloakIssuer, id, secret, 200)
	request("PUT", service.CloakIssuer, id, strings.Repeat("b", 40), 409)
	request("PUT", service.CloakIssuer, "sub2api-ffffffffffffffffffffffff", secret, 409)
	require.Equal(t, saved, repo.sealed)
	client, password, err := service.NewSettingService(repo, cfg).CloakDelegate(context.Background())
	require.NoError(t, err)
	require.Equal(t, id, client)
	require.Equal(t, secret, password)
	repo.sealed = "invalid"
	request("GET", "", "", "", 503)
	request("PUT", service.CloakIssuer, id, secret, 503)
}
