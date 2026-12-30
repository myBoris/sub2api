package repository

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type dockerHubTestTransport func(*http.Request) (*http.Response, error)

func (f dockerHubTestTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func imageTestDigest(data []byte) string {
	hash := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(hash[:])
}

func imageTestJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	require.NoError(t, err)
	return data
}

type imageTestEntry struct {
	name, body string
	kind       byte
}

func imageTestLayer(t *testing.T, entries ...imageTestEntry) []byte {
	t.Helper()
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	archive := tar.NewWriter(gz)
	for _, entry := range entries {
		kind := entry.kind
		if kind == 0 {
			kind = tar.TypeReg
		}
		header := &tar.Header{Name: entry.name, Mode: 0755, Size: int64(len(entry.body)), Typeflag: kind}
		if kind != tar.TypeReg {
			header.Size = 0
			header.Linkname = "/etc/passwd"
		}
		require.NoError(t, archive.WriteHeader(header))
		if kind == tar.TypeReg {
			_, err := archive.Write([]byte(entry.body))
			require.NoError(t, err)
		}
	}
	require.NoError(t, archive.Close())
	require.NoError(t, gz.Close())
	return compressed.Bytes()
}

func newImageTestClient(t *testing.T, corrupt string) (*dockerHubImageClient, string, *[]string) {
	t.Helper()
	blobs := map[string][]byte{}
	config := imageTestJSON(t, map[string]any{"os": "linux", "architecture": runtime.GOARCH, "config": map[string]any{"Labels": map[string]string{"org.opencontainers.image.revision": "custom-commit", "org.opencontainers.image.version": "0.10.0"}}})
	configDigest := imageTestDigest(config)
	blobs[configDigest] = config
	var layers []map[string]any
	for _, data := range [][]byte{
		imageTestLayer(t, imageTestEntry{name: "app/sub2api", body: "old binary"}),
		imageTestLayer(t, imageTestEntry{name: "app/sub2api", body: "custom binary with frontend"}),
		imageTestLayer(t, imageTestEntry{name: "app/docker-entrypoint.sh", body: "#!/bin/sh"}),
	} {
		digest := imageTestDigest(data)
		blobs[digest] = data
		layers = append(layers, map[string]any{"digest": digest, "size": len(data), "mediaType": "application/vnd.oci.image.layer.v1.tar+gzip"})
	}
	manifest := imageTestJSON(t, map[string]any{"schemaVersion": 2, "config": map[string]any{"digest": configDigest}, "layers": layers})
	digest := imageTestDigest(manifest)
	index := imageTestJSON(t, map[string]any{"manifests": []map[string]any{
		{"digest": imageTestDigest([]byte("attestation")), "platform": map[string]string{"os": "unknown", "architecture": "unknown"}},
		{"digest": digest, "platform": map[string]string{"os": "linux", "architecture": runtime.GOARCH, "variant": "v7"}},
	}})
	requests := []string{}
	client := &dockerHubImageClient{client: &http.Client{Transport: dockerHubTestTransport(func(req *http.Request) (*http.Response, error) {
		requests = append(requests, req.URL.String())
		var data []byte
		switch req.URL.Host {
		case "hub.docker.com":
			require.Empty(t, req.Header.Get("Authorization"))
			if req.URL.Query().Get("page") == "2" {
				data = []byte(`{"results":[{"name":"v0.10.0","last_updated":"2026-12-30T00:00:00Z"},{"name":"0.10.0","last_updated":"2026-12-30T00:00:00Z"}]}`)
			} else {
				data = []byte(`{"next":"https://hub.docker.com/v2/repositories/ancodej/sub2api/tags?page=2","results":[{"name":"latest"},{"name":"0.2.99"},{"name":"v99.0.0-rc1"},{"name":"build-0.99.0"},{"name":"0.2.9"}]}`)
			}
		case "auth.docker.io":
			require.Empty(t, req.Header.Get("Authorization"))
			require.Equal(t, "repository:ancodej/sub2api:pull", req.URL.Query().Get("scope"))
			data = []byte(`{"token":"pull-only-token"}`)
		case "registry-1.docker.io":
			require.Equal(t, "Bearer pull-only-token", req.Header.Get("Authorization"))
			prefix := "/v2/" + service.DockerHubUpdateRepository
			switch req.URL.Path {
			case prefix + "/manifests/0.10.0":
				data = index
			case prefix + "/manifests/" + digest:
				data = manifest
				if corrupt == "manifest" {
					data = append(append([]byte{}, data...), ' ')
				}
			default:
				key := strings.TrimPrefix(req.URL.Path, prefix+"/blobs/")
				data = blobs[key]
				if corrupt == "layer" && key == layers[1]["digest"] {
					data = bytes.Repeat([]byte("x"), len(data))
				}
				if corrupt == "config" && key == configDigest {
					data = append(append([]byte{}, data...), ' ')
				}
			}
		default:
			return nil, fmt.Errorf("unexpected destination %s", req.URL.Host)
		}
		if data == nil {
			return nil, fmt.Errorf("unexpected request %s", req.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data)), Header: make(http.Header)}, nil
	})}}
	return client, digest, &requests
}

