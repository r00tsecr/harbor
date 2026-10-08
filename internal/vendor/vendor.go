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
	"strconv"
	"strings"
	"time"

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
	Stream string
	Trends string
	FOFA   string
	Hunter string
}

// DefaultBases are the public vendor endpoints.
func DefaultBases() Bases {
	return Bases{
		Shodan: "https://api.shodan.io",
		Stream: "https://stream.shodan.io",
		Trends: "https://trends.shodan.io",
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
		hits, _, _, err := searchShodanPage(ctx, client, bases.Shodan, creds.APIKey, query, 1)
		return hits, err
	case "fofa":
		if strings.TrimSpace(creds.Email) == "" {
			return nil, fmt.Errorf("FOFA 需要 email 和 apikey")
		}
		hits, _, _, err := searchFOFAPage(ctx, client, bases.FOFA, creds, query, 1, SurveyPageSize)
		return hits, err
	case "hunter":
		hits, _, _, err := searchHunterPage(ctx, client, bases.Hunter, creds.APIKey, query, 1)
		return hits, err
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

// DefaultQuery is the Harbor query used when the operator leaves a platform query empty.
func DefaultQuery(source string) string {
	return defaultQuery(strings.ToLower(strings.TrimSpace(source)))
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

// SurveyPageSize is the page size Shodan, Hunter, and a single FOFA preview use.
// Shodan returns at most 100 matches per request. One query credit covers one such page.
const SurveyPageSize = 100

// A FOFA survey call reads one window of fofaSurveyPageSize rows.
// One survey uses at most fofaSurveyQueries calls, and fewer when the account reports a smaller non-negative remainder.
var (
	fofaSurveyPageSize = 10000
	fofaSurveyQueries  = 200
)

// SearchSurvey reads the Harbor origins a platform still has for the query.
// Shodan and Hunter walk pages of SurveyPageSize until a short page, until the
// total reported on the first page is covered, or until the request is cancelled.
// A later page can raise that total by at most one page. A page that still fails
// after retries is skipped. Three failed pages in a row stop the walk and return
// the rows already read with that error. A search cursor that has expired ends the walk.
// FOFA reads one window of fofaSurveyPageSize rows per call. A larger total
// continues with before set to the oldest lastupdatetime in that window, and
// stops once the first call's size is covered, at most fofaSurveyQueries calls.
// matched is that first size when the platform reports one.
func SearchSurvey(ctx context.Context, client *http.Client, bases Bases, source string, creds Creds, query string) ([]Hit, int, error) {
	if client == nil {
		client = http.DefaultClient
	}
	source = strings.ToLower(strings.TrimSpace(source))
	if strings.TrimSpace(creds.APIKey) == "" {
		return nil, 0, fmt.Errorf("%s: 缺少 apikey", sourceName(source))
	}
	if strings.TrimSpace(query) == "" {
		query = defaultQuery(source)
	}
	if source == "fofa" && strings.TrimSpace(creds.Email) == "" {
		return nil, 0, fmt.Errorf("FOFA 需要 email 和 apikey")
	}
	if source == "fofa" {
		return searchFOFACovered(ctx, client, bases.FOFA, creds, query)
	}
	var all []Hit
	var matched, seen int
	var pageErr error
	missed := 0
	for page := 1; ; page++ {
		if err := ctx.Err(); err != nil {
			if len(all) == 0 {
				return nil, 0, err
			}
			return dedupeHits(all), matchedOrSeen(matched, seen), err
		}
		hits, raw, total, err := searchSurveyPage(ctx, client, bases, source, creds, query, page)
		if err != nil {
			if len(all) == 0 || strings.Contains(err.Error(), "已用完") || cursorExpired(err) {
				if cursorExpired(err) && matched > 0 && seen+SurveyPageSize >= matched {
					return dedupeHits(all), matched, nil
				}
				return dedupeHits(all), matchedOrSeen(matched, seen), err
			}
			pageErr = err
			missed++
			if missed >= 3 {
				return dedupeHits(all), matchedOrSeen(matched, seen), err
			}
			if err := waitSurvey(ctx, time.Second); err != nil {
				return dedupeHits(all), matchedOrSeen(matched, seen), err
			}
			continue
		}
		missed = 0
		matched = growSurveyTotal(matched, total)
		all = append(all, hits...)
		seen += raw
		if surveyDone(raw, seen, matched, SurveyPageSize) {
			break
		}
		if err := waitSurvey(ctx, time.Second); err != nil {
			return dedupeHits(all), matchedOrSeen(matched, seen), err
		}
	}
	return dedupeHits(all), matchedOrSeen(matched, seen), pageErr
}

func waitSurvey(ctx context.Context, pause time.Duration) error {
	timer := time.NewTimer(pause)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func matchedOrSeen(matched, seen int) int {
	if matched > 0 {
		return matched
	}
	return seen
}

// growSurveyTotal keeps the total reported by the first page.
// A later page may move that total by at most one page as the index changes.
func growSurveyTotal(matched, total int) int {
	if total <= 0 {
		return matched
	}
	if matched == 0 || (total > matched && total-matched <= SurveyPageSize) {
		return total
	}
	return matched
}

func cursorExpired(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "cursor timed out") || strings.Contains(msg, "restart the search")
}

func searchSurveyPage(ctx context.Context, client *http.Client, bases Bases, source string, creds Creds, query string, page int) ([]Hit, int, int, error) {
	var last error
	for attempt := 0; attempt < 5; attempt++ {
		if attempt > 0 {
			wait := time.Duration(1<<(attempt-1)) * time.Second
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, 0, 0, ctx.Err()
			case <-timer.C:
			}
		}
		hits, raw, total, err := searchOnePage(ctx, client, bases, source, creds, query, page)
		if err == nil || !retryableVendor(err) {
			return hits, raw, total, err
		}
		last = err
	}
	return nil, 0, 0, last
}

func searchOnePage(ctx context.Context, client *http.Client, bases Bases, source string, creds Creds, query string, page int) ([]Hit, int, int, error) {
	switch source {
	case "shodan":
		return searchShodanPage(ctx, client, bases.Shodan, creds.APIKey, query, page)
	case "fofa":
		return searchFOFAPage(ctx, client, bases.FOFA, creds, query, page, fofaSurveyPageSize)
	case "hunter":
		return searchHunterPage(ctx, client, bases.Hunter, creds.APIKey, query, page)
	default:
		return nil, 0, 0, fmt.Errorf("未知数据源")
	}
}

func surveyDone(raw, seen, matched, pageSize int) bool {
	if pageSize < 1 {
		pageSize = SurveyPageSize
	}
	return raw < pageSize || (matched > 0 && seen >= matched)
}

func retryableVendor(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "已用完") || strings.Contains(msg, "cursor timed out") || strings.Contains(msg, "restart the search") {
		return false
	}
	if strings.Contains(msg, "429") || strings.Contains(msg, "rate limit") || strings.Contains(msg, "too many") || strings.Contains(msg, "频繁") || strings.Contains(msg, "过快") {
		return true
	}
	if strings.Contains(msg, "deadline exceeded") || strings.Contains(msg, "client.timeout") || strings.Contains(msg, "awaiting headers") {
		return true
	}
	if strings.Contains(msg, "500") || strings.Contains(msg, "503") || strings.Contains(msg, "eof") || strings.Contains(msg, "connection reset") || strings.Contains(msg, "broken pipe") {
		return true
	}
	for _, code := range []string{"501", "502", "504"} {
		if strings.Contains(msg, code) {
			return true
		}
	}
	return false
}

func searchShodanPage(ctx context.Context, client *http.Client, base, key, query string, page int) ([]Hit, int, int, error) {
	if page < 1 {
		page = 1
	}
	u, err := url.Parse(strings.TrimRight(base, "/") + "/shodan/host/search")
	if err != nil {
		return nil, 0, 0, err
	}
	q := u.Query()
	q.Set("key", key)
	q.Set("query", query)
	q.Set("page", strconv.Itoa(page))
	u.RawQuery = q.Encode()
	var parsed struct {
		Error   string `json:"error"`
		Total   int    `json:"total"`
		Matches []struct {
			IPStr     string          `json:"ip_str"`
			Port      int             `json:"port"`
			Hostnames []string        `json:"hostnames"`
			Org       string          `json:"org"`
			SSL       json.RawMessage `json:"ssl"`
		} `json:"matches"`
	}
	if err := getVendor(ctx, client, u.String(), &parsed); err != nil {
		return nil, 0, 0, fmt.Errorf("Shodan: %w", err)
	}
	if parsed.Error != "" {
		return nil, 0, 0, fmt.Errorf("Shodan: %s", parsed.Error)
	}
	hits := make([]Hit, 0, len(parsed.Matches))
	for _, m := range parsed.Matches {
		host := strings.TrimSpace(m.IPStr)
		if len(m.Hostnames) > 0 && strings.TrimSpace(m.Hostnames[0]) != "" {
			host = strings.TrimSpace(m.Hostnames[0])
		}
		tlsOn, subjectO, subjectCN := sslSubject(m.SSL)
		raw := endpointURL(host, m.Port, tlsOn)
		harborURL, err := model.NormalizeHarborURL(raw)
		if err != nil {
			continue
		}
		company := subjectO
		if company == "" {
			company = strings.TrimSpace(m.Org)
		}
		domains := append([]string{}, m.Hostnames...)
		if subjectCN != "" {
			domains = append(domains, subjectCN)
		}
		hits = append(hits, Hit{
			HarborURL: harborURL,
			Company:   company,
			Domains:   model.DomainList(domains),
			Source:    "shodan",
		})
	}
	return dedupeHits(hits), len(parsed.Matches), parsed.Total, nil
}

func searchFOFAPage(ctx context.Context, client *http.Client, base string, creds Creds, query string, page, size int) ([]Hit, int, int, error) {
	hits, raw, total, _, err := fetchFOFASurvey(ctx, client, base, creds, query, page, size)
	return hits, raw, total, err
}

func fetchFOFASurvey(ctx context.Context, client *http.Client, base string, creds Creds, query string, page, size int) ([]Hit, int, int, string, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = SurveyPageSize
	}
	u, err := url.Parse(strings.TrimRight(base, "/") + "/api/v1/search/all")
	if err != nil {
		return nil, 0, 0, "", err
	}
	q := u.Query()
	q.Set("email", strings.TrimSpace(creds.Email))
	q.Set("key", creds.APIKey)
	q.Set("qbase64", base64.URLEncoding.EncodeToString([]byte(query)))
	q.Set("fields", fofaSurveyFields)
	q.Set("size", strconv.Itoa(size))
	q.Set("page", strconv.Itoa(page))
	u.RawQuery = q.Encode()
	var parsed struct {
		Error   any        `json:"error"`
		Errmsg  string     `json:"errmsg"`
		Size    int        `json:"size"`
		Results [][]string `json:"results"`
	}
	if err := getVendor(ctx, client, u.String(), &parsed); err != nil {
		return nil, 0, 0, "", fmt.Errorf("FOFA: %w", err)
	}
	if fofaFailed(parsed.Error) {
		msg := strings.TrimSpace(parsed.Errmsg)
		if msg == "" {
			msg = "请求被拒绝"
		}
		return nil, 0, 0, "", fmt.Errorf("FOFA: %s", msg)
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
	return dedupeHits(hits), len(parsed.Results), parsed.Size, oldestFOFAUpdate(parsed.Results), nil
}

// oldestFOFAUpdate is the earliest non-empty lastupdatetime in a FOFA result page.
// The field is the fifth survey column. Rows without a parseable time are ignored.
func oldestFOFAUpdate(rows [][]string) string {
	var oldest string
	var oldestAt time.Time
	for _, row := range rows {
		if len(row) < 5 {
			continue
		}
		at, ok := parseFOFATime(row[4])
		if !ok {
			continue
		}
		if oldest == "" || at.Before(oldestAt) {
			oldest = strings.TrimSpace(row[4])
			oldestAt = at
		}
	}
	return oldest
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

func searchHunterPage(ctx context.Context, client *http.Client, base, key, query string, page int) ([]Hit, int, int, error) {
	if page < 1 {
		page = 1
	}
	u, err := url.Parse(strings.TrimRight(base, "/") + "/openApi/search")
	if err != nil {
		return nil, 0, 0, err
	}
	q := u.Query()
	q.Set("api-key", key)
	q.Set("search", base64.StdEncoding.EncodeToString([]byte(query)))
	q.Set("page", strconv.Itoa(page))
	q.Set("page_size", strconv.Itoa(SurveyPageSize))
	u.RawQuery = q.Encode()
	var parsed struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Total int `json:"total"`
			Arr   []struct {
				URL     string `json:"url"`
				IP      string `json:"ip"`
				Port    int    `json:"port"`
				Domain  string `json:"domain"`
				Company string `json:"company"`
			} `json:"arr"`
		} `json:"data"`
	}
	if err := getVendor(ctx, client, u.String(), &parsed); err != nil {
		return nil, 0, 0, fmt.Errorf("Hunter: %w", err)
	}
	if parsed.Code != http.StatusOK && parsed.Code != 0 {
		msg := strings.TrimSpace(parsed.Message)
		if msg == "" {
			msg = "请求被拒绝"
		}
		return nil, 0, 0, fmt.Errorf("Hunter: %s", msg)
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
	return dedupeHits(hits), len(parsed.Data.Arr), parsed.Data.Total, nil
}

// dedupeHits keeps one row per normalized Harbor URL and folds later company and domains into it.
func dedupeHits(hits []Hit) []Hit {
	if len(hits) == 0 {
		return []Hit{}
	}
	seen := map[string]int{}
	out := make([]Hit, 0, len(hits))
	for _, hit := range hits {
		if i, ok := seen[hit.HarborURL]; ok {
			if out[i].Company == "" {
				out[i].Company = hit.Company
			}
			out[i].Domains = model.DomainList(append(append([]string{}, out[i].Domains...), hit.Domains...))
			continue
		}
		seen[hit.HarborURL] = len(out)
		out = append(out, hit)
	}
	return out
}

func hostWithPort(host string, port int) string {
	return endpointURL(host, port, port != 80)
}

// endpointURL chooses http for port 80 and for other ports that presented no TLS certificate.
// Port 443 stays https.
func endpointURL(host string, port int, tlsOn bool) string {
	host = strings.TrimSpace(host)
	if host == "" {
		return ""
	}
	if strings.Contains(host, "://") {
		return host
	}
	scheme := "http"
	if port == 443 || (tlsOn && port != 80) {
		scheme = "https"
	}
	if port > 0 && port != 443 && port != 80 && !strings.Contains(host, ":") {
		host = fmt.Sprintf("%s:%d", host, port)
	}
	return scheme + "://" + host
}

func sslSubject(raw json.RawMessage) (tlsOn bool, org, cn string) {
	if len(raw) == 0 || string(raw) == "null" {
		return false, "", ""
	}
	var parsed struct {
		Cert struct {
			Subject struct {
				O  string `json:"O"`
				CN string `json:"CN"`
			} `json:"subject"`
		} `json:"cert"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return true, "", ""
	}
	return true, strings.TrimSpace(parsed.Cert.Subject.O), strings.TrimSpace(parsed.Cert.Subject.CN)
}

func getVendor(ctx context.Context, client *http.Client, endpoint string, dest any) error {
	if client == nil {
		client = http.DefaultClient
	}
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
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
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
		return fmt.Errorf("%s: %s", resp.Status, msg)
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
