//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/stretchr/testify/require"
)

func TestAntigravityGeminiSchedulingMatchesForwarding(t *testing.T) {
	const base = "gemini-4-carbon"
	const medium = base + "-medium"
	onlyMedium := map[string]string{medium: medium}
	gateway := &GatewayService{}
	forwarder := &AntigravityGatewayService{}

	for _, tt := range []struct {
		name     string
		mapping  map[string]string
		model    string
		upstream string
	}{
		{"bare model with only medium available", onlyMedium, base, medium},
		{"prefixed bare model", onlyMedium, "models/" + base, medium},
		{"explicit available tier", onlyMedium, medium, medium},
		{"explicit missing tier cannot switch tiers", onlyMedium, base + "-high", ""},
		{"unrelated model", onlyMedium, "gemini-4-neon", ""},
		{"explicit alias wins", map[string]string{base: "gemini-4-carbon-low", medium: medium}, base, "gemini-4-carbon-low"},
		{"disabled base", map[string]string{base: "", medium: medium}, base, ""},
		{"wildcard alias wins", map[string]string{"gemini-4-*": "custom", medium: medium}, base, "custom"},
		{"tier wildcard alone does not declare base", map[string]string{base + "-*": "custom"}, base, ""},
		{"injected tiers do not declare base", onlyMedium, "gemini-3.1-pro", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			account := newAntigravityAccountWithMapping(tt.mapping)
			account.Type = AccountTypeOAuth
			require.Equal(t, tt.upstream != "", gateway.isModelSupportedByAccountWithContext(t.Context(), account, tt.model))
			require.Equal(t, tt.upstream != "", gateway.isModelSupportedByAccount(account, tt.model))
			require.Equal(t, tt.upstream, forwarder.getMappedModelForThinkingLevel(account, tt.model, "medium"))
		})
	}
}

func TestAntigravityGeminiSchedulingUsesRequestTier(t *testing.T) {
	const base = "gemini-4-neon"
	account := newAntigravityAccountWithMapping(map[string]string{
		base + "-low":    base + "-low",
		base + "-medium": "custom-medium",
		base + "-high":   base + "-high",
		base + "-xhigh":  base + "-xhigh",
	})
	account.Type = AccountTypeOAuth
	for _, tt := range []struct {
		config string
		want   string
	}{
		{`"thinkingLevel":"LOW"`, base + "-low"},
		{`"thinkingLevel":"MEDIUM"`, "custom-medium"},
		{`"thinkingLevel":"HIGH"`, base + "-high"},
		{`"thinkingLevel":"XHIGH"`, base + "-xhigh"},
		{`"thinkingLevel":"MINIMAL"`, base + "-low"},
		{`"thinkingLevel":"MAX"`, base + "-xhigh"},
		{`"thinkingBudget":4000`, "custom-medium"},
		{"", base + "-high"},
	} {
		t.Run(tt.config, func(t *testing.T) {
			body := []byte(`{"generationConfig":{"thinkingConfig":{` + tt.config + `}}}`)
			ctx := WithGeminiThinkingLevel(t.Context(), base, body)
			require.Equal(t, tt.want, resolveAccountUpstreamModel(ctx, account, base))
			require.Equal(t, tt.want, resolveFinalAntigravityModelKey(ctx, account, base))
			require.Equal(t, tt.want, resolveGeminiNativeTargetModel(account, base, body))
		})
	}
}

func TestAntigravityGeminiTierSelectionAndDiagnosis(t *testing.T) {
	const base = "gemini-4-neon"
	account := newAntigravityAccountWithMapping(map[string]string{base + "-xhigh": base + "-xhigh"})
	account.Type, account.Status, account.Schedulable = AccountTypeOAuth, StatusActive, true
	repo := &mockAccountRepoForPlatform{accounts: []Account{*account}, accountsByID: map[int64]*Account{account.ID: account}}
	svc := &GatewayService{accountRepo: repo, cfg: testConfig(), cache: &mockGatewayCacheForPlatform{}}
	ctx := context.WithValue(t.Context(), ctxkey.ForcePlatform, PlatformAntigravity)

	// 仅有 XHIGH 的账号不能把普通请求自动升档，且该诊断不能污染随后显式指定 XHIGH 的请求。
	high := WithGeminiThinkingLevel(ctx, base, []byte(`{}`))
	require.False(t, svc.DiagnoseModelAvailabilityForPlatform(high, nil, base, PlatformAntigravity).HasModelSupport)
	xhigh := WithGeminiThinkingLevel(ctx, base, []byte(`{"generationConfig":{"thinkingConfig":{"thinkingLevel":"XHIGH"}}}`))
	require.True(t, svc.DiagnoseModelAvailabilityForPlatform(xhigh, nil, base, PlatformAntigravity).HasModelSupport)
	selection, err := svc.SelectAccountWithLoadAwareness(xhigh, nil, "", base, nil, "", 0)
	require.NoError(t, err)
	require.Equal(t, account.ID, selection.Account.ID)
}

func TestAntigravityGeminiTierSchedulingRequiresOAuth(t *testing.T) {
	const base = "gemini-4-carbon"
	account := newAntigravityAccountWithMapping(map[string]string{base + "-medium": base + "-medium"})
	ctx := WithGeminiThinkingLevel(t.Context(), base, []byte(`{"generationConfig":{"thinkingConfig":{"thinkingLevel":"MEDIUM"}}}`))
	for _, typ := range []string{AccountTypeAPIKey, AccountTypeUpstream} {
		account.Type = typ
		require.Empty(t, mapAntigravityModelForRequest(ctx, account, base))
		require.Equal(t, base+"-medium", mapAntigravityModelForRequest(ctx, account, base+"-medium"))
	}
}

func TestAntigravityGeminiStickyBindingUsesRequestTier(t *testing.T) {
	const base = "gemini-4-carbon"
	account := newAntigravityAccountWithMapping(map[string]string{
		base + "-medium": base + "-medium",
		base + "-high":   base + "-high",
	})
	account.Type, account.Status, account.Schedulable = AccountTypeOAuth, StatusActive, true
	account.Extra = map[string]any{modelRateLimitsKey: map[string]any{
		base + "-high": map[string]any{"rate_limit_reset_at": time.Now().Add(time.Minute).Format(time.RFC3339)},
	}}
	svc := &GatewayService{}
	medium := WithGeminiThinkingLevel(t.Context(), base, []byte(`{"generationConfig":{"thinkingConfig":{"thinkingLevel":"MEDIUM"}}}`))
	high := WithGeminiThinkingLevel(t.Context(), base, []byte(`{}`))
	require.False(t, svc.ShouldClearStickyAccountWithContext(medium, account, base))
	require.True(t, svc.ShouldClearStickyAccountWithContext(high, account, base))
}
