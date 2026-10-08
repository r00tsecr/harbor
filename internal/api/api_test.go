package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"harbor-asset/internal/auth"
	"harbor-asset/internal/csvx"
	"harbor-asset/internal/fixtest"
	"harbor-asset/internal/library"
	"harbor-asset/internal/model"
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
	images, err := library.Open(filepath.Join(t.TempDir(), "images"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(New(Config{
		Store:   st,
		Auth:    mgr,
		Client:  reg.Client,
		ICPBase: icp,
		Bases:   vendor.Bases{Hunter: hunter.URL},
		Images:  images,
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
	if !strings.Contains(found, reg.URL) || !strings.Contains(found, fixtest.NginxRepo) || !strings.Contains(found, `"size_unit":"GB"`) || !strings.Contains(found, `"total":`) {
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
	if !strings.Contains(jump, reg.URL) || !strings.Contains(jump, "/harbor/projects/1/repositories/nginx/artifacts-tab") {
		t.Fatalf("jump = %s", jump)
	}
	okResp, okBody := callRaw(t, client, http.MethodGet, srv.URL+"/api/assets/"+id+"/download?tag="+fixtest.NginxTag, token, nil)
	if okResp.StatusCode != http.StatusOK || okResp.Header.Get("Content-Type") != "application/x-tar" || !strings.Contains(okResp.Header.Get("Content-Disposition"), ".tar") {
		t.Fatalf("download status %d type %s", okResp.StatusCode, okResp.Header.Get("Content-Type"))
	}
	fixtest.AssertImageTar(t, okBody)
	if okResp.Header.Get("X-Harbor-Image") != "packed" {
		t.Fatalf("pack header %s", okResp.Header.Get("X-Harbor-Image"))
	}
	manifestHits := reg.ManifestGets()
	cachedResp, cachedBody := callRaw(t, client, http.MethodGet, srv.URL+"/api/assets/"+id+"/download?tag="+fixtest.NginxTag, token, nil)
	if cachedResp.StatusCode != http.StatusOK || cachedResp.Header.Get("X-Harbor-Image") != "cached" || !bytes.Equal(cachedBody, okBody) || reg.ManifestGets() != manifestHits {
		t.Fatalf("cached status %d header %s hits %d->%d", cachedResp.StatusCode, cachedResp.Header.Get("X-Harbor-Image"), manifestHits, reg.ManifestGets())
	}
	listed := call(t, client, http.MethodGet, srv.URL+"/api/images", token, nil, http.StatusOK)
	if !strings.Contains(listed, fixtest.NginxRepo) || !strings.Contains(listed, fixtest.NginxTag) {
		t.Fatalf("image list %s", listed)
	}
	var imagePage struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(listed), &imagePage); err != nil || len(imagePage.Items) != 1 {
		t.Fatalf("image list parse %s", listed)
	}
	libBody := call(t, client, http.MethodGet, srv.URL+"/api/images/"+imagePage.Items[0].ID+"/download", token, nil, http.StatusOK)
	if libBody != string(okBody) {
		t.Fatal("library download mismatch")
	}
	call(t, client, http.MethodDelete, srv.URL+"/api/images/"+imagePage.Items[0].ID, token, nil, http.StatusOK)
	emptyImages := call(t, client, http.MethodGet, srv.URL+"/api/images", token, nil, http.StatusOK)
	if !strings.Contains(emptyImages, `"items":[]`) {
		t.Fatalf("images after delete %s", emptyImages)
	}
	call(t, client, http.MethodGet, srv.URL+"/api/images/"+imagePage.Items[0].ID+"/download", token, nil, http.StatusNotFound)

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
	if bytes.Contains(deniedBody, []byte(fixtest.DeniedBody)) || bytes.Contains(deniedBody, []byte("library/nginx")) {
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

func TestSettingsBackVendorSearch(t *testing.T) {
	var seen atomic.Value
	shodan := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.URL.Query().Get("key")
		seen.Store(key)
		if key != "stored-key" && key != "body-key" {
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "Invalid API key"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"matches": []map[string]any{{
				"ip_str":    "203.0.113.10",
				"port":      443,
				"hostnames": []string{"harbor.example.cn"},
				"org":       "示例机构",
			}},
		})
	}))
	defer shodan.Close()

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
		Client: &http.Client{Transport: &http.Transport{Proxy: nil}},
		Bases:  vendor.Bases{Shodan: shodan.URL},
	}))
	defer srv.Close()
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}

	call(t, client, http.MethodGet, srv.URL+"/api/settings", "", nil, http.StatusUnauthorized)
	loginBody := call(t, client, http.MethodPost, srv.URL+"/api/login", "", []byte(`{"username":"admin","password":"admin"}`), http.StatusOK)
	var login struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(loginBody), &login); err != nil || login.Token == "" {
		t.Fatalf("login: %s", loginBody)
	}
	token := login.Token

	missing := call(t, client, http.MethodPost, srv.URL+"/api/import/search", token, []byte(`{"source":"shodan","query":"country:\"CN\" product:\"Harbor\""}`), http.StatusBadRequest)
	if !strings.Contains(missing, "设置") {
		t.Fatalf("missing key body = %s", missing)
	}
	saved := call(t, client, http.MethodPost, srv.URL+"/api/settings", token, []byte(`{"shodan_apikey":"stored-key"}`), http.StatusOK)
	if !strings.Contains(saved, `"shodan_apikey":"stored-key"`) || !strings.Contains(saved, `"shodan_apikey_set":true`) {
		t.Fatalf("settings view = %s", saved)
	}
	found := call(t, client, http.MethodPost, srv.URL+"/api/import/search", token, []byte(`{"source":"shodan","query":"country:\"CN\" product:\"Harbor\""}`), http.StatusOK)
	if !strings.Contains(found, "https://harbor.example.cn") {
		t.Fatalf("stored key search = %s", found)
	}
	if seen.Load().(string) != "stored-key" {
		t.Fatalf("vendor saw %v", seen.Load())
	}
	override := call(t, client, http.MethodPost, srv.URL+"/api/import/search", token, []byte(`{"source":"shodan","apikey":"body-key","query":"product:\"Harbor\""}`), http.StatusOK)
	if !strings.Contains(override, "https://harbor.example.cn") {
		t.Fatalf("override search = %s", override)
	}
	if seen.Load().(string) != "body-key" {
		t.Fatalf("body key was not sent, vendor saw %v", seen.Load())
	}
	cleared := call(t, client, http.MethodPost, srv.URL+"/api/settings", token, []byte(`{"clear":["shodan_apikey"]}`), http.StatusOK)
	if strings.Contains(cleared, `"shodan_apikey_set":true`) {
		t.Fatalf("cleared settings = %s", cleared)
	}
	call(t, client, http.MethodPost, srv.URL+"/api/settings", token, []byte(`{"clear":["nope"]}`), http.StatusBadRequest)

	asset, err := st.Upsert(model.Asset{
		HarborURL:     "https://harbor.example.com",
		RepoName:      "library/nginx",
		Company:       "示例机构",
		Domains:       []string{"harbor.example.com"},
		Public:        true,
		SizeMagnitude: 1,
		SizeUnit:      "MB",
		PullCount:     1,
		Tags:          []model.Tag{{Name: "latest"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	one := call(t, client, http.MethodGet, srv.URL+"/api/assets/"+asset.ID, token, nil, http.StatusOK)
	if !strings.Contains(one, "library/nginx") || !strings.Contains(one, asset.ID) {
		t.Fatalf("asset = %s", one)
	}
	call(t, client, http.MethodGet, srv.URL+"/api/assets/missing", token, nil, http.StatusNotFound)
}

func TestSurveyPullsConfiguredPlatforms(t *testing.T) {
	var shodanHits, fofaHits, hunterHits atomic.Int32
	shodan := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		shodanHits.Add(1)
		if page := r.URL.Query().Get("page"); page != "" && page != "1" {
			t.Errorf("shodan page %s", page)
		}
		if r.URL.Query().Get("key") != "shodan-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Query().Get("query") != `product:"Harbor"` && r.URL.Query().Get("query") != `country:"CN" product:"Harbor"` {
			t.Errorf("shodan query %q", r.URL.Query().Get("query"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"matches": []map[string]any{{
				"ip_str":    "203.0.113.10",
				"port":      443,
				"hostnames": []string{"harbor.example.cn"},
				"org":       "示例机构",
			}},
		})
	}))
	defer shodan.Close()
	fofa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fofaHits.Add(1)
		if r.URL.Path == "/api/v1/info/my" {
			_ = json.NewEncoder(w).Encode(map[string]any{"error": false, "email": "mapper@example.com", "username": "mapper", "remain_api_query": -1})
			return
		}
		if r.URL.Query().Get("email") != "mapper@example.com" || r.URL.Query().Get("key") != "fofa-key" {
			_ = json.NewEncoder(w).Encode(map[string]any{"error": true, "errmsg": "凭据无效"})
			return
		}
		raw, err := base64.URLEncoding.DecodeString(r.URL.Query().Get("qbase64"))
		if err != nil || (string(raw) != `app="Harbor"` && string(raw) != `app="Harbor" && country="CN"`) {
			t.Errorf("fofa query %q", raw)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": false,
			"results": [][]string{
				{"https://fofa-harbor.example", "203.0.113.11", "fofa-harbor.example", "Harbor"},
				{"https://harbor.example.cn", "203.0.113.10", "harbor.example.cn", "Harbor"},
			},
		})
	}))
	defer fofa.Close()
	hunter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hunterHits.Add(1)
		if r.URL.Query().Get("api-key") != "hunter-key" {
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 401, "message": "invalid api key"})
			return
		}
		raw, err := base64.StdEncoding.DecodeString(r.URL.Query().Get("search"))
		if err != nil || string(raw) != `app.name="Harbor"` {
			t.Errorf("hunter query %q", raw)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 200,
			"data": map[string]any{
				"arr": []map[string]any{{
					"url":     "https://hunter-harbor.example",
					"domain":  "hunter-harbor.example",
					"company": "猎人公司",
				}},
			},
		})
	}))
	defer hunter.Close()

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
		Client: &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil}},
		Bases:  vendor.Bases{Shodan: shodan.URL, FOFA: fofa.URL, Hunter: hunter.URL},
	}))
	defer srv.Close()
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}

	call(t, client, http.MethodPost, srv.URL+"/api/survey", "", []byte(`{"queries":{}}`), http.StatusUnauthorized)
	loginBody := call(t, client, http.MethodPost, srv.URL+"/api/login", "", []byte(`{"username":"admin","password":"admin"}`), http.StatusOK)
	var login struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(loginBody), &login); err != nil || login.Token == "" {
		t.Fatalf("login: %s", loginBody)
	}
	token := login.Token

	missing := call(t, client, http.MethodPost, srv.URL+"/api/survey", token, []byte(`{"queries":{}}`), http.StatusBadRequest)
	if !strings.Contains(missing, "设置") || shodanHits.Load() != 0 || fofaHits.Load() != 0 || hunterHits.Load() != 0 {
		t.Fatalf("missing creds body=%s hits=%d %d %d", missing, shodanHits.Load(), fofaHits.Load(), hunterHits.Load())
	}

	saved := call(t, client, http.MethodPost, srv.URL+"/api/settings", token, []byte(`{"shodan_apikey":"shodan-key","fofa_email":"mapper@example.com","fofa_apikey":"fofa-key","hunter_apikey":"hunter-key"}`), http.StatusOK)
	for _, secret := range []string{"shodan-key", "fofa-key", "hunter-key"} {
		if !strings.Contains(saved, secret) {
			t.Fatalf("settings omitted a key: %s", saved)
		}
	}

	pulled := call(t, client, http.MethodPost, srv.URL+"/api/survey", token, []byte(`{"queries":{"shodan":"country:\"CN\" product:\"Harbor\"","fofa":"app=\"Harbor\" && country=\"CN\""}}`), http.StatusOK)
	for _, secret := range []string{"shodan-key", "fofa-key", "hunter-key"} {
		if strings.Contains(pulled, secret) {
			t.Fatalf("survey echoed a key: %s", pulled)
		}
	}
	for _, want := range []string{"https://harbor.example.cn", "https://fofa-harbor.example", "https://hunter-harbor.example", `app.name=\"Harbor\"`, `"sources":["shodan","fofa"]`} {
		if !strings.Contains(pulled, want) {
			t.Fatalf("survey missing %s in %s", want, pulled)
		}
	}
	if strings.Contains(pulled, "未配置") {
		t.Fatalf("survey listed an unconfigured platform: %s", pulled)
	}
	rows, err := st.Search("")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("survey wrote %d assets", len(rows))
	}

	fofaBefore := fofaHits.Load()
	hunterBefore := hunterHits.Load()
	call(t, client, http.MethodPost, srv.URL+"/api/settings", token, []byte(`{"clear":["fofa_email","fofa_apikey","hunter_apikey"]}`), http.StatusOK)
	only := call(t, client, http.MethodPost, srv.URL+"/api/survey", token, []byte(`{"queries":{}}`), http.StatusOK)
	if strings.Contains(only, "FOFA") || strings.Contains(only, "Hunter") || strings.Contains(only, "未配置") || !strings.Contains(only, "https://harbor.example.cn") {
		t.Fatalf("shodan-only survey = %s", only)
	}
	if fofaHits.Load() != fofaBefore || hunterHits.Load() != hunterBefore {
		t.Fatalf("unconfigured platforms were queried: fofa %d hunter %d", fofaHits.Load(), hunterHits.Load())
	}

	call(t, client, http.MethodPost, srv.URL+"/api/settings", token, []byte(`{"shodan_apikey":"rejected-key","fofa_email":"mapper@example.com","fofa_apikey":"fofa-key","hunter_apikey":"hunter-key"}`), http.StatusOK)
	rejected := call(t, client, http.MethodPost, srv.URL+"/api/survey", token, []byte(`{"queries":{}}`), http.StatusOK)
	if strings.Contains(rejected, "Shodan:") || strings.Contains(rejected, "未配置") || strings.Contains(rejected, "被拒绝") {
		t.Fatalf("rejected key stayed in the survey body: %s", rejected)
	}
	if !strings.Contains(rejected, "https://fofa-harbor.example") || !strings.Contains(rejected, "https://hunter-harbor.example") {
		t.Fatalf("rejected key hid other platforms: %s", rejected)
	}
	rows, err = st.Search("")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("rejected survey wrote %d assets", len(rows))
	}
}

