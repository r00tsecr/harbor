package store

import (
	"path/filepath"
	"strings"
	"testing"

	"harbor-asset/internal/nexus"
)

func TestNexusQueueAndChecks(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "assets.db"))
	if err != nil {
		t.Fatal(err)
	}
	first, err := st.UpsertNexus(nexus.Project{Origin: "http://first.example:8081", Company: "甲", Domains: []string{"first.example"}})
	if err != nil {
		t.Fatal(err)
	}
	second, err := st.UpsertNexus(nexus.Project{Origin: "http://second.example:8081", Company: "乙", Domains: []string{"second.example"}})
	if err != nil {
		t.Fatal(err)
	}
	page, err := st.ListNexusQueue("", 20, 0)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || page.Pending != 2 || len(page.Items) != 2 || page.Items[0].ID != second.ID || page.Items[1].ID != first.ID {
		t.Fatalf("order %#v", page.Items)
	}
	if page.Items[0].Tries != 0 || page.Items[0].Company != "乙" || len(page.Items[0].Domains) != 1 {
		t.Fatalf("row %#v", page.Items[0])
	}
	narrow, err := st.ListNexusQueue("second.example", 20, 0)
	if err != nil || narrow.Total != 1 || narrow.Pending != 2 || narrow.Items[0].Origin != second.Origin {
		t.Fatalf("search total=%d pending=%d %#v %v", narrow.Total, narrow.Pending, narrow.Items, err)
	}

	dropped, err := st.RetryNexus(second.ID)
	if err != nil || dropped {
		t.Fatalf("first retry dropped=%v %v", dropped, err)
	}
	dropped, err = st.RetryNexus(second.ID)
	if err != nil || dropped {
		t.Fatalf("second retry dropped=%v %v", dropped, err)
	}
	page, err = st.ListNexusQueue("", 20, 0)
	if err != nil || page.Items[0].ID != first.ID || page.Items[1].Tries != 2 {
		t.Fatalf("after retries %#v %v", page.Items, err)
	}
	dropped, err = st.RetryNexus(second.ID)
	if err != nil || !dropped {
		t.Fatalf("third retry dropped=%v %v", dropped, err)
	}
	page, err = st.ListNexusQueue("", 20, 0)
	if err != nil || page.Total != 1 || page.Pending != 1 || page.Items[0].ID != first.ID {
		t.Fatalf("after drop total=%d pending=%d %#v %v", page.Total, page.Pending, page.Items, err)
	}

	if err := st.AddNexusCheck(second.Origin, "failed", "端口拒绝", 0); err != nil {
		t.Fatal(err)
	}
	if err := st.AddNexusCheck("http://written.example:8081", "confirmed", "", 3); err != nil {
		t.Fatal(err)
	}
	if err := st.AddNexusCheck("http://empty.example:8081", "empty", "", 0); err != nil {
		t.Fatal(err)
	}
	if err := st.AddNexusCheck("http://nope.example:8081", "nope", "", 0); err == nil {
		t.Fatal("accepted an unknown status")
	}
	long := strings.Repeat("测", 200)
	if err := st.AddNexusCheck("http://long.example:8081", "failed", long, 0); err != nil {
		t.Fatal(err)
	}
	checks, err := st.ListNexusChecks("", "", 20, 0)
	if err != nil {
		t.Fatal(err)
	}
	if checks.Total != 4 || checks.Pending != 1 || checks.Confirmed != 1 || checks.Empty != 1 || checks.Failed != 2 {
		t.Fatalf("counts total=%d pending=%d confirmed=%d empty=%d failed=%d", checks.Total, checks.Pending, checks.Confirmed, checks.Empty, checks.Failed)
	}
	if checks.Items[0].Status != "failed" || len([]rune(checks.Items[0].Detail)) != 180 {
		t.Fatalf("newest %#v", checks.Items[0])
	}
	failed, err := st.ListNexusChecks("端口", "failed", 20, 0)
	if err != nil || failed.Total != 1 || failed.Items[0].Origin != second.Origin || failed.Items[0].Detail != "端口拒绝" || failed.Failed != 2 {
		t.Fatalf("failed search %#v %v", failed, err)
	}
}
