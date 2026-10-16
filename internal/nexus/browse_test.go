package nexus

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"harbor-asset/internal/fixtest"
)

func TestDecodeExampleBrowseURL(t *testing.T) {
	got, err := DecodeBrowse("http://203.0.113.65:8081/#browse/browse:applications:istio-base%2F1.1.0%2Fistio-base-1.1.0.tgz")
	if err != nil {
		t.Fatal(err)
	}
	if got.Origin != "http://203.0.113.65:8081" || got.Repository != "applications" || got.Path != "istio-base/1.1.0/istio-base-1.1.0.tgz" {
		t.Fatalf("browse = %#v", got)
	}
	content, err := ContentURL(got.Origin, got.Repository, got.Path)
	if err != nil {
		t.Fatal(err)
	}
	if content != "http://203.0.113.65:8081/repository/applications/istio-base/1.1.0/istio-base-1.1.0.tgz" {
		t.Fatalf("content url %s", content)
	}
	repoOnly, err := DecodeBrowse("#browse/browse:applications")
	if err != nil || repoOnly.Repository != "applications" || repoOnly.Path != "" {
		t.Fatalf("repo only %#v %v", repoOnly, err)
	}
}

func TestReadTreeFoldsPagesIntoSummary(t *testing.T) {
	nx := fixtest.StartNexus(t)
	tree, err := (&Client{}).ReadTree(context.Background(), nx.URL)
	if err != nil {
		t.Fatal(err)
	}
	if nx.AuthHits.Load() != 0 {
		t.Fatal("anonymous read sent Authorization")
	}
	leaf := findAsset(tree, fixtest.NexusPath)
	if leaf == nil {
		t.Fatalf("missing example path in %#v", tree)
	}
	if leaf.Path != fixtest.NexusPath || leaf.Summary.Path != fixtest.NexusPath || leaf.Summary.Repository != fixtest.NexusRepo {
		t.Fatalf("leaf = %#v", leaf)
	}
	if leaf.Summary.Name != fixtest.NexusName || leaf.Summary.Version != fixtest.NexusVersion || leaf.Summary.Format != fixtest.NexusFormat {
		t.Fatalf("summary = %#v", leaf.Summary)
	}
	if leaf.Summary.Group != fixtest.NexusGroup || leaf.Summary.ContentType != fixtest.NexusType || leaf.Summary.Size != int64(len(fixtest.NexusBody)) || leaf.Summary.LastModified != fixtest.NexusWhen {
		t.Fatalf("summary attributes = %#v", leaf.Summary)
	}
	if findAsset(tree, fixtest.NexusNotes) == nil || findAsset(tree, fixtest.NexusExtra) == nil {
		t.Fatalf("folded pages missing a node: %#v", tree)
	}
	if tree[0].Path != "" || tree[0].Summary.Repository != fixtest.NexusRepo {
		t.Fatalf("repository root = %#v", tree[0])
	}
	if tree[0].Reference == nil || tree[0].Reference.Format != "helm" || tree[0].Reference.Type != "hosted" || tree[0].Reference.Online == nil || !*tree[0].Reference.Online {
		t.Fatalf("reference = %#v", tree[0].Reference)
	}
	proxy := findRepo(tree, "quay-proxy")
	if proxy == nil || proxy.Reference == nil || proxy.Reference.Format != "docker" || proxy.Reference.Type != "proxy" || proxy.Reference.Description != "Remote Available" {
		t.Fatalf("proxy = %#v", proxy)
	}
}

func TestRepositoryReferencesPageAndFallBack(t *testing.T) {
	prev := referenceLimit
	referenceLimit = 1
	t.Cleanup(func() { referenceLimit = prev })
	nx := fixtest.StartNexus(t)
	refs, err := (&Client{}).ListRepositories(context.Background(), nx.URL)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 2 || refs[0].Name != fixtest.NexusRepo || refs[1].Name != "quay-proxy" {
		t.Fatalf("refs = %#v", refs)
	}
	if nx.AuthHits.Load() != 0 {
		t.Fatal("reference read sent Authorization")
	}
	restOnly := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/service/rest/v1/repositories" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"name":"applications","format":"raw"}]`))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(restOnly.Close)
	refs, err = (&Client{}).ListRepositories(context.Background(), restOnly.URL)
	if err != nil || len(refs) != 1 || refs[0].Name != "applications" || refs[0].Format != "" {
		t.Fatalf("rest refs = %#v %v", refs, err)
	}
}

