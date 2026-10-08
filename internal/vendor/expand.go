package vendor

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// FacetValue is one bucket in a Shodan facet.
// Value is decoded from either a JSON string or a JSON number.
type FacetValue struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

func (f *FacetValue) UnmarshalJSON(data []byte) error {
	var probe struct {
		Value any `json:"value"`
		Count int `json:"count"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return err
	}
	f.Count = probe.Count
	f.Value = scalarText(probe.Value)
	return nil
}

// FacetGroup is one property broken down by value.
// Month is set when the group comes from the newest month of a trends response.
type FacetGroup struct {
	Name   string       `json:"name"`
	Month  string       `json:"month,omitempty"`
	Values []FacetValue `json:"values"`
}

// CountPage is the credit-free summary from GET /shodan/host/count.
type CountPage struct {
	Query  string       `json:"query"`
	Total  int64        `json:"total"`
	Facets []FacetGroup `json:"facets"`
}

// TrendPoint is one month of historical results.
type TrendPoint struct {
	Month string `json:"month"`
	Count int64  `json:"count"`
}

// TrendPage is a monthly series from the Shodan Trends API.
type TrendPage struct {
	Query  string       `json:"query"`
	Total  int64        `json:"total"`
	Months []TrendPoint `json:"months"`
	Facets []FacetGroup `json:"facets"`
}

// StreamPage is a bounded slice of a Shodan streaming response.
type StreamPage struct {
	Kind  string        `json:"kind"`
	Query string        `json:"query,omitempty"`
	Items []Observation `json:"items"`
}

// ShodanCount asks /shodan/host/count for a total and facets. It does not return hosts.
func ShodanCount(ctx context.Context, client *http.Client, base, key, query, facets string) (CountPage, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return CountPage{}, fmt.Errorf("请填写查询")
	}
	if strings.TrimSpace(key) == "" {
		return CountPage{}, fmt.Errorf("Shodan: 缺少 apikey")
	}
	facets, err := cleanFacets(facets, "country:8,org:8,port:8")
	if err != nil {
		return CountPage{}, err
	}
	endpoint, err := withKey(base, "/shodan/host/count", key, url.Values{
		"query":  {query},
		"facets": {facets},
	})
	if err != nil {
		return CountPage{}, err
	}
	var parsed struct {
		Error  string                     `json:"error"`
		Total  int64                      `json:"total"`
		Facets map[string]json.RawMessage `json:"facets"`
	}
	if err := getVendor(ctx, client, endpoint, &parsed); err != nil {
		return CountPage{}, fmt.Errorf("Shodan: %w", err)
	}
	if parsed.Error != "" {
		return CountPage{}, fmt.Errorf("Shodan: %s", parsed.Error)
	}
	return CountPage{Query: query, Total: parsed.Total, Facets: facetGroups(parsed.Facets, false)}, nil
}

// ShodanTrends asks the Trends API for a monthly breakdown.
func ShodanTrends(ctx context.Context, client *http.Client, base, key, query, facets string) (TrendPage, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return TrendPage{}, fmt.Errorf("请填写查询")
	}
	if strings.TrimSpace(key) == "" {
		return TrendPage{}, fmt.Errorf("Shodan: 缺少 apikey")
	}
	facets, err := cleanFacets(facets, "country:8")
	if err != nil {
		return TrendPage{}, err
	}
	endpoint, err := withKey(base, "/api/v1/search", key, url.Values{
		"query":  {query},
		"facets": {facets},
	})
	if err != nil {
		return TrendPage{}, err
	}
	var parsed struct {
		Error   string                     `json:"error"`
		Total   int64                      `json:"total"`
		Matches []TrendPoint               `json:"matches"`
		Facets  map[string]json.RawMessage `json:"facets"`
	}
	if err := getVendor(ctx, client, endpoint, &parsed); err != nil {
		return TrendPage{}, fmt.Errorf("Shodan: %w", err)
	}
	if parsed.Error != "" {
		return TrendPage{}, fmt.Errorf("Shodan: %s", parsed.Error)
	}
	months := parsed.Matches
	if len(months) > 120 {
		months = months[len(months)-120:]
	}
	if months == nil {
		months = []TrendPoint{}
	}
	return TrendPage{Query: query, Total: parsed.Total, Months: months, Facets: facetGroups(parsed.Facets, true)}, nil
}

// ShodanStream reads a Shodan stream until limit banners are parsed or the context ends.
// kind is custom, ports, countries, or alert. The result is not written to the asset store.
func ShodanStream(ctx context.Context, client *http.Client, base, key, kind, query, ports, countries string, limit int) (StreamPage, error) {
	if strings.TrimSpace(key) == "" {
		return StreamPage{}, fmt.Errorf("Shodan: 缺少 apikey")
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 40 {
		limit = 40
	}
	endpoint, kind, query, err := streamEndpoint(base, key, kind, query, ports, countries)
	if err != nil {
		return StreamPage{}, err
	}
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return StreamPage{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "harbor-asset-mapper/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return StreamPage{}, fmt.Errorf("Shodan: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		msg := vendorMessage(body)
		if msg == "" {
			if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
				msg = "实时流未授权，当前套餐无法使用 Streaming API"
			} else {
				msg = resp.Status
			}
		}
		return StreamPage{}, fmt.Errorf("Shodan: %s", msg)
	}
	items := make([]Observation, 0, limit)
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for len(items) < limit && sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || streamDebug(line) {
			continue
		}
		if msg := streamError(line); msg != "" {
			if len(items) == 0 {
				return StreamPage{}, fmt.Errorf("Shodan: %s", msg)
			}
			break
		}
		item, ok := observationFromMatch(json.RawMessage(line))
		if ok {
			items = append(items, item)
		}
	}
	if err := sc.Err(); err != nil && len(items) == 0 && ctx.Err() == nil {
		return StreamPage{}, fmt.Errorf("Shodan: %v", err)
	}
	return StreamPage{Kind: kind, Query: query, Items: dedupeObservations(items)}, nil
}

func streamEndpoint(base, key, kind, query, ports, countries string) (string, string, string, error) {
	kind = strings.ToLower(strings.TrimSpace(kind))
	if kind == "" {
		kind = "custom"
	}
	u, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil {
		return "", "", "", err
	}
	switch kind {
	case "custom":
		query = strings.TrimSpace(query)
		if query == "" {
			return "", "", "", fmt.Errorf("请填写查询")
		}
		u.Path = strings.TrimRight(u.Path, "/") + "/shodan/custom"
		q := u.Query()
		q.Set("key", strings.TrimSpace(key))
		q.Set("query", query)
		u.RawQuery = q.Encode()
		return u.String(), kind, query, nil
	case "ports":
		list, err := cleanPorts(ports)
		if err != nil {
			return "", "", "", err
		}
		u.Path = strings.TrimRight(u.Path, "/") + "/shodan/ports/" + list
		q := u.Query()
		q.Set("key", strings.TrimSpace(key))
		u.RawQuery = q.Encode()
		return u.String(), kind, list, nil
	case "countries":
		list, err := cleanCountries(countries)
		if err != nil {
			return "", "", "", err
		}
		u.Path = strings.TrimRight(u.Path, "/") + "/shodan/countries/" + list
		q := u.Query()
		q.Set("key", strings.TrimSpace(key))
		u.RawQuery = q.Encode()
		return u.String(), kind, list, nil
	case "alert":
		u.Path = strings.TrimRight(u.Path, "/") + "/shodan/alert"
		q := u.Query()
		q.Set("key", strings.TrimSpace(key))
		u.RawQuery = q.Encode()
		return u.String(), kind, "", nil
	default:
		return "", "", "", fmt.Errorf("未知实时流")
	}
}

func cleanFacets(raw, fallback string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback, nil
	}
	if len(raw) > 80 || strings.ContainsAny(raw, " &/?#\n\r") {
		return "", fmt.Errorf("分面参数无效")
	}
	return raw, nil
}

func cleanPorts(raw string) (string, error) {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 1 || n > 65535 {
			return "", fmt.Errorf("端口无效")
		}
		out = append(out, strconv.Itoa(n))
		if len(out) > 20 {
			return "", fmt.Errorf("端口过多")
		}
	}
	if len(out) == 0 {
		return "", fmt.Errorf("请填写端口")
	}
	return strings.Join(out, ","), nil
}

func cleanCountries(raw string) (string, error) {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.ToUpper(strings.TrimSpace(part))
		if part == "" {
			continue
		}
		if len(part) != 2 || !isLetters(part) {
			return "", fmt.Errorf("国家代码无效")
		}
		out = append(out, part)
		if len(out) > 20 {
			return "", fmt.Errorf("国家过多")
		}
	}
	if len(out) == 0 {
		return "", fmt.Errorf("请填写国家代码")
	}
	return strings.Join(out, ","), nil
}

func isLetters(value string) bool {
	for _, r := range value {
		if !unicode.IsLetter(r) {
			return false
		}
	}
	return true
}

func streamDebug(line string) bool {
	var probe struct {
		Event string `json:"event"`
	}
	if err := json.Unmarshal([]byte(line), &probe); err != nil {
		return false
	}
	return probe.Event == "debug"
}

func streamError(line string) string {
	var probe struct {
		Error string `json:"error"`
		IPStr string `json:"ip_str"`
		Port  int    `json:"port"`
	}
	if err := json.Unmarshal([]byte(line), &probe); err != nil {
		return ""
	}
	if probe.Error != "" && probe.IPStr == "" && probe.Port == 0 {
		return probe.Error
	}
	return ""
}

func facetGroups(raw map[string]json.RawMessage, latest bool) []FacetGroup {
	if len(raw) == 0 {
		return []FacetGroup{}
	}
	names := make([]string, 0, len(raw))
	for name := range raw {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]FacetGroup, 0, len(names))
	for _, name := range names {
		group, ok := oneFacet(name, raw[name], latest)
		if ok {
			out = append(out, group)
		}
	}
	return out
}

func oneFacet(name string, raw json.RawMessage, latest bool) (FacetGroup, bool) {
	var rows []json.RawMessage
	if err := json.Unmarshal(raw, &rows); err != nil || len(rows) == 0 {
		return FacetGroup{}, false
	}
	var probe struct {
		Values json.RawMessage `json:"values"`
	}
	_ = json.Unmarshal(rows[0], &probe)
	if len(probe.Values) > 0 && string(probe.Values) != "null" {
		pick := rows[0]
		if latest {
			pick = rows[len(rows)-1]
		}
		var bucket struct {
			Key    string       `json:"key"`
			Values []FacetValue `json:"values"`
		}
		if err := json.Unmarshal(pick, &bucket); err != nil {
			return FacetGroup{}, false
		}
		return FacetGroup{Name: name, Month: bucket.Key, Values: clipValues(bucket.Values)}, true
	}
	var values []FacetValue
	if err := json.Unmarshal(raw, &values); err != nil {
		return FacetGroup{}, false
	}
	return FacetGroup{Name: name, Values: clipValues(values)}, true
}

func clipValues(values []FacetValue) []FacetValue {
	out := make([]FacetValue, 0, len(values))
	for _, item := range values {
		item.Value = strings.TrimSpace(item.Value)
		if item.Value == "" {
			continue
		}
		out = append(out, item)
		if len(out) == 8 {
			break
		}
	}
	if out == nil {
		return []FacetValue{}
	}
	return out
}
