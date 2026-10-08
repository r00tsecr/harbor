package harbor

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
)

const (
	maxPullBytes   int64 = 1 << 30
	maxManifest    int64 = 4 << 20
	maxConfig      int64 = 8 << 20
	acceptManifest       = "application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.v2+json, application/vnd.oci.image.manifest.v1+json"
)

var errTooLarge = errors.New("镜像超过 1GB 上限")

// SaveTar writes a docker-load archive for one tag of a public project.
// An anonymous pull token is requested only after the registry asks for one.
// A non-public project, or a token the registry refuses, returns ErrAccessDenied
// and leaves dst untouched. Callers must discard dst when SaveTar returns an error.
func SaveTar(ctx context.Context, client *http.Client, harborURL, repoName, tag string, public bool, dst io.Writer, scratch, platform string) error {
	if !public {
		return ErrAccessDenied
	}
	platform, err := NormalizePlatform(platform)
	if err != nil {
		return err
	}
	if client == nil {
		client = http.DefaultClient
	}
	project, repo, base, err := parts(harborURL, repoName)
	if err != nil {
		return err
	}
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return fmt.Errorf("缺少标签名称")
	}
	reg := &registry{
		client:  client,
		base:    base,
		name:    project + "/" + repo,
		project: project,
		repo:    repo,
		scratch: scratch,
	}
	man, err := reg.manifest(ctx, tag, platform)
	if err != nil {
		return err
	}
	cfg, err := reg.configBlob(ctx, man.Config)
	if err != nil {
		return err
	}
	var layers []layerFile
	defer func() {
		for _, layer := range layers {
			layer.close()
		}
	}()
	for _, desc := range man.Layers {
		layer, err := reg.pullLayer(ctx, desc)
		if err != nil {
			return err
		}
		layers = append(layers, layer)
	}
	if err := matchDiffs(cfg, layers); err != nil {
		return err
	}
	return writeDockerTar(dst, reg.name, tag, cfg, layers)
}

type descriptor struct {
	MediaType string `json:"mediaType"`
	Digest    string `json:"digest"`
	Size      int64  `json:"size"`
}

type schema2 struct {
	Config descriptor   `json:"config"`
	Layers []descriptor `json:"layers"`
}

type layerFile struct {
	file   *os.File
	size   int64
	diffID string
}

func (l layerFile) close() {
	if l.file == nil {
		return
	}
	name := l.file.Name()
	_ = l.file.Close()
	_ = os.Remove(name)
}

type registry struct {
	client     *http.Client
	base       string
	name       string
	project    string
	repo       string
	scratch    string
	token      string
	triedToken bool
	spent      int64
}

func (r *registry) manifest(ctx context.Context, ref, platform string) (schema2, error) {
	body, media, err := r.getBytes(ctx, r.refURL("manifests", ref), acceptManifest, maxManifest)
	if err != nil {
		return schema2{}, err
	}
	if isIndex(media, body) {
		digest, err := pickPlatform(body, platform)
		if err != nil {
			return schema2{}, err
		}
		body, _, err = r.getBytes(ctx, r.refURL("manifests", digest), acceptManifest, maxManifest)
		if err != nil {
			return schema2{}, err
		}
	}
	var man schema2
	if json.Unmarshal(body, &man) != nil || man.Config.Digest == "" || len(man.Layers) == 0 {
		return schema2{}, fmt.Errorf("不支持的清单格式")
	}
	return man, nil
}

func (r *registry) configBlob(ctx context.Context, desc descriptor) ([]byte, error) {
	if err := digestAlg(desc.Digest); err != nil {
		return nil, err
	}
	if desc.Size > maxConfig {
		return nil, errTooLarge
	}
	body, _, err := r.getBytes(ctx, r.blobURL(desc.Digest), "", maxConfig)
	if err != nil {
		return nil, err
	}
	if err := matchDigest(desc.Digest, body, "配置摘要不一致"); err != nil {
		return nil, err
	}
	return body, nil
}

