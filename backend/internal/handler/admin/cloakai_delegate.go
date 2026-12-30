package admin

import (
	"errors"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// Only expose the pinned issuer and client ID, including on idempotent retries.
func (h *SettingHandler) CloakAIDelegate(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	ctx := c.Request.Context()
	if c.Request.Method == http.MethodPut {
		var in struct {
			Issuer   string `json:"issuer"`
			ClientID string `json:"client_id"`
			Secret   string `json:"client_secret"`
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
		if c.ShouldBindJSON(&in) != nil || in.Issuer != service.CloakIssuer || in.ClientID == "" || len(in.Secret) < 32 {
			c.AbortWithStatus(400)
			return
		}
		if err := h.settingService.BindCloakDelegate(ctx, in.ClientID, in.Secret); err != nil {
			if errors.Is(err, service.ErrCloakConflict) {
				c.AbortWithStatus(409)
			} else {
				c.AbortWithStatus(503)
			}
			return
		}
	}
	id, _, err := h.settingService.CloakDelegate(ctx)
	if err != nil || id == "" && !h.settingService.IsTotpEncryptionKeyConfigured() {
		c.AbortWithStatus(503)
		return
	}
	c.JSON(200, gin.H{"version": 1, "issuer": service.CloakIssuer, "client_id": id, "storage": "database"})
}
