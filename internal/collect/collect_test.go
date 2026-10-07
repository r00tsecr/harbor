package collect

import (
	"context"
	"errors"
	"net/url"
	"testing"

	"harbor-asset/internal/enrich"
	"harbor-asset/internal/fixtest"
	"harbor-asset/internal/harbor"
	"harbor-asset/internal/model"
	"harbor-asset/internal/store"
)

func TestCollectAndTagActions(t *testing.T) {
	t.Log("fixture gap: none; Harbor TLS certificate and ICP备案 are local httptest servers; no live vendor, ICP, or third-party Harbor calls")
	ctx := context.Background()
	reg := fixtest.StartTLS(t)
	icp := fixtest.StartICP(t)

	assets, err := Collect(ctx, reg.Client, icp, reg.URL, enrich.Hint{})
	if err != nil {
		t.Fatal(err)
	}
	if reg.SawAuth() {
		t.Fatal("collector sent credentials to Harbor")
	}
	nginx := findRepo(t, assets, fixtest.NginxRepo)
	app := findRepo(t, assets, fixtest.AppRepo)

	if nginx.HarborURL != reg.URL {
		t.Fatalf("harbor url = %s, want %s", nginx.HarborURL, reg.URL)
	}
	if nginx.Company != fixtest.TLSOrg+"；"+fixtest.ICPCompany {
		t.Fatalf("company = %q", nginx.Company)
	}
	requireDomains(t, nginx.Domains, []string{fixtest.CertDomain, fixtest.ExtraDomain, fixtest.AltDomain})
	if !nginx.Public || nginx.PrivateDev {
		t.Fatalf("public project private_dev = public:%v private:%v", nginx.Public, nginx.PrivateDev)
	}
	if nginx.SizeMagnitude != 2 || nginx.SizeUnit != "GB" {
		t.Fatalf("nginx size = %v %s", nginx.SizeMagnitude, nginx.SizeUnit)
	}
	if nginx.PullCount != fixtest.NginxPull {
		t.Fatalf("pulls = %d", nginx.PullCount)
	}
	if len(nginx.Tags) != 1 || nginx.Tags[0].Name != fixtest.NginxTag || nginx.Tags[0].Digest != fixtest.NginxDigest {
		t.Fatalf("tags = %#v", nginx.Tags)
	}

	if app.Public || !app.PrivateDev {
		t.Fatalf("private project = public:%v private_dev:%v", app.Public, app.PrivateDev)
	}
	if app.SizeMagnitude != 5 || app.SizeUnit != "MB" {
		t.Fatalf("app size = %v %s", app.SizeMagnitude, app.SizeUnit)
	}
	if app.PullCount != fixtest.AppPull || len(app.Tags) != 1 || app.Tags[0].Name != fixtest.AppTag {
		t.Fatalf("app meta = pulls %d tags %#v", app.PullCount, app.Tags)
	}

	st, err := store.Open(t.TempDir() + "/assets.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, asset := range assets {
		if _, err := st.Upsert(asset); err != nil {
			t.Fatal(err)
		}
	}
	found, err := st.Search(fixtest.NginxRepo)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].RepoName != fixtest.NginxRepo || found[0].HarborURL != reg.URL {
		t.Fatalf("search hit = %#v", found)
	}
	miss, err := st.Search("zzz-no-match")
	if err != nil {
		t.Fatal(err)
	}
	if len(miss) != 0 {
		t.Fatalf("non-match = %#v", miss)
	}

	detail, err := harbor.Detail(ctx, reg.Client, reg.URL, fixtest.NginxRepo, fixtest.NginxTag)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Digest != fixtest.NginxDigest || detail.Size != fixtest.NginxBytes || detail.Tag != fixtest.NginxTag || detail.MediaType != fixtest.MediaType || detail.PushTime != fixtest.PushTime {
		t.Fatalf("detail = %#v", detail)
	}
	jump, err := harbor.JumpURL(reg.URL, fixtest.NginxRepo, fixtest.NginxTag)
	if err != nil {
		t.Fatal(err)
	}
	ju, err := url.Parse(jump)
	if err != nil {
		t.Fatal(err)
	}
	src, err := url.Parse(reg.URL)
	if err != nil {
		t.Fatal(err)
	}
	if ju.Host != src.Host {
		t.Fatalf("jump host %s, harbor host %s", ju.Host, src.Host)
	}
	wantPath := "/harbor/projects/library/repositories/nginx/artifacts/" + fixtest.NginxTag
	if ju.Path != wantPath {
		t.Fatalf("jump path = %s", ju.Path)
	}

	body, err := harbor.Download(ctx, reg.Client, reg.URL, fixtest.NginxRepo, fixtest.NginxTag)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != fixtest.Manifest {
		t.Fatalf("download = %q", body)
	}
	denied, err := harbor.Download(ctx, reg.Client, reg.URL, fixtest.AppRepo, fixtest.AppTag)
	if !errors.Is(err, harbor.ErrAccessDenied) {
		t.Fatalf("denied err = %v", err)
	}
	if len(denied) != 0 || string(denied) == fixtest.DeniedBody {
		t.Fatalf("denied bytes = %q", denied)
	}
	if reg.SawAuth() {
		t.Fatal("tag actions sent credentials to Harbor")
	}
}

func TestCollectWithoutSourcesDoesNotInventIdentity(t *testing.T) {
	reg := fixtest.StartPlain(t)
	assets, err := Collect(context.Background(), reg.Client, "", reg.URL, enrich.Hint{})
	if err != nil {
		t.Fatal(err)
	}
	nginx := findRepo(t, assets, fixtest.NginxRepo)
	if nginx.Company != "" || len(nginx.Domains) != 0 {
		t.Fatalf("invented identity company=%q domains=%v", nginx.Company, nginx.Domains)
	}
	if nginx.RepoName != fixtest.NginxRepo || nginx.PullCount != fixtest.NginxPull {
		t.Fatalf("repo fields lost: %#v", nginx)
	}
}

func findRepo(t *testing.T, assets []model.Asset, name string) model.Asset {
	t.Helper()
	for _, asset := range assets {
		if asset.RepoName == name {
			return asset
		}
	}
	t.Fatalf("missing repo %s in %#v", name, assets)
	return model.Asset{}
}

func requireDomains(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("domains = %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("domains = %#v, want %#v", got, want)
		}
	}
}
