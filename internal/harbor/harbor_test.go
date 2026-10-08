package harbor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestListRepositoriesKeepsSlashNamesAndSkipsMissing(t *testing.T) {
	var artifactURIs []string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v2.0/projects", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, []map[string]any{
			{"name": "library", "project_id": 1, "metadata": map[string]any{"public": "true"}},
		})
	})
	mux.HandleFunc("GET /api/v2.0/projects/library/repositories", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, []map[string]any{
			{"name": "library/nginx", "pull_count": 1},
			{"name": "library/quay.io/strimzi/operator", "pull_count": 2},
			{"name": "library/missing", "pull_count": 3},
		})
	})
	mux.HandleFunc("GET /api/v2.0/projects/{project}/repositories/{repo}/artifacts", func(w http.ResponseWriter, r *http.Request) {
		artifactURIs = append(artifactURIs, r.RequestURI)
		repo, _ := url.PathUnescape(r.PathValue("repo"))
		switch r.PathValue("project") + "/" + repo {
		case "library/nginx":
			writeJSON(w, []map[string]any{{"digest": "sha256:nginx", "size": 10, "tags": []map[string]string{{"name": "latest"}}}})
		case "library/quay.io/strimzi/operator":
			writeJSON(w, []map[string]any{{"digest": "sha256:slash", "size": 11, "tags": []map[string]string{{"name": "v1"}}}})
		default:
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc("GET /api/v2.0/projects/{project}/repositories/{repo}/artifacts/{ref}", func(w http.ResponseWriter, r *http.Request) {
		repo, _ := url.PathUnescape(r.PathValue("repo"))
		if r.PathValue("project")+"/"+repo == "library/quay.io/strimzi/operator" && r.PathValue("ref") == "v1" {
			writeJSON(w, map[string]any{"digest": "sha256:slash", "size": 11, "tags": []map[string]string{{"name": "v1"}}})
			return
		}
		http.NotFound(w, r)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	assets, err := ListRepositories(context.Background(), srv.Client(), srv.URL, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, asset := range assets {
		if len(asset.Tags) == 1 {
			got[asset.RepoName] = asset.Tags[0].Name
		} else {
			got[asset.RepoName] = ""
		}
	}
	if got["library/nginx"] != "latest" || got["library/quay.io/strimzi/operator"] != "v1" || len(got) != 2 {
		t.Fatalf("assets = %#v uris = %#v", got, artifactURIs)
	}
	var slashURI string
	for _, raw := range artifactURIs {
		if strings.Contains(raw, "strimzi") {
			slashURI = raw
		}
	}
	if !strings.Contains(slashURI, "quay.io%252Fstrimzi%252Foperator") {
		t.Fatalf("slash repository request = %s", slashURI)
	}
	detail, err := Detail(context.Background(), srv.Client(), srv.URL, "library/quay.io/strimzi/operator", "v1")
	if err != nil {
		t.Fatal(err)
	}
	if detail.Digest != "sha256:slash" {
		t.Fatalf("detail = %#v", detail)
	}
	jump, err := JumpURL(srv.URL, "library/quay.io/strimzi/operator", 1)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(jump, "/repositories/quay.io%2Fstrimzi%2Foperator/artifacts-tab") || strings.Contains(jump, "%252F") {
		t.Fatalf("jump = %s", jump)
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
