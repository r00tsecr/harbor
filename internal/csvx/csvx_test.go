package csvx_test

import (
	"bytes"
	"strings"
	"testing"

	"harbor-asset/internal/csvx"
	"harbor-asset/internal/impex"
	"harbor-asset/internal/store"
)

func TestTemplateRoundTrip(t *testing.T) {
	tpl := csvx.Template()
	text := string(tpl)
	for _, col := range csvx.Columns {
		if !strings.Contains(text, col) {
			t.Fatalf("template missing %s", col)
		}
	}
	body := string(tpl) + strings.Join([]string{
		"https://harbor.example.com,library/demo,示例公司,b.example|a.example,是,是,1.5,GB,9,v2|v1",
		"https://harbor.example.com,library/hidden,示例公司,a.example,否,,8,MB,1,dev",
		"",
	}, "\n")
	st, err := store.Open(t.TempDir() + "/assets.json")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := impex.CSV(st, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if len(saved) != 2 {
		t.Fatalf("saved %d", len(saved))
	}
	demo, err := st.Search("library/demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(demo) != 1 {
		t.Fatalf("demo search = %#v", demo)
	}
	row := demo[0]
	if row.HarborURL != "https://harbor.example.com" || row.RepoName != "library/demo" || row.Company != "示例公司" {
		t.Fatalf("identity %#v", row)
	}
	if len(row.Domains) != 2 || row.Domains[0] != "a.example" || row.Domains[1] != "b.example" {
		t.Fatalf("domains %#v", row.Domains)
	}
	if !row.Public || !row.PrivateDev {
		t.Fatalf("explicit private dev not kept: public=%v private=%v", row.Public, row.PrivateDev)
	}
	if row.SizeMagnitude != 1.5 || row.SizeUnit != "GB" || row.PullCount != 9 {
		t.Fatalf("size/pulls = %v %s %d", row.SizeMagnitude, row.SizeUnit, row.PullCount)
	}
	if len(row.Tags) != 2 || row.Tags[0].Name != "v1" || row.Tags[1].Name != "v2" {
		t.Fatalf("tags %#v", row.Tags)
	}
	hidden, err := st.Search("library/hidden")
	if err != nil {
		t.Fatal(err)
	}
	if len(hidden) != 1 || hidden[0].Public || !hidden[0].PrivateDev || hidden[0].SizeUnit != "MB" || hidden[0].SizeMagnitude != 8 {
		t.Fatalf("derived row %#v", hidden)
	}
	miss, err := st.Search("zzz-no-match")
	if err != nil {
		t.Fatal(err)
	}
	if len(miss) != 0 {
		t.Fatalf("non-match %#v", miss)
	}
}

func TestMalformedCSVDoesNotImport(t *testing.T) {
	st, err := store.Open(t.TempDir() + "/assets.json")
	if err != nil {
		t.Fatal(err)
	}
	bad := string(csvx.Template()) + "https://harbor.example.com,library/demo,示例公司,a.example,是,是,1,TB,1,v1\n"
	if _, err := impex.CSV(st, bytes.NewReader([]byte(bad))); err == nil {
		t.Fatal("expected malformed csv error")
	}
	got, err := st.Search("")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("store changed after error: %#v", got)
	}
	if _, err := impex.CSV(st, strings.NewReader("a,b,c\n1,2,3\n")); err == nil {
		t.Fatal("expected header error")
	}
	got, err = st.Search("")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("store changed after header error: %#v", got)
	}
}
