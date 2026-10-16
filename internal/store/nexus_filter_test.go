package store

import (
	"path/filepath"
	"testing"

	"harbor-asset/internal/nexus"
)

func TestNexusRepoFilters(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "assets.db"))
	if err != nil {
		t.Fatal(err)
	}
	online := true
	offline := false
	insert := func(name, kind, format, policy, status string, on *bool) {
		t.Helper()
		asset, err := nexus.NewAsset("http://nexus.example:8081", "", nil, nexus.Repository{
			Name: name, Type: kind, Format: format, VersionPolicy: policy, Online: on, Description: status,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.UpsertNexusRepo(asset); err != nil {
			t.Fatal(err)
		}
	}
	insert("quay-proxy", "proxy", "docker", "", "Remote Available", &online)
	insert("applications", "hosted", "helm", "RELEASE", "", &online)
	insert("old-proxy", "proxy", "docker", "", "Remote Auto Blocked and Unavailable", &offline)

	page, err := st.ListNexusRepos(NexusQuery{Status: "Remote Available", Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if page.All != 3 || page.Total != 1 || len(page.Items) != 1 || page.Items[0].Name != "quay-proxy" {
		t.Fatalf("status page all=%d total=%d %#v", page.All, page.Total, page.Items)
	}
	if len(page.Facets.Format) != 2 || len(page.Facets.Status) != 2 || len(page.Facets.Type) != 2 {
		t.Fatalf("facets %#v", page.Facets)
	}

	page, err = st.ListNexusRepos(NexusQuery{Format: "docker", Online: "no", Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || page.Items[0].Name != "old-proxy" {
		t.Fatalf("offline docker %#v", page.Items)
	}

	page, err = st.ListNexusRepos(NexusQuery{Type: "hosted", VersionPolicy: "RELEASE", Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || page.Items[0].Name != "applications" {
		t.Fatalf("hosted %#v", page.Items)
	}
}
