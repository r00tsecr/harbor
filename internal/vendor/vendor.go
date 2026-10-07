// Package vendor queries Shodan, FOFA, and Hunter for Harbor origins.
// Base URLs are injectable so callers can point at a fixture instead of the public internet.
package vendor

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"harbor-asset/internal/model"
)

// Hit is one Harbor origin returned by a search, before it is collected.
type Hit struct {
	HarborURL string   `json:"harbor_url"`
	Company   string   `json:"company"`
	Domains   []string `json:"domains"`
	Source    string   `json:"source"`
}

// Creds are the operator-supplied vendor credentials.
// FOFA requires both Email and APIKey. Shodan and Hunter require APIKey.
type Creds struct {
	APIKey string
	Email  string
}

// Bases are the API origins, with no trailing path beyond the host.
type Bases struct {
	Shodan string
	FOFA   string
	Hunter string
}

// DefaultBases are the public vendor endpoints.
func DefaultBases() Bases {
	return Bases{
		Shodan: "https://api.shodan.io",
		FOFA:   "https://fofa.info",
		Hunter: "https://hunter.qianxin.com",
	}
}

// Search runs one vendor query and returns hits. It does not write the asset store.
// A rejected key or a vendor error is returned to the caller.
func Search(ctx context.Context, client *http.Client, bases Bases, source string, creds Creds, query string) ([]Hit, error) {
	if client == nil {
		client = http.DefaultClient
	}
	source = strings.ToLower(strings.TrimSpace(source))
	if strings.TrimSpace(creds.APIKey) == "" {
		return nil, fmt.Errorf("%s: 缺少 apikey", sourceName(source))
	}
	if strings.TrimSpace(query) == "" {
		query = defaultQuery(source)
	}
	switch source {
	case "shodan":
		return searchShodan(ctx, client, bases.Shodan, creds.APIKey, query)
	case "fofa":
		if strings.TrimSpace(creds.Email) == "" {
			return nil, fmt.Errorf("FOFA 需要 email 和 apikey")
		}
		return searchFOFA(ctx, client, bases.FOFA, creds, query)
	case "hunter":
		return searchHunter(ctx, client, bases.Hunter, creds.APIKey, query)
	default:
		return nil, fmt.Errorf("未知数据源")
	}
}

func sourceName(source string) string {
	switch source {
	case "shodan":
		return "Shodan"
	case "fofa":
		return "FOFA"
	case "hunter":
		return "Hunter"
	default:
		return "数据源"
	}
}

func defaultQuery(source string) string {
	switch source {
	case "shodan":
		return `product:"Harbor"`
	case "fofa":
		return `app="Harbor"`
	case "hunter":
		return `app.name="Harbor"`
	default:
		return "Harbor"
	}
}

func searchShodan(ctx context.Context, client *http.Client, base, key, query string) ([]Hit, error) {
	u, err := url.Parse(strings.TrimRight(base, "/") + "/shodan/host/search")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("key", key)
	q.Set("query", query)
	u.RawQuery = q.Encode()
	var parsed struct {
		Error   string `json:"error"`
		Matches []struct {
			IPStr     string   `json:"ip_str"`
			Port      int      `json:"port"`
			Hostnames []string `json:"hostnames"`
			Org       string   `json:"org"`
			SSL       struct {
				Cert struct {
					Subject struct {
						O  string `json:"O"`
						CN string `json:"CN"`
					} `json:"subject"`
				} `json:"cert"`
			} `json:"ssl"`
		} `json:"matches"`
	}
	if err := getVendor(ctx, client, u.String(), &parsed); err != nil {
		return nil, fmt.Errorf("Shodan: %w", err)
	}
	if parsed.Error != "" {
		return nil, fmt.Errorf("Shodan: %s", parsed.Error)
	}
	hits := make([]Hit, 0, len(parsed.Matches))
	for _, m := range parsed.Matches {
		host := strings.TrimSpace(m.IPStr)
		if len(m.Hostnames) > 0 && strings.TrimSpace(m.Hostnames[0]) != "" {
			host = strings.TrimSpace(m.Hostnames[0])
		}
		raw := hostWithPort(host, m.Port)
		harborURL, err := model.NormalizeHarborURL(raw)
		if err != nil {
			continue
		}
		company := strings.TrimSpace(m.SSL.Cert.Subject.O)
		if company == "" {
			company = strings.TrimSpace(m.Org)
		}
		domains := append([]string{}, m.Hostnames...)
		if cn := strings.TrimSpace(m.SSL.Cert.Subject.CN); cn != "" {
			domains = append(domains, cn)
		}
		hits = append(hits, Hit{
			HarborURL: harborURL,
			Company:   company,
			Domains:   model.DomainList(domains),
			Source:    "shodan",
		})
	}
	return hits, nil
}

