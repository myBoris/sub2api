package repository

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httpclient"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/klauspost/compress/zstd"
)

const (
	dockerHubAPI       = "https://hub.docker.com"
	dockerRegistryAPI  = "https://registry-1.docker.io"
	dockerAuthAPI      = "https://auth.docker.io/token?service=registry.docker.io&scope=repository:ancodej/sub2api:pull"
	imageMetadataLimit = 4 << 20
	imageLayerLimit    = 500 << 20
	imageTotalLimit    = 1 << 30
)

var stableImageTag = regexp.MustCompile(`^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
var imageSHA256 = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

type dockerHubImageClient struct {
	client  *http.Client
	initErr error
}

func NewDockerHubImageClient(proxyURL string, allowDirectOnProxyError bool) service.DockerHubImageClient {
	client, err := httpclient.GetClient(httpclient.Options{Timeout: 10 * time.Minute, ProxyURL: proxyURL})
	if err != nil {
		if !allowDirectOnProxyError {
			return &dockerHubImageClient{initErr: fmt.Errorf("update proxy initialization failed")}
		}
		client = &http.Client{Timeout: 10 * time.Minute}
	}
	client = cloneHTTPClient(client)
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return fmt.Errorf("too many image download redirects")
		}
		if req.URL.Scheme != "https" || req.URL.User != nil {
			return fmt.Errorf("image downloads require HTTPS")
		}
		if req.URL.Host != "registry-1.docker.io" {
			req.Header.Del("Authorization")
		}
		return nil
	}
	return &dockerHubImageClient{client: client}
}

type imageDescriptor struct {
	MediaType string `json:"mediaType"`
	Digest    string `json:"digest"`
	Size      int64  `json:"size"`
	Platform  struct {
		OS           string `json:"os"`
		Architecture string `json:"architecture"`
		Variant      string `json:"variant"`
	} `json:"platform"`
}

type imageManifest struct {
	MediaType string            `json:"mediaType"`
	Manifests []imageDescriptor `json:"manifests"`
	Config    imageDescriptor   `json:"config"`
	Layers    []imageDescriptor `json:"layers"`
}

func (c *dockerHubImageClient) request(ctx context.Context, endpoint, token string) (*http.Response, error) {
	if c.initErr != nil {
		return nil, c.initErr
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Sub2API-Updater")
	req.Header.Set("Accept", "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json, application/json")
	if token != "" && req.URL.Host == "registry-1.docker.io" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Docker Hub request failed")
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("Docker Hub returned HTTP %d", resp.StatusCode)
	}
	return resp, nil
}

func (c *dockerHubImageClient) readMetadata(ctx context.Context, endpoint, token, digest string) ([]byte, error) {
	resp, err := c.request(ctx, endpoint, token)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, imageMetadataLimit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > imageMetadataLimit {
		return nil, fmt.Errorf("image metadata exceeds size limit")
	}
	if digest != "" && !matchesImageDigest(data, digest) {
		return nil, fmt.Errorf("image metadata digest mismatch")
	}
	return data, nil
}

func matchesImageDigest(data []byte, digest string) bool {
	hash := sha256.Sum256(data)
	return digest == "sha256:"+hex.EncodeToString(hash[:])
}

func (c *dockerHubImageClient) token(ctx context.Context) (string, error) {
	data, err := c.readMetadata(ctx, dockerAuthAPI, "", "")
	if err != nil {
		return "", err
	}
	var auth struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(data, &auth); err != nil {
		return "", err
	}
	if auth.Token == "" {
		return "", fmt.Errorf("Docker Hub returned no pull token")
	}
	return auth.Token, nil
}

type dockerHubTag struct {
	Name    string `json:"name"`
	Updated string `json:"last_updated"`
	Version [3]uint64
}

func (c *dockerHubImageClient) stableTags(ctx context.Context) ([]dockerHubTag, error) {
	endpoint := dockerHubAPI + "/v2/repositories/" + service.DockerHubUpdateRepository + "/tags?page_size=100"
	var tags []dockerHubTag
	for page := 0; endpoint != ""; page++ {
		if page >= 20 {
			return nil, fmt.Errorf("Docker Hub tag listing exceeds page limit")
		}
		// Never follow arbitrary URLs supplied by the pagination response.
		parsed, err := url.Parse(endpoint)
		if err != nil || parsed.Scheme != "https" || parsed.Host != "hub.docker.com" || parsed.User != nil || strings.TrimSuffix(parsed.Path, "/") != "/v2/repositories/"+service.DockerHubUpdateRepository+"/tags" {
			return nil, fmt.Errorf("unexpected Docker Hub pagination URL")
		}
		data, err := c.readMetadata(ctx, endpoint, "", "")
		if err != nil {
			return nil, err
		}
		var listing struct {
			Next    string         `json:"next"`
			Results []dockerHubTag `json:"results"`
		}
		if err := json.Unmarshal(data, &listing); err != nil {
			return nil, err
		}
		for _, tag := range listing.Results {
			match := stableImageTag.FindStringSubmatch(tag.Name)
			if match == nil {
				continue
			}
			valid := true
			for i := range tag.Version {
				value, err := strconv.ParseUint(match[i+1], 10, 32)
				if err != nil {
					valid = false
					break
				}
				tag.Version[i] = value
			}
			if valid {
				tags = append(tags, tag)
			}
		}
		endpoint = listing.Next
	}
	if len(tags) == 0 {
		return nil, fmt.Errorf("no stable version tags found for %s", service.DockerHubUpdateRepository)
	}
	sort.Slice(tags, func(i, j int) bool {
		for part := range tags[i].Version {
			if tags[i].Version[part] != tags[j].Version[part] {
				return tags[i].Version[part] > tags[j].Version[part]
			}
		}
		if tags[i].Updated != tags[j].Updated {
			return tags[i].Updated > tags[j].Updated
		}
		return tags[i].Name < tags[j].Name
	})
	return tags, nil
}

func (c *dockerHubImageClient) manifest(ctx context.Context, reference, token string) (*imageManifest, string, error) {
	if !imageSHA256.MatchString(reference) && !stableImageTag.MatchString(reference) {
		return nil, "", fmt.Errorf("invalid image reference")
	}
	expected := ""
	if imageSHA256.MatchString(reference) {
		expected = reference
	}
	data, err := c.readMetadata(ctx, dockerRegistryAPI+"/v2/"+service.DockerHubUpdateRepository+"/manifests/"+reference, token, expected)
	if err != nil {
		return nil, "", err
	}
	var manifest imageManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, "", err
	}
	hash := sha256.Sum256(data)
	digest := "sha256:" + hex.EncodeToString(hash[:])
	if len(manifest.Manifests) > 0 {
		for _, child := range manifest.Manifests {
			if child.Platform.OS == "linux" && child.Platform.Architecture == runtime.GOARCH &&
				(runtime.GOARCH != "arm" || child.Platform.Variant == "v7") {
				if !imageSHA256.MatchString(child.Digest) {
					return nil, "", fmt.Errorf("invalid platform image digest")
				}
				// Only one index level is needed for Docker Hub images; reject nested indexes.
				data, err = c.readMetadata(ctx, dockerRegistryAPI+"/v2/"+service.DockerHubUpdateRepository+"/manifests/"+child.Digest, token, child.Digest)
				if err != nil {
					return nil, "", err
				}
				manifest = imageManifest{}
				if err := json.Unmarshal(data, &manifest); err != nil {
					return nil, "", err
				}
				digest = child.Digest
				break
			}
		}
	}
	if len(manifest.Layers) == 0 || len(manifest.Manifests) > 0 || !imageSHA256.MatchString(manifest.Config.Digest) {
		return nil, "", fmt.Errorf("no compatible Linux/%s image found", runtime.GOARCH)
	}
	return &manifest, digest, nil
}

func (c *dockerHubImageClient) LatestRelease(ctx context.Context) (*service.DockerHubRelease, error) {
	return c.ReleaseForVersion(ctx, "")
}

func (c *dockerHubImageClient) ReleaseForVersion(ctx context.Context, version string) (*service.DockerHubRelease, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	tags, err := c.stableTags(ctx)
	if err != nil {
		return nil, err
	}
	var versions []string
	var tag dockerHubTag
	for _, candidate := range tags {
		v := strings.TrimPrefix(candidate.Name, "v")
		if len(versions) > 0 && versions[len(versions)-1] == v {
			continue
		}
		versions = append(versions, v)
		if tag.Name == "" && (version == "" || version == v) {
			tag = candidate
		}
	}
	if tag.Name == "" {
		return nil, fmt.Errorf("requested stable image version unavailable")
	}
	token, err := c.token(ctx)
	if err != nil {
		return nil, err
	}
	manifest, digest, err := c.manifest(ctx, tag.Name, token)
	if err != nil {
		return nil, err
	}
	data, err := c.readMetadata(ctx, dockerRegistryAPI+"/v2/"+service.DockerHubUpdateRepository+"/blobs/"+manifest.Config.Digest, token, manifest.Config.Digest)
	if err != nil {
		return nil, err
	}
	var config struct {
		OS           string `json:"os"`
		Architecture string `json:"architecture"`
		Created      string `json:"created"`
		Config       struct {
			Labels map[string]string `json:"Labels"`
		} `json:"config"`
	}
	if err := json.Unmarshal(data, &config); err != nil {
		return nil, err
	}
	if config.OS != "linux" || config.Architecture != runtime.GOARCH {
		return nil, fmt.Errorf("image platform does not match Linux/%s", runtime.GOARCH)
	}
	version = strings.TrimPrefix(tag.Name, "v")
	if label := config.Config.Labels["org.opencontainers.image.version"]; label != "" && strings.TrimPrefix(label, "v") != version {
		return nil, fmt.Errorf("image version label does not match its tag")
	}
	builtAt := config.Config.Labels["org.opencontainers.image.created"]
	if builtAt == "" {
		builtAt = config.Created
	}
	return &service.DockerHubRelease{
		Versions: versions, Version: version, Tag: tag.Name, Digest: digest, PublishedAt: tag.Updated,
		Revision: config.Config.Labels["org.opencontainers.image.revision"],
		BuiltAt:  builtAt,
	}, nil
}

func (c *dockerHubImageClient) downloadLayer(ctx context.Context, token string, layer imageDescriptor, destination string) error {
	if !imageSHA256.MatchString(layer.Digest) || layer.Size <= 0 || layer.Size > imageLayerLimit {
		return fmt.Errorf("invalid or oversized image layer")
	}
	resp, err := c.request(ctx, dockerRegistryAPI+"/v2/"+service.DockerHubUpdateRepository+"/blobs/"+layer.Digest, token)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	file, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	hash := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(file, hash), io.LimitReader(resp.Body, layer.Size+1))
	closeErr := file.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if written != layer.Size || "sha256:"+hex.EncodeToString(hash.Sum(nil)) != layer.Digest {
		return fmt.Errorf("image layer size or digest mismatch")
	}
	return nil
}

// extractImageBinary never unpacks arbitrary filesystem paths. Layers are read
// newest first, honoring deletion markers instead of reviving an older binary.
func extractImageBinary(layerPath, mediaType, destination string) (bool, error) {
	file, err := os.Open(layerPath)
	if err != nil {
		return false, err
	}
	defer func() { _ = file.Close() }()
	var reader io.Reader = file
	switch {
	case strings.HasSuffix(mediaType, "+gzip"), strings.HasSuffix(mediaType, ".gzip"):
		decoder, err := gzip.NewReader(file)
		if err != nil {
			return false, err
		}
		defer func() { _ = decoder.Close() }()
		reader = decoder
	case strings.HasSuffix(mediaType, "+zstd"):
		decoder, err := zstd.NewReader(file, zstd.WithDecoderMaxMemory(128<<20))
		if err != nil {
			return false, err
		}
		defer decoder.Close()
		reader = decoder
	case mediaType == "application/vnd.oci.image.layer.v1.tar", mediaType == "application/vnd.docker.image.rootfs.diff.tar":
	default:
		return false, fmt.Errorf("unsupported image layer type: %s", mediaType)
	}
	limited := &io.LimitedReader{R: reader, N: imageTotalLimit + 1}
	archive := tar.NewReader(limited)
	found, deleted := false, false
	for {
		header, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return false, err
		}
		name := strings.TrimPrefix(header.Name, "./")
		if name != path.Clean(name) || strings.HasPrefix(name, "/") {
			continue
		}
		if name == ".wh.app" || name == "app/.wh.sub2api" {
			deleted = true
		}
		if name == "app/.wh..wh..opq" || name == ".wh..wh..opq" {
			deleted = true
		}
		if name != "app/sub2api" {
			continue
		}
		if header.Typeflag != tar.TypeReg || header.Size <= 0 || header.Size > imageLayerLimit {
			return false, fmt.Errorf("image binary is not a bounded regular file")
		}
		output, err := os.OpenFile(destination, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
		if err != nil {
			return false, err
		}
		_, copyErr := io.CopyN(output, archive, header.Size)
		closeErr := output.Close()
		if copyErr != nil {
			return false, copyErr
		}
		if closeErr != nil {
			return false, closeErr
		}
		found = true
	}
	if limited.N <= 1 {
		return false, fmt.Errorf("image layer exceeds decompression limit")
	}
	if deleted && !found {
		return false, fmt.Errorf("image binary was removed by an image layer")
	}
	return found, nil
}

func (c *dockerHubImageClient) ExtractBinary(ctx context.Context, digest, destination string) error {
	if !imageSHA256.MatchString(digest) {
		return fmt.Errorf("invalid immutable image digest")
	}
	token, err := c.token(ctx)
	if err != nil {
		return err
	}
	manifest, _, err := c.manifest(ctx, digest, token)
	if err != nil {
		return err
	}
	var total int64
	for index := len(manifest.Layers) - 1; index >= 0; index-- {
		layer := manifest.Layers[index]
		if layer.Size <= 0 || layer.Size > imageLayerLimit || total > imageTotalLimit-layer.Size {
			return fmt.Errorf("image exceeds download size limit")
		}
		total += layer.Size
		layerPath := filepath.Join(filepath.Dir(destination), "image-layer")
		if err := c.downloadLayer(ctx, token, layer, layerPath); err != nil {
			return err
		}
		found, extractErr := extractImageBinary(layerPath, layer.MediaType, destination)
		_ = os.Remove(layerPath)
		if extractErr != nil {
			return extractErr
		}
		if found {
			return nil
		}
	}
	return fmt.Errorf("/app/sub2api not found in Docker Hub image")
}
