package vendor

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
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

func shrinkFOFAWindow(t *testing.T, size int) {
	t.Helper()
	prev := fofaSurveyPageSize
	fofaSurveyPageSize = size
	t.Cleanup(func() { fofaSurveyPageSize = prev })
}

func TestFOFASurveyContinuesFromTheOldestUpdate(t *testing.T) {
	quietFOFAPause(t)
	shrinkFOFAWindow(t, 2)
	const total = 5
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/info/my" {
			_ = json.NewEncoder(w).Encode(map[string]any{"error": false, "email": "mapper@example.com", "username": "mapper", "remain_api_query": -1})
			return
		}
		n := calls.Add(1)
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		size, _ := strconv.Atoi(r.URL.Query().Get("size"))
		if page != 1 {
			t.Errorf("page=%d", page)
		}
		if n < 3 && size != fofaSurveyPageSize {
			t.Errorf("size=%d", size)
		}
		if n == 3 && size != 1 {
			t.Errorf("last size=%d", size)
		}
		if r.URL.Query().Get("fields") != fofaSurveyFields {
			t.Errorf("fields=%s", r.URL.Query().Get("fields"))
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
			results = [][]string{
				{"https://a.example", "203.0.113.2", "a.example", "Harbor", "2024-03-02 00:00:10"},
				{"https://b.example", "203.0.113.3", "b.example", "Harbor", "2024-03-02 00:00:08"},
			}
		case strings.Contains(query, `before="2024-03-02 00:00:08"`):
			reported = 3
			results = [][]string{
				{"https://c.example", "203.0.113.4", "c.example", "Harbor", "2024-03-01 12:00:00"},
				{"https://d.example", "203.0.113.5", "d.example", "Harbor", "2024-03-01 11:00:00"},
			}
		case strings.Contains(query, `before="2024-03-01 11:00:00"`):
			reported = 1
			results = [][]string{
				{"https://e.example", "203.0.113.6", "e.example", "Harbor", "2024-03-01 09:00:00"},
			}
		default:
			t.Errorf("query %s", query)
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
	if calls.Load() != 3 || matched != total || len(hits) != 5 {
		t.Fatalf("calls=%d matched=%d hits=%d", calls.Load(), matched, len(hits))
	}
	got := map[string]bool{}
	for _, hit := range hits {
		got[hit.HarborURL] = true
	}
	for _, want := range []string{"https://a.example", "https://b.example", "https://c.example", "https://d.example", "https://e.example"} {
		if !got[want] {
			t.Fatalf("missing %s in %v", want, got)
		}
	}
}

func TestFOFASurveyKeepsTheWindowWhenTheBudgetIsSpent(t *testing.T) {
	quietFOFAPause(t)
	shrinkFOFAWindow(t, 1)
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
			"error": false,
			"size":  fofaSurveyPageSize * 5,
			"results": [][]string{
				{"https://only.example", "203.0.113.10", "only.example", "Harbor", "2024-03-02 00:00:10"},
			},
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

func TestFOFASurveyStopsWhenTheCursorDoesNotMove(t *testing.T) {
	quietFOFAPause(t)
	shrinkFOFAWindow(t, 2)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/info/my" {
			_ = json.NewEncoder(w).Encode(map[string]any{"error": false, "email": "mapper@example.com", "username": "mapper", "remain_api_query": -1})
			return
		}
		n := calls.Add(1)
		raw, err := base64.URLEncoding.DecodeString(r.URL.Query().Get("qbase64"))
		if err != nil {
			t.Errorf("qbase64: %v", err)
			return
		}
		query := string(raw)
		if n > 1 && !strings.Contains(query, `before="2024-03-02 00:00:08"`) {
			t.Errorf("query %s", query)
		}
		host := "https://a.example"
		if n > 1 {
			host = "https://b.example"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": false,
			"size":  9,
			"results": [][]string{
				{host, "203.0.113.2", "a.example", "Harbor", "2024-03-02 00:00:08"},
				{"https://same.example", "203.0.113.3", "same.example", "Harbor", "2024-03-02 00:00:08"},
			},
		})
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	hits, matched, err := SearchSurvey(ctx, srv.Client(), Bases{FOFA: srv.URL}, "fofa", Creds{APIKey: "k", Email: "mapper@example.com"}, `app="Harbor"`)
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || matched != 9 || len(hits) != 3 {
		t.Fatalf("calls=%d matched=%d hits=%d", calls.Load(), matched, len(hits))
	}
}

