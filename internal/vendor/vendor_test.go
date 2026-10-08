package vendor_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"harbor-asset/internal/fixtest"
	"harbor-asset/internal/impex"
	"harbor-asset/internal/store"
	"harbor-asset/internal/vendor"
)

func TestVendorImportAndManualSelection(t *testing.T) {
	t.Log("fixture gap: none; FOFA email+apikey, Shodan apikey, and Hunter apikey are checked on local fixtures; no live Shodan, FOFA, Hunter, ICP, or third-party Harbor calls")
	ctx := context.Background()
	reg := fixtest.StartTLS(t)
	icp := fixtest.StartICP(t)

	var decoyHits atomic.Int32
	decoy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		decoyHits.Add(1)
		http.Error(w, "absent", http.StatusInternalServerError)
	}))
	defer decoy.Close()

	shodanKey := "shodan-test-key"
	fofaKey := "fofa-test-key"
	fofaEmail := "mapper@example.com"
	hunterKey := "hunter-test-key"
	query := `app="Harbor"`

	var shodanSeen atomic.Value
	shodan := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/shodan/host/search" {
			http.NotFound(w, r)
			return
		}
		shodanSeen.Store(r.URL.RawQuery)
		if r.URL.Query().Get("key") != shodanKey {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "Invalid API key"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"matches": []map[string]any{{
				"ip_str":    "127.0.0.1",
				"port":      reg.Port,
				"hostnames": []string{"127.0.0.1"},
				"org":       "shodan-org",
				"ssl":       map[string]any{"cert": map[string]any{"subject": map[string]string{"O": "shodan-org"}}},
			}},
		})
	}))
	defer shodan.Close()

	var fofaSeen atomic.Value
	fofa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/search/all" {
			http.NotFound(w, r)
			return
		}
		fofaSeen.Store(r.URL.RawQuery)
		if r.URL.Query().Get("key") != fofaKey || r.URL.Query().Get("email") != fofaEmail {
			_ = json.NewEncoder(w).Encode(map[string]any{"error": true, "errmsg": "auth failed"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": false,
			"results": [][]string{
				{reg.URL, "127.0.0.1", fixtest.CertDomain, "Harbor"},
			},
		})
	}))
	defer fofa.Close()

	var hunterSeen atomic.Value
	hunter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/openApi/search" {
			http.NotFound(w, r)
			return
		}
		hunterSeen.Store(r.URL.RawQuery)
		if r.URL.Query().Get("api-key") != hunterKey {
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 401, "message": "invalid api key"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 200,
			"data": map[string]any{
				"arr": []map[string]any{
					{"url": reg.URL, "domain": fixtest.CertDomain, "company": "猎人公司"},
					{"url": decoy.URL, "domain": "unchecked.example", "company": "未勾选"},
				},
			},
		})
	}))
	defer hunter.Close()

	bases := vendor.Bases{Shodan: shodan.URL, FOFA: fofa.URL, Hunter: hunter.URL}
	client := reg.Client

	if _, err := vendor.Search(ctx, client, bases, "shodan", vendor.Creds{APIKey: "wrong"}, query); err == nil {
		t.Fatal("rejected shodan key returned success")
	}
	if _, err := vendor.Search(ctx, client, bases, "fofa", vendor.Creds{APIKey: fofaKey}, query); err == nil {
		t.Fatal("fofa without email returned success")
	}

	shodanHits, err := vendor.Search(ctx, client, bases, "shodan", vendor.Creds{APIKey: shodanKey}, query)
	if err != nil {
		t.Fatal(err)
	}
	if len(shodanHits) != 1 || shodanHits[0].HarborURL != reg.URL {
		t.Fatalf("shodan hits = %#v", shodanHits)
	}
	if !queryHas(shodanSeen.Load(), "key", shodanKey) || !queryHas(shodanSeen.Load(), "query", query) {
		t.Fatalf("shodan query = %v", shodanSeen.Load())
	}

	fofaHits, err := vendor.Search(ctx, client, bases, "fofa", vendor.Creds{APIKey: fofaKey, Email: fofaEmail}, query)
	if err != nil {
		t.Fatal(err)
	}
	if len(fofaHits) != 1 || fofaHits[0].HarborURL != reg.URL {
		t.Fatalf("fofa hits = %#v", fofaHits)
	}
	raw, _ := fofaSeen.Load().(string)
	enc := encodedQuery(raw, "qbase64")
	decoded, err := base64.URLEncoding.DecodeString(enc)
	if err != nil || string(decoded) != query {
		t.Fatalf("fofa qbase64 %q decode %q err %v", enc, decoded, err)
	}
	if !queryHas(raw, "email", fofaEmail) || !queryHas(raw, "key", fofaKey) {
		t.Fatalf("fofa query = %s", raw)
	}

	hunterHits, err := vendor.Search(ctx, client, bases, "hunter", vendor.Creds{APIKey: hunterKey}, query)
	if err != nil {
		t.Fatal(err)
	}
	if len(hunterHits) != 2 {
		t.Fatalf("hunter hits = %#v", hunterHits)
	}
	hraw, _ := hunterSeen.Load().(string)
	hdec, err := base64.StdEncoding.DecodeString(encodedQuery(hraw, "search"))
	if err != nil || string(hdec) != query || !queryHas(hraw, "api-key", hunterKey) {
		t.Fatalf("hunter query = %s decode %q err %v", hraw, hdec, err)
	}

	st, err := store.Open(t.TempDir() + "/assets.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := impex.Hits(ctx, st, client, icp, shodanHits); err != nil {
		t.Fatal(err)
	}
	if _, err := impex.Hits(ctx, st, client, icp, fofaHits); err != nil {
		t.Fatal(err)
	}
	beforeManual, err := st.Search("")
	if err != nil {
		t.Fatal(err)
	}
	if len(beforeManual) != 2 {
		t.Fatalf("imported repos = %d", len(beforeManual))
	}

	// Manual search itself must not add the unchecked origin.
	manualStore, err := store.Open(t.TempDir() + "/manual.json")
	if err != nil {
		t.Fatal(err)
	}
	preview, err := vendor.Search(ctx, client, bases, "hunter", vendor.Creds{APIKey: hunterKey}, query)
	if err != nil {
		t.Fatal(err)
	}
	untouched, err := manualStore.Search("")
	if err != nil {
		t.Fatal(err)
	}
	if len(untouched) != 0 {
		t.Fatal("search wrote the store")
	}
	var selected []vendor.Hit
	for _, hit := range preview {
		if hit.HarborURL == reg.URL {
			selected = append(selected, hit)
		}
	}
	if len(preview) != 2 || len(selected) != 1 {
		t.Fatalf("preview=%d selected=%d", len(preview), len(selected))
	}
	if _, err := impex.Hits(ctx, manualStore, client, icp, selected); err != nil {
		t.Fatal(err)
	}
	if decoyHits.Load() != 0 {
		t.Fatalf("unchecked origin was collected %d times", decoyHits.Load())
	}
	got, err := manualStore.Search(fixtest.NginxRepo)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].HarborURL != reg.URL || got[0].RepoName != fixtest.NginxRepo {
		t.Fatalf("checked import = %#v", got)
	}
	if got[0].Company == "" || got[0].SizeUnit == "" || got[0].PullCount != fixtest.NginxPull {
		t.Fatalf("collected fields missing: %#v", got[0])
	}
	miss, err := manualStore.Search(decoy.URL)
	if err != nil {
		t.Fatal(err)
	}
	if len(miss) != 0 {
		t.Fatalf("unchecked imported: %#v", miss)
	}
	other, err := manualStore.Search("zzz-no-match")
	if err != nil {
		t.Fatal(err)
	}
	if len(other) != 0 {
		t.Fatalf("non-match %#v", other)
	}
}

func queryHas(raw any, key, want string) bool {
	s, _ := raw.(string)
	vals, err := url.ParseQuery(s)
	if err != nil {
		return false
	}
	return vals.Get(key) == want
}

func encodedQuery(raw, key string) string {
	vals, err := url.ParseQuery(raw)
	if err != nil {
		return ""
	}
	return vals.Get(key)
}
