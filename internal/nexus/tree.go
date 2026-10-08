package nexus

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// SummariesFromComponents reads one components page.
// The second result is the continuation token, empty when the page is the last.
func SummariesFromComponents(body []byte) ([]Summary, string, error) {
	var page struct {
		Items []struct {
			Repository string     `json:"repository"`
			Format     string     `json:"format"`
			Group      any        `json:"group"`
			Name       string     `json:"name"`
			Version    string     `json:"version"`
			Assets     []rawAsset `json:"assets"`
		} `json:"items"`
		ContinuationToken *string `json:"continuationToken"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, "", fmt.Errorf("组件列表无效")
	}
	out := make([]Summary, 0)
	for _, item := range page.Items {
		for _, asset := range item.Assets {
			sum := asset.summary()
			if sum.Repository == "" {
				sum.Repository = strings.TrimSpace(item.Repository)
			}
			if sum.Format == "" {
				sum.Format = strings.TrimSpace(item.Format)
			}
			sum.Group = stringish(item.Group)
			sum.Name = strings.TrimSpace(item.Name)
			sum.Version = strings.TrimSpace(item.Version)
			if sum.Repository == "" || sum.Path == "" {
				continue
			}
			out = append(out, sum)
		}
	}
	return out, tokenOf(page.ContinuationToken), nil
}

// SummariesFromAssets reads one assets page.
func SummariesFromAssets(body []byte) ([]Summary, string, error) {
	var page struct {
		Items             []rawAsset `json:"items"`
		ContinuationToken *string    `json:"continuationToken"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, "", fmt.Errorf("资产列表无效")
	}
	out := make([]Summary, 0, len(page.Items))
	for _, asset := range page.Items {
		sum := asset.summary()
		if sum.Repository == "" || sum.Path == "" {
			continue
		}
		out = append(out, sum)
	}
	return out, tokenOf(page.ContinuationToken), nil
}

// RepositoriesFrom reads the repository list and returns repository names.
func RepositoriesFrom(body []byte) ([]string, error) {
	var rows []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, fmt.Errorf("仓库列表无效")
	}
	seen := map[string]struct{}{}
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		name := strings.Trim(strings.TrimSpace(row.Name), "/")
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	return out, nil
}

// MergeSummaries folds component and asset rows by repository and path.
// Coordinates already present stay. Empty attributes are filled from the later row.
func MergeSummaries(parts ...[]Summary) []Summary {
	index := map[string]int{}
	out := make([]Summary, 0)
	for _, list := range parts {
		for _, item := range list {
			item.Repository = strings.Trim(strings.TrimSpace(item.Repository), "/")
			item.Path = strings.Trim(strings.TrimSpace(item.Path), "/")
			if item.Repository == "" || item.Path == "" {
				continue
			}
			key := item.Repository + "\n" + item.Path
			if i, ok := index[key]; ok {
				out[i] = fillSummary(out[i], item)
				continue
			}
			index[key] = len(out)
			out = append(out, item)
		}
	}
	return out
}

// BuildTree nests applications under their repository, then by path segments.
func BuildTree(items []Summary) []Node {
	roots := map[string]*builder{}
	var order []string
	for _, item := range items {
		repo := strings.Trim(strings.TrimSpace(item.Repository), "/")
		if repo == "" {
			continue
		}
		root := roots[repo]
		if root == nil {
			root = &builder{name: repo, summary: Summary{Repository: repo, Path: ""}}
			roots[repo] = root
			order = append(order, repo)
		}
		path := strings.Trim(strings.TrimSpace(item.Path), "/")
		if path == "" {
			continue
		}
		cur := root
		var walked []string
		skip := false
		for _, part := range strings.Split(path, "/") {
			if part == "" || part == "." || part == ".." {
				skip = true
				break
			}
			walked = append(walked, part)
			if cur.kids == nil {
				cur.kids = map[string]*builder{}
			}
			next := cur.kids[part]
			if next == nil {
				prefix := strings.Join(walked, "/")
				next = &builder{
					name:    part,
					path:    prefix,
					summary: Summary{Repository: repo, Path: prefix},
				}
				cur.kids[part] = next
			}
			cur = next
		}
		if skip || cur == root {
			continue
		}
		item.Repository = repo
		item.Path = path
		cur.summary = item
		cur.path = path
		cur.asset = true
	}
	sort.Strings(order)
	out := make([]Node, 0, len(order))
	for _, name := range order {
		out = append(out, roots[name].node())
	}
	return out
}

type builder struct {
	name    string
	path    string
	summary Summary
	asset   bool
	kids    map[string]*builder
}

func (b *builder) node() Node {
	n := Node{Name: b.name, Path: b.path, Summary: b.summary, Asset: b.asset}
	if len(b.kids) == 0 {
		return n
	}
	names := make([]string, 0, len(b.kids))
	for name := range b.kids {
		names = append(names, name)
	}
	sort.Strings(names)
	n.Children = make([]Node, 0, len(names))
	for _, name := range names {
		n.Children = append(n.Children, b.kids[name].node())
	}
	return n
}

type rawAsset struct {
	Path         string    `json:"path"`
	Repository   string    `json:"repository"`
	Format       string    `json:"format"`
	ContentType  string    `json:"contentType"`
	LastModified string    `json:"lastModified"`
	FileSize     flexInt64 `json:"fileSize"`
}

func (a rawAsset) summary() Summary {
	return Summary{
		Repository:   strings.Trim(strings.TrimSpace(a.Repository), "/"),
		Format:       strings.TrimSpace(a.Format),
		Path:         strings.Trim(strings.TrimSpace(a.Path), "/"),
		ContentType:  strings.TrimSpace(a.ContentType),
		Size:         int64(a.FileSize),
		LastModified: strings.TrimSpace(a.LastModified),
	}
}

type flexInt64 int64

func (n *flexInt64) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*n = 0
		return nil
	}
	var i int64
	if err := json.Unmarshal(b, &i); err == nil {
		*n = flexInt64(i)
		return nil
	}
	var f float64
	if err := json.Unmarshal(b, &f); err != nil {
		return err
	}
	*n = flexInt64(f)
	return nil
}

func tokenOf(token *string) string {
	if token == nil {
		return ""
	}
	return strings.TrimSpace(*token)
}

func stringish(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	default:
		return ""
	}
}

func fillSummary(dst, src Summary) Summary {
	if dst.Format == "" {
		dst.Format = src.Format
	}
	if dst.Group == "" {
		dst.Group = src.Group
	}
	if dst.Name == "" {
		dst.Name = src.Name
	}
	if dst.Version == "" {
		dst.Version = src.Version
	}
	if dst.ContentType == "" {
		dst.ContentType = src.ContentType
	}
	if dst.Size == 0 {
		dst.Size = src.Size
	}
	if dst.LastModified == "" {
		dst.LastModified = src.LastModified
	}
	return dst
}
