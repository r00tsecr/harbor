package store

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"harbor-asset/internal/model"
)

func TestSearchSavedAssets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "assets.json")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	nginx := model.Asset{
		HarborURL:     "https://harbor.example.com",
		RepoName:      "library/nginx",
		Company:       "示例公司",
		Domains:       []string{"b.example", "a.example"},
		Public:        true,
		PrivateDev:    false,
		SizeMagnitude: 1.5,
		SizeUnit:      "GB",
		PullCount:     10,
		Tags:          []model.Tag{{Name: "1.25", Digest: "sha256:abc"}},
	}
	app := nginx
	app.RepoName = "internal/app"
	app.Public = false
	app.PrivateDev = true
	app.SizeMagnitude = 8
	app.SizeUnit = "MB"
	app.PullCount = 2
	app.Tags = []model.Tag{{Name: "dev"}}
	if _, err := st.Upsert(nginx); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Upsert(app); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := reopened.Search("library/nginx")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("search matches = %d, want 1", len(got))
	}
	row := got[0]
	if row.HarborURL != "https://harbor.example.com" || row.RepoName != "library/nginx" {
		t.Fatalf("identity = %s %s", row.HarborURL, row.RepoName)
	}
	if row.Company != "示例公司" {
		t.Fatalf("company = %s", row.Company)
	}
	if !reflect.DeepEqual(row.Domains, []string{"a.example", "b.example"}) {
		t.Fatalf("domains = %#v", row.Domains)
	}
	if row.Public != true || row.PrivateDev != false {
		t.Fatalf("public=%v private_dev=%v", row.Public, row.PrivateDev)
	}
	if row.SizeMagnitude != 1.5 || row.SizeUnit != "GB" {
		t.Fatalf("size = %v %s", row.SizeMagnitude, row.SizeUnit)
	}
	if row.PullCount != 10 {
		t.Fatalf("pulls = %d", row.PullCount)
	}
	if len(row.Tags) != 1 || row.Tags[0].Name != "1.25" {
		t.Fatalf("tags = %#v", row.Tags)
	}

	miss, err := reopened.Search("zzz-no-match")
	if err != nil {
		t.Fatal(err)
	}
	if len(miss) != 0 {
		t.Fatalf("non-match returned %#v", miss)
	}
	byTag, err := reopened.Search("dev")
	if err != nil {
		t.Fatal(err)
	}
	if len(byTag) != 1 || byTag[0].RepoName != "internal/app" {
		t.Fatalf("tag search = %#v", byTag)
	}
}

func TestListAssetsPagesAndMatchesHost(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "harbor.db"))
	if err != nil {
		t.Fatal(err)
	}
	rows := []model.Asset{
		{
			HarborURL: "http://10.1.2.3:8443", RepoName: "library/alpha", Company: "甲",
			Domains: []string{"cdn.example"}, Public: true, SizeMagnitude: 2, SizeUnit: "GB",
			PullCount: 4, ProjectID: 1, Tags: []model.Tag{{Name: "latest"}, {Name: "1.0"}},
		},
		{
			HarborURL: "https://harbor.example.com", RepoName: "library/beta", Company: "乙",
			Domains: []string{"ops.example"}, Public: false, PrivateDev: true, SizeMagnitude: 8, SizeUnit: "MB",
			PullCount: 1, ProjectID: 2, Tags: []model.Tag{{Name: "dev"}},
		},
		{
			HarborURL: "http://10.9.9.9", RepoName: "library/gamma", Company: "甲",
			Public: true, SizeMagnitude: 1, SizeUnit: "MB", PullCount: 3, ProjectID: 3,
		},
	}
	for _, row := range rows {
		if _, err := st.Upsert(row); err != nil {
			t.Fatal(err)
		}
	}
	page, err := st.ListAssets(AssetFilter{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 3 || len(page.Items) != 1 || page.Items[0].RepoName != "library/alpha" || page.Items[0].TagCount != 2 {
		t.Fatalf("first page %#v", page)
	}
	if page.Public != 2 || page.PrivateDev != 1 || page.Companies != 2 || page.Pulls != 8 || page.Tagged != 2 {
		t.Fatalf("totals %#v", page)
	}
	next, err := st.ListAssets(AssetFilter{Limit: 1, Offset: 1})
	if err != nil || len(next.Items) != 1 || next.Items[0].RepoName != "library/beta" {
		t.Fatalf("second page %#v %v", next.Items, err)
	}
	byIP, err := st.ListAssets(AssetFilter{Host: "10.1.2.3"})
	if err != nil || byIP.Total != 1 || byIP.Items[0].RepoName != "library/alpha" {
		t.Fatalf("ip search %#v %v", byIP, err)
	}
	byDomain, err := st.ListAssets(AssetFilter{Q: "ops.example"})
	if err != nil || byDomain.Total != 1 || byDomain.Items[0].RepoName != "library/beta" {
		t.Fatalf("domain search %#v %v", byDomain, err)
	}
	byTag, err := st.ListAssets(AssetFilter{Tag: "dev", Public: "no"})
	if err != nil || byTag.Total != 1 || byTag.Items[0].RepoName != "library/beta" {
		t.Fatalf("tag filter %#v %v", byTag, err)
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "harbor.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting("shodan_apikey", "stored-key"); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := reopened.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if got["shodan_apikey"] != "stored-key" {
		t.Fatalf("settings = %#v", got)
	}
	if err := reopened.DeleteSetting("shodan_apikey"); err != nil {
		t.Fatal(err)
	}
	got, err = reopened.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got["shodan_apikey"]; ok {
		t.Fatalf("deleted setting still present: %#v", got)
	}
}

func TestRejectNonSQLiteFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.json")
	if err := os.WriteFile(path, []byte("{\"assets\":[]}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil {
		t.Fatal("non-sqlite file opened")
	}
}