func TestFOFASurveyRetriesASlowWindow(t *testing.T) {
	quietFOFAPause(t)
	shrinkFOFAWindow(t, 1)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/info/my" {
			_ = json.NewEncoder(w).Encode(map[string]any{"error": false, "email": "mapper@example.com", "username": "mapper", "remain_api_query": -1})
			return
		}
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": true, "errmsg": "429 请求过快"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error":   false,
			"size":    1,
			"results": [][]string{{"https://retry.example", "203.0.113.9", "retry.example", "Harbor", "2024-03-02 00:00:10"}},
		})
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	hits, matched, err := SearchSurvey(ctx, srv.Client(), Bases{FOFA: srv.URL}, "fofa", Creds{APIKey: "k", Email: "mapper@example.com"}, `app="Harbor"`)
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || matched != 1 || len(hits) != 1 {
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

func TestFOFASurveyStopsAtTheFirstTotal(t *testing.T) {
	quietFOFAPause(t)
	shrinkFOFAWindow(t, 2)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/info/my" {
			_ = json.NewEncoder(w).Encode(map[string]any{"error": false, "email": "mapper@example.com", "username": "mapper", "remain_api_query": -1})
			return
		}
		n := calls.Add(1)
		raw, err := base64.URLEncoding.DecodeString(r.URL.Query().Get("qbase64"))
		if err != nil {
			t.Errorf("qbase64: %v", err)
			return
		}
		query := string(raw)
		stamp := "2024-06-01 00:00:00"
		host := "https://new.example"
		reported := 4
		if n > 1 {
			if !strings.Contains(query, `before="2024-06-01 00:00:00"`) {
				t.Errorf("query %s", query)
			}
			stamp = "2023-01-01 00:00:00"
			host = "https://old.example"
			reported = 99999
		}
		tail := "https://tail.example"
		if n > 1 {
			tail = "https://older.example"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": false,
			"size":  reported,
			"results": [][]string{
				{host, "203.0.113.2", "a.example", "Harbor", "2024-08-01 00:00:00"},
				{tail, "203.0.113.3", "tail.example", "Harbor", stamp},
			},
		})
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	hits, matched, err := SearchSurvey(ctx, srv.Client(), Bases{FOFA: srv.URL}, "fofa", Creds{APIKey: "k", Email: "mapper@example.com"}, `app="Harbor"`)
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || matched != 4 || len(hits) != 4 {
		t.Fatalf("calls=%d matched=%d hits=%d", calls.Load(), matched, len(hits))
	}
}

func TestFOFABeforeCursor(t *testing.T) {
	next, at, ok := fofaBeforeCursor("2024-03-02 00:00:08")
	if !ok || next != "2024-03-02 00:00:08" || !at.Equal(time.Date(2024, 3, 2, 0, 0, 8, 0, time.UTC)) {
		t.Fatalf("next=%s at=%s ok=%v", next, at, ok)
	}
	next, _, ok = fofaBeforeCursor("2024-03-02")
	if !ok || next != "2024-03-02 00:00:00" {
		t.Fatalf("date-only next=%s ok=%v", next, ok)
	}
	if _, _, ok = fofaBeforeCursor(""); ok {
		t.Fatal("empty time advanced")
	}
	if _, _, ok = fofaBeforeCursor("not-a-time"); ok {
		t.Fatal("garbage time advanced")
	}
	if oldestFOFAUpdate([][]string{
		{"h", "1", "d", "t", "2024-03-02 00:00:10"},
		{"h", "1", "d", "t", "2024-03-02 00:00:08"},
		{"h", "1", "d", "t"},
		{"h", "1", "d", "t", "later"},
	}) != "2024-03-02 00:00:08" {
		t.Fatal("oldest update was not the earliest parseable time")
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
