package vendor_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"harbor-asset/internal/vendor"
)

func TestShodanPlainPortUsesHTTP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/shodan/host/search" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total": 2,
				"matches": []map[string]any{
					{"ip_str": "203.0.113.8", "port": 8080, "product": "Harbor", "hostnames": []string{"registry.example"}},
					{"ip_str": "203.0.113.9", "port": 8443, "product": "Harbor", "hostnames": []string{"tls.example"}, "ssl": map[string]any{"cert": map[string]any{}}},
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ip_str":    "203.0.113.8",
			"hostnames": []string{"registry.example"},
			"data": []map[string]any{{
				"port": 8080, "product": "Harbor",
			}},
		})
	}))
	defer srv.Close()
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	page, err := vendor.ShodanSearch(context.Background(), client, srv.URL, "k", `product:"Harbor"`, 1)
	if err != nil {
		t.Fatal(err)
	}
	if page.Items[0].HarborURL != "http://registry.example:8080" {
		t.Fatalf("plain url %s", page.Items[0].HarborURL)
	}
	if page.Items[1].HarborURL != "https://tls.example:8443" {
		t.Fatalf("tls url %s", page.Items[1].HarborURL)
	}
	view, err := vendor.ShodanHost(context.Background(), client, srv.URL, "k", "203.0.113.8")
	if err != nil {
		t.Fatal(err)
	}
	hit, ok := vendor.HarborHit(view, 8080)
	if !ok || hit.HarborURL != "http://registry.example:8080" {
		t.Fatalf("hit %+v ok %v", hit, ok)
	}
}