func (r *registry) pullLayer(ctx context.Context, desc descriptor) (layerFile, error) {
	if err := digestAlg(desc.Digest); err != nil {
		return layerFile{}, err
	}
	mt := strings.ToLower(desc.MediaType)
	if strings.Contains(mt, "foreign") {
		return layerFile{}, fmt.Errorf("镜像包含外部图层，无法打包")
	}
	if strings.Contains(mt, "zstd") {
		return layerFile{}, fmt.Errorf("不支持 zstd 图层")
	}
	if desc.Size > maxPullBytes {
		return layerFile{}, errTooLarge
	}
	resp, err := r.get(ctx, r.blobURL(desc.Digest), "")
	if err != nil {
		return layerFile{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return layerFile{}, ErrAccessDenied
	}
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return layerFile{}, fmt.Errorf("镜像仓库返回 %s", resp.Status)
	}
	dir := r.scratch
	pattern := "harbor-layer-*.tar"
	if dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return layerFile{}, err
		}
		pattern = "layer-*.tar"
	}
	file, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return layerFile{}, err
	}
	keep := false
	defer func() {
		if !keep {
			name := file.Name()
			_ = file.Close()
			_ = os.Remove(name)
		}
	}()
	blobHash := sha256.New()
	src := io.TeeReader(resp.Body, blobHash)
	decoded, decClose, err := openLayer(desc.MediaType, src)
	if err != nil {
		return layerFile{}, err
	}
	diffHash := sha256.New()
	remain := maxPullBytes - r.spent
	written, err := io.Copy(file, io.TeeReader(io.LimitReader(decoded, remain+1), diffHash))
	if decClose != nil {
		if cerr := decClose(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		return layerFile{}, err
	}
	if written > remain {
		return layerFile{}, errTooLarge
	}
	if err := r.account(written); err != nil {
		return layerFile{}, err
	}
	// Bytes bufio already pulled are in the hash; this reads whatever is still on the wire.
	_, _ = io.Copy(io.Discard, src)
	sum := blobHash.Sum(nil)
	got := "sha256:" + hex.EncodeToString(sum)
	if !strings.EqualFold(got, desc.Digest) {
		return layerFile{}, fmt.Errorf("图层摘要不一致")
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return layerFile{}, err
	}
	keep = true
	return layerFile{
		file:   file,
		size:   written,
		diffID: "sha256:" + hex.EncodeToString(diffHash.Sum(nil)),
	}, nil
}

func openLayer(mediaType string, r io.Reader) (io.Reader, func() error, error) {
	mt := strings.ToLower(strings.TrimSpace(mediaType))
	br := bufio.NewReader(r)
	gzipped := strings.Contains(mt, "gzip")
	if !gzipped {
		magic, _ := br.Peek(2)
		gzipped = len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b
	}
	if !gzipped {
		return br, nil, nil
	}
	gr, err := gzip.NewReader(br)
	if err != nil {
		return nil, nil, fmt.Errorf("图层不是 gzip")
	}
	return gr, gr.Close, nil
}

func (r *registry) getBytes(ctx context.Context, raw, accept string, limit int64) ([]byte, string, error) {
	resp, err := r.get(ctx, raw, accept)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return nil, "", ErrAccessDenied
	}
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return nil, "", fmt.Errorf("镜像仓库返回 %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(body)) > limit || r.account(int64(len(body))) != nil {
		return nil, "", errTooLarge
	}
	return body, resp.Header.Get("Content-Type"), nil
}

func (r *registry) account(n int64) error {
	if n < 0 || r.spent > maxPullBytes-n {
		return errTooLarge
	}
	r.spent += n
	return nil
}

func (r *registry) get(ctx context.Context, raw, accept string) (*http.Response, error) {
	resp, err := r.round(ctx, raw, accept, true)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusUnauthorized || r.triedToken {
		return resp, nil
	}
	challenge := resp.Header.Get("WWW-Authenticate")
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	r.triedToken = true
	if err := r.exchange(ctx, challenge); err != nil {
		return nil, err
	}
	return r.round(ctx, raw, accept, true)
}

