package api

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"harbor-asset/internal/auth"
	"harbor-asset/internal/fixtest"
	"harbor-asset/internal/store"
	"harbor-asset/internal/vendor"
)

func TestFOFAPageReadsOneSmallPage(t *testing.T) {
	reg := fixtest.StartTLS(t)
	var searches atomic.Int32
	var statsCalls atomic.Int32
	var hostCalls atomic.Int32
	fofa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("key") != "fofa-page-key" || r.URL.Query().Get("email") != "mapper@example.com" {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": true, "errmsg": "key error"})
			return
		}
		switch {
		case r.URL.Path == "/api/v1/search/all":
			searches.Add(1)
			raw, _ := base64.URLEncoding.DecodeString(r.URL.Query().Get("qbase64"))
			query := string(raw)
			if strings.Contains(query, `app="Harbor"`) {
				if r.URL.Query().Get("size") != "5" {
					t.Errorf("confirm size=%s", r.URL.Query().Get("size"))
				}
				if strings.Contains(query, "203.0.113.50") {
					_ = json.NewEncoder(w).Encode(map[string]any{"error": false, "size": 0, "results": [][]string{}})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": false,
					"size":  1,
					"results": [][]string{{
						reg.URL, "127.0.0.1", strconv.Itoa(reg.Port), "https", "harbor.example.test", "Harbor", "nginx", "Harbor", "示例机构", "China", "Hangzhou", "2026-10-01",
					}},
				})
				return
			}
			if r.URL.Query().Get("size") != "100" {
				t.Errorf("browse size=%s", r.URL.Query().Get("size"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": false,
				"size":  3,
				"results": [][]string{
					{reg.URL, "127.0.0.1", strconv.Itoa(reg.Port), "https", "harbor.example.test", "Harbor", "nginx", "Harbor", "示例机构", "China", "Hangzhou", "2026-10-01"},
					{"http://203.0.113.50", "203.0.113.50", "80", "http", "", "Welcome", "nginx", "", "其他", "China", "Beijing", "2026-10-02"},
				},
			})
		case r.URL.Path == "/api/v1/search/stats":
			statsCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": false,
				"size":  3,
				"aggs": map[string]any{
					"country": []map[string]any{{"count": 3, "name": "CN"}},
				},
			})
		case strings.HasPrefix(r.URL.Path, "/api/v1/host/"):
			hostCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error":   false,
				"org":     "示例机构",
				"port":    []int{reg.Port},
				"product": []string{"Harbor"},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer fofa.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "harbor.db"))
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := auth.New("admin", "admin")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(New(Config{
		Store:  st,
		Auth:   mgr,
		Client: reg.Client,
		Bases:  vendor.Bases{FOFA: fofa.URL},
	}))
	defer srv.Close()
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	call(t, client, http.MethodPost, srv.URL+"/api/fofa/search", "", []byte(`{"query":"port=\"443\""}`), http.StatusUnauthorized)

	token := loginToken(t, client, srv.URL, "admin", "admin")
	call(t, client, http.MethodPost, srv.URL+"/api/fofa/search", token, []byte(`{"query":""}`), http.StatusBadRequest)
	missing := call(t, client, http.MethodPost, srv.URL+"/api/fofa/search", token, []byte(`{"query":"port=\"443\""}`), http.StatusBadRequest)
	if !strings.Contains(missing, "设置") || searches.Load() != 0 {
		t.Fatalf("missing key = %s searches=%d", missing, searches.Load())
	}
	call(t, client, http.MethodPost, srv.URL+"/api/settings", token, []byte(`{"fofa_email":"mapper@example.com","fofa_apikey":"fofa-page-key"}`), http.StatusOK)

	capped := call(t, client, http.MethodPost, srv.URL+"/api/fofa/search", token, []byte(`{"query":"port=\"443\"","page":6}`), http.StatusBadRequest)
	if !strings.Contains(capped, "500") || searches.Load() != 0 {
		t.Fatalf("page cap = %s searches=%d", capped, searches.Load())
	}

	roleBody := call(t, client, http.MethodPost, srv.URL+"/api/roles", token, []byte(`{"name":"只看Shodan","permissions":["shodan"]}`), http.StatusOK)
	shodanRole := roleID(t, roleBody)
	call(t, client, http.MethodPost, srv.URL+"/api/users", token, []byte(`{"username":"shodan-only","password":"shodan-page-8","role_ids":[`+itoa(shodanRole)+`]}`), http.StatusOK)
	outsider := loginToken(t, client, srv.URL, "shodan-only", "shodan-page-8")
	denied := call(t, client, http.MethodPost, srv.URL+"/api/fofa/search", outsider, []byte(`{"query":"port=\"443\""}`), http.StatusForbidden)
	if !strings.Contains(denied, "没有权限") || searches.Load() != 0 {
		t.Fatalf("outsider = %s searches=%d", denied, searches.Load())
	}
	call(t, client, http.MethodPost, srv.URL+"/api/fofa/stats", outsider, []byte(`{"query":"port=\"443\""}`), http.StatusForbidden)
	call(t, client, http.MethodGet, srv.URL+"/api/fofa/host?ip=127.0.0.1", outsider, nil, http.StatusForbidden)
	call(t, client, http.MethodPost, srv.URL+"/api/fofa/enqueue", outsider, []byte(`{"items":[{"ip":"127.0.0.1","port":80}]}`), http.StatusForbidden)

	found := call(t, client, http.MethodPost, srv.URL+"/api/fofa/search", token, []byte(`{"query":"port=\"443\"","page":1}`), http.StatusOK)
	if strings.Contains(found, "fofa-page-key") || searches.Load() != 1 || statsCalls.Load() != 0 || hostCalls.Load() != 0 {
		t.Fatalf("search leaked or fanout searches=%d stats=%d host=%d body=%s", searches.Load(), statsCalls.Load(), hostCalls.Load(), found)
	}
	var page struct {
		Total int `json:"total"`
		Items []struct {
			IP     string `json:"ip"`
			Port   int    `json:"port"`
			Harbor bool   `json:"harbor"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(found), &page); err != nil {
		t.Fatal(err)
	}
	if page.Total != 3 || len(page.Items) != 2 {
		t.Fatalf("page total=%d items=%d", page.Total, len(page.Items))
	}
	exported := call(t, client, http.MethodPost, srv.URL+"/api/fofa/export", token, []byte(foundItems(found)), http.StatusOK)
	if !strings.HasPrefix(exported, "\uFEFF") || !strings.Contains(exported, "是否 Harbor") || !strings.Contains(exported, "127.0.0.1") {
		t.Fatalf("export = %q", exported)
	}

	stats := call(t, client, http.MethodPost, srv.URL+"/api/fofa/stats", token, []byte(`{"query":"port=\"443\""}`), http.StatusOK)
	if !strings.Contains(stats, `"total":3`) || statsCalls.Load() != 1 {
		t.Fatalf("stats = %s calls=%d", stats, statsCalls.Load())
	}
	detail := call(t, client, http.MethodGet, srv.URL+"/api/fofa/host?ip=127.0.0.1", token, nil, http.StatusOK)
	if !strings.Contains(detail, `"harbor":true`) || hostCalls.Load() != 1 || strings.Contains(detail, "fofa-page-key") {
		t.Fatalf("detail calls=%d body=%s", hostCalls.Load(), detail)
	}

	mixed := `{"items":[{"ip":"203.0.113.50","port":80},{"ip":"127.0.0.1","port":` + strconv.Itoa(reg.Port) + `}]}`
	rejected := call(t, client, http.MethodPost, srv.URL+"/api/fofa/enqueue", token, []byte(mixed), http.StatusBadRequest)
	if !strings.Contains(rejected, "仅 Harbor") {
		t.Fatalf("mixed enqueue = %s", rejected)
	}
	only := `{"items":[{"ip":"127.0.0.1","port":` + strconv.Itoa(reg.Port) + `}]}`
	queued := call(t, client, http.MethodPost, srv.URL+"/api/fofa/enqueue", token, []byte(only), http.StatusOK)
	if !strings.Contains(queued, `"queued":1`) {
		t.Fatalf("enqueue = %s", queued)
	}
}