func TestSurveyReadsFurtherPages(t *testing.T) {
	var calls atomic.Int32
	shodan := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		page := r.URL.Query().Get("page")
		if page != "1" && page != "2" {
			t.Errorf("page %s", page)
		}
		n := vendor.SurveyPageSize
		basePort := 20000
		if page == "2" {
			n = 1
			basePort = 30000
		}
		matches := make([]map[string]any, 0, n)
		for i := 0; i < n; i++ {
			matches = append(matches, map[string]any{
				"ip_str":    "203.0.113.10",
				"port":      basePort + i,
				"hostnames": []string{fmt.Sprintf("p%s-%d.example", page, i)},
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"matches": matches})
	}))
	defer shodan.Close()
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
		Client: &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil}},
		Bases:  vendor.Bases{Shodan: shodan.URL, FOFA: shodan.URL, Hunter: shodan.URL},
	}))
	defer srv.Close()
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	loginBody := call(t, client, http.MethodPost, srv.URL+"/api/login", "", []byte(`{"username":"admin","password":"admin"}`), http.StatusOK)
	var login struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(loginBody), &login); err != nil {
		t.Fatal(err)
	}
	call(t, client, http.MethodPost, srv.URL+"/api/settings", login.Token, []byte(`{"shodan_apikey":"shodan-key"}`), http.StatusOK)
	body := call(t, client, http.MethodPost, srv.URL+"/api/survey", login.Token, []byte(`{"queries":{}}`), http.StatusOK)
	var parsed struct {
		Platforms []struct {
			Source string `json:"source"`
		} `json:"platforms"`
		Items []struct {
			HarborURL string `json:"harbor_url"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &parsed); err != nil {
		t.Fatalf("survey json: %v %s", err, body)
	}
	if calls.Load() != 2 || len(parsed.Items) != vendor.SurveyPageSize+1 || len(parsed.Platforms) != 1 || parsed.Platforms[0].Source != "shodan" {
		t.Fatalf("pages=%d items=%d platforms=%v body=%s", calls.Load(), len(parsed.Items), parsed.Platforms, body)
	}
	if strings.Contains(body, "FOFA") || strings.Contains(body, "Hunter") {
		t.Fatalf("other platforms appeared: %s", body)
	}
}

func TestSurveyFollowsPlatformTotal(t *testing.T) {
	const total = vendor.SurveyPageSize*6 + 1
	var calls atomic.Int32
	shodan := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		n, err := strconv.Atoi(page)
		if err != nil || n < 1 || n > 7 {
			t.Errorf("page %s", page)
		}
		calls.Add(1)
		count := vendor.SurveyPageSize
		if n == 7 {
			count = 1
		}
		matches := make([]map[string]any, 0, count)
		for i := 0; i < count; i++ {
			matches = append(matches, map[string]any{
				"ip_str":    "203.0.113.10",
				"port":      20000 + (n-1)*vendor.SurveyPageSize + i,
				"hostnames": []string{fmt.Sprintf("p%s-%d.example", page, i)},
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"total": total, "matches": matches})
	}))
	defer shodan.Close()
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
		Client: &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil}},
		Bases:  vendor.Bases{Shodan: shodan.URL},
	}))
	defer srv.Close()
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	loginBody := call(t, client, http.MethodPost, srv.URL+"/api/login", "", []byte(`{"username":"admin","password":"admin"}`), http.StatusOK)
	var login struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(loginBody), &login); err != nil {
		t.Fatal(err)
	}
	call(t, client, http.MethodPost, srv.URL+"/api/settings", login.Token, []byte(`{"shodan_apikey":"shodan-key"}`), http.StatusOK)
	body := call(t, client, http.MethodPost, srv.URL+"/api/survey", login.Token, []byte(`{"queries":{}}`), http.StatusOK)
	var parsed struct {
		Platforms []struct {
			Matched int `json:"matched"`
			Count   int `json:"count"`
		} `json:"platforms"`
		Items []struct {
			HarborURL string `json:"harbor_url"`
		} `json:"items"`
		Notices []string `json:"notices"`
	}
	if err := json.Unmarshal([]byte(body), &parsed); err != nil {
		t.Fatalf("survey json: %v %s", err, body)
	}
	if calls.Load() != 7 || len(parsed.Items) != total || len(parsed.Platforms) != 1 || parsed.Platforms[0].Matched != total || parsed.Platforms[0].Count != total || len(parsed.Notices) != 0 {
		t.Fatalf("pages=%d items=%d platforms=%v notices=%v", calls.Load(), len(parsed.Items), parsed.Platforms, parsed.Notices)
	}
}

func TestShodanPageImportsOnlyHarbor(t *testing.T) {
	reg := fixtest.StartTLS(t)
	harborIP := "127.0.0.1"
	nginxIP := "203.0.113.50"
	searches := 0
	shodan := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("key") != "shodan-page-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/shodan/host/search" {
			searches++
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total": 3,
				"matches": []map[string]any{
					{"ip_str": harborIP, "port": reg.Port, "product": "Harbor", "org": "示例机构", "location": map[string]string{"country_name": "China", "city": "Hangzhou"}, "http": map[string]string{"title": "Harbor"}},
					{"ip_str": harborIP, "port": reg.Port, "product": "Harbor", "hostnames": []string{"extra.example"}},
					{"ip_str": nginxIP, "port": 80, "product": "nginx", "org": "其他", "http": map[string]string{"title": "Welcome"}},
					{"ip_str": "203.0.113.51", "port": 443, "cpe": []string{"cpe:/a:goharbor:harbor"}, "org": "证书里的 Harbor"},
				},
			})
			return
		}
		ip := strings.TrimPrefix(r.URL.Path, "/shodan/host/")
		switch ip {
		case harborIP:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ip_str": harborIP,
				"org":    "示例机构",
				"data": []map[string]any{{
					"port": reg.Port, "product": "Harbor", "transport": "tcp",
					"ssl": map[string]any{"cert": map[string]any{"subject": map[string]string{"CN": "127.0.0.1"}}},
				}},
			})
		case nginxIP:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ip_str": nginxIP,
				"org":    "其他",
				"data": []map[string]any{{
					"port": 80, "product": "nginx", "transport": "tcp",
				}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer shodan.Close()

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
		Bases:  vendor.Bases{Shodan: shodan.URL},
	}))
	defer srv.Close()
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	call(t, client, http.MethodPost, srv.URL+"/api/shodan/search", "", []byte(`{"query":"product:\"Harbor\""}`), http.StatusUnauthorized)

	loginBody := call(t, client, http.MethodPost, srv.URL+"/api/login", "", []byte(`{"username":"admin","password":"admin"}`), http.StatusOK)
	var login struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(loginBody), &login); err != nil || login.Token == "" {
		t.Fatalf("login: %s", loginBody)
	}
	token := login.Token
	call(t, client, http.MethodPost, srv.URL+"/api/shodan/search", token, []byte(`{"query":""}`), http.StatusBadRequest)
	missing := call(t, client, http.MethodPost, srv.URL+"/api/shodan/search", token, []byte(`{"query":"product:\"nginx\""}`), http.StatusBadRequest)
	if !strings.Contains(missing, "设置") {
		t.Fatalf("missing key = %s", missing)
	}
	call(t, client, http.MethodPost, srv.URL+"/api/settings", token, []byte(`{"shodan_apikey":"shodan-page-key"}`), http.StatusOK)

	capped := call(t, client, http.MethodPost, srv.URL+"/api/shodan/search", token, []byte(`{"query":"port:80","page":6}`), http.StatusBadRequest)
	if !strings.Contains(capped, "500") {
		t.Fatalf("page cap = %s", capped)
	}
	if searches != 0 {
		t.Fatalf("page 6 called shodan %d times", searches)
	}
	call(t, client, http.MethodPost, srv.URL+"/api/shodan/search", token, []byte(`{"query":"port:80","page":5}`), http.StatusOK)
	if searches != 1 {
		t.Fatalf("page 5 searches=%d", searches)
	}

	found := call(t, client, http.MethodPost, srv.URL+"/api/shodan/search", token, []byte(`{"query":"product:\"nginx\" port:80"}`), http.StatusOK)
	if strings.Contains(found, "shodan-page-key") {
		t.Fatalf("search echoed the key: %s", found)
	}
	var page struct {
		Total int `json:"total"`
		Items []struct {
			IP        string   `json:"ip"`
			Port      int      `json:"port"`
			Product   string   `json:"product"`
			Harbor    bool     `json:"harbor"`
			Hostnames []string `json:"hostnames"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(found), &page); err != nil {
		t.Fatal(err)
	}
	if page.Total != 3 || len(page.Items) != 3 {
		t.Fatalf("deduped page total=%d items=%d body=%s", page.Total, len(page.Items), found)
	}
	var harborRows, nginxRows int
	for _, item := range page.Items {
		if item.IP == harborIP && item.Port == reg.Port {
			harborRows++
			if !item.Harbor || len(item.Hostnames) != 1 || item.Hostnames[0] != "extra.example" {
				t.Fatalf("harbor row = %+v", item)
			}
		}
		if item.IP == nginxIP {
			nginxRows++
			if item.Harbor {
				t.Fatalf("nginx marked harbor: %+v", item)
			}
		}
		if item.IP == "203.0.113.51" && !item.Harbor {
			t.Fatalf("cpe harbor was not identified: %+v", item)
		}
	}
	if harborRows != 1 || nginxRows != 1 {
		t.Fatalf("rows harbor=%d nginx=%d", harborRows, nginxRows)
	}

	detail := call(t, client, http.MethodGet, srv.URL+"/api/shodan/host?ip="+harborIP, token, nil, http.StatusOK)
	if !strings.Contains(detail, `"harbor":true`) || strings.Contains(detail, "shodan-page-key") {
		t.Fatalf("detail = %s", detail)
	}

	exported := call(t, client, http.MethodPost, srv.URL+"/api/shodan/export", token, []byte(foundItems(found)), http.StatusOK)
	if !strings.HasPrefix(exported, "\uFEFF") || !strings.Contains(exported, "是否 Harbor") || !strings.Contains(exported, "nginx") || !strings.Contains(exported, harborIP) {
		t.Fatalf("export = %q", exported)
	}

	mixed := `{"items":[{"ip":"` + harborIP + `","port":` + strconv.Itoa(reg.Port) + `},{"ip":"` + nginxIP + `","port":80}]}`
	rejected := call(t, client, http.MethodPost, srv.URL+"/api/shodan/import", token, []byte(mixed), http.StatusBadRequest)
	if !strings.Contains(rejected, "仅 Harbor") {
		t.Fatalf("mixed import = %s", rejected)
	}
	rows, err := st.Search("")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("rejected import wrote %d assets", len(rows))
	}
	onlyNginx := `{"items":[{"ip":"` + nginxIP + `","port":80}]}`
	call(t, client, http.MethodPost, srv.URL+"/api/shodan/import", token, []byte(onlyNginx), http.StatusBadRequest)

	onlyHarbor := `{"items":[{"ip":"` + harborIP + `","port":` + strconv.Itoa(reg.Port) + `}]}`
	imported := call(t, client, http.MethodPost, srv.URL+"/api/shodan/import", token, []byte(onlyHarbor), http.StatusOK)
	if !strings.Contains(imported, fixtest.NginxRepo) || !strings.Contains(imported, reg.URL) {
		t.Fatalf("harbor import = %s", imported)
	}
}