func TestDockerHubImageSelectsStableTagPlatformAndExtractsImmutableBinary(t *testing.T) {
	client, digest, requests := newImageTestClient(t, "")
	release, err := client.LatestRelease(t.Context())
	require.NoError(t, err)
	require.Equal(t, "0.10.0", release.Version)
	require.Equal(t, []string{"0.10.0", "0.2.99", "0.2.9"}, release.Versions)
	require.Equal(t, "0.10.0", release.Tag)
	require.Equal(t, "custom-commit", release.Revision)
	require.Equal(t, digest, release.Digest)
	destination := filepath.Join(t.TempDir(), "sub2api")
	require.NoError(t, client.ExtractBinary(t.Context(), release.Digest, destination))
	data, err := os.ReadFile(destination)
	require.NoError(t, err)
	require.Equal(t, "custom binary with frontend", string(data))
	for _, request := range *requests {
		require.NotContains(t, request, "Wei-Shaw")
	}
}

func TestDockerHubImageRejectsCorruptMetadataAndLayers(t *testing.T) {
	for _, corrupt := range []string{"manifest", "config", "layer"} {
		t.Run(corrupt, func(t *testing.T) {
			client, digest, _ := newImageTestClient(t, corrupt)
			if corrupt == "layer" {
				err := client.ExtractBinary(t.Context(), digest, filepath.Join(t.TempDir(), "sub2api"))
				require.ErrorContains(t, err, "digest mismatch")
			} else {
				_, err := client.LatestRelease(t.Context())
				require.ErrorContains(t, err, "digest mismatch")
			}
		})
	}
}

func TestDockerHubImageExtractionHonorsPathsWhiteoutsAndFileTypes(t *testing.T) {
	for _, tc := range []struct {
		name      string
		entries   []imageTestEntry
		found     bool
		errorText string
	}{
		{"valid", []imageTestEntry{{name: "./app/sub2api", body: "binary"}}, true, ""},
		{"unrelated binary", []imageTestEntry{{name: "tmp/sub2api", body: "wrong"}}, false, ""},
		{"traversal", []imageTestEntry{{name: "app/../app/sub2api", body: "wrong"}}, false, ""},
		{"symlink", []imageTestEntry{{name: "app/sub2api", kind: tar.TypeSymlink}}, false, "regular file"},
		{"whiteout", []imageTestEntry{{name: "app/.wh.sub2api"}}, false, "removed"},
		{"opaque", []imageTestEntry{{name: "app/.wh..wh..opq"}}, false, "removed"},
		{"opaque with replacement", []imageTestEntry{{name: "app/.wh..wh..opq"}, {name: "app/sub2api", body: "new"}}, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			layerPath := filepath.Join(dir, "layer")
			require.NoError(t, os.WriteFile(layerPath, imageTestLayer(t, tc.entries...), 0600))
			found, err := extractImageBinary(layerPath, "application/vnd.oci.image.layer.v1.tar+gzip", filepath.Join(dir, "binary"))
			require.Equal(t, tc.found, found)
			if tc.errorText != "" {
				require.ErrorContains(t, err, tc.errorText)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestDockerHubImageRejectsUnsafePaginationAndMissingPlatform(t *testing.T) {
	for _, response := range []string{`{"next":"http://127.0.0.1/private","results":[]}`, `{"results":[{"name":"latest"},{"name":"1.0.0-beta"}]}`} {
		client := &dockerHubImageClient{client: &http.Client{Transport: dockerHubTestTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response))}, nil
		})}}
		_, err := client.stableTags(context.Background())
		require.Error(t, err)
	}
	client, _, _ := newImageTestClient(t, "")
	require.ErrorContains(t, client.ExtractBinary(t.Context(), "latest", filepath.Join(t.TempDir(), "binary")), "immutable")
}
