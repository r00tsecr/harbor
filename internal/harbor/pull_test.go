package harbor

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"harbor-asset/internal/fixtest"
)

func TestParseBearer(t *testing.T) {
	realm, service, scope, ok := parseBearer(`Bearer realm="https://registry.example/service/token",service="harbor-registry",scope="repository:library/alpine:pull"`)
	if !ok || realm != "https://registry.example/service/token" || service != "harbor-registry" || scope != "repository:library/alpine:pull" {
		t.Fatalf("parse = %q %q %q ok=%v", realm, service, scope, ok)
	}
	if _, _, _, ok := parseBearer(`Basic realm="x"`); ok {
		t.Fatal("basic treated as bearer")
	}
}

func TestSaveTarAnonymousTokenAndHTTPRealm(t *testing.T) {
	img := fixtest.NginxImage()
	sum := sha256.Sum256(img.Manifest)
	manifestDigest := "sha256:" + hex.EncodeToString(sum[:])
	armDigest := "sha256:" + strings.Repeat("ab", 32)
	var tokenHits atomic.Int32
	var badAuth atomic.Bool
	var armHits atomic.Int32
	const issued = "anon-pull-token"
	const secretBody = "SECRET-TOKEN-BODY"
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if auth := r.Header.Get("Authorization"); auth != "" && auth != "Bearer "+issued {
			badAuth.Store(true)
		}
		switch {
		case r.URL.Path == "/service/token":
			if r.Header.Get("Authorization") != "" {
				badAuth.Store(true)
				http.Error(w, secretBody, http.StatusUnauthorized)
				return
			}
			if r.URL.Query().Get("service") != "harbor-registry" || r.URL.Query().Get("scope") != "repository:library/nginx:pull" {
				http.Error(w, "bad scope", http.StatusBadRequest)
				return
			}
			tokenHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]string{"token": issued})
		case r.URL.Path == "/v2/library/nginx/manifests/1.25":
			if r.Header.Get("Authorization") != "Bearer "+issued {
				w.Header().Set("WWW-Authenticate", `Bearer realm="https://`+srv.Listener.Addr().String()+`/service/token",service="harbor-registry",scope="repository:library/nginx:pull"`)
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(secretBody))
				return
			}
			w.Header().Set("Content-Type", "application/vnd.docker.distribution.manifest.list.v2+json")
			_, _ = w.Write(platformIndex(manifestDigest, armDigest, len(img.Manifest)))
		case strings.HasPrefix(r.URL.Path, "/v2/library/nginx/manifests/sha256:"):
			if r.Header.Get("Authorization") != "Bearer "+issued {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			digest := strings.TrimPrefix(r.URL.Path, "/v2/library/nginx/manifests/")
			if digest == armDigest {
				armHits.Add(1)
				http.NotFound(w, r)
				return
			}
			if digest != manifestDigest {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/vnd.docker.distribution.manifest.v2+json")
			_, _ = w.Write(img.Manifest)
		case strings.HasPrefix(r.URL.Path, "/v2/library/nginx/blobs/"):
			if r.Header.Get("Authorization") != "Bearer "+issued {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			blob, ok := img.Blobs[strings.TrimPrefix(r.URL.Path, "/v2/library/nginx/blobs/")]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(blob)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{Proxy: nil}}
	var buf bytes.Buffer
	if err := SaveTar(context.Background(), client, srv.URL, "library/nginx", "1.25", true, &buf, "", ""); err != nil {
		t.Fatal(err)
	}
	if tokenHits.Load() != 1 || badAuth.Load() || armHits.Load() != 0 {
		t.Fatalf("tokenHits=%d badAuth=%v armHits=%d", tokenHits.Load(), badAuth.Load(), armHits.Load())
	}
	fixtest.AssertImageTar(t, buf.Bytes())
	if bytes.Contains(buf.Bytes(), []byte(secretBody)) || bytes.Contains(buf.Bytes(), []byte(issued)) {
		t.Fatal("tar contains token material")
	}
}

func TestSaveTarTokenDeniedWritesNothing(t *testing.T) {
	const secretBody = "SECRET-TOKEN-BODY"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/service/token" {
			if r.Header.Get("Authorization") != "" {
				t.Errorf("token request carried authorization")
			}
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(secretBody))
			return
		}
		w.Header().Set("WWW-Authenticate", `Bearer realm="http://`+r.Host+`/service/token",service="harbor-registry",scope="repository:library/nginx:pull"`)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(secretBody))
	}))
	defer srv.Close()
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil}}
	var buf bytes.Buffer
	err := SaveTar(context.Background(), client, srv.URL, "library/nginx", "1.25", true, &buf, "", "")
	if !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("err = %v", err)
	}
	if buf.Len() != 0 || strings.Contains(err.Error(), secretBody) {
		t.Fatalf("err %v bytes %d", err, buf.Len())
	}
}