func searchFOFA(ctx context.Context, client *http.Client, base string, creds Creds, query string) ([]Hit, error) {
	u, err := url.Parse(strings.TrimRight(base, "/") + "/api/v1/search/all")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("email", strings.TrimSpace(creds.Email))
	q.Set("key", creds.APIKey)
	q.Set("qbase64", base64.StdEncoding.EncodeToString([]byte(query)))
	q.Set("fields", "host,ip,domain,title")
	q.Set("size", "100")
	u.RawQuery = q.Encode()
	var parsed struct {
		Error   any        `json:"error"`
		Errmsg  string     `json:"errmsg"`
		Results [][]string `json:"results"`
	}
	if err := getVendor(ctx, client, u.String(), &parsed); err != nil {
		return nil, fmt.Errorf("FOFA: %w", err)
	}
	if fofaFailed(parsed.Error) {
		msg := strings.TrimSpace(parsed.Errmsg)
		if msg == "" {
			msg = "请求被拒绝"
		}
		return nil, fmt.Errorf("FOFA: %s", msg)
	}
	hits := make([]Hit, 0, len(parsed.Results))
	for _, row := range parsed.Results {
		if len(row) == 0 {
			continue
		}
		harborURL, err := model.NormalizeHarborURL(row[0])
		if err != nil {
			continue
		}
		var domains []string
		if len(row) > 2 {
			domains = model.DomainList([]string{row[2]})
		}
		hits = append(hits, Hit{
			HarborURL: harborURL,
			Domains:   domains,
			Source:    "fofa",
		})
	}
	return hits, nil
}

func fofaFailed(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return strings.TrimSpace(t) != "" && !strings.EqualFold(t, "false")
	default:
		return false
	}
}

func searchHunter(ctx context.Context, client *http.Client, base, key, query string) ([]Hit, error) {
	u, err := url.Parse(strings.TrimRight(base, "/") + "/openApi/search")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("api-key", key)
	q.Set("search", base64.StdEncoding.EncodeToString([]byte(query)))
	q.Set("page", "1")
	q.Set("page_size", "100")
	u.RawQuery = q.Encode()
	var parsed struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Arr []struct {
				URL     string `json:"url"`
				IP      string `json:"ip"`
				Port    int    `json:"port"`
				Domain  string `json:"domain"`
				Company string `json:"company"`
			} `json:"arr"`
		} `json:"data"`
	}
	if err := getVendor(ctx, client, u.String(), &parsed); err != nil {
		return nil, fmt.Errorf("Hunter: %w", err)
	}
	if parsed.Code != http.StatusOK && parsed.Code != 0 {
		msg := strings.TrimSpace(parsed.Message)
		if msg == "" {
			msg = "请求被拒绝"
		}
		return nil, fmt.Errorf("Hunter: %s", msg)
	}
	hits := make([]Hit, 0, len(parsed.Data.Arr))
	for _, row := range parsed.Data.Arr {
		raw := strings.TrimSpace(row.URL)
		if raw == "" {
			raw = hostWithPort(row.IP, row.Port)
		}
		harborURL, err := model.NormalizeHarborURL(raw)
		if err != nil {
			continue
		}
		hits = append(hits, Hit{
			HarborURL: harborURL,
			Company:   strings.TrimSpace(row.Company),
			Domains:   model.DomainList([]string{row.Domain}),
			Source:    "hunter",
		})
	}
	return hits, nil
}

func hostWithPort(host string, port int) string {
	host = strings.TrimSpace(host)
	if host == "" {
		return ""
	}
	scheme := "https"
	if port == 80 {
		scheme = "http"
	}
	if strings.Contains(host, "://") {
		return host
	}
	if port > 0 && port != 443 && port != 80 && !strings.Contains(host, ":") {
		host = fmt.Sprintf("%s:%d", host, port)
	}
	return scheme + "://" + host
}

func getVendor(ctx context.Context, client *http.Client, endpoint string, dest any) error {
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
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		msg := vendorMessage(body)
		if msg == "" {
			msg = "apikey 被拒绝"
		}
		return fmt.Errorf("%s", msg)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := vendorMessage(body)
		if msg == "" {
			msg = resp.Status
		}
		return fmt.Errorf("%s", msg)
	}
	if err := json.Unmarshal(body, dest); err != nil {
		return fmt.Errorf("响应无法解析")
	}
	return nil
}

func vendorMessage(body []byte) string {
	var probe struct {
		Error   any    `json:"error"`
		Errmsg  string `json:"errmsg"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &probe); err != nil {
		return ""
	}
	if probe.Errmsg != "" {
		return probe.Errmsg
	}
	if probe.Message != "" {
		return probe.Message
	}
	switch t := probe.Error.(type) {
	case string:
		return t
	default:
		return ""
	}
}
