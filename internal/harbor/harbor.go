// Package harbor talks to a registry's ordinary HTTP API.
// It does not guess credentials and does not retry an access denial.
package harbor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"harbor-asset/internal/model"
	"harbor-asset/internal/sizefmt"
)

// ErrAccessDenied means the registry refused the artifact (HTTP 401 or 403).
// Callers must not treat the response body as artifact bytes.
var ErrAccessDenied = errors.New("harbor access denied")

const pageSize = 100

type project struct {
	Name     string `json:"name"`
	Metadata struct {
		Public any `json:"public"`
	} `json:"metadata"`
}

type repository struct {
	Name      string `json:"name"`
	PullCount int64  `json:"pull_count"`
}

type artifact struct {
	Digest    string `json:"digest"`
	Size      int64  `json:"size"`
	MediaType string `json:"media_type"`
	PushTime  string `json:"push_time"`
	Tags      []struct {
		Name string `json:"name"`
	} `json:"tags"`
}

// ListRepositories reads public project metadata, repository size, pull count, and tags.
// company and domains are stamped onto every repository from the caller (TLS/ICP/import).
// 是否私有开发 follows project publicity because a live listing has no separate import column.
func ListRepositories(ctx context.Context, client *http.Client, harborURL, company string, domains []string) ([]model.Asset, error) {
	if client == nil {
		client = http.DefaultClient
	}
	base, err := model.NormalizeHarborURL(harborURL)
	if err != nil {
		return nil, err
	}
	projects, err := getPaged[project](ctx, client, base+"/api/v2.0/projects")
	if err != nil {
		return nil, err
	}
	var out []model.Asset
	for _, p := range projects {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			continue
		}
		repos, err := getPaged[repository](ctx, client, base+"/api/v2.0/projects/"+url.PathEscape(name)+"/repositories")
		if err != nil {
			return nil, err
		}
		public := truthy(p.Metadata.Public)
		for _, repo := range repos {
			full := fullName(name, repo.Name)
			arts, err := getPaged[artifact](ctx, client, base+"/api/v2.0/projects/"+url.PathEscape(name)+"/repositories/"+url.PathEscape(repoPath(name, full))+"/artifacts?with_tag=true")
			if err != nil {
				return nil, err
			}
			var total int64
			var tags []model.Tag
			seenTag := map[string]struct{}{}
			for _, art := range arts {
				total = add(total, art.Size)
				for _, tg := range art.Tags {
					n := strings.TrimSpace(tg.Name)
					if n == "" {
						continue
					}
					if _, ok := seenTag[n]; ok {
						continue
					}
					seenTag[n] = struct{}{}
					tags = append(tags, model.Tag{Name: n, Digest: art.Digest})
				}
			}
			mag, unit := sizefmt.Format(total)
			asset, err := model.Canonical(model.Asset{
				HarborURL:     base,
				RepoName:      full,
				Company:       company,
				Domains:       domains,
				Public:        public,
				PrivateDev:    model.PrivateDevFromPublic(public),
				SizeMagnitude: mag,
				SizeUnit:      unit,
				PullCount:     repo.PullCount,
				Tags:          tags,
			})
			if err != nil {
				return nil, err
			}
			out = append(out, asset)
		}
	}
	if out == nil {
		out = []model.Asset{}
	}
	return out, nil
}

// Detail loads one tag's artifact record from the Harbor API.
func Detail(ctx context.Context, client *http.Client, harborURL, repoName, tag string) (model.ArtifactDetail, error) {
	if client == nil {
		client = http.DefaultClient
	}
	project, repo, base, err := parts(harborURL, repoName)
	if err != nil {
		return model.ArtifactDetail{}, err
	}
	endpoint := base + "/api/v2.0/projects/" + url.PathEscape(project) + "/repositories/" + url.PathEscape(repo) + "/artifacts/" + url.PathEscape(tag)
	var art artifact
	if err := getJSON(ctx, client, endpoint, &art); err != nil {
		return model.ArtifactDetail{}, err
	}
	return model.ArtifactDetail{
		Tag:       tag,
		Digest:    art.Digest,
		Size:      art.Size,
		MediaType: art.MediaType,
		PushTime:  art.PushTime,
		RepoName:  project + "/" + repo,
	}, nil
}

// JumpURL is a browser URL on the same Harbor for this repository tag.
func JumpURL(harborURL, repoName, tag string) (string, error) {
	project, repo, base, err := parts(harborURL, repoName)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	u.Path = "/harbor/projects/" + project + "/repositories/" + repo + "/artifacts/" + tag
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

// Download fetches artifact bytes from the registry's own public manifest URL.
// On HTTP 401 or 403 it returns ErrAccessDenied and no bytes.
func Download(ctx context.Context, client *http.Client, harborURL, repoName, tag string) ([]byte, error) {
	if client == nil {
		client = http.DefaultClient
	}
	project, repo, base, err := parts(harborURL, repoName)
	if err != nil {
		return nil, err
	}
	endpoint := base + "/v2/" + url.PathEscape(project) + "/" + url.PathEscape(repo) + "/manifests/" + url.PathEscape(tag)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.docker.distribution.manifest.v2+json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return nil, ErrAccessDenied
	}
	if resp.StatusCode != http.StatusOK {
		snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("harbor download %s: %s", resp.Status, strings.TrimSpace(string(snippet)))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	return body, nil
}

func parts(harborURL, repoName string) (project, repo, base string, err error) {
	base, err = model.NormalizeHarborURL(harborURL)
	if err != nil {
		return "", "", "", err
	}
	project, repo, err = model.SplitRepo(repoName)
	if err != nil {
		return "", "", "", err
	}
	return project, repo, base, nil
}

func fullName(project, name string) string {
	name = strings.Trim(strings.TrimSpace(name), "/")
	if strings.HasPrefix(name, project+"/") {
		return name
	}
	return project + "/" + name
}

func repoPath(project, full string) string {
	return strings.TrimPrefix(full, project+"/")
}

func truthy(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		s := strings.ToLower(strings.TrimSpace(t))
		return s == "true" || s == "1" || s == "yes"
	case float64:
		return t != 0
	default:
		return false
	}
}

func add(sum, n int64) int64 {
	if n <= 0 {
		return sum
	}
	if sum > (1<<63-1)-n {
		return 1<<63 - 1
	}
	return sum + n
}

func getPaged[T any](ctx context.Context, client *http.Client, first string) ([]T, error) {
	var all []T
	for page := 1; page <= 50; page++ {
		u, err := withPage(first, page)
		if err != nil {
			return nil, err
		}
		var batch []T
		if err := getJSON(ctx, client, u, &batch); err != nil {
			return nil, err
		}
		all = append(all, batch...)
		if len(batch) < pageSize {
			break
		}
	}
	return all, nil
}

func withPage(raw string, page int) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("page", strconv.Itoa(page))
	q.Set("page_size", strconv.Itoa(pageSize))
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func getJSON(ctx context.Context, client *http.Client, endpoint string, dest any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "harbor-asset-mapper/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		snippet := body
		if len(snippet) > 200 {
			snippet = snippet[:200]
		}
		return fmt.Errorf("harbor api %s: %s", resp.Status, strings.TrimSpace(string(snippet)))
	}
	if err := json.Unmarshal(body, dest); err != nil {
		return fmt.Errorf("harbor api decode: %w", err)
	}
	return nil
}
