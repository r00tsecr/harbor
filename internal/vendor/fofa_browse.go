package vendor

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"harbor-asset/internal/model"
)

const (
	fofaBrowseSize   = 100
	fofaConfirmSize  = 5
	fofaBrowseFields = "host,ip,port,protocol,domain,title,server,product,org,country_name,city,lastupdatetime"
	fofaStatsFields  = "country,as_organization,port"
)

// FOFASearch runs one browse page of an arbitrary FOFA query.
// Each page asks for 100 rows. Services that are not Harbor stay in the result.
// It does not write the asset store and does not contact the discovered hosts.
func FOFASearch(ctx context.Context, client *http.Client, base string, creds Creds, query string, page int) (SearchPage, error) {
	if page < 1 {
		page = 1
	}
	return fofaCollect(ctx, client, base, creds, query, page, fofaBrowseSize, false)
}

// FOFAHarborHit asks FOFA whether this IP and port is still a Harbor service.
// A matching row becomes an import hit. The asset store is left unchanged.
func FOFAHarborHit(ctx context.Context, client *http.Client, base string, creds Creds, ipRaw string, port int) (Hit, bool, error) {
	ip := net.ParseIP(strings.TrimSpace(ipRaw))
	if ip == nil {
		return Hit{}, false, fmt.Errorf("IP 无效")
	}
	if port < 1 || port > 65535 {
		return Hit{}, false, fmt.Errorf("端口无效")
	}
	query := fmt.Sprintf("ip=%q && port=%q && app=%q", ip.String(), strconv.Itoa(port), "Harbor")
	page, err := fofaCollect(ctx, client, base, creds, query, 1, fofaConfirmSize, true)
	if err != nil {
		return Hit{}, false, err
	}
	for _, item := range page.Items {
		if item.Port != port || item.HarborURL == "" || !sameHost(item.IP, ip.String()) {
			continue
		}
		return Hit{
			HarborURL: item.HarborURL,
			Company:   item.Company,
			Domains:   item.Domains,
			Source:    "fofa",
		}, true, nil
	}
	return Hit{}, false, nil
}

// FOFAStats aggregates one FOFA query. It returns totals and buckets, not hosts.
func FOFAStats(ctx context.Context, client *http.Client, base string, creds Creds, query string) (CountPage, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return CountPage{}, fmt.Errorf("请填写查询")
	}
	endpoint, err := fofaEndpoint(base, "/api/v1/search/stats", creds, query, url.Values{
		"fields": {fofaStatsFields},
	})
	if err != nil {
		return CountPage{}, err
	}
	var parsed struct {
		Error  any                        `json:"error"`
		Errmsg string                     `json:"errmsg"`
		Size   int                        `json:"size"`
		Aggs   map[string]json.RawMessage `json:"aggs"`
	}
	if err := getVendor(ctx, client, endpoint, &parsed); err != nil {
		return CountPage{}, fmt.Errorf("FOFA: %w", err)
	}
	if err := fofaResultError(parsed.Error, parsed.Errmsg); err != nil {
		return CountPage{}, err
	}
	return CountPage{Query: query, Total: int64(parsed.Size), Facets: fofaFacetGroups(parsed.Aggs)}, nil
}

// FOFAHost loads one IP from FOFA, including the ports on that host.
func FOFAHost(ctx context.Context, client *http.Client, base string, creds Creds, ipRaw string) (HostView, error) {
	ip := net.ParseIP(strings.TrimSpace(ipRaw))
	if ip == nil {
		return HostView{}, fmt.Errorf("IP 无效")
	}
	endpoint, err := fofaEndpoint(base, "/api/v1/host/"+url.PathEscape(ip.String()), creds, "", url.Values{
		"detail": {"true"},
	})
	if err != nil {
		return HostView{}, err
	}
	var parsed struct {
		Error       any             `json:"error"`
		Errmsg      string          `json:"errmsg"`
		Org         string          `json:"org"`
		CountryName string          `json:"country_name"`
		Domain      json.RawMessage `json:"domain"`
		Product     json.RawMessage `json:"product"`
		Ports       []struct {
			Port     int    `json:"port"`
			Protocol string `json:"protocol"`
			Products []struct {
				Product string `json:"product"`
				Version string `json:"version"`
			} `json:"products"`
		} `json:"ports"`
		PortList []int `json:"port"`
	}
	if err := getVendor(ctx, client, endpoint, &parsed); err != nil {
		return HostView{}, fmt.Errorf("FOFA: %w", err)
	}
	if err := fofaResultError(parsed.Error, parsed.Errmsg); err != nil {
		return HostView{}, err
	}
	view := HostView{
		IP:        ip.String(),
		Org:       strings.TrimSpace(parsed.Org),
		Country:   strings.TrimSpace(parsed.CountryName),
		Hostnames: stringList(parsed.Domain),
		Ports:     []HostPort{},
	}
	hostProducts := stringList(parsed.Product)
	if len(parsed.Ports) == 0 {
		for _, port := range parsed.PortList {
			if port <= 0 {
				continue
			}
			view.Ports = append(view.Ports, fofaHostPort(ip.String(), port, "", hostProducts, nil, view.Hostnames))
		}
		return view, nil
	}
	for _, row := range parsed.Ports {
		if row.Port <= 0 {
			continue
		}
		names := make([]string, 0, len(row.Products))
		versions := make([]string, 0, len(row.Products))
		for _, product := range row.Products {
			if name := strings.TrimSpace(product.Product); name != "" {
				names = append(names, name)
			}
			if version := strings.TrimSpace(product.Version); version != "" {
				versions = append(versions, version)
			}
		}
		if len(names) == 0 {
			names = hostProducts
		}
		view.Ports = append(view.Ports, fofaHostPort(ip.String(), row.Port, row.Protocol, names, versions, view.Hostnames))
	}
	return view, nil
}