func TestShodanCountTrendsStreamAndAccountCheck(t *testing.T) {
	fix := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api-info":
			if r.URL.Query().Get("key") != "live-key" {
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "Invalid API key"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"plan": "dev", "query_credits": 42, "scan_credits": 7, "monitored_ips": 1, "unlocked": true,
			})
		case "/api/v1/info/my":
			if r.URL.Query().Get("email") != "mapper@example.com" || r.URL.Query().Get("key") != "fofa-key" {
				_ = json.NewEncoder(w).Encode(map[string]any{"error": true, "errmsg": "key error"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": false, "email": "mapper@example.com", "username": "mapper", "fcoin": 3, "vip_level": 1, "isvip": true,
				"fofa_point": 10, "remain_free_point": 0, "remain_api_query": -1, "remain_api_data": 80,
			})
		case "/openApi/userInfo":
			if r.URL.Query().Get("api-key") != "hunter-key" {
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 401, "message": "invalid api key"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 200, "data": map[string]any{"rest_quota": "80", "consume_quota": 2}})
		case "/shodan/host/count":
			if r.URL.Query().Get("facets") != "country:2" {
				t.Errorf("facets = %s", r.URL.Query().Get("facets"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total": 6312,
				"facets": map[string]any{
					"country": []map[string]any{{"count": 100, "value": "CN"}, {"count": 40, "value": "US"}},
					"port":    []map[string]any{{"count": 3, "value": 443}},
				},
			})
		case "/api/v1/search":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total":   90,
				"matches": []map[string]any{{"month": "2024-01", "count": 10}, {"month": "2024-02", "count": 12}},
				"facets": map[string]any{
					"country": []map[string]any{
						{"key": "2024-01", "values": []map[string]any{{"count": 4, "value": "US"}}},
						{"key": "2024-02", "values": []map[string]any{{"count": 9, "value": "CN"}}},
					},
				},
			})
		case "/shodan/custom":
			_, _ = w.Write([]byte("{\"ip_str\":\"203.0.113.10\",\"port\":443,\"product\":\"Harbor\",\"org\":\"Example\"}\n"))
			_, _ = w.Write([]byte("{\"event\":\"debug\",\"discarded\":2}\n"))
			_, _ = w.Write([]byte("{\"ip_str\":\"203.0.113.11\",\"port\":80,\"product\":\"nginx\"}\n"))
		case "/shodan/ports/80":
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "enterprise only"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer fix.Close()
	st, err := store.Open(filepath.Join(t.TempDir(), "harbor.db"))
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := auth.New("admin", "admin")
	if err != nil {
		t.Fatal(err)
	}
	outbound := &http.Client{Transport: &http.Transport{Proxy: nil}}
	srv := httptest.NewServer(New(Config{
		Store:  st,
		Auth:   mgr,
		Client: outbound,
		Bases: vendor.Bases{
			Shodan: fix.URL, Stream: fix.URL, Trends: fix.URL, FOFA: fix.URL, Hunter: fix.URL,
		},
	}))
	defer srv.Close()
	caller := &http.Client{Transport: &http.Transport{Proxy: nil}}
	loginBody := call(t, caller, http.MethodPost, srv.URL+"/api/login", "", []byte(`{"username":"admin","password":"admin"}`), http.StatusOK)
	var login struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(loginBody), &login); err != nil {
		t.Fatal(err)
	}
	token := login.Token
	call(t, caller, http.MethodPost, srv.URL+"/api/settings/check", "", []byte(`{"source":"shodan"}`), http.StatusUnauthorized)
	saved := call(t, caller, http.MethodPost, srv.URL+"/api/settings", token, []byte(`{"shodan_apikey":"live-key","fofa_email":"mapper@example.com","fofa_apikey":"fofa-key","hunter_apikey":"hunter-key"}`), http.StatusOK)
	if !strings.Contains(saved, `"fofa_apikey":"fofa-key"`) || !strings.Contains(saved, `"hunter_apikey":"hunter-key"`) {
		t.Fatalf("settings = %s", saved)
	}
	checked := call(t, caller, http.MethodPost, srv.URL+"/api/settings/check", token, []byte(`{"source":"shodan"}`), http.StatusOK)
	if !strings.Contains(checked, "套餐") || !strings.Contains(checked, "dev") || strings.Contains(checked, "live-key") {
		t.Fatalf("shodan check = %s", checked)
	}
	fofa := call(t, caller, http.MethodPost, srv.URL+"/api/settings/check", token, []byte(`{"source":"fofa"}`), http.StatusOK)
	if !strings.Contains(fofa, "mapper@example.com") || !strings.Contains(fofa, "VIP") || !strings.Contains(fofa, "剩余查询次数") || !strings.Contains(fofa, "不限") || !strings.Contains(fofa, "剩余返回数量") || !strings.Contains(fofa, "80") {
		t.Fatalf("fofa check = %s", fofa)
	}
	hunter := call(t, caller, http.MethodPost, srv.URL+"/api/settings/check", token, []byte(`{"source":"hunter"}`), http.StatusOK)
	if !strings.Contains(hunter, "剩余额度") || !strings.Contains(hunter, "80") {
		t.Fatalf("hunter check = %s", hunter)
	}
	bad := call(t, caller, http.MethodPost, srv.URL+"/api/settings/check", token, []byte(`{"source":"shodan","shodan_apikey":"nope"}`), http.StatusBadRequest)
	if !strings.Contains(bad, "Invalid API key") && !strings.Contains(bad, "被拒绝") {
		t.Fatalf("rejected check = %s", bad)
	}
	counted := call(t, caller, http.MethodPost, srv.URL+"/api/shodan/count", token, []byte(`{"query":"product:\"Harbor\"","facets":"country:2"}`), http.StatusOK)
	if !strings.Contains(counted, `"total":6312`) || !strings.Contains(counted, "CN") || !strings.Contains(counted, "443") {
		t.Fatalf("count = %s", counted)
	}
	trended := call(t, caller, http.MethodPost, srv.URL+"/api/shodan/trends", token, []byte(`{"query":"product:\"Harbor\""}`), http.StatusOK)
	if !strings.Contains(trended, "2024-01") || !strings.Contains(trended, "2024-02") || !strings.Contains(trended, "CN") || strings.Contains(trended, "US") {
		t.Fatalf("trends = %s", trended)
	}
	streamed := call(t, caller, http.MethodPost, srv.URL+"/api/shodan/stream", token, []byte(`{"kind":"custom","query":"product:\"Harbor\"","limit":10}`), http.StatusOK)
	if !strings.Contains(streamed, "203.0.113.10") || !strings.Contains(streamed, "203.0.113.11") || !strings.Contains(streamed, `"harbor":true`) {
		t.Fatalf("stream = %s", streamed)
	}
	denied := call(t, caller, http.MethodPost, srv.URL+"/api/shodan/stream", token, []byte(`{"kind":"ports","ports":"80"}`), http.StatusBadRequest)
	if !strings.Contains(denied, "enterprise only") {
		t.Fatalf("ports stream = %s", denied)
	}
	call(t, caller, http.MethodPost, srv.URL+"/api/shodan/stream", token, []byte(`{"kind":"custom","query":""}`), http.StatusBadRequest)
}

