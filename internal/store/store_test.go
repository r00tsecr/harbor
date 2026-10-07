package store

import (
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
