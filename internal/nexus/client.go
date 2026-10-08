package nexus

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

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

// ReadTree lists repositories, folds component and asset pages, and returns the application tree.
func (c *Client) ReadTree(ctx context.Context, origin string) ([]Node, error) {
	origin, err := NormalizeOrigin(origin)
	if err != nil {
		return nil, err
	}
	if _, code, err := c.getJSON(ctx, origin+"/service/rest/v1/status"); err != nil {
		return nil, err
	} else if code < 200 || code >= 300 {
		return nil, fmt.Errorf("Nexus 返回 %d", code)
	}
	body, code, err := c.getJSON(ctx, origin+"/service/rest/v1/repositories")
	if err != nil {
		return nil, err
	}
	if code < 200 || code >= 300 {
		return nil, fmt.Errorf("Nexus 返回 %d", code)
	}
	names, err := RepositoriesFrom(body)
	if err != nil {
		return nil, err
	}
	var items []Summary
	read, denied := 0, 0
	for _, name := range names {
		comps, err := c.collect(ctx, origin, name, "components")
		if errors.Is(err, ErrAccessDenied) {
			denied++
			continue
		}
		if err != nil {
			return nil, err
		}
		assets, err := c.collect(ctx, origin, name, "assets")
		if errors.Is(err, ErrAccessDenied) {
			denied++
			continue
		}
		if err != nil {
			return nil, err
		}
		read++
		items = append(items, MergeSummaries(comps, assets)...)
		items = append(items, Summary{Repository: name})
	}
	if read == 0 && denied > 0 {
		return nil, ErrAccessDenied
	}
	return BuildTree(items), nil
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
		return Record{}, err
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
		return nil, 0, err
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

func cleanType(ct string) string {
	ct = strings.TrimSpace(strings.Split(ct, ";")[0])
	if ct == "" || strings.ContainsAny(ct, " \r\n") || strings.Count(ct, "/") != 1 {
		return ""
	}
	return ct
}