func TestPlatformsListsIndexArchitectures(t *testing.T) {
	amd := "sha256:" + strings.Repeat("aa", 32)
	arm := "sha256:" + strings.Repeat("bb", 32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/library/nginx/manifests/latest" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.docker.distribution.manifest.list.v2+json")
		_, _ = w.Write(platformIndex(amd, arm, 10))
	}))
	defer srv.Close()
	got, err := Platforms(context.Background(), srv.Client(), srv.URL, "library/nginx", "latest")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "linux/amd64" || got[1] != "linux/arm64" {
		t.Fatalf("platforms = %#v", got)
	}
	body := platformIndex(amd, arm, 10)
	picked, err := pickPlatform(body, "linux/arm64")
	if err != nil || picked != arm {
		t.Fatalf("arm pick %s %v", picked, err)
	}
	def, err := pickPlatform(body, "")
	if err != nil || def != amd {
		t.Fatalf("default pick %s %v", def, err)
	}
}

func TestSaveTarSkipsNonPublic(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	var buf bytes.Buffer
	err := SaveTar(context.Background(), srv.Client(), srv.URL, "internal/app", "dev", false, &buf, "", "")
	if !errors.Is(err, ErrAccessDenied) || buf.Len() != 0 || hits.Load() != 0 {
		t.Fatalf("err=%v bytes=%d hits=%d", err, buf.Len(), hits.Load())
	}
}

func TestSaveTarRegistryForbidden(t *testing.T) {
	reg := fixtest.StartPlain(t)
	var buf bytes.Buffer
	err := SaveTar(context.Background(), reg.Client, reg.URL, fixtest.AppRepo, fixtest.AppTag, true, &buf, "", "")
	if !errors.Is(err, ErrAccessDenied) {
		t.Fatal(err)
	}
	if buf.Len() != 0 || strings.Contains(err.Error(), fixtest.DeniedBody) || reg.SawAuth() {
		t.Fatalf("err=%v bytes=%d auth=%v", err, buf.Len(), reg.SawAuth())
	}
}

func platformIndex(amd64, arm string, size int) []byte {
	body, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.docker.distribution.manifest.list.v2+json",
		"manifests": []any{
			map[string]any{
				"mediaType": "application/vnd.in-toto+json",
				"digest":    "sha256:" + strings.Repeat("cd", 32),
				"platform":  map[string]string{"os": "unknown", "architecture": "unknown"},
			},
			map[string]any{
				"mediaType": "application/vnd.docker.distribution.manifest.v2+json",
				"digest":    arm,
				"size":      2,
				"platform":  map[string]string{"os": "linux", "architecture": "arm64"},
			},
			map[string]any{
				"mediaType": "application/vnd.docker.distribution.manifest.v2+json",
				"digest":    amd64,
				"size":      size,
				"platform":  map[string]string{"os": "linux", "architecture": "amd64"},
			},
		},
	})
	return body
}
