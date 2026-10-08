package vendor

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"harbor-asset/internal/model"
)

// Observation is one internet service returned by a general Shodan query.
// Harbor is true only when Shodan identifies that service as Harbor.
type Observation struct {
	IP        string   `json:"ip"`
	Port      int      `json:"port"`
	Transport string   `json:"transport"`
	Hostnames []string `json:"hostnames"`
	Org       string   `json:"org"`
	Product   string   `json:"product"`
	Version   string   `json:"version"`
	Country   string   `json:"country"`
	City      string   `json:"city"`
	Title     string   `json:"title"`
	CPEs      []string `json:"cpes"`
	Tags      []string `json:"tags"`
	Timestamp string   `json:"timestamp"`
	Harbor    bool     `json:"harbor"`
	HarborURL string   `json:"harbor_url,omitempty"`
	Company   string   `json:"company,omitempty"`
	Domains   []string `json:"domains,omitempty"`
}

// SearchPage is one page of a general Shodan query.
type SearchPage struct {
	Query string        `json:"query"`
	Total int           `json:"total"`
	Page  int           `json:"page"`
	Items []Observation `json:"items"`
}

// HostPort is one service on a Shodan host detail.
type HostPort struct {
	Port      int      `json:"port"`
	Transport string   `json:"transport"`
	Product   string   `json:"product"`
	Version   string   `json:"version"`
	Title     string   `json:"title"`
	CPEs      []string `json:"cpes"`
	Tags      []string `json:"tags"`
	Harbor    bool     `json:"harbor"`
	Banner    string   `json:"banner"`
	HarborURL string   `json:"harbor_url,omitempty"`
}

// HostView is the operator-facing detail of one IP.
type HostView struct {
	IP        string     `json:"ip"`
	Org       string     `json:"org"`
	Country   string     `json:"country"`
	City      string     `json:"city"`
	Hostnames []string   `json:"hostnames"`
	Ports     []HostPort `json:"ports"`
}

// HarborService reports whether Shodan product, CPE, or tag data names Harbor.
func HarborService(product string, cpes, tags []string) bool {
	if containsHarbor(product) {
		return true
	}
	for _, item := range cpes {
		if containsHarbor(item) {
			return true
		}
	}
	for _, item := range tags {
		if containsHarbor(item) {
			return true
		}
	}
	return false
}

func containsHarbor(value string) bool {
	return strings.Contains(strings.ToLower(value), "harbor")
}

// ShodanSearch runs an unrestricted Shodan query. Duplicate IP and port rows are merged.
// It does not write the asset store and does not contact the discovered hosts.
func ShodanSearch(ctx context.Context, client *http.Client, base, key, query string, page int) (SearchPage, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return SearchPage{}, fmt.Errorf("请填写查询")
	}
	if strings.TrimSpace(key) == "" {
		return SearchPage{}, fmt.Errorf("Shodan: 缺少 apikey")
	}
	if page < 1 {
		page = 1
	}
	if client == nil {
		client = http.DefaultClient
	}
	u, err := url.Parse(strings.TrimRight(base, "/") + "/shodan/host/search")
	if err != nil {
		return SearchPage{}, err
	}
	q := u.Query()
	q.Set("key", key)
	q.Set("query", query)
	q.Set("page", strconv.Itoa(page))
	u.RawQuery = q.Encode()
	var parsed struct {
		Error   string            `json:"error"`
		Total   int               `json:"total"`
		Matches []json.RawMessage `json:"matches"`
	}
	if err := getVendor(ctx, client, u.String(), &parsed); err != nil {
		return SearchPage{}, fmt.Errorf("Shodan: %w", err)
	}
	if parsed.Error != "" {
		return SearchPage{}, fmt.Errorf("Shodan: %s", parsed.Error)
	}
	items := make([]Observation, 0, len(parsed.Matches))
	for _, raw := range parsed.Matches {
		item, ok := observationFromMatch(raw)
		if ok {
			items = append(items, item)
		}
	}
	return SearchPage{Query: query, Total: parsed.Total, Page: page, Items: dedupeObservations(items)}, nil
}