func fofaCollect(ctx context.Context, client *http.Client, base string, creds Creds, query string, page, size int, forceHarbor bool) (SearchPage, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return SearchPage{}, fmt.Errorf("请填写查询")
	}
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = fofaBrowseSize
	}
	endpoint, err := fofaEndpoint(base, "/api/v1/search/all", creds, query, url.Values{
		"fields": {fofaBrowseFields},
		"size":   {strconv.Itoa(size)},
		"page":   {strconv.Itoa(page)},
	})
	if err != nil {
		return SearchPage{}, err
	}
	var parsed struct {
		Error   any        `json:"error"`
		Errmsg  string     `json:"errmsg"`
		Size    int        `json:"size"`
		Results [][]string `json:"results"`
	}
	if err := getVendor(ctx, client, endpoint, &parsed); err != nil {
		return SearchPage{}, fmt.Errorf("FOFA: %w", err)
	}
	if err := fofaResultError(parsed.Error, parsed.Errmsg); err != nil {
		return SearchPage{}, err
	}
	items := make([]Observation, 0, len(parsed.Results))
	for _, row := range parsed.Results {
		item, ok := observationFromFOFA(row, forceHarbor)
		if ok {
			items = append(items, item)
		}
	}
	return SearchPage{Query: query, Total: parsed.Size, Page: page, Items: dedupeObservations(items)}, nil
}

