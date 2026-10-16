package fixtest

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

const (
	NexusRepo       = "applications"
	NexusPath       = "istio-base/1.1.0/istio-base-1.1.0.tgz"
	NexusBody       = "nexus-istio-bytes"
	NexusName       = "istio-base"
	NexusVersion    = "1.1.0"
	NexusFormat     = "raw"
	NexusGroup      = "charts"
	NexusType       = "application/gzip"
	NexusWhen       = "2019-03-19T00:00:00.000+00:00"
	NexusNotes      = "notes/readme.txt"
	NexusExtra      = "extra/only-asset.txt"
	NexusDenied     = "secret/hidden.txt"
	NexusDeniedBody = "DENIED-NEXUS-BYTES"
)

// Nexus is a local Sonatype Nexus Repository Manager fixture.
type Nexus struct {
	URL      string
	AuthHits atomic.Int32
}

// StartNexus serves status, repositories, paged components and assets, and content paths.
func StartNexus(t *testing.T) *Nexus {
	t.Helper()
	n := &Nexus{}
	srv := httptest.NewServer(n.handler())
	t.Cleanup(srv.Close)
	n.URL = srv.URL
	return n
}

func (n *Nexus) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			n.AuthHits.Add(1)
		}
		switch {
		case r.URL.Path == "/service/rest/v1/status":
			writeJSON(w, map[string]string{"status": "ok"})
		case r.URL.Path == "/service/extdirect" && r.Method == http.MethodPost:
			n.references(w, r)
		case r.URL.Path == "/service/rest/v1/repositories":
			writeJSON(w, []map[string]string{{
				"name":   NexusRepo,
				"format": NexusFormat,
				"type":   "hosted",
				"url":    "http://127.0.0.1/repository/" + NexusRepo,
			}})
		case r.URL.Path == "/service/rest/v1/components":
			n.components(w, r)
		case r.URL.Path == "/service/rest/v1/assets":
			n.assets(w, r)
		case r.URL.Path == "/repository/"+NexusRepo+"/"+NexusPath:
			w.Header().Set("Content-Type", NexusType)
			w.Header().Set("Last-Modified", "Tue, 19 Mar 2019 00:00:00 GMT")
			_, _ = w.Write([]byte(NexusBody))
		case r.URL.Path == "/repository/"+NexusRepo+"/"+NexusDenied:
			http.Error(w, NexusDeniedBody, http.StatusUnauthorized)
		default:
			http.NotFound(w, r)
		}
	})
}

func (n *Nexus) references(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Data []struct {
			Start int `json:"start"`
			Limit int `json:"limit"`
		} `json:"data"`
	}
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	_ = json.Unmarshal(raw, &req)
	all := []map[string]any{
		reference(NexusRepo, "hosted", "helm", n.URL+"/repository/"+NexusRepo+"/", true, ""),
		reference("quay-proxy", "proxy", "docker", n.URL+"/repository/quay-proxy/", true, "Remote Available"),
	}
	start, limit := 0, len(all)
	if len(req.Data) > 0 {
		start = req.Data[0].Start
		if req.Data[0].Limit > 0 {
			limit = req.Data[0].Limit
		}
	}
	if start < 0 || start > len(all) {
		start = len(all)
	}
	end := start + limit
	if end > len(all) {
		end = len(all)
	}
	writeJSON(w, map[string]any{
		"tid":    1,
		"action": "coreui_Repository",
		"method": "readReferences",
		"result": map[string]any{"success": true, "data": all[start:end]},
		"type":   "rpc",
	})
}

func reference(name, kind, format, rawURL string, online bool, description string) map[string]any {
	var desc any
	if description != "" {
		desc = description
	}
	return map[string]any{
		"type":          kind,
		"format":        format,
		"versionPolicy": nil,
		"url":           rawURL,
		"status": map[string]any{
			"repositoryName": name,
			"online":         online,
			"description":    desc,
			"reason":         nil,
		},
		"sortOrder": 0,
		"id":        name,
		"name":      name,
	}
}

func (n *Nexus) components(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("repository") != NexusRepo {
		writeJSON(w, map[string]any{"items": []any{}, "continuationToken": nil})
		return
	}
	if r.URL.Query().Get("continuationToken") == "" {
		writeJSON(w, map[string]any{
			"items":             []any{component("notes", "1", NexusNotes, "text/plain", len("note"))},
			"continuationToken": "page-2",
		})
		return
	}
	writeJSON(w, map[string]any{
		"items":             []any{component(NexusName, NexusVersion, NexusPath, NexusType, len(NexusBody))},
		"continuationToken": nil,
	})
}

func (n *Nexus) assets(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("repository") != NexusRepo {
		writeJSON(w, map[string]any{"items": []any{}, "continuationToken": nil})
		return
	}
	writeJSON(w, map[string]any{
		"items": []any{
			asset(NexusPath, NexusType, len(NexusBody)),
			asset(NexusExtra, "text/plain", 4),
		},
		"continuationToken": nil,
	})
}

func component(name, version, path, contentType string, size int) map[string]any {
	return map[string]any{
		"id":         "component-" + name,
		"repository": NexusRepo,
		"format":     NexusFormat,
		"group":      NexusGroup,
		"name":       name,
		"version":    version,
		"assets":     []any{asset(path, contentType, size)},
	}
}

func asset(path, contentType string, size int) map[string]any {
	return map[string]any{
		"downloadUrl":  "http://127.0.0.1:1/not-the-content-path",
		"path":         path,
		"id":           "asset-" + path,
		"repository":   NexusRepo,
		"format":       NexusFormat,
		"contentType":  contentType,
		"lastModified": NexusWhen,
		"fileSize":     size,
	}
}