func (r *registry) exchange(ctx context.Context, challenge string) error {
	realm, service, scope, ok := parseBearer(challenge)
	if !ok || strings.TrimSpace(realm) == "" {
		return ErrAccessDenied
	}
	if strings.TrimSpace(scope) == "" {
		scope = "repository:" + r.name + ":pull"
	}
	endpoint, err := tokenEndpoint(realm, service, scope)
	if err != nil {
		return ErrAccessDenied
	}
	resp, err := r.round(ctx, endpoint, "application/json", false)
	if err != nil {
		if next, ok := r.httpTokenURL(endpoint); ok {
			resp, err = r.round(ctx, next, "application/json", false)
		}
	}
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return ErrAccessDenied
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("令牌服务返回 %s", resp.Status)
	}
	var payload struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return fmt.Errorf("令牌响应无效")
	}
	tok := payload.Token
	if tok == "" {
		tok = payload.AccessToken
	}
	if tok == "" {
		return fmt.Errorf("令牌响应无效")
	}
	r.token = tok
	return nil
}

func (r *registry) round(ctx context.Context, raw, accept string, withAuth bool) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "harbor-asset-mapper/1.0")
	req.Header.Set("Accept-Encoding", "identity")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if withAuth && r.token != "" && sameHost(r.base, req.URL) {
		req.Header.Set("Authorization", "Bearer "+r.token)
	}
	return r.client.Do(req)
}

func (r *registry) refURL(kind, ref string) string {
	return r.base + "/v2/" + url.PathEscape(r.project) + "/" + url.PathEscape(r.repo) + "/" + kind + "/" + refPath(ref)
}

func (r *registry) blobURL(digest string) string {
	return r.refURL("blobs", digest)
}

func (r *registry) httpTokenURL(raw string) (string, bool) {
	tokenURL, err := url.Parse(raw)
	if err != nil || tokenURL.Scheme != "https" {
		return "", false
	}
	base, err := url.Parse(r.base)
	if err != nil || base.Scheme != "http" || !strings.EqualFold(base.Host, tokenURL.Host) {
		return "", false
	}
	tokenURL.Scheme = "http"
	return tokenURL.String(), true
}

func refPath(ref string) string {
	alg, sum, ok := strings.Cut(ref, ":")
	if ok && alg == "sha256" && isHex(sum) {
		return alg + ":" + sum
	}
	return url.PathEscape(ref)
}

func isHex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f', c >= 'A' && c <= 'F':
		default:
			return false
		}
	}
	return true
}

func sameHost(base string, u *url.URL) bool {
	parsed, err := url.Parse(base)
	if err != nil || u == nil {
		return false
	}
	return strings.EqualFold(parsed.Host, u.Host)
}

func tokenEndpoint(realm, service, scope string) (string, error) {
	u, err := url.Parse(realm)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("令牌地址无效")
	}
	q := u.Query()
	if service != "" {
		q.Set("service", service)
	}
	q.Set("scope", scope)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func parseBearer(header string) (realm, service, scope string, ok bool) {
	lower := strings.ToLower(header)
	i := strings.Index(lower, "bearer ")
	if i < 0 {
		return "", "", "", false
	}
	rest := strings.TrimSpace(header[i+len("Bearer "):])
	params := map[string]string{}
	for len(rest) > 0 {
		rest = strings.TrimLeft(rest, ", \t")
		if rest == "" {
			break
		}
		eq := strings.IndexByte(rest, '=')
		if eq <= 0 {
			break
		}
		key := strings.ToLower(strings.TrimSpace(rest[:eq]))
		rest = rest[eq+1:]
		var val string
		if strings.HasPrefix(rest, `"`) {
			rest = rest[1:]
			var b strings.Builder
			for len(rest) > 0 {
				if rest[0] == '\\' && len(rest) > 1 {
					b.WriteByte(rest[1])
					rest = rest[2:]
					continue
				}
				if rest[0] == '"' {
					rest = rest[1:]
					break
				}
				b.WriteByte(rest[0])
				rest = rest[1:]
			}
			val = b.String()
		} else {
			end := strings.IndexAny(rest, ", \t")
			if end < 0 {
				val = rest
				rest = ""
			} else {
				val = rest[:end]
				rest = rest[end:]
			}
		}
		params[key] = val
	}
	realm = params["realm"]
	return realm, params["service"], params["scope"], realm != ""
}

