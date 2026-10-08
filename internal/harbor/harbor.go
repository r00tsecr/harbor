// Package harbor talks to a registry's ordinary HTTP API.
// Public image downloads use an anonymous registry pull and are packed as a docker-load tar.
// It does not guess credentials. A refused token or a non-public project yields ErrAccessDenied and no image bytes.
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
	ProjectID int    `json:"project_id"`
	Name      string `json:"name"`
	Metadata  struct {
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
	var soft error
	note := func(err error) {
		if err == nil || missingRepo(err) || soft != nil {
			return
		}
		soft = err
	}
	for _, p := range projects {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			continue
		}
		repos, err := getPaged[repository](ctx, client, base+"/api/v2.0/projects/"+url.PathEscape(name)+"/repositories")
		if err != nil {
			note(err)
			continue
		}
		public := truthy(p.Metadata.Public)
		for _, repo := range repos {
			full := fullName(name, repo.Name)
			arts, err := getPaged[artifact](ctx, client, base+"/api/v2.0/projects/"+url.PathEscape(name)+"/repositories/"+repoSegment(repoPath(name, full))+"/artifacts?with_tag=true")
			if err != nil {
				note(err)
				continue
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
				ProjectID:     p.ProjectID,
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
	if len(out) == 0 && soft != nil {
		return nil, soft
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
	endpoint := base + "/api/v2.0/projects/" + url.PathEscape(project) + "/repositories/" + repoSegment(repo) + "/artifacts/" + url.PathEscape(tag)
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

// JumpURL is the Harbor UI page for one repository.
// Harbor's own router uses the numeric project id and an artifacts-tab path.
func JumpURL(harborURL, repoName string, projectID int) (string, error) {
	_, repo, base, err := parts(harborURL, repoName)
	if err != nil {
		return "", err
	}
	if projectID <= 0 {
		return "", fmt.Errorf("缺少项目编号")
	}
	return base + "/harbor/projects/" + strconv.Itoa(projectID) + "/repositories/" + url.PathEscape(repo) + "/artifacts-tab", nil
}

// ProjectID reads the numeric project id from the Harbor project API.
func ProjectID(ctx context.Context, client *http.Client, harborURL, projectName string) (int, error) {
	if client == nil {
		client = http.DefaultClient
	}
	base, err := model.NormalizeHarborURL(harborURL)
	if err != nil {
		return 0, err
	}
	projectName = strings.TrimSpace(projectName)
	if projectName == "" {
		return 0, fmt.Errorf("缺少项目名称")
	}
	var item project
	endpoint := base + "/api/v2.0/projects/" + url.PathEscape(projectName)
	if err := getJSON(ctx, client, endpoint, &item); err != nil {
		return 0, err
	}
	if item.ProjectID <= 0 {
		return 0, fmt.Errorf("缺少项目编号")
	}
	return item.ProjectID, nil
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

// repoSegment encodes a repository name for Harbor's project API.
// The server decodes the request path once before routing, so a slash in the name is escaped twice.
func repoSegment(name string) string {
	return url.PathEscape(url.PathEscape(name))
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

type apiStatusError struct {
	code   int
	status string
	body   string
}

func (e *apiStatusError) Error() string {
	return fmt.Sprintf("harbor api %s: %s", e.status, e.body)
}

func missingRepo(err error) bool {
	var status *apiStatusError
	return errors.As(err, &status) && status.code == http.StatusNotFound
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
		return &apiStatusError{code: resp.StatusCode, status: resp.Status, body: strings.TrimSpace(string(snippet))}
	}
	if err := json.Unmarshal(body, dest); err != nil {
		return fmt.Errorf("harbor api decode: %w", err)
	}
	return nil
}