func TestSyncQueueSkipsFinishedOrigin(t *testing.T) {
	reg := fixtest.StartTLS(t)
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusInternalServerError)
	}))
	defer bad.Close()
	st, err := store.Open(filepath.Join(t.TempDir(), "harbor.db"))
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := auth.New("admin", "admin")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(New(Config{Store: st, Auth: mgr, Client: reg.Client}))
	defer srv.Close()
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	call(t, client, http.MethodGet, srv.URL+"/api/sync", "", nil, http.StatusUnauthorized)
	loginBody := call(t, client, http.MethodPost, srv.URL+"/api/login", "", []byte(`{"username":"admin","password":"admin"}`), http.StatusOK)
	var login struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(loginBody), &login); err != nil || login.Token == "" {
		t.Fatal(loginBody)
	}
	token := login.Token
	payload := `{"items":[{"harbor_url":"` + reg.URL + `","company":"队列公司","domains":["queue.example"]},{"harbor_url":"` + reg.URL + `"},{"harbor_url":"` + bad.URL + `"}]}`
	first := call(t, client, http.MethodPost, srv.URL+"/api/sync", token, []byte(payload), http.StatusOK)
	if !strings.Contains(first, `"queued":2`) {
		t.Fatalf("enqueue = %s", first)
	}
	deadline := time.Now().Add(8 * time.Second)
	var saved []model.Asset
	for time.Now().Before(deadline) {
		saved, err = st.Search(fixtest.NginxRepo)
		snap, snapErr := st.SyncSnapshot()
		if err == nil && snapErr == nil && len(saved) == 1 && saved[0].ProjectID == 1 && snap.Failed >= 1 && snap.Running == 0 && snap.Pending == 0 {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if len(saved) != 1 || saved[0].ProjectID != 1 {
		t.Fatalf("synced asset = %#v err=%v", saved, err)
	}
	again := call(t, client, http.MethodPost, srv.URL+"/api/sync", token, []byte(`{"items":[{"harbor_url":"`+reg.URL+`"}]}`), http.StatusOK)
	if !strings.Contains(again, `"queued":0`) || !strings.Contains(again, `"skipped":1`) {
		t.Fatalf("second enqueue = %s", again)
	}
	retried := call(t, client, http.MethodPost, srv.URL+"/api/sync/retry", token, []byte(`{}`), http.StatusOK)
	if !strings.Contains(retried, `"retried":1`) {
		t.Fatalf("retry = %s", retried)
	}
}

func TestSyncStopLetsTheQueueContinue(t *testing.T) {
	reg := fixtest.StartTLS(t)
	started := make(chan struct{})
	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-started:
		default:
			close(started)
		}
		<-r.Context().Done()
	}))
	defer hang.Close()
	st, err := store.Open(filepath.Join(t.TempDir(), "harbor.db"))
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := auth.New("admin", "admin")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(New(Config{Store: st, Auth: mgr, Client: reg.Client}))
	defer srv.Close()
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	loginBody := call(t, client, http.MethodPost, srv.URL+"/api/login", "", []byte(`{"username":"admin","password":"admin"}`), http.StatusOK)
	var login struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(loginBody), &login); err != nil || login.Token == "" {
		t.Fatal(loginBody)
	}
	token := login.Token
	payload := `{"items":[{"harbor_url":"` + hang.URL + `"},{"harbor_url":"` + reg.URL + `"}]}`
	queued := call(t, client, http.MethodPost, srv.URL+"/api/sync", token, []byte(payload), http.StatusOK)
	if !strings.Contains(queued, `"queued":2`) {
		t.Fatalf("enqueue = %s", queued)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("hung origin was not claimed")
	}
	deadline := time.Now().Add(4 * time.Second)
	for {
		saved, err := st.Search(fixtest.NginxRepo)
		if err == nil && len(saved) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("healthy origin waited behind the hung one: %v", err)
		}
		time.Sleep(30 * time.Millisecond)
	}
	stopped := call(t, client, http.MethodPost, srv.URL+"/api/sync/stop", token, []byte(`{"harbor_url":"`+hang.URL+`"}`), http.StatusOK)
	if !strings.Contains(stopped, `"stopped":1`) && !strings.Contains(stopped, hang.URL) {
		t.Fatalf("stop = %s", stopped)
	}
	deadline = time.Now().Add(3 * time.Second)
	for {
		snap, err := st.SyncSnapshot()
		if err == nil && snap.Running == 0 && snap.Stopped == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("stop left the queue running: %+v %v", snap, err)
		}
		time.Sleep(30 * time.Millisecond)
	}
	one := call(t, client, http.MethodPost, srv.URL+"/api/sync/retry", token, []byte(`{"harbor_url":"`+hang.URL+`"}`), http.StatusOK)
	if !strings.Contains(one, `"retried":1`) {
		t.Fatalf("single retry = %s", one)
	}
	call(t, client, http.MethodPost, srv.URL+"/api/sync/stop", token, []byte(`{"harbor_url":"`+hang.URL+`"}`), http.StatusOK)
}

