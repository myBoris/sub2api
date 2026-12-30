package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const DockerHubUpdateRepository = "ancodej/sub2api"

// DockerHubImageClient reads only the custom public image repository. Digest is
// the immutable, platform-specific manifest used to extract /app/sub2api.
type DockerHubImageClient interface {
	LatestRelease(context.Context) (*DockerHubRelease, error)
	ReleaseForVersion(context.Context, string) (*DockerHubRelease, error)
	ExtractBinary(ctx context.Context, digest, destination string) error
}

type DockerHubRelease struct {
	Versions    []string `json:"versions"`
	Version     string   `json:"version"`
	Tag         string   `json:"tag"`
	Digest      string   `json:"digest"`
	Revision    string   `json:"revision"`
	PublishedAt string   `json:"published_at"`
	BuiltAt     string   `json:"built_at"`
}

type DockerHubUpdateInfo struct {
	Versions        []string `json:"versions"`
	CurrentVersion  string   `json:"current_version"`
	LatestVersion   string   `json:"latest_version"`
	HasUpdate       bool     `json:"has_update"`
	Repository      string   `json:"repository"`
	Tag             string   `json:"tag"`
	Digest          string   `json:"digest"`
	Revision        string   `json:"revision"`
	CurrentRevision string   `json:"current_revision"`
	PublishedAt     string   `json:"published_at"`
	Supported       bool     `json:"supported"`
	Cached          bool     `json:"cached"`
	Warning         string   `json:"warning,omitempty"`
}

func (s *UpdateService) CheckDockerHubUpdate(ctx context.Context, force bool) (*DockerHubUpdateInfo, error) {
	info := &DockerHubUpdateInfo{
		CurrentVersion: s.currentVersion, CurrentRevision: s.currentCommit,
		Repository: DockerHubUpdateRepository,
		Supported:  runtime.GOOS == "linux" && s.buildType == "release",
	}
	s.dockerMu.Lock()
	defer s.dockerMu.Unlock()
	if s.dockerClient == nil {
		info.Warning = "Docker Hub update client is unavailable"
		return info, nil
	}
	release := s.dockerCached
	fresh := !s.dockerCachedAt.IsZero() && time.Since(s.dockerCachedAt) < time.Duration(updateCacheTTL)*time.Second
	if force || !fresh {
		latest, err := s.dockerClient.LatestRelease(ctx)
		if err != nil {
			info.Warning = "Docker Hub: " + err.Error()
		} else if latest == nil {
			info.Warning = "Docker Hub returned no release"
		} else {
			release = latest
			s.dockerCached = latest
			s.dockerCachedAt = time.Now()
		}
	} else {
		info.Cached = true
	}
	if release == nil {
		return info, nil
	}
	for _, v := range release.Versions {
		if compareVersions(s.currentVersion, v) < 0 {
			info.Versions = append(info.Versions, v)
		}
	}
	info.LatestVersion, info.Tag, info.Digest = release.Version, release.Tag, release.Digest
	info.Revision, info.PublishedAt = release.Revision, release.PublishedAt
	// Failed checks may display cached metadata, but must not offer stale updates.
	if info.Warning != "" {
		info.Cached = true
		return info, nil
	}
	comparison := compareVersions(s.currentVersion, release.Version)
	remoteBuild, remoteErr := time.Parse(time.RFC3339, release.BuiltAt)
	localBuild, localErr := time.Parse(time.RFC3339, s.currentBuildDate)
	info.HasUpdate = comparison < 0 || (comparison == 0 && knownBuildRevision(s.currentCommit) &&
		knownBuildRevision(release.Revision) && s.currentCommit != release.Revision &&
		remoteErr == nil && localErr == nil && remoteBuild.After(localBuild))
	if comparison == 0 && info.HasUpdate {
		info.Versions = append(info.Versions, release.Version)
	}
	return info, nil
}

func knownBuildRevision(revision string) bool {
	return revision != "" && revision != "unknown" && revision != "docker" && revision != "local"
}

// PerformDockerHubUpdate deliberately bypasses the official release assets.
// Extracting the embedded binary also updates its bundled frontend, without a
// Docker socket or privileges to recreate unrelated containers.
func (s *UpdateService) PerformDockerHubUpdate(ctx context.Context) error {
	return s.UpdateImageVersion(ctx, "")
}

// Resolve the requested stable tag again on the node. Never accept an image URL from a controller.
func (s *UpdateService) UpdateImageVersion(ctx context.Context, version string) error {
	info, err := s.CheckDockerHubUpdate(ctx, true)
	if err != nil {
		return err
	}
	if info.Warning != "" {
		return fmt.Errorf("cannot check Docker Hub update: %s", info.Warning)
	}
	if !info.Supported {
		return fmt.Errorf("Docker Hub online updates require a Linux release build")
	}
	if version != "" && version != info.LatestVersion {
		if compareVersions(s.currentVersion, version) >= 0 {
			return fmt.Errorf("target must be newer than the installed version")
		}
		selected, err := s.dockerClient.ReleaseForVersion(ctx, version)
		if err != nil {
			return err
		}
		if selected == nil || selected.Version != version {
			return fmt.Errorf("image version mismatch")
		}
		info.Digest = selected.Digest
	}
	if !info.HasUpdate {
		return ErrNoUpdateAvailable
	}
	if !strings.HasPrefix(info.Digest, "sha256:") {
		return fmt.Errorf("Docker Hub release has no immutable image digest")
	}
	exePath, err := s.resolveExecutablePath()
	if err != nil {
		return fmt.Errorf("failed to get executable path: %w", err)
	}
	tempDir, err := os.MkdirTemp(filepath.Dir(exePath), ".sub2api-docker-update-*")
	if err != nil {
		return fmt.Errorf("failed to create update directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(tempDir) }()
	newBinary := filepath.Join(tempDir, "sub2api")
	if err := s.dockerClient.ExtractBinary(ctx, info.Digest, newBinary); err != nil {
		return fmt.Errorf("Docker Hub image extraction failed: %w", err)
	}
	return s.installUpdateBinary(ctx, newBinary, exePath)
}
