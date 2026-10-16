package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"harbor-asset/internal/auth"
	"harbor-asset/internal/fixtest"
	"harbor-asset/internal/library"
	"harbor-asset/internal/nexus"
	"harbor-asset/internal/store"
	"harbor-asset/internal/vendor"
)

func TestNexusAPIListsTreeDownloadAndSurvey(t *testing.T) {
	reg := fixtest.StartTLS(t)
	nx := fixtest.StartNexus(t)
	var shodanQuery atomic.Value
	var fofaQuery atomic.Value
	vendors := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/shodan/host/search"):
			shodanQuery.Store(r.URL.Query().Get("query"))
			u, _ := url.Parse(nx.URL)
			port, _ := strconv.Atoi(u.Port())
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total": 1,
				"matches": []any{map[string]any{
					"ip_str":    u.Hostname(),
					"port":      port,
					"hostnames": []string{},
					"org":       "示例机构",
				}},
			})
		case strings.HasSuffix(r.URL.Path, "/api/v1/info/my"):
			remain := -1
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error":            false,
				"email":            "mapper@example.com",
				"username":         "mapper",
				"remain_api_query": remain,
				"remain_api_data":  remain,
			})
		case strings.HasSuffix(r.URL.Path, "/api/v1/search/all"):
			raw, err := base64.URLEncoding.DecodeString(r.URL.Query().Get("qbase64"))
			if err != nil {
				http.Error(w, "bad query", http.StatusBadRequest)
				return
			}
			fofaQuery.Store(string(raw))
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error":   false,
				"size":    1,
				"results": [][]string{{nx.URL, "127.0.0.1", "", "Nexus Repository Manager"}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer vendors.Close()
	var hunterHits atomic.Int32
	hunter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hunterHits.Add(1)
		http.Error(w, "hunter", http.StatusInternalServerError)
	}))
	defer hunter.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "assets.db"))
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
	files, err := nexus.OpenFiles(filepath.Join(t.TempDir(), "nexus"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(New(Config{
		Store:  st,
		Auth:   mgr,
		Client: reg.Client,
		Bases:  vendor.Bases{Shodan: vendors.URL, FOFA: vendors.URL, Hunter: hunter.URL},
		Images: images,
		Nexus:  files,
	}))
	defer srv.Close()
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	token := nexusLogin(t, client, srv.URL)

	call(t, client, http.MethodPost, srv.URL+"/api/nexus/survey", token, []byte(`{}`), http.StatusBadRequest)
	if err := st.SetSetting("shodan_apikey", "shodan-nexus-test"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting("fofa_email", "mapper@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting("fofa_apikey", "fofa-nexus-test"); err != nil {
		t.Fatal(err)
	}
	surveyBody := call(t, client, http.MethodPost, srv.URL+"/api/nexus/survey", token, []byte(`{}`), http.StatusOK)
	if strings.Contains(surveyBody, "shodan-nexus-test") || strings.Contains(surveyBody, "fofa-nexus-test") || strings.Contains(surveyBody, "mapper@example.com") {
		t.Fatal("survey response contained credentials")
	}
	var surveyed struct {
		Origins   []string `json:"origins"`
		Platforms []struct {
			Source   string `json:"source"`
			Query    string `json:"query"`
			Count    int    `json:"count"`
			Imported int    `json:"imported"`
		} `json:"platforms"`
	}
	if err := json.Unmarshal([]byte(surveyBody), &surveyed); err != nil {
		t.Fatal(err)
	}
	if len(surveyed.Origins) != 1 || surveyed.Origins[0] != nx.URL {
		t.Fatalf("origins %#v", surveyed.Origins)
	}
	seen := map[string]bool{}
	for _, platform := range surveyed.Platforms {
		seen[platform.Source] = true
		if platform.Query != nexus.Query(platform.Source) || strings.Contains(platform.Query, "Harbor") {
			t.Fatalf("platform query %#v", platform)
		}
		if platform.Count != 1 || platform.Imported != 1 {
			t.Fatalf("platform counts %#v", platform)
		}
	}
	if !seen["shodan"] || !seen["fofa"] || seen["hunter"] {
		t.Fatalf("platforms %#v", surveyed.Platforms)
	}
	if shodanQuery.Load().(string) != nexus.Query("shodan") || fofaQuery.Load().(string) != nexus.Query("fofa") {
		t.Fatalf("vendor queries shodan %v fofa %v", shodanQuery.Load(), fofaQuery.Load())
	}
	if hunterHits.Load() != 0 {
		t.Fatal("survey called hunter")
	}
	again := call(t, client, http.MethodPost, srv.URL+"/api/nexus/survey", token, []byte(`{}`), http.StatusOK)
	if strings.Count(again, nx.URL) != 1 {
		t.Fatalf("second survey origins %s", again)
	}

	promoted, drop, err := nexus.PromoteOrigin(context.Background(), reg.Client, nx.URL, "示例机构", nil)
	if err != nil || !drop || len(promoted) != 2 {
		t.Fatalf("promote %v %v %#v", err, drop, promoted)
	}
	for _, asset := range promoted {
		if _, err := st.UpsertNexusRepo(asset); err != nil {
			t.Fatal(err)
		}
	}
	listed := call(t, client, http.MethodGet, srv.URL+"/api/nexus", token, nil, http.StatusOK)
	var nexusPage struct {
		Items []struct {
			ID          string `json:"id"`
			Origin      string `json:"origin"`
			Name        string `json:"name"`
			URL         string `json:"url"`
			Type        string `json:"type"`
			Format      string `json:"format"`
			Description string `json:"description"`
		} `json:"items"`
		Total int `json:"total"`
	}
	if err := json.Unmarshal([]byte(listed), &nexusPage); err != nil || nexusPage.Total != 2 || len(nexusPage.Items) != 2 {
		t.Fatalf("nexus list %s", listed)
	}
	var repoID string
	seenRepo := map[string]bool{}
	for _, item := range nexusPage.Items {
		if item.Origin != nx.URL || !strings.HasPrefix(item.URL, nx.URL+"/repository/") {
			t.Fatalf("nexus row %#v", item)
		}
		seenRepo[item.Name] = true
		if item.Name == fixtest.NexusRepo {
			repoID = item.ID
			if item.Format != "helm" || item.Type != "hosted" {
				t.Fatalf("applications %#v", item)
			}
		}
		if item.Name == "quay-proxy" && (item.Format != "docker" || item.Description != "Remote Available") {
			t.Fatalf("proxy %#v", item)
		}
	}
	if repoID == "" || !seenRepo["quay-proxy"] || strings.Contains(listed, "library/nginx") {
		t.Fatalf("nexus list %s", listed)
	}
	narrow := call(t, client, http.MethodGet, srv.URL+"/api/nexus?"+url.Values{"status": {"Remote Available"}, "format": {"docker"}}.Encode(), token, nil, http.StatusOK)
	var narrowPage struct {
		Items []struct {
			Name string `json:"name"`
		} `json:"items"`
		Total int `json:"total"`
		All   int `json:"all"`
	}
	if err := json.Unmarshal([]byte(narrow), &narrowPage); err != nil || narrowPage.All != 2 || narrowPage.Total != 1 || len(narrowPage.Items) != 1 || narrowPage.Items[0].Name != "quay-proxy" {
		t.Fatalf("filtered nexus list %s", narrow)
	}

	queued := call(t, client, http.MethodGet, srv.URL+"/api/nexus/queue", token, nil, http.StatusOK)
	if strings.Contains(queued, "项目不存在") || !strings.Contains(queued, nx.URL) {
		t.Fatalf("queue %s", queued)
	}
	var queuePage struct {
		Items []struct {
			Origin string `json:"origin"`
			Tries  int    `json:"tries"`
		} `json:"items"`
		Total   int `json:"total"`
		Pending int `json:"pending"`
	}
	if err := json.Unmarshal([]byte(queued), &queuePage); err != nil || queuePage.Pending < 1 || queuePage.Total < 1 {
		t.Fatalf("queue %s", queued)
	}
	queuedOrigin := false
	for _, item := range queuePage.Items {
		if item.Origin == nx.URL && item.Tries == 0 {
			queuedOrigin = true
		}
	}
	if !queuedOrigin {
		t.Fatalf("queue %s", queued)
	}
	if err := st.AddNexusCheck(nx.URL, "confirmed", "", 2); err != nil {
		t.Fatal(err)
	}
	checked := call(t, client, http.MethodGet, srv.URL+"/api/nexus/checks?status=confirmed", token, nil, http.StatusOK)
	if strings.Contains(checked, "项目不存在") || !strings.Contains(checked, nx.URL) {
		t.Fatalf("checks %s", checked)
	}
	var checkPage struct {
		Items []struct {
			Origin string `json:"origin"`
			Status string `json:"status"`
			Repos  int    `json:"repos"`
		} `json:"items"`
		Confirmed int `json:"confirmed"`
	}
	if err := json.Unmarshal([]byte(checked), &checkPage); err != nil || checkPage.Confirmed != 1 || len(checkPage.Items) != 1 || checkPage.Items[0].Status != "confirmed" || checkPage.Items[0].Repos != 2 || checkPage.Items[0].Origin != nx.URL {
		t.Fatalf("checks %s", checked)
	}

	call(t, client, http.MethodPost, srv.URL+"/api/collect", token, []byte(`{"harbor_url":"`+reg.URL+`"}`), http.StatusOK)
	harborList := call(t, client, http.MethodGet, srv.URL+"/api/assets?q="+fixtest.NginxRepo, token, nil, http.StatusOK)
	if strings.Contains(harborList, nx.URL) || !strings.Contains(harborList, fixtest.NginxRepo) {
		t.Fatalf("harbor list %s", harborList)
	}
	var harborPage struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(harborList), &harborPage); err != nil || len(harborPage.Items) != 1 {
		t.Fatalf("harbor page %s", harborList)
	}
	harborResp, _ := callRaw(t, client, http.MethodGet, srv.URL+"/api/assets/"+harborPage.Items[0].ID+"/download?tag="+fixtest.NginxTag, token, nil)
	if harborResp.StatusCode != http.StatusOK || harborResp.Header.Get("Content-Type") != "application/x-tar" || !strings.Contains(harborResp.Header.Get("Content-Disposition"), ".tar") {
		t.Fatalf("harbor download %d %s", harborResp.StatusCode, harborResp.Header.Get("Content-Type"))
	}

	id := repoID
	detail := call(t, client, http.MethodGet, srv.URL+"/api/nexus/"+id, token, nil, http.StatusOK)
	var project nexus.Asset
	if err := json.Unmarshal([]byte(detail), &project); err != nil {
		t.Fatal(err)
	}
	if project.Origin != nx.URL || project.Name != fixtest.NexusRepo || project.Format != "helm" || project.Type != "hosted" {
		t.Fatalf("project %s", detail)
	}
	browsed := call(t, client, http.MethodGet, srv.URL+"/api/nexus/"+id+"/browse", token, nil, http.StatusOK)
	var opened struct {
		Tree []nexus.Node `json:"tree"`
	}
	if err := json.Unmarshal([]byte(browsed), &opened); err != nil {
		t.Fatal(err)
	}
	leaf := findNexusAsset(opened.Tree, fixtest.NexusPath)
	if leaf == nil || leaf.Summary.Repository != fixtest.NexusRepo || leaf.Summary.Path != fixtest.NexusPath || leaf.Summary.Name != fixtest.NexusName || leaf.Path != fixtest.NexusPath {
		t.Fatalf("tree %s", browsed)
	}
	if nx.AuthHits.Load() != 0 {
		t.Fatal("detail sent Authorization")
	}

	deniedURL := srv.URL + "/api/nexus/" + id + "/download?" + url.Values{"path": {fixtest.NexusDenied}}.Encode()
	deniedResp, deniedBody := callRaw(t, client, http.MethodGet, deniedURL, token, nil)
	if deniedResp.StatusCode != http.StatusForbidden || !strings.Contains(string(deniedBody), "目标 Nexus 拒绝访问") || strings.Contains(string(deniedBody), fixtest.NexusDeniedBody) {
		t.Fatalf("denied %d %s", deniedResp.StatusCode, deniedBody)
	}
	if nexusBytesStored(t, files.Dir()) {
		t.Fatal("refused download stored a file")
	}

	okURL := srv.URL + "/api/nexus/" + id + "/download?" + url.Values{"path": {fixtest.NexusPath}}.Encode()
	okResp, okBody := callRaw(t, client, http.MethodGet, okURL, token, nil)
	if okResp.StatusCode != http.StatusOK || okResp.Header.Get("Content-Type") == "application/x-tar" || string(okBody) != fixtest.NexusBody {
		t.Fatalf("nexus download %d %s %q", okResp.StatusCode, okResp.Header.Get("Content-Type"), okBody)
	}
	if !strings.Contains(okResp.Header.Get("Content-Disposition"), "istio-base-1.1.0.tgz") {
		t.Fatalf("disposition %s", okResp.Header.Get("Content-Disposition"))
	}
	meta := readNexusMeta(t, files.Dir())
	if meta.Path != fixtest.NexusPath || meta.Summary.Path != fixtest.NexusPath || meta.Summary.Name != fixtest.NexusName || meta.Summary.Repository != fixtest.NexusRepo || meta.Summary.Version != fixtest.NexusVersion {
		t.Fatalf("saved summary %#v", meta)
	}
	if nx.AuthHits.Load() != 0 {
		t.Fatal("download sent Authorization")
	}
	stored := call(t, client, http.MethodGet, srv.URL+"/api/nexus/files", token, nil, http.StatusOK)
	var storedPage struct {
		Items []struct {
			ID   string `json:"id"`
			Path string `json:"path"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(stored), &storedPage); err != nil || len(storedPage.Items) != 1 || storedPage.Items[0].Path != fixtest.NexusPath {
		t.Fatalf("nexus files %s", stored)
	}
	fileResp, fileBody := callRaw(t, client, http.MethodGet, srv.URL+"/api/nexus/files/"+storedPage.Items[0].ID+"/download", token, nil)
	if fileResp.StatusCode != http.StatusOK || string(fileBody) != fixtest.NexusBody {
		t.Fatalf("stored download %d %q", fileResp.StatusCode, fileBody)
	}
	call(t, client, http.MethodDelete, srv.URL+"/api/nexus/files/"+storedPage.Items[0].ID, token, nil, http.StatusOK)
	after := call(t, client, http.MethodGet, srv.URL+"/api/nexus/files", token, nil, http.StatusOK)
	if strings.Contains(after, storedPage.Items[0].ID) {
		t.Fatalf("deleted file still listed %s", after)
	}
	jobs := call(t, client, http.MethodGet, srv.URL+"/api/sync/jobs", token, nil, http.StatusOK)
	if strings.Contains(jobs, nx.URL) {
		t.Fatalf("nexus origin entered the harbor queue %s", jobs)
	}
}

func TestNexusSurveyKeepsTheOtherPlatformWhenOneStops(t *testing.T) {
	var shodanQuery atomic.Value
	vendors := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/shodan/host/search"):
			shodanQuery.Store(r.URL.Query().Get("query"))
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total": 1,
				"matches": []any{map[string]any{
					"ip_str":    "203.0.113.20",
					"port":      8081,
					"hostnames": []string{"kept.example.test"},
					"org":       "保留机构",
				}},
			})
		case strings.HasSuffix(r.URL.Path, "/api/v1/info/my"):
			remain := 0
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error":            false,
				"email":            "mapper@example.com",
				"username":         "mapper",
				"remain_api_query": remain,
			})
		default:
			http.Error(w, `{"error":true,"errmsg":"查询次数已用完"}`, http.StatusOK)
		}
	}))
	defer vendors.Close()
	st, err := store.Open(filepath.Join(t.TempDir(), "assets.db"))
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := auth.New("admin", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting("shodan_apikey", "shodan-keep-test"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting("fofa_email", "mapper@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting("fofa_apikey", "fofa-keep-test"); err != nil {
		t.Fatal(err)
	}
	images, err := library.Open(filepath.Join(t.TempDir(), "images"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(New(Config{
		Store:  st,
		Auth:   mgr,
		Images: images,
		Bases:  vendor.Bases{Shodan: vendors.URL, FOFA: vendors.URL},
	}))
	defer srv.Close()
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	token := nexusLogin(t, client, srv.URL)
	body := call(t, client, http.MethodPost, srv.URL+"/api/nexus/survey", token, []byte(`{}`), http.StatusOK)
	if strings.Contains(body, "shodan-keep-test") || strings.Contains(body, "fofa-keep-test") || strings.Contains(body, "mapper@example.com") {
		t.Fatal("survey response contained credentials")
	}
	if !strings.Contains(body, "已用完") || !strings.Contains(body, "http://kept.example.test:8081") {
		t.Fatalf("partial survey %s", body)
	}
	if shodanQuery.Load().(string) != `http.title:"Nexus Repository Manager"` {
		t.Fatalf("shodan query %v", shodanQuery.Load())
	}
	listed := call(t, client, http.MethodGet, srv.URL+"/api/nexus", token, nil, http.StatusOK)
	if strings.Contains(listed, "kept.example.test") || strings.Contains(listed, "library/") {
		t.Fatalf("nexus list %s", listed)
	}
	harbor := call(t, client, http.MethodGet, srv.URL+"/api/assets", token, nil, http.StatusOK)
	if strings.Contains(harbor, "kept.example.test") || !strings.Contains(harbor, `"items":[]`) {
		t.Fatalf("harbor list %s", harbor)
	}
}

func nexusLogin(t *testing.T, client *http.Client, base string) string {
	t.Helper()
	body := call(t, client, http.MethodPost, base+"/api/login", "", []byte(`{"username":"admin","password":"admin"}`), http.StatusOK)
	var login struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(body), &login); err != nil || login.Token == "" {
		t.Fatalf("login %s", body)
	}
	return login.Token
}

func findNexusAsset(nodes []nexus.Node, path string) *nexus.Node {
	for i := range nodes {
		if nodes[i].Asset && nodes[i].Path == path {
			return &nodes[i]
		}
		if found := findNexusAsset(nodes[i].Children, path); found != nil {
			return found
		}
	}
	return nil
}

func nexusBytesStored(t *testing.T, dir string) bool {
	t.Helper()
	found := false
	_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err == nil && info != nil && !info.IsDir() {
			found = true
		}
		return nil
	})
	return found
}

func readNexusMeta(t *testing.T, dir string) nexus.Record {
	t.Helper()
	var rec nexus.Record
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.Name() != "meta.json" {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return json.Unmarshal(b, &rec)
	})
	if err != nil || rec.Path == "" {
		t.Fatalf("meta %v %#v", err, rec)
	}
	return rec
}