func TestSyncPauseHoldsTheQueueAndLogsTheFailure(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusInternalServerError)
	}))
	defer bad.Close()
	started := make(chan struct{})
	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-started:
		default:
			close(started)
		}
		<-r.Context().Done()
	}))
	defer hang.Close()
	st, err := store.Open(filepath.Join(t.TempDir(), "harbor.db"))
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := auth.New("admin", "admin")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(New(Config{Store: st, Auth: mgr}))
	defer srv.Close()
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	call(t, client, http.MethodGet, srv.URL+"/api/sync/logs", "", nil, http.StatusUnauthorized)
	call(t, client, http.MethodGet, srv.URL+"/api/sync/jobs", "", nil, http.StatusUnauthorized)
	loginBody := call(t, client, http.MethodPost, srv.URL+"/api/login", "", []byte(`{"username":"admin","password":"admin"}`), http.StatusOK)
	var login struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(loginBody), &login); err != nil || login.Token == "" {
		t.Fatal(loginBody)
	}
	token := login.Token
	paused := call(t, client, http.MethodPost, srv.URL+"/api/sync/pause", token, []byte(`{}`), http.StatusOK)
	if !strings.Contains(paused, `"paused":true`) {
		t.Fatalf("pause = %s", paused)
	}
	queued := call(t, client, http.MethodPost, srv.URL+"/api/sync", token, []byte(`{"items":[{"harbor_url":"`+bad.URL+`"}]}`), http.StatusOK)
	if !strings.Contains(queued, `"queued":1`) {
		t.Fatalf("enqueue while paused = %s", queued)
	}
	time.Sleep(1200 * time.Millisecond)
	snap, err := st.SyncSnapshot()
	if err != nil || !snap.Paused || snap.Running != 0 || snap.Pending != 1 {
		t.Fatalf("paused queue claimed work: %+v %v", snap, err)
	}
	resumed := call(t, client, http.MethodPost, srv.URL+"/api/sync/resume", token, []byte(`{}`), http.StatusOK)
	if !strings.Contains(resumed, `"paused":false`) {
		t.Fatalf("resume = %s", resumed)
	}
	deadline := time.Now().Add(6 * time.Second)
	var failedLog string
	for time.Now().Before(deadline) {
		failedLog = call(t, client, http.MethodGet, srv.URL+"/api/sync/logs?status=failed", token, nil, http.StatusOK)
		if strings.Contains(failedLog, bad.URL) && strings.Contains(failedLog, "nope") {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if !strings.Contains(failedLog, bad.URL) || !strings.Contains(failedLog, "nope") {
		t.Fatalf("failed log = %s", failedLog)
	}
	var page struct {
		Logs []store.SyncLog `json:"logs"`
	}
	if err := json.Unmarshal([]byte(failedLog), &page); err != nil {
		t.Fatal(err)
	}
	var stamped bool
	for _, row := range page.Logs {
		if row.HarborURL == bad.URL && row.Status == "failed" && len(row.At) == 19 && strings.Contains(row.Detail, "nope") {
			stamped = true
		}
	}
	if !stamped {
		t.Fatalf("log rows = %#v", page.Logs)
	}
	listed := call(t, client, http.MethodGet, srv.URL+"/api/sync/jobs?status=failed&limit=5", token, nil, http.StatusOK)
	if !strings.Contains(listed, bad.URL) || !strings.Contains(listed, `"total":`) {
		t.Fatalf("job page = %s", listed)
	}
	progress := call(t, client, http.MethodGet, srv.URL+"/api/sync", token, nil, http.StatusOK)
	if !strings.Contains(progress, `"jobs":[]`) || strings.Contains(progress, bad.URL) {
		t.Fatalf("progress included job rows: %s", progress)
	}
	call(t, client, http.MethodPost, srv.URL+"/api/sync/pause", token, nil, http.StatusOK)
	queued = call(t, client, http.MethodPost, srv.URL+"/api/sync", token, []byte(`{"items":[{"harbor_url":"`+hang.URL+`"}]}`), http.StatusOK)
	if !strings.Contains(queued, `"queued":1`) {
		t.Fatalf("enqueue hang = %s", queued)
	}
	time.Sleep(800 * time.Millisecond)
	snap, err = st.SyncSnapshot()
	if err != nil || snap.Running != 0 {
		t.Fatalf("paused queue claimed the hung origin: %+v %v", snap, err)
	}
	resumed = call(t, client, http.MethodPost, srv.URL+"/api/sync/resume", token, []byte(`{}`), http.StatusOK)
	if !strings.Contains(resumed, `"paused":false`) {
		t.Fatalf("resume before hang = %s", resumed)
	}
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("hung origin was not claimed")
	}
	held := call(t, client, http.MethodPost, srv.URL+"/api/sync/pause", token, []byte(`{}`), http.StatusOK)
	if !strings.Contains(held, `"paused":true`) {
		t.Fatalf("pause running = %s", held)
	}
	deadline = time.Now().Add(4 * time.Second)
	for {
		snap, err = st.SyncSnapshot()
		if err != nil {
			t.Fatal(err)
		}
		jobs, _, jobErr := st.ListSyncJobs(20, 0, "pending")
		if jobErr != nil {
			t.Fatal(jobErr)
		}
		waiting := false
		for _, job := range jobs {
			if job.HarborURL == hang.URL && job.Status == "pending" && job.Detail != "读取超时" {
				waiting = true
			}
		}
		if waiting && snap.Running == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("pause left the hung origin: %+v jobs=%+v", snap, jobs)
		}
		time.Sleep(30 * time.Millisecond)
	}
	logs := call(t, client, http.MethodGet, srv.URL+"/api/sync/logs?status=failed", token, nil, http.StatusOK)
	if strings.Contains(logs, hang.URL) {
		t.Fatalf("paused origin was logged as failed: %s", logs)
	}
}

func foundItems(searchBody string) string {
	var page struct {
		Items json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal([]byte(searchBody), &page); err != nil {
		return `{"items":[]}`
	}
	return `{"items":` + string(page.Items) + `}`
}
