package vendor

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func TestFOFABrowseKeepsOtherServices(t *testing.T) {
	var searches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("email") != "mapper@example.com" || r.URL.Query().Get("key") != "fofa-key" {
			t.Errorf("creds email=%s key set=%t", r.URL.Query().Get("email"), r.URL.Query().Get("key") != "")
		}
		switch r.URL.Path {
		case "/api/v1/search/all":
			searches.Add(1)
			if r.URL.Query().Get("size") != strconv.Itoa(fofaBrowseSize) || r.URL.Query().Get("page") != "2" {
				t.Errorf("browse size=%s page=%s", r.URL.Query().Get("size"), r.URL.Query().Get("page"))
			}
			if r.URL.Query().Get("fields") != fofaBrowseFields || r.URL.Query().Get("full") != "" {
				t.Errorf("fields=%s full=%s", r.URL.Query().Get("fields"), r.URL.Query().Get("full"))
			}
			raw, err := base64.URLEncoding.DecodeString(r.URL.Query().Get("qbase64"))
			if err != nil || string(raw) != `port="443"` {
				t.Errorf("query %q err %v", raw, err)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": false,
				"size":  1400,
				"results": [][]string{
					fofaRow("https://harbor.example.test:8443", "203.0.113.10", "8443", "https", "harbor.example.test", "Harbor", "nginx", "Harbor", "示例机构", "China", "Hangzhou", "2026-10-01"),
					fofaRow("https://harbor.example.test:8443", "203.0.113.10", "8443", "https", "extra.example", "Harbor", "nginx", "Harbor", "示例机构", "China", "Hangzhou", "2026-10-01"),
					fofaRow("http://203.0.113.50", "203.0.113.50", "80", "http", "", "Welcome", "nginx", "", "其他", "China", "Beijing", "2026-10-02"),
					fofaRow("https://203.0.113.51", "203.0.113.51", "443", "https", "docs.example", "Harbor", "nginx", "", "文档", "United States", "Austin", "2026-10-03"),
					fofaRow("not a host", "", "", "", "", "", "", "", "", "", "", ""),
				},
			})
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	page, err := FOFASearch(context.Background(), srv.Client(), srv.URL, Creds{Email: "mapper@example.com", APIKey: "fofa-key"}, `port="443"`, 2)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1400 || page.Page != 2 || len(page.Items) != 3 || searches.Load() != 1 {
		t.Fatalf("page=%+v searches=%d", page, searches.Load())
	}
	var harbor, nginx, titled int
	for _, item := range page.Items {
		switch item.IP {
		case "203.0.113.10":
			harbor++
			if !item.Harbor || item.Port != 8443 || item.HarborURL != "https://harbor.example.test:8443" || item.Product != "Harbor" || item.Org != "示例机构" {
				t.Fatalf("harbor row %+v", item)
			}
			if len(item.Hostnames) != 2 {
				t.Fatalf("hostnames %+v", item.Hostnames)
			}
		case "203.0.113.50":
			nginx++
			if item.Harbor || item.HarborURL != "" || item.Product != "nginx" {
				t.Fatalf("nginx row %+v", item)
			}
		case "203.0.113.51":
			titled++
			if !item.Harbor || item.Product != "nginx" {
				t.Fatalf("title row %+v", item)
			}
		default:
			t.Fatalf("unexpected row %+v", item)
		}
	}
	if harbor != 1 || nginx != 1 || titled != 1 {
		t.Fatalf("rows harbor=%d nginx=%d titled=%d", harbor, nginx, titled)
	}

	if _, err := FOFASearch(context.Background(), srv.Client(), srv.URL, Creds{}, `port="443"`, 1); err == nil || searches.Load() != 1 {
		t.Fatalf("empty creds err=%v searches=%d", err, searches.Load())
	}
	if _, err := FOFASearch(context.Background(), srv.Client(), srv.URL, Creds{Email: "mapper@example.com", APIKey: "fofa-key"}, "  ", 1); err == nil || searches.Load() != 1 {
		t.Fatalf("empty query err=%v searches=%d", err, searches.Load())
	}
}

