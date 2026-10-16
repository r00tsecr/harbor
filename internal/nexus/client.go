package nexus

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// errExtDirectUnavailable means this origin did not return repository references.
var errExtDirectUnavailable = errors.New("extdirect unavailable")

// MaxBytes is the largest anonymous asset this service stores.
const MaxBytes int64 = 1 << 30

// Client reads a Nexus origin with the anonymous access that origin grants.
type Client struct {
	HTTP *http.Client
}

func (c *Client) http() *http.Client {
	if c != nil && c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

// PromoteOrigin reads one origin's repositories.
// The bool is true when the origin should leave the candidate table:
// the repository list was read, or the origin cannot be requested.
func PromoteOrigin(ctx context.Context, httpClient *http.Client, origin, company string, domains []string) ([]Asset, bool, error) {
	repos, err := (&Client{HTTP: httpClient}).ListRepositories(ctx, origin)
	if err != nil {
		return nil, Discard(err), err
	}
	out := make([]Asset, 0, len(repos))
	for _, repo := range repos {
		asset, err := NewAsset(origin, company, domains, repo)
		if err != nil {
			continue
		}
		out = append(out, asset)
	}
	return out, true, nil
}

// ListRepositories reads repository references for one origin.
// The call is coreui_Repository.readReferences. A missing extdirect response
// uses the REST repository list.
func (c *Client) ListRepositories(ctx context.Context, origin string) ([]Repository, error) {
	origin, err := NormalizeOrigin(origin)
	if err != nil {
		return nil, err
	}
	refs, err := c.readReferences(ctx, origin)
	if err == nil {
		return refs, nil
	}
	if !errors.Is(err, errExtDirectUnavailable) {
		return nil, err
	}
	return c.repositoriesFromREST(ctx, origin)
}

// ReadRepository folds one repository's component and asset pages into a tree.
func (c *Client) ReadRepository(ctx context.Context, origin, repository string) ([]Node, error) {
	origin, err := NormalizeOrigin(origin)
	if err != nil {
		return nil, err
	}
	repository = strings.Trim(strings.TrimSpace(repository), "/")
	if repository == "" || repository == "." || repository == ".." {
		return nil, fmt.Errorf("路径无效")
	}
	items, err := c.readRepositoryItems(ctx, origin, repository)
	if err != nil {
		return nil, err
	}
	return BuildTree(items), nil
}

// ReadTree lists repositories, folds component and asset pages, and returns the application tree.
func (c *Client) ReadTree(ctx context.Context, origin string) ([]Node, error) {
	refs, err := c.ListRepositories(ctx, origin)
	if err != nil {
		return nil, err
	}
	origin, err = NormalizeOrigin(origin)
	if err != nil {
		return nil, err
	}
	var items []Summary
	read, denied := 0, 0
	for _, ref := range refs {
		got, err := c.readRepositoryItems(ctx, origin, ref.Name)
		if errors.Is(err, ErrAccessDenied) {
			denied++
			continue
		}
		if err != nil {
			return nil, err
		}
		read++
		items = append(items, got...)
	}
	if read == 0 && denied > 0 {
		return nil, ErrAccessDenied
	}
	tree := BuildTree(items)
	byName := map[string]Repository{}
	for _, ref := range refs {
		byName[ref.Name] = ref
	}
	for i := range tree {
		if ref, ok := byName[tree[i].Name]; ok {
			copyRef := ref
			tree[i].Reference = &copyRef
		}
	}
	return tree, nil
}

func (c *Client) readRepositoryItems(ctx context.Context, origin, name string) ([]Summary, error) {
	comps, err := c.collect(ctx, origin, name, "components")
	if err != nil && !errors.Is(err, ErrAccessDenied) {
		return nil, err
	}
	compDenied := errors.Is(err, ErrAccessDenied)
	assets, err := c.collect(ctx, origin, name, "assets")
	if err != nil && !errors.Is(err, ErrAccessDenied) {
		return nil, err
	}
	assetDenied := errors.Is(err, ErrAccessDenied)
	if compDenied && assetDenied {
		return nil, ErrAccessDenied
	}
	items := MergeSummaries(comps, assets)
	return append(items, Summary{Repository: name}), nil
}

func (c *Client) readReferences(ctx context.Context, origin string) ([]Repository, error) {
	limit := referenceLimit
	if limit < 1 {
		limit = 1
	}
	seen := map[string]struct{}{}
	var all []Repository
	for page := 1; page <= 100; page++ {
		start := (page - 1) * limit
		body, code, err := c.postJSON(ctx, origin+"/service/extdirect", referenceRequest(page, start, limit))
		if err != nil {
			if page == 1 {
				return nil, err
			}
			break
		}
		if code < 200 || code >= 300 {
			if page == 1 {
				return nil, errExtDirectUnavailable
			}
			break
		}
		batch, total, err := ReferencesFrom(body)
		if err != nil {
			if page == 1 {
				return nil, errExtDirectUnavailable
			}
			break
		}
		added := 0
		for _, ref := range batch {
			if _, ok := seen[ref.Name]; ok {
				continue
			}
			seen[ref.Name] = struct{}{}
			all = append(all, ref)
			added++
		}
		if added == 0 || len(batch) < limit || (total > 0 && len(all) >= total) {
			break
		}
	}
	return all, nil
}

func (c *Client) repositoriesFromREST(ctx context.Context, origin string) ([]Repository, error) {
	body, code, err := c.getJSON(ctx, origin+"/service/rest/v1/repositories")
	if err != nil {
		return nil, err
	}
	if code == http.StatusUnauthorized || code == http.StatusForbidden {
		return nil, ErrAccessDenied
	}
	if code < 200 || code >= 300 {
		return nil, fmt.Errorf("Nexus 返回 %d", code)
	}
	names, err := RepositoriesFrom(body)
	if err != nil {
		return nil, err
	}
	out := make([]Repository, 0, len(names))
	for _, name := range names {
		out = append(out, Repository{Name: name})
	}
	return out, nil
}

// Download fetches one asset from its repository content path and stores the bytes with Summary and path.
// A refused anonymous response stores nothing.
func (c *Client) Download(ctx context.Context, files *Files, origin, repository, path string) (Record, error) {
	if files == nil {
		return Record{}, fmt.Errorf("Nexus 目录未配置")
	}
	origin, err := NormalizeOrigin(origin)
	if err != nil {
		return Record{}, err
	}
	repository = strings.Trim(strings.TrimSpace(repository), "/")
	path = strings.Trim(strings.TrimSpace(path), "/")
	if repository == "" || path == "" || strings.Contains(path, "..") {
		return Record{}, fmt.Errorf("仓库或路径为空")
	}
	rawURL, err := ContentURL(origin, repository, path)
	if err != nil {
		return Record{}, err
	}
	sum := Summary{Repository: repository, Path: path}
	found, ferr := c.lookup(ctx, origin, repository, path)
	if ferr != nil && !errors.Is(ferr, ErrAccessDenied) {
		return Record{}, ferr
	}
	if ferr == nil {
		sum = found
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return Record{}, err
	}
	req.Header.Set("Accept", "*/*")
	resp, err := c.http().Do(req)
	if err != nil {
		return Record{}, explainDial(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return Record{}, ErrAccessDenied
	}
	if resp.StatusCode != http.StatusOK {
		return Record{}, fmt.Errorf("Nexus 返回 %d", resp.StatusCode)
	}
	if resp.ContentLength > MaxBytes {
		return Record{}, fmt.Errorf("文件超过 1GB")
	}
	if sum.ContentType == "" {
		sum.ContentType = cleanType(resp.Header.Get("Content-Type"))
	}
	if sum.LastModified == "" {
		sum.LastModified = strings.TrimSpace(resp.Header.Get("Last-Modified"))
	}
	return files.Save(origin, sum, resp.Body)
}

// ContentURL is the repository content path for one asset.
func ContentURL(origin, repository, path string) (string, error) {
	origin, err := NormalizeOrigin(origin)
	if err != nil {
		return "", err
	}
	repository = strings.Trim(strings.TrimSpace(repository), "/")
	path = strings.Trim(strings.TrimSpace(path), "/")
	if repository == "" || path == "" {
		return "", fmt.Errorf("仓库或路径为空")
	}
	if repository == "." || repository == ".." {
		return "", fmt.Errorf("路径无效")
	}
	var b strings.Builder
	b.WriteString(origin)
	b.WriteString("/repository/")
	b.WriteString(url.PathEscape(repository))
	for _, seg := range strings.Split(path, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("路径无效")
		}
		b.WriteByte('/')
		b.WriteString(url.PathEscape(seg))
	}
	return b.String(), nil
}

func (c *Client) lookup(ctx context.Context, origin, repository, path string) (Summary, error) {
	var lists [][]Summary
	denied := 0
	for _, kind := range []string{"components", "assets"} {
		items, err := c.collect(ctx, origin, repository, kind)
		if errors.Is(err, ErrAccessDenied) {
			denied++
			continue
		}
		if err != nil {
			return Summary{}, err
		}
		lists = append(lists, items)
	}
	for _, item := range MergeSummaries(lists...) {
		if item.Repository == repository && item.Path == path {
			return item, nil
		}
	}
	if len(lists) == 0 && denied > 0 {
		return Summary{}, ErrAccessDenied
	}
	return Summary{Repository: repository, Path: path}, nil
}

func (c *Client) collect(ctx context.Context, origin, repository, kind string) ([]Summary, error) {
	var all []Summary
	seen := map[string]struct{}{}
	token := ""
	for page := 0; page < 1000; page++ {
		rawURL, err := listURL(origin, kind, repository, token)
		if err != nil {
			return nil, err
		}
		body, code, err := c.getJSON(ctx, rawURL)
		if err != nil {
			return nil, err
		}
		if code < 200 || code >= 300 {
			return nil, fmt.Errorf("Nexus 返回 %d", code)
		}
		var items []Summary
		var next string
		if kind == "components" {
			items, next, err = SummariesFromComponents(body)
		} else {
			items, next, err = SummariesFromAssets(body)
		}
		if err != nil {
			return nil, err
		}
		all = append(all, items...)
		if next == "" || next == token {
			break
		}
		if _, ok := seen[next]; ok {
			break
		}
		seen[next] = struct{}{}
		token = next
	}
	return all, nil
}

func listURL(origin, kind, repository, token string) (string, error) {
	u, err := url.Parse(origin + "/service/rest/v1/" + kind)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("repository", repository)
	if token != "" {
		q.Set("continuationToken", token)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func (c *Client) getJSON(ctx context.Context, rawURL string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.http().Do(req)
	if err != nil {
		return nil, 0, explainDial(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return nil, resp.StatusCode, ErrAccessDenied
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return body, resp.StatusCode, nil
}

func (c *Client) postJSON(ctx context.Context, rawURL string, payload []byte) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(payload))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http().Do(req)
	if err != nil {
		return nil, 0, explainDial(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return nil, resp.StatusCode, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return body, resp.StatusCode, nil
}

// explainDial turns a failed dial into the same short reason Harbor records.
func explainDial(err error) error {
	if err == nil || errors.Is(err, ErrAccessDenied) || errors.Is(err, context.Canceled) {
		return err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("连接超时")
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return fmt.Errorf("域名不存在")
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "no such host"):
		return fmt.Errorf("域名不存在")
	case strings.Contains(msg, "connection refused"):
		return fmt.Errorf("端口拒绝")
	case strings.Contains(msg, "no route to host"), strings.Contains(msg, "network is unreachable"):
		return fmt.Errorf("网络不可达")
	case strings.Contains(msg, "i/o timeout"), strings.Contains(msg, "timeout"):
		return fmt.Errorf("连接超时")
	case strings.Contains(msg, "first record does not look like a tls handshake"),
		strings.Contains(msg, "record layer failure"),
		strings.Contains(msg, "server gave http response to https client"):
		return fmt.Errorf("不是 HTTPS 服务")
	case strings.Contains(msg, "certificate is valid for"), strings.Contains(msg, "doesn't match any of the subject alternative names"):
		return fmt.Errorf("证书名称和地址不一致")
	default:
		return err
	}
}

func cleanType(ct string) string {
	ct = strings.TrimSpace(strings.Split(ct, ";")[0])
	if ct == "" || strings.ContainsAny(ct, " \r\n") || strings.Count(ct, "/") != 1 {
		return ""
	}
	return ct
}
