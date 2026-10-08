// Package model is the stored shape of a Harbor exposure asset.
package model

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"net"
	"net/url"
	"sort"
	"strings"
)

// Asset is one repository discovered on a Harbor instance.
// SizeMagnitude and SizeUnit together are the repository size; SizeUnit is MB or GB.
// PrivateDev is an explicit import value when one was supplied, otherwise the inverse of Public.
type Asset struct {
	ID            string   `json:"id"`
	HarborURL     string   `json:"harbor_url"`
	RepoName      string   `json:"repo_name"`
	Company       string   `json:"company"`
	Domains       []string `json:"domains"`
	Public        bool     `json:"public"`
	PrivateDev    bool     `json:"private_dev"`
	SizeMagnitude float64  `json:"size_magnitude"`
	SizeUnit      string   `json:"size_unit"`
	PullCount     int64    `json:"pull_count"`
	Tags          []Tag    `json:"tags"`
	ProjectID     int      `json:"project_id,omitempty"`
}

// Tag is a named artifact reference on a repository.
type Tag struct {
	Name   string `json:"name"`
	Digest string `json:"digest,omitempty"`
}

// ArtifactDetail is the registry's description of one tag.
type ArtifactDetail struct {
	Tag       string `json:"tag"`
	Digest    string `json:"digest"`
	Size      int64  `json:"size"`
	MediaType string `json:"media_type"`
	PushTime  string `json:"push_time"`
	RepoName  string `json:"repo_name"`
}

// PrivateDevFromPublic is the value used when an import did not set 是否私有开发 explicitly.
func PrivateDevFromPublic(public bool) bool {
	return !public
}

// ID is a stable identity for a repository on a Harbor origin.
func ID(harborURL, repoName string) string {
	sum := sha256.Sum256([]byte(strings.TrimRight(strings.TrimSpace(harborURL), "/") + "\n" + strings.TrimSpace(repoName)))
	return hex.EncodeToString(sum[:16])
}

// SplitRepo splits "project/repo" into the Harbor project and the repository path.
func SplitRepo(full string) (project, repo string, err error) {
	full = strings.Trim(strings.TrimSpace(full), "/")
	i := strings.Index(full, "/")
	if i <= 0 || i >= len(full)-1 {
		return "", "", fmt.Errorf("仓库名称需要「项目/仓库」形式")
	}
	return full[:i], full[i+1:], nil
}

// NormalizeHarborURL returns the http(s) origin, without a path, query, or trailing slash.
func NormalizeHarborURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("Harbor URL 为空")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("Harbor URL 无效")
	}
	if u.User != nil {
		return "", fmt.Errorf("Harbor URL 不能携带用户信息")
	}
	origin := url.URL{Scheme: u.Scheme, Host: u.Host}
	return origin.String(), nil
}

// Canonical validates an asset and fills its stable id, domain order, and tag order.
func Canonical(a Asset) (Asset, error) {
	var err error
	a.HarborURL, err = NormalizeHarborURL(a.HarborURL)
	if err != nil {
		return Asset{}, err
	}
	a.RepoName = strings.Trim(strings.TrimSpace(a.RepoName), "/")
	if _, _, err = SplitRepo(a.RepoName); err != nil {
		return Asset{}, err
	}
	a.Company = strings.TrimSpace(a.Company)
	a.SizeUnit = strings.ToUpper(strings.TrimSpace(a.SizeUnit))
	if a.SizeUnit != "MB" && a.SizeUnit != "GB" {
		return Asset{}, fmt.Errorf("仓库大小单位必须是 MB 或 GB")
	}
	if math.IsNaN(a.SizeMagnitude) || math.IsInf(a.SizeMagnitude, 0) || a.SizeMagnitude < 0 {
		return Asset{}, fmt.Errorf("仓库大小数值无效")
	}
	if a.PullCount < 0 {
		return Asset{}, fmt.Errorf("拉取次数无效")
	}
	a.Domains = cleanDomains(a.Domains)
	a.Tags = cleanTags(a.Tags)
	a.ID = ID(a.HarborURL, a.RepoName)
	return a, nil
}

func cleanDomains(in []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(in))
	for _, d := range in {
		d = normDomain(d)
		if d == "" {
			continue
		}
		if _, ok := seen[d]; ok {
			continue
		}
		seen[d] = struct{}{}
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

func cleanTags(in []Tag) []Tag {
	seen := map[string]struct{}{}
	out := make([]Tag, 0, len(in))
	for _, t := range in {
		t.Name = strings.TrimSpace(t.Name)
		t.Digest = strings.TrimSpace(t.Digest)
		if t.Name == "" {
			continue
		}
		if _, ok := seen[t.Name]; ok {
			continue
		}
		seen[t.Name] = struct{}{}
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name == out[j].Name {
			return out[i].Digest < out[j].Digest
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func normDomain(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	s = strings.TrimSuffix(s, ".")
	if s == "" || strings.ContainsAny(s, " \t/") || !strings.Contains(s, ".") {
		return ""
	}
	if ip := net.ParseIP(s); ip != nil {
		return ""
	}
	return s
}

// DomainList normalizes a set of domain strings the same way stored assets do.
func DomainList(in []string) []string {
	return cleanDomains(in)
}