func isIndex(contentType string, body []byte) bool {
	mt := strings.ToLower(contentType)
	if strings.Contains(mt, "manifest.list") || strings.Contains(mt, "image.index") {
		return true
	}
	var probe struct {
		MediaType string `json:"mediaType"`
		Config    struct {
			Digest string `json:"digest"`
		} `json:"config"`
		Manifests []json.RawMessage `json:"manifests"`
	}
	if json.Unmarshal(body, &probe) != nil {
		return false
	}
	pmt := strings.ToLower(probe.MediaType)
	if strings.Contains(pmt, "manifest.list") || strings.Contains(pmt, "image.index") {
		return true
	}
	return probe.Config.Digest == "" && len(probe.Manifests) > 0
}

// NormalizePlatform accepts an empty value or an os/arch label such as linux/amd64.
func NormalizePlatform(raw string) (string, error) {
	raw = strings.TrimSpace(strings.ToLower(raw))
	if raw == "" {
		return "", nil
	}
	parts := strings.Split(raw, "/")
	if len(parts) < 2 || len(parts) > 3 {
		return "", fmt.Errorf("架构无效")
	}
	for _, part := range parts {
		if part == "" || strings.ContainsAny(part, " \t\\") {
			return "", fmt.Errorf("架构无效")
		}
	}
	return strings.Join(parts, "/"), nil
}

// Platforms lists os/arch labels from a multi-arch index.
// A single image manifest returns an empty list.
func Platforms(ctx context.Context, client *http.Client, harborURL, repoName, tag string) ([]string, error) {
	if client == nil {
		client = http.DefaultClient
	}
	project, repo, base, err := parts(harborURL, repoName)
	if err != nil {
		return nil, err
	}
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return nil, fmt.Errorf("缺少标签名称")
	}
	reg := &registry{
		client:  client,
		base:    base,
		name:    project + "/" + repo,
		project: project,
		repo:    repo,
	}
	body, media, err := reg.getBytes(ctx, reg.refURL("manifests", tag), acceptManifest, maxManifest)
	if err != nil {
		return nil, err
	}
	if !isIndex(media, body) {
		return []string{}, nil
	}
	labels := indexPlatforms(body)
	if labels == nil {
		labels = []string{}
	}
	return labels, nil
}

type indexManifest struct {
	MediaType string `json:"mediaType"`
	Digest    string `json:"digest"`
	Platform  struct {
		OS           string `json:"os"`
		Architecture string `json:"architecture"`
		Variant      string `json:"variant"`
	} `json:"platform"`
}

func pickPlatform(body []byte, want string) (string, error) {
	var index struct {
		Manifests []indexManifest `json:"manifests"`
	}
	if json.Unmarshal(body, &index) != nil || len(index.Manifests) == 0 {
		return "", fmt.Errorf("不支持的清单格式")
	}
	var linux, first string
	for _, item := range index.Manifests {
		if !usablePlatform(item) {
			continue
		}
		label := platformLabel(item.Platform.OS, item.Platform.Architecture, item.Platform.Variant)
		if want != "" && label == want {
			return item.Digest, nil
		}
		if first == "" {
			first = item.Digest
		}
		if want == "" && strings.EqualFold(item.Platform.OS, "linux") && strings.EqualFold(item.Platform.Architecture, "amd64") {
			return item.Digest, nil
		}
		if linux == "" && strings.EqualFold(item.Platform.OS, "linux") {
			linux = item.Digest
		}
	}
	if want != "" {
		return "", fmt.Errorf("没有该架构")
	}
	if linux != "" {
		return linux, nil
	}
	if first != "" {
		return first, nil
	}
	return "", fmt.Errorf("不支持的清单格式")
}

func indexPlatforms(body []byte) []string {
	var index struct {
		Manifests []indexManifest `json:"manifests"`
	}
	if json.Unmarshal(body, &index) != nil {
		return []string{}
	}
	seen := map[string]struct{}{}
	out := make([]string, 0)
	for _, item := range index.Manifests {
		if !usablePlatform(item) {
			continue
		}
		label := platformLabel(item.Platform.OS, item.Platform.Architecture, item.Platform.Variant)
		if label == "" {
			continue
		}
		if _, ok := seen[label]; ok {
			continue
		}
		seen[label] = struct{}{}
		out = append(out, label)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if platformRank(out[i]) != platformRank(out[j]) {
			return platformRank(out[i]) < platformRank(out[j])
		}
		return out[i] < out[j]
	})
	return out
}

