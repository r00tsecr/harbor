// Package nexus reads one Sonatype Nexus Repository Manager as one project.
// The project is that instance's browse of assets and components.
// Applications stay in the detail tree, with the browse Summary and asset path.
package nexus

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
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
type Node struct {
	Name     string  `json:"name"`
	Path     string  `json:"path"`
	Summary  Summary `json:"summary"`
	Asset    bool    `json:"asset,omitempty"`
	Children []Node  `json:"children,omitempty"`
}

// Project is one Nexus origin. It is not a Harbor repository row.
type Project struct {
	ID      string   `json:"id"`
	Origin  string   `json:"origin"`
	Company string   `json:"company"`
	Domains []string `json:"domains"`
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
