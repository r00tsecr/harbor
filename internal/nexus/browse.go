// Package nexus reads repositories from a Sonatype Nexus Repository Manager.
// Each repository URL is one asset. The detail tree lists that repository's components and assets.
package nexus

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"

	"harbor-asset/internal/model"
)

// ErrAccessDenied means the repository refused an anonymous read.
// Callers store no file bytes and do not supply credentials.
var ErrAccessDenied = fmt.Errorf("目标 Nexus 拒绝访问")

// Summary is the browse Summary for one application: component coordinates
// and the asset attributes the instance returned.
type Summary struct {
	Repository   string `json:"repository"`
	Format       string `json:"format,omitempty"`
	Group        string `json:"group,omitempty"`
	Name         string `json:"name,omitempty"`
	Version      string `json:"version,omitempty"`
	Path         string `json:"path"`
	ContentType  string `json:"content_type,omitempty"`
	Size         int64  `json:"size,omitempty"`
	LastModified string `json:"last_modified,omitempty"`
}

// Node is one entry in an application's tree.
// Path is empty on a repository root. Summary is present on every node.
// Reference is set on a repository root when the instance returned one.
type Node struct {
	Name      string      `json:"name"`
	Path      string      `json:"path"`
	Summary   Summary     `json:"summary"`
	Asset     bool        `json:"asset,omitempty"`
	Reference *Repository `json:"reference,omitempty"`
	Children  []Node      `json:"children,omitempty"`
}

// Repository is one repository reference from the instance.
type Repository struct {
	Name          string `json:"name"`
	Type          string `json:"type,omitempty"`
	Format        string `json:"format,omitempty"`
	VersionPolicy string `json:"version_policy,omitempty"`
	URL           string `json:"url,omitempty"`
	Online        *bool  `json:"online,omitempty"`
	Description   string `json:"description,omitempty"`
	Reason        string `json:"reason,omitempty"`
}

// Project is a Nexus origin waiting to be read. It is not a row in the asset table.
type Project struct {
	ID      string   `json:"id"`
	Origin  string   `json:"origin"`
	Company string   `json:"company"`
	Domains []string `json:"domains"`
	Tries   int      `json:"tries"`
}

// Asset is one repository in the asset table.
// ID is derived from the repository URL, so one address is one row.
type Asset struct {
	ID            string   `json:"id"`
	URL           string   `json:"url"`
	Origin        string   `json:"origin"`
	Name          string   `json:"name"`
	Type          string   `json:"type,omitempty"`
	Format        string   `json:"format,omitempty"`
	VersionPolicy string   `json:"version_policy,omitempty"`
	Online        *bool    `json:"online,omitempty"`
	Description   string   `json:"description,omitempty"`
	Reason        string   `json:"reason,omitempty"`
	Company       string   `json:"company,omitempty"`
	Domains       []string `json:"domains,omitempty"`
}

// Browse is a decoded Nexus browse address.
type Browse struct {
	Origin     string
	Repository string
	Path       string
}

// NormalizeOrigin returns the http(s) origin, without a path, query, or userinfo.
func NormalizeOrigin(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("Nexus 地址为空")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("Nexus 地址无效")
	}
	if u.User != nil {
		return "", fmt.Errorf("Nexus 地址不能携带用户信息")
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host}).String(), nil
}

// ProjectID is the stable id of one normalized origin.
func ProjectID(origin string) string {
	sum := sha256.Sum256([]byte(origin))
	return hex.EncodeToString(sum[:16])
}

// NewProject normalizes an origin and fills its id and domain list.
func NewProject(origin, company string, domains []string) (Project, error) {
	origin, err := NormalizeOrigin(origin)
	if err != nil {
		return Project{}, err
	}
	if domains == nil {
		domains = []string{}
	}
	return Project{
		ID:      ProjectID(origin),
		Origin:  origin,
		Company: strings.TrimSpace(company),
		Domains: model.DomainList(domains),
	}, nil
}