// ShodanHost loads one IP from Shodan for the detail view.
func ShodanHost(ctx context.Context, client *http.Client, base, key, ipRaw string) (HostView, error) {
	ip := net.ParseIP(strings.TrimSpace(ipRaw))
	if ip == nil {
		return HostView{}, fmt.Errorf("IP 无效")
	}
	if strings.TrimSpace(key) == "" {
		return HostView{}, fmt.Errorf("Shodan: 缺少 apikey")
	}
	if client == nil {
		client = http.DefaultClient
	}
	u, err := url.Parse(strings.TrimRight(base, "/") + "/shodan/host/" + url.PathEscape(ip.String()))
	if err != nil {
		return HostView{}, err
	}
	q := u.Query()
	q.Set("key", key)
	u.RawQuery = q.Encode()
	var parsed json.RawMessage
	if err := getVendor(ctx, client, u.String(), &parsed); err != nil {
		return HostView{}, fmt.Errorf("Shodan: %w", err)
	}
	return hostFromRaw(ip.String(), parsed)
}

// HarborHit builds an import hit when the host detail shows Harbor on port.
func HarborHit(view HostView, port int) (Hit, bool) {
	for _, item := range view.Ports {
		if item.Port != port || !item.Harbor {
			continue
		}
		harborURL := item.HarborURL
		if harborURL == "" {
			return Hit{}, false
		}
		return Hit{
			HarborURL: harborURL,
			Company:   strings.TrimSpace(view.Org),
			Domains:   model.DomainList(view.Hostnames),
			Source:    "shodan",
		}, true
	}
	return Hit{}, false
}

// ExportObservations writes the current result page as UTF-8 CSV.
func ExportObservations(items []Observation) []byte {
	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"IP", "端口", "传输协议", "产品", "版本", "组织", "主机名", "国家", "城市", "标题", "是否 Harbor", "Harbor URL"})
	for _, item := range items {
		harbor := "否"
		if item.Harbor {
			harbor = "是"
		}
		_ = w.Write([]string{
			item.IP,
			strconv.Itoa(item.Port),
			item.Transport,
			item.Product,
			item.Version,
			item.Org,
			strings.Join(item.Hostnames, "|"),
			item.Country,
			item.City,
			item.Title,
			harbor,
			item.HarborURL,
		})
	}
	w.Flush()
	return buf.Bytes()
}

func observationFromMatch(raw json.RawMessage) (Observation, bool) {
	var m struct {
		IPStr     string          `json:"ip_str"`
		Port      int             `json:"port"`
		Hostnames []string        `json:"hostnames"`
		Org       string          `json:"org"`
		Product   string          `json:"product"`
		Version   string          `json:"version"`
		Transport string          `json:"transport"`
		Timestamp string          `json:"timestamp"`
		Tags      json.RawMessage `json:"tags"`
		CPE       json.RawMessage `json:"cpe"`
		Data      string          `json:"data"`
		Location  struct {
			CountryName string `json:"country_name"`
			City        string `json:"city"`
		} `json:"location"`
		HTTP json.RawMessage `json:"http"`
		SSL  json.RawMessage `json:"ssl"`
	}
	if err := json.Unmarshal(raw, &m); err != nil || strings.TrimSpace(m.IPStr) == "" || m.Port <= 0 {
		return Observation{}, false
	}
	cpes := stringList(m.CPE)
	tags := stringList(m.Tags)
	hostnames := uniqStrings(m.Hostnames)
	title := httpTitle(m.HTTP)
	harbor := HarborService(m.Product, cpes, tags)
	tlsOn, subjectO, subjectCN := sslSubject(m.SSL)
	item := Observation{
		IP:        strings.TrimSpace(m.IPStr),
		Port:      m.Port,
		Transport: strings.TrimSpace(m.Transport),
		Hostnames: hostnames,
		Org:       strings.TrimSpace(m.Org),
		Product:   strings.TrimSpace(m.Product),
		Version:   strings.TrimSpace(m.Version),
		Country:   strings.TrimSpace(m.Location.CountryName),
		City:      strings.TrimSpace(m.Location.City),
		Title:     clip(title, 180),
		CPEs:      cpes,
		Tags:      tags,
		Timestamp: strings.TrimSpace(m.Timestamp),
		Harbor:    harbor,
	}
	if harbor {
		endpoint := serviceEndpoint(item.IP, item.Port, hostnames, tlsOn)
		if harborURL, err := model.NormalizeHarborURL(endpoint); err == nil {
			item.HarborURL = harborURL
		}
		item.Company = subjectO
		if item.Company == "" {
			item.Company = item.Org
		}
		domains := append([]string{}, hostnames...)
		if subjectCN != "" {
			domains = append(domains, subjectCN)
		}
		item.Domains = model.DomainList(domains)
	}
	_ = m.Data
	return item, true
}