func TestRepositoryURLIsTheAssetID(t *testing.T) {
	online := true
	a, err := NewAsset("http://203.0.113.65:8081", "", nil, Repository{
		Name: "quay-proxy", Type: "proxy", Format: "docker", Online: &online, Description: "Remote Available",
		URL: "http://203.0.113.65:8081/repository/quay-proxy/",
	})
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewAsset("http://203.0.113.65:8081/", "", nil, Repository{
		Name: "quay-proxy", URL: "http://203.0.113.65:8081/repository/quay-proxy",
	})
	if err != nil || a.ID != b.ID || a.URL != "http://203.0.113.65:8081/repository/quay-proxy" {
		t.Fatalf("id %s %s url %s", a.ID, b.ID, a.URL)
	}
	closed, drop, err := PromoteOrigin(context.Background(), http.DefaultClient, "http://127.0.0.1:1", "", nil)
	if !drop || len(closed) != 0 || err == nil || err.Error() != "端口拒绝" {
		t.Fatalf("closed %v %v %v", drop, closed, err)
	}
}

func TestExplainDialNamesTheFailure(t *testing.T) {
	err := explainDial(&net.DNSError{Err: "no such host", Name: "missing.example", IsNotFound: true})
	if err == nil || err.Error() != "域名不存在" || strings.Contains(err.Error(), "missing.example") {
		t.Fatalf("dns %v", err)
	}
	if explainDial(errors.New("dial tcp 127.0.0.1:8081: connect: connection refused")).Error() != "端口拒绝" {
		t.Fatal("refused")
	}
	if explainDial(errors.New("dial tcp: lookup x: no route to host")).Error() != "网络不可达" {
		t.Fatal("route")
	}
	tlsErr := explainDial(errors.New(`Get "https://203.0.113.65:8081/service/extdirect": tls: first record does not look like a TLS handshake`))
	if tlsErr == nil || tlsErr.Error() != "不是 HTTPS 服务" || strings.Contains(tlsErr.Error(), "203.0.113.65") {
		t.Fatalf("tls %v", tlsErr)
	}
}

func TestAnonymousDownloadStoresSummaryAndRefusalStoresNothing(t *testing.T) {
	nx := fixtest.StartNexus(t)
	files, err := OpenFiles(filepath.Join(t.TempDir(), "nexus"))
	if err != nil {
		t.Fatal(err)
	}
	client := &Client{}
	_, err = client.Download(context.Background(), files, nx.URL, fixtest.NexusRepo, fixtest.NexusDenied)
	if err != ErrAccessDenied {
		t.Fatalf("denied err %v", err)
	}
	if nx.AuthHits.Load() != 0 {
		t.Fatal("download sent Authorization")
	}
	if bytesIn(t, files.Dir(), fixtest.NexusDeniedBody) || fileCount(t, files.Dir()) != 0 {
		t.Fatal("refused download stored bytes")
	}
	for _, repo := range []string{".", ".."} {
		raw, err := ContentURL(nx.URL, repo, fixtest.NexusPath)
		if err == nil || strings.Contains(raw, "/repository/.") {
			t.Fatalf("repository %q -> %s %v", repo, raw, err)
		}
		if _, err := client.Download(context.Background(), files, nx.URL, repo, fixtest.NexusPath); err == nil {
			t.Fatalf("download accepted repository %q", repo)
		}
	}
	if fileCount(t, files.Dir()) != 0 {
		t.Fatal("dot repository stored a file")
	}
	rec, err := client.Download(context.Background(), files, nx.URL, fixtest.NexusRepo, fixtest.NexusPath)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Path != fixtest.NexusPath || rec.Summary.Path != fixtest.NexusPath || rec.Summary.Name != fixtest.NexusName || rec.Summary.Repository != fixtest.NexusRepo {
		t.Fatalf("record = %#v", rec)
	}
	fh, stored, err := files.Open(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	body, err := readAll(fh)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != fixtest.NexusBody || stored.Summary.Version != fixtest.NexusVersion || stored.Path != fixtest.NexusPath {
		t.Fatalf("stored %q %#v", body, stored)
	}
}

func findRepo(nodes []Node, name string) *Node {
	for i := range nodes {
		if nodes[i].Name == name && nodes[i].Path == "" {
			return &nodes[i]
		}
	}
	return nil
}

func findAsset(nodes []Node, path string) *Node {
	for i := range nodes {
		if nodes[i].Asset && nodes[i].Path == path {
			return &nodes[i]
		}
		if found := findAsset(nodes[i].Children, path); found != nil {
			return found
		}
	}
	return nil
}

func fileCount(t *testing.T, dir string) int {
	t.Helper()
	n := 0
	_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err == nil && info != nil && !info.IsDir() {
			n++
		}
		return nil
	})
	return n
}

func bytesIn(t *testing.T, dir, marker string) bool {
	t.Helper()
	found := false
	_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		b, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(b), marker) {
			found = true
		}
		return nil
	})
	return found
}

func readAll(fh *os.File) ([]byte, error) {
	return os.ReadFile(fh.Name())
}