// NewAsset builds the asset row for one repository.
// The id is the canonical repository URL, with or without a trailing slash.
func NewAsset(origin, company string, domains []string, repo Repository) (Asset, error) {
	origin, err := NormalizeOrigin(origin)
	if err != nil {
		return Asset{}, err
	}
	raw := strings.TrimSpace(repo.URL)
	if raw == "" {
		name := strings.Trim(strings.TrimSpace(repo.Name), "/")
		if name == "" || name == "." || name == ".." || strings.Contains(name, "/") {
			return Asset{}, fmt.Errorf("仓库地址无效")
		}
		raw = origin + "/repository/" + url.PathEscape(name)
	}
	canonical, err := canonicalRepositoryURL(raw)
	if err != nil {
		return Asset{}, err
	}
	name := strings.Trim(strings.TrimSpace(repo.Name), "/")
	if name == "" || name == "." || name == ".." {
		name = path.Base(canonical)
	}
	if domains == nil {
		domains = []string{}
	}
	sum := sha256.Sum256([]byte(canonical))
	return Asset{
		ID:            hex.EncodeToString(sum[:16]),
		URL:           canonical,
		Origin:        origin,
		Name:          name,
		Type:          strings.TrimSpace(repo.Type),
		Format:        strings.TrimSpace(repo.Format),
		VersionPolicy: strings.TrimSpace(repo.VersionPolicy),
		Online:        repo.Online,
		Description:   strings.TrimSpace(repo.Description),
		Reason:        strings.TrimSpace(repo.Reason),
		Company:       strings.TrimSpace(company),
		Domains:       model.DomainList(domains),
	}, nil
}

func canonicalRepositoryURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return "", fmt.Errorf("仓库地址无效")
	}
	u.RawQuery = ""
	u.Fragment = ""
	u.Path = strings.TrimRight(u.Path, "/")
	if u.Path == "" || u.Path == "/" {
		return "", fmt.Errorf("仓库地址无效")
	}
	for _, seg := range strings.Split(u.Path, "/") {
		if seg == "." || seg == ".." {
			return "", fmt.Errorf("仓库地址无效")
		}
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}).String(), nil
}

// Discard reports that this origin has no repository list to store.
func Discard(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, ErrAccessDenied) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	switch err.Error() {
	case "域名不存在", "端口拒绝", "网络不可达", "连接超时", "不是 HTTPS 服务", "证书名称和地址不一致", "路径无效", "Nexus 地址无效", "Nexus 地址为空":
		return true
	default:
		return false
	}
}

// DecodeBrowse reads a Nexus browse address.
// The fragment browse/browse:{repository}:{encoded-path} is the browse grammar.
// The example decodes to repository applications and path istio-base/1.1.0/istio-base-1.1.0.tgz.
func DecodeBrowse(raw string) (Browse, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Browse{}, fmt.Errorf("浏览地址为空")
	}
	var origin, fragment string
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			return Browse{}, fmt.Errorf("浏览地址无效")
		}
		origin, err = NormalizeOrigin(u.Scheme + "://" + u.Host)
		if err != nil {
			return Browse{}, err
		}
		fragment = u.Fragment
	} else {
		fragment = strings.TrimPrefix(raw, "#")
	}
	fragment = strings.Trim(fragment, "/")
	rest, ok := cutBrowse(fragment)
	if !ok {
		return Browse{}, fmt.Errorf("浏览地址无效")
	}
	repo, pathEsc, _ := strings.Cut(rest, ":")
	repo = strings.TrimSpace(repo)
	if repo == "" || strings.Contains(repo, "/") {
		return Browse{}, fmt.Errorf("仓库名称无效")
	}
	path, err := url.PathUnescape(pathEsc)
	if err != nil {
		return Browse{}, fmt.Errorf("路径无效")
	}
	path = strings.Trim(path, "/")
	if strings.Contains(path, "..") {
		return Browse{}, fmt.Errorf("路径无效")
	}
	return Browse{Origin: origin, Repository: repo, Path: path}, nil
}

func cutBrowse(fragment string) (string, bool) {
	const full = "browse/browse:"
	if i := strings.Index(fragment, full); i >= 0 {
		return fragment[i+len(full):], true
	}
	const short = "browse:"
	if i := strings.Index(fragment, short); i >= 0 {
		return fragment[i+len(short):], true
	}
	return "", false
}

// Query is the survey query for one platform when the operator leaves it empty.
func Query(source string) string {
	switch strings.ToLower(strings.TrimSpace(source)) {
	case "shodan":
		return `http.title:"Nexus Repository Manager"`
	case "fofa":
		return `app="Nexus-Repository-Manager"`
	default:
		return ""
	}
}
