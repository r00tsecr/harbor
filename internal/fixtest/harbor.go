// Package fixtest serves a local Harbor, TLS certificate, and ICP备案 fixture.
package fixtest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

const (
	TLSOrg      = "测试公司"
	ICPCompany  = "测试公司备案"
	CertDomain  = "harbor.example.com"
	AltDomain   = "registry.example.com"
	ExtraDomain = "icp-extra.example.com"

	NginxRepo   = "library/nginx"
	NginxTag    = "1.25"
	NginxDigest = "sha256:1111nginx"
	NginxPull   = int64(42)
	NginxBytes  = int64(2 * 1024 * 1024 * 1024)

	AppRepo   = "internal/app"
	AppTag    = "dev"
	AppDigest = "sha256:2222app"
	AppPull   = int64(3)
	AppBytes  = int64(5 * 1024 * 1024)

	MediaType  = "application/vnd.docker.container.image.v1+json"
	PushTime   = "2024-06-01T00:00:00.000Z"
	DeniedBody = "DENIED-ARTIFACT-BYTES"
)

// Harbor is a fixture registry. Client trusts its certificate when TLS is on.
type Harbor struct {
	URL       string
	Port      int
	Client    *http.Client
	saw       atomic.Bool
	manifests atomic.Int32
}

// ManifestGets counts manifest requests. A cached artifact must not increase it.
func (h *Harbor) ManifestGets() int { return int(h.manifests.Load()) }

// SawAuth reports whether any request carried an Authorization header.
func (h *Harbor) SawAuth() bool { return h.saw.Load() }

// StartTLS serves the fixture over HTTPS with an organization and SAN certificate.
func StartTLS(t *testing.T) *Harbor {
	t.Helper()
	cert, pool := leafCert(t)
	h := &Harbor{}
	ts := httptest.NewUnstartedServer(h.handler())
	ts.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	h.URL = ts.URL
	h.Port = portOf(t, ts.URL)
	h.Client = &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			Proxy:           nil,
			TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
		},
	}
	return h
}

// StartPlain serves the same API without TLS, so certificate identity is absent.
func StartPlain(t *testing.T) *Harbor {
	t.Helper()
	h := &Harbor{}
	ts := httptest.NewServer(h.handler())
	t.Cleanup(ts.Close)
	h.URL = ts.URL
	h.Port = portOf(t, ts.URL)
	h.Client = &http.Client{
		Timeout:   10 * time.Second,
		Transport: &http.Transport{Proxy: nil},
	}
	return h
}

// StartICP serves an ICP备案 lookup. Only CertDomain returns a company and an extra domain.
func StartICP(t *testing.T) string {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/query" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("domain") == CertDomain {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"company": ICPCompany,
				"domains": []string{CertDomain, ExtraDomain},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"company": "", "domains": []string{}})
	}))
	t.Cleanup(ts.Close)
	return ts.URL
}

func (h *Harbor) handler() http.Handler {
	mux := http.NewServeMux()
	note := func(r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			h.saw.Store(true)
		}
	}
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		note(r)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("harbor"))
	})
	mux.HandleFunc("GET /api/v2.0/projects", func(w http.ResponseWriter, r *http.Request) {
		note(r)
		writeJSON(w, []map[string]any{
			{"name": "library", "project_id": 1, "metadata": map[string]any{"public": "true"}},
			{"name": "internal", "project_id": 2, "metadata": map[string]any{"public": "false"}},
		})
	})
	mux.HandleFunc("GET /api/v2.0/projects/{project}", func(w http.ResponseWriter, r *http.Request) {
		note(r)
		switch r.PathValue("project") {
		case "library":
			writeJSON(w, map[string]any{"name": "library", "project_id": 1, "metadata": map[string]any{"public": "true"}})
		case "internal":
			writeJSON(w, map[string]any{"name": "internal", "project_id": 2, "metadata": map[string]any{"public": "false"}})
		default:
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc("GET /api/v2.0/projects/{project}/repositories", func(w http.ResponseWriter, r *http.Request) {
		note(r)
		switch r.PathValue("project") {
		case "library":
			writeJSON(w, []map[string]any{{"name": NginxRepo, "pull_count": NginxPull}})
		case "internal":
			writeJSON(w, []map[string]any{{"name": AppRepo, "pull_count": AppPull}})
		default:
			http.NotFound(w, r)
		}
	})
	mux.HandleFunc("GET /api/v2.0/projects/{project}/repositories/{repo}/artifacts", func(w http.ResponseWriter, r *http.Request) {
		note(r)
		writeArtifactList(w, r)
	})
	mux.HandleFunc("GET /api/v2.0/projects/{project}/repositories/{repo}/artifacts/{ref}", func(w http.ResponseWriter, r *http.Request) {
		note(r)
		writeArtifactOne(w, r)
	})
	mux.HandleFunc("GET /v2/{project}/{repo}/manifests/{tag}", func(w http.ResponseWriter, r *http.Request) {
		note(r)
		h.manifests.Add(1)
		project, repo, tag := r.PathValue("project"), r.PathValue("repo"), r.PathValue("tag")
		if project == "library" && repo == "nginx" && tag == NginxTag {
			w.Header().Set("Content-Type", "application/vnd.docker.distribution.manifest.v2+json")
			_, _ = w.Write(nginxImage.Manifest)
			return
		}
		if project == "internal" && repo == "app" && tag == AppTag {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(DeniedBody))
			return
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc("GET /v2/{project}/{repo}/blobs/{digest}", func(w http.ResponseWriter, r *http.Request) {
		note(r)
		if r.PathValue("project") != "library" || r.PathValue("repo") != "nginx" {
			http.NotFound(w, r)
			return
		}
		blob, ok := nginxImage.Blobs[r.PathValue("digest")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(blob)
	})
	return mux
}

func writeArtifactList(w http.ResponseWriter, r *http.Request) {
	switch r.PathValue("project") + "/" + r.PathValue("repo") {
	case NginxRepo:
		writeJSON(w, []map[string]any{artifact(NginxDigest, NginxBytes, NginxTag)})
	case AppRepo:
		writeJSON(w, []map[string]any{artifact(AppDigest, AppBytes, AppTag)})
	default:
		http.NotFound(w, r)
	}
}

func writeArtifactOne(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("project") + "/" + r.PathValue("repo")
	ref := r.PathValue("ref")
	switch {
	case key == NginxRepo && ref == NginxTag:
		writeJSON(w, artifact(NginxDigest, NginxBytes, NginxTag))
	case key == AppRepo && ref == AppTag:
		writeJSON(w, artifact(AppDigest, AppBytes, AppTag))
	default:
		http.NotFound(w, r)
	}
}

func artifact(digest string, size int64, tag string) map[string]any {
	return map[string]any{
		"digest":     digest,
		"size":       size,
		"media_type": MediaType,
		"push_time":  PushTime,
		"tags":       []map[string]string{{"name": tag, "push_time": PushTime}},
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func portOf(t *testing.T, raw string) int {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func leafCert(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "fixture-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTpl, caTpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leafTpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject: pkix.Name{
			CommonName:   CertDomain,
			Organization: []string{TLSOrg},
		},
		DNSNames:    []string{CertDomain, AltDomain},
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:   time.Now().Add(-time.Hour),
		NotAfter:    time.Now().Add(24 * time.Hour),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTpl, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(caCert)
	return tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: leafKey}, pool
}
