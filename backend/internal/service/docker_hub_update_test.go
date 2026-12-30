//go:build unit

package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type dockerHubUpdateStub struct {
	release    *DockerHubRelease
	err        error
	calls      int
	extracted  string
	payload    []byte
	extractErr error
}

func (c *dockerHubUpdateStub) LatestRelease(context.Context) (*DockerHubRelease, error) {
	c.calls++
	return c.release, c.err
}

func (c *dockerHubUpdateStub) ExtractBinary(_ context.Context, digest, destination string) error {
	c.extracted = digest
	if c.extractErr != nil {
		return c.extractErr
	}
	return os.WriteFile(destination, c.payload, 0600)
}

func TestDockerHubUpdateVersionAndRevision(t *testing.T) {
	for _, tc := range []struct {
		name, current, latest, local, remote string
		want                                 bool
	}{
		{"new version", "0.2.32", "0.2.33", "same", "same", true},
		{"same version new build", "0.2.33", "0.2.33", "old", "new", true},
		{"same build", "0.2.33", "0.2.33", "same", "same", false},
		{"no revision cannot infer rebuild", "0.2.33", "0.2.33", "unknown", "new", false},
		{"never downgrade", "0.2.34", "0.2.33", "old", "new", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &dockerHubUpdateStub{release: &DockerHubRelease{Version: tc.latest, Revision: tc.remote, BuiltAt: "2026-12-30T03:00:00Z"}}
			svc := ProvideUpdateService(&updateServiceCacheStub{}, &updateServiceGitHubClientStub{}, client, BuildInfo{Version: tc.current, Commit: tc.local, BuildType: "release", Date: "2026-12-29T03:00:00Z"})
			info, err := svc.CheckDockerHubUpdate(t.Context(), false)
			require.NoError(t, err)
			require.Equal(t, tc.want, info.HasUpdate)
			require.Equal(t, DockerHubUpdateRepository, info.Repository)
		})
	}
}

func TestDockerHubUpdateCacheAndFailureIsolation(t *testing.T) {
	client := &dockerHubUpdateStub{release: &DockerHubRelease{Version: "0.2.33", Tag: "v0.2.33"}}
	svc := ProvideUpdateService(&updateServiceCacheStub{}, &updateServiceGitHubClientStub{release: &GitHubRelease{TagName: "v9.0.0", HTMLURL: "https://github.com/Wei-Shaw/sub2api/releases/tag/v9.0.0"}}, client, BuildInfo{Version: "0.2.32", BuildType: "release"})
	info, err := svc.CheckDockerHubUpdate(t.Context(), false)
	require.NoError(t, err)
	require.True(t, info.HasUpdate)
	_, err = svc.CheckDockerHubUpdate(t.Context(), false)
	require.NoError(t, err)
	require.Equal(t, 1, client.calls)
	client.err = errors.New("registry unavailable")
	info, err = svc.CheckDockerHubUpdate(t.Context(), true)
	require.NoError(t, err)
	require.Contains(t, info.Warning, "registry unavailable")
	require.True(t, info.Cached)
	require.False(t, info.HasUpdate)
	require.Equal(t, "0.2.33", info.LatestVersion)
	official, err := svc.CheckUpdate(t.Context(), true)
	require.NoError(t, err)
	require.Equal(t, "9.0.0", official.LatestVersion)
	require.Equal(t, "https://github.com/Wei-Shaw/sub2api/releases/tag/v9.0.0", official.ReleaseInfo.HTMLURL)
	client.err = nil
	svc.dockerCachedAt = time.Now().Add(-time.Hour)
	_, err = svc.CheckDockerHubUpdate(t.Context(), false)
	require.NoError(t, err)
	require.Equal(t, 3, client.calls)
}

func TestDockerHubUpdateDoesNotReplaceNewerLocalBuildWithOlderImage(t *testing.T) {
	client := &dockerHubUpdateStub{release: &DockerHubRelease{Version: "0.2.33", Revision: "older-image", BuiltAt: "2026-12-29T03:00:00Z"}}
	svc := ProvideUpdateService(&updateServiceCacheStub{}, &updateServiceGitHubClientStub{}, client, BuildInfo{Version: "0.2.33", Commit: "newer-local", BuildType: "release", Date: "2026-12-30T03:00:00Z"})
	info, err := svc.CheckDockerHubUpdate(t.Context(), true)
	require.NoError(t, err)
	require.False(t, info.HasUpdate)
}

func TestDockerHubUpdatePreservesBinaryOnFailureAndKeepsRollback(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("online image replacement is Linux-only")
	}
	for _, tc := range []struct {
		name                  string
		extractErr, verifyErr error
	}{
		{"success", nil, nil},
		{"download fails", errors.New("interrupted layer"), nil},
		{"preflight fails", nil, errors.New("wrong architecture")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			executable := filepath.Join(dir, "sub2api")
			require.NoError(t, os.WriteFile(executable, []byte("custom original"), 0755))
			digest := "sha256:" + strings.Repeat("a", 64)
			client := &dockerHubUpdateStub{release: &DockerHubRelease{Version: "0.2.33", Digest: digest}, payload: []byte("custom replacement"), extractErr: tc.extractErr}
			svc := ProvideUpdateService(&updateServiceCacheStub{}, &updateServiceGitHubClientStub{}, client, BuildInfo{Version: "0.2.32", BuildType: "release"})
			svc.executablePathFn = func() (string, error) { return executable, nil }
			svc.verifyBinaryFn = func(context.Context, string) error { return tc.verifyErr }
			err := svc.PerformDockerHubUpdate(t.Context())
			contents, readErr := os.ReadFile(executable)
			require.NoError(t, readErr)
			require.Equal(t, digest, client.extracted)
			if tc.extractErr != nil || tc.verifyErr != nil {
				require.Error(t, err)
				require.Equal(t, "custom original", string(contents))
				require.NoFileExists(t, executable+".backup")
			} else {
				require.NoError(t, err)
				require.Equal(t, "custom replacement", string(contents))
				backup, err := os.ReadFile(executable + ".backup")
				require.NoError(t, err)
				require.Equal(t, "custom original", string(backup))
			}
			leftovers, err := filepath.Glob(filepath.Join(dir, ".sub2api-docker-update-*"))
			require.NoError(t, err)
			require.Empty(t, leftovers)
		})
	}
}

func TestDockerHubUpdateNeverFallsBackToOfficial(t *testing.T) {
	client := &dockerHubUpdateStub{err: errors.New("Docker Hub offline")}
	svc := ProvideUpdateService(&updateServiceCacheStub{}, &updateServiceGitHubClientStub{}, client, BuildInfo{Version: "0.2.32", BuildType: "release"})
	require.ErrorContains(t, svc.PerformDockerHubUpdate(t.Context()), "Docker Hub offline")
	require.Empty(t, client.extracted)
}

func (c *dockerHubUpdateStub) ReleaseForVersion(ctx context.Context, version string) (*DockerHubRelease, error) {
	return c.LatestRelease(ctx)
}