func usablePlatform(item indexManifest) bool {
	mt := strings.ToLower(item.MediaType)
	if strings.Contains(mt, "in-toto") || strings.Contains(mt, "attestation") {
		return false
	}
	if strings.EqualFold(item.Platform.OS, "unknown") && strings.EqualFold(item.Platform.Architecture, "unknown") {
		return false
	}
	return item.Digest != "" && strings.TrimSpace(item.Platform.OS) != "" && strings.TrimSpace(item.Platform.Architecture) != ""
}

func platformLabel(osName, arch, variant string) string {
	osName = strings.ToLower(strings.TrimSpace(osName))
	arch = strings.ToLower(strings.TrimSpace(arch))
	variant = strings.ToLower(strings.TrimSpace(variant))
	if osName == "" || arch == "" {
		return ""
	}
	if variant == "" {
		return osName + "/" + arch
	}
	return osName + "/" + arch + "/" + variant
}

func platformRank(label string) int {
	switch label {
	case "linux/amd64":
		return 0
	case "linux/arm64":
		return 1
	default:
		if strings.HasPrefix(label, "linux/") {
			return 2
		}
		return 3
	}
}

func digestAlg(digest string) error {
	alg, sum, ok := strings.Cut(strings.TrimSpace(digest), ":")
	if !ok || alg != "sha256" || !isHex(sum) {
		return fmt.Errorf("不支持的摘要算法")
	}
	return nil
}

func matchDigest(digest string, data []byte, mismatch string) error {
	if err := digestAlg(digest); err != nil {
		return err
	}
	_, sum, _ := strings.Cut(strings.TrimSpace(digest), ":")
	got := sha256.Sum256(data)
	if !strings.EqualFold(hex.EncodeToString(got[:]), sum) {
		if mismatch == "" {
			mismatch = "摘要不一致"
		}
		return errors.New(mismatch)
	}
	return nil
}

func matchDiffs(cfg []byte, layers []layerFile) error {
	var parsed struct {
		RootFS struct {
			DiffIDs []string `json:"diff_ids"`
		} `json:"rootfs"`
	}
	if json.Unmarshal(cfg, &parsed) != nil {
		return fmt.Errorf("不支持的镜像配置")
	}
	if len(parsed.RootFS.DiffIDs) != len(layers) {
		return fmt.Errorf("图层数量与镜像配置不一致")
	}
	for i, id := range parsed.RootFS.DiffIDs {
		if !strings.EqualFold(id, layers[i].diffID) {
			return fmt.Errorf("图层摘要不一致")
		}
	}
	return nil
}

func writeDockerTar(dst io.Writer, name, tag string, cfg []byte, layers []layerFile) error {
	sum := sha256.Sum256(cfg)
	id := hex.EncodeToString(sum[:])
	tw := tar.NewWriter(dst)
	var layerPaths []string
	for _, layer := range layers {
		hexID := strings.TrimPrefix(strings.ToLower(layer.diffID), "sha256:")
		path := hexID + "/layer.tar"
		layerPaths = append(layerPaths, path)
		if err := writeStream(tw, path, layer.file, layer.size); err != nil {
			_ = tw.Close()
			return err
		}
	}
	if err := writeBytes(tw, id+".json", cfg); err != nil {
		_ = tw.Close()
		return err
	}
	item, err := json.Marshal([]map[string]any{{
		"Config":   id + ".json",
		"RepoTags": []string{name + ":" + tag},
		"Layers":   layerPaths,
	}})
	if err != nil {
		_ = tw.Close()
		return err
	}
	if err := writeBytes(tw, "manifest.json", item); err != nil {
		_ = tw.Close()
		return err
	}
	repos, err := json.Marshal(map[string]map[string]string{
		name: {tag: id},
	})
	if err != nil {
		_ = tw.Close()
		return err
	}
	if err := writeBytes(tw, "repositories", repos); err != nil {
		_ = tw.Close()
		return err
	}
	return tw.Close()
}

func writeStream(tw *tar.Writer, name string, r io.Reader, size int64) error {
	hdr := &tar.Header{Name: name, Mode: 0o644, Size: size, ModTime: time.Unix(0, 0)}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	_, err := io.Copy(tw, r)
	return err
}

func writeBytes(tw *tar.Writer, name string, body []byte) error {
	return writeStream(tw, name, bytes.NewReader(body), int64(len(body)))
}
