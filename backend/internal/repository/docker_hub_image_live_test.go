package repository

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/sysutil"
	"github.com/stretchr/testify/require"
)

// Opt in explicitly: this downloads a real public image layer, but never
// replaces a running service or requires access to the Docker daemon.
func TestDockerHubLiveImageDownload(t *testing.T) {
	if os.Getenv("SUB2API_DOCKER_HUB_LIVE_TEST") != "1" {
		t.Skip("live Docker Hub test not requested")
	}
	client := NewDockerHubImageClient("", false)
	release, err := client.LatestRelease(t.Context())
	require.NoError(t, err)
	t.Logf("Docker Hub: %s (%s), revision %s", release.Tag, release.Digest, release.Revision)
	destination := filepath.Join(t.TempDir(), "sub2api")
	require.NoError(t, client.ExtractBinary(t.Context(), release.Digest, destination))
	if runtime.GOOS == "linux" {
		require.NoError(t, os.Chmod(destination, 0755))
		require.NoError(t, sysutil.VerifyBinaryRunnable(t.Context(), destination))
		output, err := exec.CommandContext(t.Context(), destination, "-version").CombinedOutput()
		require.NoError(t, err, string(output))
		require.Contains(t, string(output), release.Version)
		if release.Revision != "" {
			require.Contains(t, string(output), release.Revision)
		}
		t.Logf("Extracted image binary: %s", output)
	}
}
