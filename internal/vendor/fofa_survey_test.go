package vendor

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func quietFOFAPause(t *testing.T) {
	t.Helper()
	prev := fofaSurveyPause
	fofaSurveyPause = 0
	t.Cleanup(func() { fofaSurveyPause = prev })
}

func TestFOFASurveySplitsWhenTheWindowIsFull(t *testing.T) {
	quietFOFAPause(t)
	const total = 15000
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/info/my" {
			_ = json.NewEncoder(w).Encode(map[string]any{"error": false, "email": "mapper@example.com", "username": "mapper", "remain_api_query": -1})
			return
		}
		calls.Add(1)
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		size, _ := strconv.Atoi(r.URL.Query().Get("size"))
		if page != 1 || size != fofaSurveyPageSize {
			t.Errorf("page=%d size=%d", page, size)
		}
		raw, err := base64.URLEncoding.DecodeString(r.URL.Query().Get("qbase64"))
		if err != nil {
			t.Errorf("qbase64: %v", err)
			return
		}
		query := string(raw)
		var results [][]string
		reported := 0
		switch {
		case query == `app="Harbor"`:
			reported = total
			results = [][]string{{"https://root.example", "203.0.113.1", "root.example", "Harbor"}}
		case strings.Contains(query, `ip="0.0.0.0/4"`):
			reported = 2
			results = [][]string{
				{"https://a.example", "203.0.113.2", "a.example", "Harbor"},
				{"https://b.example", "203.0.113.3", "b.example", "Harbor"},
			}
		case strings.Contains(query, `ip="16.0.0.0/4"`):
			reported = 1
			results = [][]string{{"https://c.example", "203.0.113.4", "c.example", "Harbor"}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"error": false, "size": reported, "results": results})
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	hits, matched, err := SearchSurvey(ctx, srv.Client(), Bases{FOFA: srv.URL}, "fofa", Creds{APIKey: "k", Email: "mapper@example.com"}, `app="Harbor"`)
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 33 || matched != total || len(hits) != 3 {
		t.Fatalf("calls=%d matched=%d hits=%d", calls.Load(), matched, len(hits))
	}
	got := map[string]bool{}
	for _, hit := range hits {
		got[hit.HarborURL] = true
	}
	for _, want := range []string{"https://a.example", "https://b.example", "https://c.example"} {
		if !got[want] {
			t.Fatalf("missing %s in %v", want, got)
		}
	}
	if got["https://root.example"] {
		t.Fatal("root window was kept after the query was split")
	}
}