func fofaEndpoint(base, path string, creds Creds, query string, extra url.Values) (string, error) {
	if strings.TrimSpace(creds.APIKey) == "" || strings.TrimSpace(creds.Email) == "" {
		return "", fmt.Errorf("FOFA: 缺少 email 或 apikey")
	}
	if strings.TrimSpace(base) == "" {
		return "", fmt.Errorf("FOFA: 缺少接口地址")
	}
	u, err := url.Parse(strings.TrimRight(base, "/") + path)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("email", strings.TrimSpace(creds.Email))
	q.Set("key", strings.TrimSpace(creds.APIKey))
	if strings.TrimSpace(query) != "" {
		q.Set("qbase64", base64.URLEncoding.EncodeToString([]byte(query)))
	}
	for key, values := range extra {
		for _, value := range values {
			q.Set(key, value)
		}
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func fofaResultError(flag any, errmsg string) error {
	if !fofaFailed(flag) {
		return nil
	}
	msg := strings.TrimSpace(errmsg)
	if msg == "" {
		msg = "请求被拒绝"
	}
	return fmt.Errorf("FOFA: %s", msg)
}

func observationFromFOFA(row []string, forceHarbor bool) (Observation, bool) {
	host := fofaCol(row, "host")
	ipText := fofaCol(row, "ip")
	protocol := fofaCol(row, "protocol")
	endpoint := fofaBrowseURL(host, ipText, protocol, fofaCol(row, "port"))
	port := portOf(fofaCol(row, "port"), endpoint)
	ip := fofaIP(ipText, endpoint)
	if ip == "" || port <= 0 {
		return Observation{}, false
	}
	product := fofaCol(row, "product")
	server := fofaCol(row, "server")
	title := fofaCol(row, "title")
	org := fofaCol(row, "org")
	domain := fofaCol(row, "domain")
	named := containsHarbor(product) || containsHarbor(server) || containsHarbor(title)
	item := Observation{
		IP:        ip,
		Port:      port,
		Transport: protocol,
		Hostnames: model.DomainList([]string{domain}),
		Org:       org,
		Product:   product,
		Country:   fofaCol(row, "country_name"),
		City:      fofaCol(row, "city"),
		Title:     clip(title, 180),
		Timestamp: fofaCol(row, "lastupdatetime"),
		CPEs:      []string{},
		Tags:      []string{},
	}
	if item.Product == "" {
		item.Product = server
	}
	if named || forceHarbor {
		if harborURL, err := model.NormalizeHarborURL(endpoint); err == nil {
			item.Harbor = true
			item.HarborURL = harborURL
			item.Company = org
			item.Domains = item.Hostnames
		}
	}
	return item, true
}

func fofaHostPort(ip string, port int, protocol string, names, versions, hostnames []string) HostPort {
	label := ""
	harbor := false
	for _, name := range uniqStrings(names) {
		if containsHarbor(name) {
			label = name
			harbor = true
			break
		}
		if label == "" {
			label = name
		}
	}
	version := ""
	if len(versions) > 0 {
		version = versions[0]
	}
	portView := HostPort{
		Port:      port,
		Transport: strings.TrimSpace(protocol),
		Product:   label,
		Version:   version,
		CPEs:      []string{},
		Tags:      []string{},
		Harbor:    harbor,
		Banner:    clip(strings.TrimSpace(protocol+" "+strings.Join(uniqStrings(names), " ")), 240),
	}
	if harbor {
		if harborURL, err := model.NormalizeHarborURL(fofaServiceURL(ip, port, protocol, hostnames)); err == nil {
			portView.HarborURL = harborURL
		}
	}
	return portView
}

func fofaBrowseURL(host, ip, protocol, portText string) string {
	raw := strings.TrimSpace(host)
	if raw == "" {
		raw = strings.TrimSpace(ip)
	}
	if raw == "" {
		return ""
	}
	port, _ := strconv.Atoi(strings.TrimSpace(portText))
	if strings.Contains(raw, "://") {
		return raw
	}
	scheme := "https"
	if strings.EqualFold(protocol, "http") || (port == 80 && !strings.EqualFold(protocol, "https")) {
		scheme = "http"
	}
	if port > 0 && port != 80 && port != 443 && !hostHasPort(raw) {
		raw = net.JoinHostPort(raw, strconv.Itoa(port))
	}
	return scheme + "://" + raw
}

func fofaServiceURL(ip string, port int, protocol string, hostnames []string) string {
	host := strings.TrimSpace(ip)
	if len(hostnames) > 0 && strings.TrimSpace(hostnames[0]) != "" {
		host = strings.TrimSpace(hostnames[0])
	}
	tlsOn := strings.EqualFold(protocol, "https") || strings.EqualFold(protocol, "tls") || port == 443
	if strings.EqualFold(protocol, "http") {
		tlsOn = false
	}
	return endpointURL(host, port, tlsOn)
}

func fofaIP(ip, endpoint string) string {
	ip = strings.TrimSpace(ip)
	if net.ParseIP(ip) != nil {
		return ip
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return ""
	}
	host := u.Hostname()
	if net.ParseIP(host) != nil {
		return host
	}
	return host
}

func portOf(value, endpoint string) int {
	if n, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && n > 0 && n <= 65535 {
		return n
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return 0
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err == nil && n > 0 && n <= 65535 {
			return n
		}
	}
	if u.Scheme == "http" {
		return 80
	}
	if u.Scheme == "https" {
		return 443
	}
	return 0
}

func fofaCol(row []string, name string) string {
	fields := strings.Split(fofaBrowseFields, ",")
	for i, field := range fields {
		if field == name && i < len(row) {
			return strings.TrimSpace(row[i])
		}
	}
	return ""
}

func fofaFacetGroups(raw map[string]json.RawMessage) []FacetGroup {
	if len(raw) == 0 {
		return []FacetGroup{}
	}
	order := strings.Split(fofaStatsFields, ",")
	seen := map[string]struct{}{}
	groups := make([]FacetGroup, 0, len(raw))
	take := func(name string) {
		if _, ok := seen[name]; ok {
			return
		}
		body, ok := raw[name]
		if !ok {
			return
		}
		seen[name] = struct{}{}
		values := fofaFacetValues(body)
		if len(values) == 0 {
			return
		}
		groups = append(groups, FacetGroup{Name: name, Values: values})
	}
	for _, name := range order {
		take(name)
	}
	for name := range raw {
		take(name)
	}
	return groups
}

func fofaFacetValues(raw json.RawMessage) []FacetValue {
	var rows []struct {
		Count int `json:"count"`
		Name  any `json:"name"`
		Value any `json:"value"`
		Key   any `json:"key"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		return []FacetValue{}
	}
	out := make([]FacetValue, 0, len(rows))
	for _, row := range rows {
		text := scalarText(row.Name)
		if text == "" {
			text = scalarText(row.Value)
		}
		if text == "" {
			text = scalarText(row.Key)
		}
		if text == "" {
			continue
		}
		out = append(out, FacetValue{Value: text, Count: row.Count})
	}
	if len(out) > 1 {
		for i := 1; i < len(out); i++ {
			item := out[i]
			j := i
			for j > 0 && out[j-1].Count < item.Count {
				out[j] = out[j-1]
				j--
			}
			out[j] = item
		}
	}
	if len(out) > 8 {
		out = out[:8]
	}
	return out
}

func hostHasPort(host string) bool {
	if strings.HasPrefix(host, "[") {
		_, _, err := net.SplitHostPort(host)
		return err == nil
	}
	if strings.Count(host, ":") == 1 {
		_, _, err := net.SplitHostPort(host)
		return err == nil
	}
	return false
}

func sameHost(a, b string) bool {
	left, right := net.ParseIP(strings.TrimSpace(a)), net.ParseIP(strings.TrimSpace(b))
	if left != nil && right != nil {
		return left.Equal(right)
	}
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}