func TestFOFAStatsHostAndHarborHit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/search/stats":
			if r.URL.Query().Get("fields") != fofaStatsFields || r.URL.Query().Get("size") != "" {
				t.Errorf("stats fields=%s size=%s", r.URL.Query().Get("fields"), r.URL.Query().Get("size"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": false,
				"size":  6312,
				"aggs": map[string]any{
					"country":         []map[string]any{{"count": 40, "name": "US"}, {"count": 100, "name": "CN"}, {"count": 1, "name": ""}},
					"as_organization": []map[string]any{{"count": 8, "name": "示例机构"}},
					"port":            []map[string]any{{"count": 9, "name": 443}, {"count": 4, "name": 80}},
				},
			})
		case "/api/v1/host/203.0.113.10":
			if r.URL.Query().Get("detail") != "true" {
				t.Errorf("detail=%s", r.URL.Query().Get("detail"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error":        false,
				"org":          "示例机构",
				"country_name": "China",
				"domain":       []string{"harbor.example.test"},
				"ports": []map[string]any{
					{"port": 8443, "protocol": "https", "products": []map[string]any{{"product": "Harbor", "version": "2.11"}}},
					{"port": 22, "protocol": "ssh", "products": []map[string]any{{"product": "OpenSSH"}}},
				},
			})
		case "/api/v1/search/all":
			if r.URL.Query().Get("size") != strconv.Itoa(fofaConfirmSize) {
				t.Errorf("confirm size=%s", r.URL.Query().Get("size"))
			}
			raw, err := base64.URLEncoding.DecodeString(r.URL.Query().Get("qbase64"))
			if err != nil {
				t.Errorf("qbase64: %v", err)
			}
			query := string(raw)
			if strings.Contains(query, "203.0.113.10") {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": false,
					"size":  1,
					"results": [][]string{
						fofaRow("https://harbor.example.test:8443", "203.0.113.10", "8443", "https", "harbor.example.test", "login", "nginx", "", "示例机构", "China", "Hangzhou", "2026-10-01"),
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"error": false, "size": 0, "results": [][]string{}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	creds := Creds{Email: "mapper@example.com", APIKey: "fofa-key"}

	stats, err := FOFAStats(context.Background(), srv.Client(), srv.URL, creds, `app="Harbor"`)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Total != 6312 || len(stats.Facets) != 3 || stats.Facets[0].Name != "country" || stats.Facets[0].Values[0].Value != "CN" || stats.Facets[0].Values[0].Count != 100 {
		t.Fatalf("stats %+v", stats)
	}
	if stats.Facets[2].Name != "port" || stats.Facets[2].Values[0].Value != "443" {
		t.Fatalf("port facet %+v", stats.Facets)
	}

	view, err := FOFAHost(context.Background(), srv.Client(), srv.URL, creds, "203.0.113.10")
	if err != nil {
		t.Fatal(err)
	}
	if view.Org != "示例机构" || len(view.Ports) != 2 || !view.Ports[0].Harbor || view.Ports[0].HarborURL != "https://harbor.example.test:8443" || view.Ports[1].Harbor {
		t.Fatalf("host %+v", view)
	}

	hit, ok, err := FOFAHarborHit(context.Background(), srv.Client(), srv.URL, creds, "203.0.113.10", 8443)
	if err != nil || !ok || hit.HarborURL != "https://harbor.example.test:8443" || hit.Source != "fofa" || hit.Company != "示例机构" {
		t.Fatalf("hit ok=%v err=%v %+v", ok, err, hit)
	}
	_, ok, err = FOFAHarborHit(context.Background(), srv.Client(), srv.URL, creds, "203.0.113.50", 80)
	if err != nil || ok {
		t.Fatalf("nginx hit ok=%v err=%v", ok, err)
	}
	if _, _, err := FOFAHarborHit(context.Background(), srv.Client(), srv.URL, creds, "not-an-ip", 80); err == nil {
		t.Fatal("invalid ip accepted")
	}
}

func fofaRow(host, ip, port, protocol, domain, title, server, product, org, country, city, updated string) []string {
	return []string{host, ip, port, protocol, domain, title, server, product, org, country, city, updated}
}
