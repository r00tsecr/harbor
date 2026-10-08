package nexus

import (
	"context"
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
