package enrich

import "testing"

func TestMergeLeavesEmptySourcesEmpty(t *testing.T) {
	got := Merge("", nil, "", nil, Hint{})
	if got.Company != "" || len(got.Domains) != 0 {
		t.Fatalf("invented identity: %#v", got)
	}
}

func TestMergeJoinsCertificateAndICP(t *testing.T) {
	got := Merge(
		"测试公司",
		[]string{"registry.example.com", "harbor.example.com"},
		"测试公司备案",
		[]string{"icp-extra.example.com", "harbor.example.com"},
		Hint{},
	)
	if got.Company != "测试公司；测试公司备案" {
		t.Fatalf("company = %q", got.Company)
	}
	want := []string{"harbor.example.com", "icp-extra.example.com", "registry.example.com"}
	if len(got.Domains) != len(want) {
		t.Fatalf("domains = %#v", got.Domains)
	}
	for i := range want {
		if got.Domains[i] != want[i] {
			t.Fatalf("domains = %#v", got.Domains)
		}
	}
}
