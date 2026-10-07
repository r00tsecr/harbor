package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"harbor-asset/internal/auth"
	"harbor-asset/internal/csvx"
	"harbor-asset/internal/fixtest"
	"harbor-asset/internal/store"
	"harbor-asset/internal/vendor"
)

func TestAPIAuthSearchImportAndTags(t *testing.T) {
	t.Log("fixture gap: none; API exercises Harbor TLS, ICP备案, FOFA email+apikey, and Hunter on local fixtures only")
	reg := fixtest.StartTLS(t)
	icp := fixtest.StartICP(t)
	var decoyHits atomic.Int32
	decoy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		decoyHits.Add(1)
		http.Error(w, "absent", http.StatusInternalServerError)
	}))
	defer decoy.Close()
	hunter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("api-key") != "hunter-test-key" {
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

	st, err := store.Open(filepath.Join(t.TempDir(), "assets.json"))
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := auth.New("admin", "admin")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(New(Config{
		Store:   st,
		Auth:    mgr,
		Client:  reg.Client,
		ICPBase: icp,
		Bases:   vendor.Bases{Hunter: hunter.URL},
	}))
	defer srv.Close()
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}

	unauthBody := call(t, client, http.MethodGet, srv.URL+"/api/assets?q="+fixtest.NginxRepo, "", nil, http.StatusUnauthorized)
	if strings.Contains(unauthBody, fixtest.NginxRepo) {
		t.Fatalf("unauthenticated search leaked data: %s", unauthBody)
	}
	call(t, client, http.MethodPost, srv.URL+"/api/import/csv", "", []byte("x"), http.StatusUnauthorized)
	call(t, client, http.MethodPost, srv.URL+"/api/import/search", "", []byte(`{"source":"hunter","apikey":"x"}`), http.StatusUnauthorized)
	call(t, client, http.MethodGet, srv.URL+"/api/assets/missing/download?tag=1.25", "", nil, http.StatusUnauthorized)
	call(t, client, http.MethodPost, srv.URL+"/api/login", "", []byte(`{"username":"admin","password":"nope"}`), http.StatusUnauthorized)

	loginBody := call(t, client, http.MethodPost, srv.URL+"/api/login", "", []byte(`{"username":"admin","password":"admin"}`), http.StatusOK)
	var login struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(loginBody), &login); err != nil || login.Token == "" {
		t.Fatalf("login: %s", loginBody)
	}
	token := login.Token

	collected := call(t, client, http.MethodPost, srv.URL+"/api/collect", token, []byte(`{"harbor_url":"`+reg.URL+`"}`), http.StatusOK)
	if !strings.Contains(collected, fixtest.NginxRepo) || !strings.Contains(collected, reg.URL) {
		t.Fatalf("collect response missing asset: %s", collected)
	}
	found := call(t, client, http.MethodGet, srv.URL+"/api/assets?q="+fixtest.NginxRepo, token, nil, http.StatusOK)
	if !strings.Contains(found, reg.URL) || !strings.Contains(found, fixtest.NginxRepo) || !strings.Contains(found, `"size_unit":"GB"`) {
		t.Fatalf("search body = %s", found)
	}
	miss := call(t, client, http.MethodGet, srv.URL+"/api/assets?q=zzz-no-match", token, nil, http.StatusOK)
	if strings.Contains(miss, fixtest.NginxRepo) || !strings.Contains(miss, `"items":[]`) {
		t.Fatalf("non-match body = %s", miss)
	}

	var page struct {
		Items []struct {
			ID   string `json:"id"`
			Tags []struct {
				Name string `json:"name"`
			} `json:"tags"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(found), &page); err != nil || len(page.Items) != 1 {
		t.Fatalf("parse search: %v %s", err, found)
	}
	id := page.Items[0].ID
	detail := call(t, client, http.MethodGet, srv.URL+"/api/assets/"+id+"/detail?tag="+fixtest.NginxTag, token, nil, http.StatusOK)
	if !strings.Contains(detail, fixtest.NginxDigest) || !strings.Contains(detail, fixtest.MediaType) {
		t.Fatalf("detail = %s", detail)
	}
	jump := call(t, client, http.MethodGet, srv.URL+"/api/assets/"+id+"/jump?tag="+fixtest.NginxTag, token, nil, http.StatusOK)
	if !strings.Contains(jump, reg.URL) || !strings.Contains(jump, "/artifacts/"+fixtest.NginxTag) {
		t.Fatalf("jump = %s", jump)
	}
	okResp, okBody := callRaw(t, client, http.MethodGet, srv.URL+"/api/assets/"+id+"/download?tag="+fixtest.NginxTag, token, nil)
	if okResp.StatusCode != http.StatusOK || string(okBody) != fixtest.Manifest {
		t.Fatalf("download status %d body %q", okResp.StatusCode, okBody)
	}

	all := call(t, client, http.MethodGet, srv.URL+"/api/assets?q="+fixtest.AppRepo, token, nil, http.StatusOK)
	var apps struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(all), &apps); err != nil || len(apps.Items) != 1 {
		t.Fatalf("app search: %s", all)
	}
	deniedResp, deniedBody := callRaw(t, client, http.MethodGet, srv.URL+"/api/assets/"+apps.Items[0].ID+"/download?tag="+fixtest.AppTag, token, nil)
	if deniedResp.StatusCode != http.StatusForbidden {
		t.Fatalf("denied status %d", deniedResp.StatusCode)
	}
	if bytes.Contains(deniedBody, []byte(fixtest.DeniedBody)) || bytes.Contains(deniedBody, []byte("nginx-public")) {
		t.Fatalf("denied response contained artifact bytes: %q", deniedBody)
	}

	tplResp, tplBody := callRaw(t, client, http.MethodGet, srv.URL+"/api/import/template", token, nil)
	if tplResp.StatusCode != http.StatusOK || !bytes.Contains(tplBody, []byte("仓库名称")) {
		t.Fatalf("template status %d body %q", tplResp.StatusCode, tplBody)
	}
	badCSV := string(csvx.Template()) + "https://harbor.example.com,library/bad,co,a.example,是,否,1,TB,1,v1\n"
	call(t, client, http.MethodPost, srv.URL+"/api/import/csv", token, []byte(badCSV), http.StatusBadRequest)
	still, err := st.Search("library/bad")
	if err != nil {
		t.Fatal(err)
	}
	if len(still) != 0 {
		t.Fatalf("bad csv imported %#v", still)
	}

	searchBody := call(t, client, http.MethodPost, srv.URL+"/api/import/search", token, []byte(`{"source":"hunter","apikey":"wrong","query":"app=\"Harbor\""}`), http.StatusBadRequest)
	if !strings.Contains(searchBody, "error") {
		t.Fatalf("vendor error body = %s", searchBody)
	}
	preview := call(t, client, http.MethodPost, srv.URL+"/api/import/search", token, []byte(`{"source":"hunter","apikey":"hunter-test-key","query":"app=\"Harbor\""}`), http.StatusOK)
	var hits struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal([]byte(preview), &hits); err != nil || len(hits.Items) != 2 {
		t.Fatalf("preview = %s", preview)
	}
	var checked []map[string]any
	for _, item := range hits.Items {
		if item["harbor_url"] == reg.URL {
			checked = append(checked, item)
		}
	}
	payload, err := json.Marshal(map[string]any{"items": checked})
	if err != nil {
		t.Fatal(err)
	}
	imported := call(t, client, http.MethodPost, srv.URL+"/api/import/selected", token, payload, http.StatusOK)
	if !strings.Contains(imported, fixtest.NginxRepo) || strings.Contains(imported, decoy.URL) {
		t.Fatalf("selected import = %s", imported)
	}
	if decoyHits.Load() != 0 {
		t.Fatalf("unchecked origin contacted %d times", decoyHits.Load())
	}
	emptySel := call(t, client, http.MethodPost, srv.URL+"/api/import/selected", token, []byte(`{"items":[]}`), http.StatusBadRequest)
	if !strings.Contains(emptySel, "error") {
		t.Fatalf("empty selection = %s", emptySel)
	}
}

func call(t *testing.T, client *http.Client, method, url, token string, body []byte, want int) string {
	t.Helper()
	resp, payload := callRaw(t, client, method, url, token, body)
	if resp.StatusCode != want {
		t.Fatalf("%s %s status %d want %d body %s", method, url, resp.StatusCode, want, payload)
	}
	return string(payload)
}

func callRaw(t *testing.T, client *http.Client, method, url, token string, body []byte) (*http.Response, []byte) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, payload
}
