//go:build unit

package handler

import (
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestGeminiV1BetaModels_AntigravityThinkingTiers(t *testing.T) {
	const carbon = "gemini-4-carbon"
	for _, tt := range []struct {
		model  string
		config string
		want   string
	}{
		{carbon, `"thinkingLevel":"LOW"`, carbon + "-low"},
		{carbon, `"thinkingLevel":"MEDIUM"`, carbon + "-medium"},
		{carbon, `"thinkingBudget":4000`, carbon + "-medium"},
		{carbon, `"thinkingLevel":"HIGH"`, carbon + "-high"},
		{"gemini-4-neon", `"thinkingLevel":"XHIGH"`, "gemini-4-neon-xhigh"},
		{"gemini-custom", `"thinkingLevel":"MINIMAL"`, "gemini-custom-minimal"},
		{"gemini-custom", `"thinkingLevel":"MAX"`, "gemini-custom-max"},
		{"gemini-custom", `"thinkingLevel":"MEDIUM"`, "gemini-custom-tiered"},
		{carbon + "-low", `"thinkingLevel":"HIGH"`, carbon + "-low"},
	} {
		t.Run(tt.model+"/"+tt.config, func(t *testing.T) {
			acc := newAntigravityTestAccount(101, 1, map[string]any{
				carbon + "-low":         carbon + "-low",
				carbon + "-medium":      carbon + "-medium",
				carbon + "-high":        carbon + "-high",
				"gemini-4-neon-xhigh":   "gemini-4-neon-xhigh",
				"gemini-custom-tiered":  "gemini-custom-tiered",
				"gemini-custom-minimal": "gemini-custom-minimal",
				"gemini-custom-max":     "gemini-custom-max",
			})
			// High 的独立冷却不应挡住其它档位。
			if tt.want != carbon+"-high" {
				acc.Extra = map[string]any{"model_rate_limits": map[string]any{
					carbon + "-high": map[string]any{"rate_limit_reset_at": time.Now().Add(time.Minute).Format(time.RFC3339)},
				}}
			}
			upstream := &geminiSignatureCaptureUpstream{}
			body := `{"contents":[{"role":"user","parts":[{"text":"1+1"}]}],"generationConfig":{"thinkingConfig":{` + tt.config + `}}}`
			rec := serveAntigravityGeminiModels(t, []*service.Account{acc}, upstream, tt.model, body)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Len(t, upstream.bodies, 1)
			require.Equal(t, tt.want, gjson.Get(upstream.bodies[0], "model").String())
		})
	}
}
