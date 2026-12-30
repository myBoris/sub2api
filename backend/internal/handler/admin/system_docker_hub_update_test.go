//go:build unit

package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestSystemHandlerCheckUpdatesKeepsOfficialAndDockerHubSeparate(t *testing.T) {
	for _, failed := range []bool{false, true} {
		t.Run(map[bool]string{false: "both available", true: "Docker Hub unavailable"}[failed], func(t *testing.T) {
			svc := &systemHandlerUpdateServiceStub{
				updateInfo: &service.UpdateInfo{CurrentVersion: "0.2.32", LatestVersion: "0.2.35", HasUpdate: true, ReleaseInfo: &service.ReleaseInfo{HTMLURL: "https://github.com/Wei-Shaw/sub2api/releases/tag/v0.2.35"}},
				dockerInfo: &service.DockerHubUpdateInfo{Repository: service.DockerHubUpdateRepository, LatestVersion: "0.2.33", HasUpdate: true},
			}
			if failed {
				svc.dockerErr = errors.New("registry unavailable")
			}
			router := newSystemHandlerTestRouter(t, svc, newMemoryIdempotencyRepoStub())
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/system/check-updates?force=true", nil))
			require.Equal(t, http.StatusOK, rec.Code)
			var body struct {
				Data service.UpdateInfo `json:"data"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			require.Equal(t, "0.2.35", body.Data.LatestVersion)
			require.Equal(t, svc.updateInfo.ReleaseInfo.HTMLURL, body.Data.ReleaseInfo.HTMLURL)
			require.NotNil(t, body.Data.DockerHub)
			if failed {
				require.Contains(t, body.Data.DockerHub.Warning, "registry unavailable")
			} else {
				require.Equal(t, "0.2.33", body.Data.DockerHub.LatestVersion)
			}
			require.Equal(t, []bool{true}, svc.checkForces)
			require.Equal(t, []bool{true}, svc.dockerCheckForces)
		})
	}
}