func TestFOFASurveyKeepsTheWindowWhenTheBudgetIsSpent(t *testing.T) {
	quietFOFAPause(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/info/my" {
			_ = json.NewEncoder(w).Encode(map[string]any{"error": false, "email": "mapper@example.com", "username": "mapper", "remain_api_query": 1})
			return
		}
		calls.Add(1)
		if r.URL.Query().Get("page") != "1" {
			t.Errorf("page %s", r.URL.Query().Get("page"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error":   false,
			"size":    fofaSurveyPageSize * 5,
			"results": [][]string{{"https://only.example", "203.0.113.10", "only.example", "Harbor"}},
		})
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	hits, matched, err := SearchSurvey(ctx, srv.Client(), Bases{FOFA: srv.URL}, "fofa", Creds{APIKey: "k", Email: "mapper@example.com"}, `app="Harbor"`)
	if err == nil || !strings.Contains(err.Error(), "已用完") {
		t.Fatalf("err = %v", err)
	}
	if calls.Load() != 1 || matched != fofaSurveyPageSize*5 || len(hits) != 1 {
		t.Fatalf("calls=%d matched=%d hits=%d", calls.Load(), matched, len(hits))
	}
}

func TestFOFASurveyStopsBeforeSearchingWhenQueriesAreSpent(t *testing.T) {
	quietFOFAPause(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/info/my" {
			_ = json.NewEncoder(w).Encode(map[string]any{"error": false, "email": "mapper@example.com", "username": "mapper", "remain_api_query": 0})
			return
		}
		calls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	hits, matched, err := SearchSurvey(ctx, srv.Client(), Bases{FOFA: srv.URL}, "fofa", Creds{APIKey: "k", Email: "mapper@example.com"}, `app="Harbor"`)
	if err == nil || !strings.Contains(err.Error(), "已用完") {
		t.Fatalf("err = %v", err)
	}
	if calls.Load() != 0 || matched != 0 || len(hits) != 0 {
		t.Fatalf("calls=%d matched=%d hits=%d", calls.Load(), matched, len(hits))
	}
}

func TestSplitFOFAPrefix(t *testing.T) {
	kids := splitFOFAPrefix(nil)
	if len(kids) != 32 {
		t.Fatalf("root children %d", len(kids))
	}
	found := false
	for _, n := range kids {
		if n.String() == "0.0.0.0/4" {
			found = true
		}
	}
	if !found {
		t.Fatal("missing 0.0.0.0/4")
	}
	_, block, err := net.ParseCIDR("16.0.0.0/4")
	if err != nil {
		t.Fatal(err)
	}
	kids = splitFOFAPrefix(block)
	if len(kids) != 16 || kids[0].String() != "16.0.0.0/8" || kids[15].String() != "31.0.0.0/8" {
		t.Fatalf("got %d from %s to %s", len(kids), kids[0].String(), kids[len(kids)-1].String())
	}
	_, wide, err := net.ParseCIDR("10.1.0.0/20")
	if err != nil {
		t.Fatal(err)
	}
	kids = splitFOFAPrefix(wide)
	if len(kids) != 16 || kids[0].String() != "10.1.0.0/24" || kids[15].String() != "10.1.15.0/24" {
		t.Fatalf("/20 children %s .. %s (%d)", kids[0].String(), kids[len(kids)-1].String(), len(kids))
	}
	_, leaf, err := net.ParseCIDR("10.1.2.0/24")
	if err != nil {
		t.Fatal(err)
	}
	if splitFOFAPrefix(leaf) != nil {
		t.Fatal("a /24 still split")
	}
	_, v6, err := net.ParseCIDR("2001:db8::/32")
	if err != nil {
		t.Fatal(err)
	}
	if splitFOFAPrefix(v6) != nil {
		t.Fatal("an IPv6 /32 still split")
	}
}

func TestShodanSurveyKeepsTheFirstTotal(t *testing.T) {
	var maxPage atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		maxPage.Store(int32(page))
		if page > 2 {
			t.Errorf("page %d", page)
		}
		total := 150
		if page == 2 {
			total = 5000000
		}
		matches := make([]map[string]any, 100)
		for i := range matches {
			id := (page-1)*100 + i
			matches[i] = map[string]any{
				"ip_str": fmt.Sprintf("10.%d.%d.%d", (id>>16)&255, (id>>8)&255, id&255),
				"port":   443,
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"total": total, "matches": matches})
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	hits, matched, err := SearchSurvey(ctx, srv.Client(), Bases{Shodan: srv.URL}, "shodan", Creds{APIKey: "k"}, `product:"Harbor"`)
	if err != nil {
		t.Fatal(err)
	}
	if matched != 150 || len(hits) != 200 || maxPage.Load() != 2 {
		t.Fatalf("matched=%d hits=%d page=%d", matched, len(hits), maxPage.Load())
	}
}

func TestShodanSurveyStopsWhenTheCursorExpires(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		calls.Add(1)
		if page != 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "Search cursor timed out. Restart the search query from page 1."})
			return
		}
		matches := make([]map[string]any, 100)
		for i := range matches {
			matches[i] = map[string]any{"ip_str": fmt.Sprintf("10.1.0.%d", i), "port": 443}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"total": 250, "matches": matches})
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	hits, matched, err := SearchSurvey(ctx, srv.Client(), Bases{Shodan: srv.URL}, "shodan", Creds{APIKey: "k"}, `product:"Harbor"`)
	if err == nil || !strings.Contains(err.Error(), "cursor timed out") {
		t.Fatalf("err = %v", err)
	}
	if matched != 250 || len(hits) != 100 || calls.Load() != 2 {
		t.Fatalf("matched=%d hits=%d calls=%d", matched, len(hits), calls.Load())
	}
}

func TestShodanSurveySkipsAFailedPage(t *testing.T) {
	var pages atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		pages.Add(1)
		if page == 2 {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "nope"})
			return
		}
		n := 100
		if page == 3 {
			n = 50
		}
		base := (page - 1) * 100
		matches := make([]map[string]any, 0, n)
		for i := 0; i < n; i++ {
			id := base + i
			matches = append(matches, map[string]any{
				"ip_str": fmt.Sprintf("10.%d.%d.%d", (id>>16)&255, (id>>8)&255, id&255),
				"port":   443,
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"total": 250, "matches": matches})
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	hits, matched, err := SearchSurvey(ctx, srv.Client(), Bases{Shodan: srv.URL}, "shodan", Creds{APIKey: "k"}, `product:"Harbor"`)
	if err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("err = %v", err)
	}
	if matched != 250 || len(hits) != 150 {
		t.Fatalf("matched=%d hits=%d pages=%d", matched, len(hits), pages.Load())
	}
}
