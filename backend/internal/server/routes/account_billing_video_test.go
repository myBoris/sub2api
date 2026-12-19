//go:build unit

package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/accountbilling"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type expiredVideoAccountStore struct{}

func (expiredVideoAccountStore) AccessStates(_ context.Context, ids []int64) (map[int64]accountbilling.AccessState, error) {
	states := make(map[int64]accountbilling.AccessState, len(ids))
	for _, id := range ids {
		states[id] = accountbilling.AccessState{Expired: true}
	}
	return states, nil
}

func TestGatewayVideoReadPreservesAccountRenewalError(t *testing.T) {
	account := newOAuthVideoTestAccount(501, 1, map[string]any{"gpt-5.4": "gpt-5.3-codex-spark"})
	h := newVideoRouteHarness(t, true, service.PlatformOpenAI, []service.Account{account})
	h.openAIGateway.SetAccountRenewalGuard(service.NewAccountRenewalGuard(expiredVideoAccountStore{}))

	upload := httptest.NewRecorder()
	h.router.ServeHTTP(upload, buildMultipartMP4Request(t, "/v1/files", "sk-video-alice", routeTestMP4Bytes()))
	require.Equal(t, http.StatusOK, upload.Code, "%s", upload.Body.String())
	fileID := gjson.GetBytes(upload.Body.Bytes(), "id").String()
	require.NotEmpty(t, fileID)

	req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{
		"model": "gpt-5.4",
		"tools": [{"type": "video_read", "execution": "server"}],
		"input": [{"type": "message", "role": "user", "content": [
			{"type": "input_text", "text": "Verify frames."},
			{"type": "input_video_reference", "execution": "server", "file_id": "`+fileID+`"}
		]}]
	}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer sk-video-alice")
	resp := httptest.NewRecorder()
	h.router.ServeHTTP(resp, req)

	require.Equal(t, http.StatusPaymentRequired, resp.Code, "%s", resp.Body.String())
	require.Equal(t, service.AccountRenewalExpiredCode, gjson.GetBytes(resp.Body.Bytes(), "error.code").String())
	require.Empty(t, h.upstream.snapshot())
}