func hostFromRaw(ip string, raw json.RawMessage) (HostView, error) {
	var m struct {
		Error     string            `json:"error"`
		Org       string            `json:"org"`
		Hostnames []string          `json:"hostnames"`
		Country   string            `json:"country_name"`
		City      string            `json:"city"`
		Data      []json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return HostView{}, fmt.Errorf("Shodan: 响应无法解析")
	}
	if strings.TrimSpace(m.Error) != "" {
		return HostView{}, fmt.Errorf("Shodan: %s", m.Error)
	}
	view := HostView{
		IP:        ip,
		Org:       strings.TrimSpace(m.Org),
		Country:   strings.TrimSpace(m.Country),
		City:      strings.TrimSpace(m.City),
		Hostnames: uniqStrings(m.Hostnames),
		Ports:     []HostPort{},
	}
	for _, row := range m.Data {
		var svc struct {
			Port      int             `json:"port"`
			Transport string          `json:"transport"`
			Product   string          `json:"product"`
			Version   string          `json:"version"`
			Tags      json.RawMessage `json:"tags"`
			CPE       json.RawMessage `json:"cpe"`
			Data      string          `json:"data"`
			HTTP      json.RawMessage `json:"http"`
			SSL       json.RawMessage `json:"ssl"`
		}
		if err := json.Unmarshal(row, &svc); err != nil || svc.Port <= 0 {
			continue
		}
		cpes := stringList(svc.CPE)
		tags := stringList(svc.Tags)
		harbor := HarborService(svc.Product, cpes, tags)
		tlsOn, _, _ := sslSubject(svc.SSL)
		port := HostPort{
			Port:      svc.Port,
			Transport: strings.TrimSpace(svc.Transport),
			Product:   strings.TrimSpace(svc.Product),
			Version:   strings.TrimSpace(svc.Version),
			Title:     clip(httpTitle(svc.HTTP), 180),
			CPEs:      cpes,
			Tags:      tags,
			Harbor:    harbor,
			Banner:    clip(svc.Data, 240),
		}
		if harbor {
			if harborURL, err := model.NormalizeHarborURL(serviceEndpoint(ip, svc.Port, view.Hostnames, tlsOn)); err == nil {
				port.HarborURL = harborURL
			}
		}
		view.Ports = append(view.Ports, port)
	}
	return view, nil
}

func serviceEndpoint(ip string, port int, hostnames []string, tlsOn bool) string {
	host := strings.TrimSpace(ip)
	if len(hostnames) > 0 && strings.TrimSpace(hostnames[0]) != "" {
		host = strings.TrimSpace(hostnames[0])
	}
	return endpointURL(host, port, tlsOn)
}

func httpTitle(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var httpBody struct {
		Title string `json:"title"`
	}
	if err := json.Unmarshal(raw, &httpBody); err != nil {
		return ""
	}
	return strings.TrimSpace(httpBody.Title)
}

func stringList(raw json.RawMessage) []string {
	if len(raw) == 0 || string(raw) == "null" {
		return []string{}
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err == nil {
		return uniqStrings(list)
	}
	var one string
	if err := json.Unmarshal(raw, &one); err == nil {
		return uniqStrings([]string{one})
	}
	return []string{}
}

func uniqStrings(in []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(in))
	for _, item := range in {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		key := strings.ToLower(item)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, item)
	}
	return out
}

func dedupeObservations(items []Observation) []Observation {
	if len(items) == 0 {
		return []Observation{}
	}
	seen := map[string]int{}
	out := make([]Observation, 0, len(items))
	for _, item := range items {
		key := item.IP + "\n" + strconv.Itoa(item.Port)
		if i, ok := seen[key]; ok {
			out[i].Hostnames = uniqStrings(append(append([]string{}, out[i].Hostnames...), item.Hostnames...))
			if out[i].Product == "" {
				out[i].Product = item.Product
			}
			if out[i].Title == "" {
				out[i].Title = item.Title
			}
			if out[i].Org == "" {
				out[i].Org = item.Org
			}
			if item.Harbor {
				out[i].Harbor = true
				out[i].HarborURL = item.HarborURL
				out[i].Company = item.Company
				out[i].Domains = item.Domains
				out[i].CPEs = item.CPEs
				out[i].Tags = item.Tags
			}
			continue
		}
		seen[key] = len(out)
		out = append(out, item)
	}
	return out
}

func clip(value string, limit int) string {
	value = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(value, "\r", " "), "\n", " "))
	if limit <= 0 || utf8.RuneCountInString(value) <= limit {
		return value
	}
	runes := []rune(value)
	return string(runes[:limit])
}
