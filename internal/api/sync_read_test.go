package api

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestSyncDialTimeoutAndRetryClass(t *testing.T) {
	if syncDialTimeout != 3*time.Second {
		t.Fatalf("dial timeout = %s", syncDialTimeout)
	}
	if got, ok := plainHTTPOrigin("https://1.2.3.4:8443/harbor"); !ok || got != "http://1.2.3.4:8443" {
		t.Fatalf("plain http origin = %q %v", got, ok)
	}
	if _, ok := plainHTTPOrigin("http://registry.example"); ok {
		t.Fatal("http origin was rewritten")
	}
	if !retryableTimeout(errors.New("Get \"https://h\": dial tcp 1.2.3.4:443: i/o timeout")) {
		t.Fatal("dial timeout was not retried")
	}
	if retryableTimeout(errors.New("dial tcp 1.2.3.4:443: connect: connection refused")) || retryableTimeout(errors.New("dial tcp: lookup gone.example: no such host")) {
		t.Fatal("closed or missing address was retried")
	}
	if retryableTimeout(errors.New("Get \"https://h\": http: server gave HTTP response to HTTPS client")) {
		t.Fatal("plain HTTP on an HTTPS URL was treated as a dial timeout")
	}
}

func TestSyncReadsWhenTheCertNameDoesNotMatch(t *testing.T) {
	ts := httptest.NewUnstartedServer(harborRepoMux())
	ts.TLS = &tls.Config{Certificates: []tls.Certificate{expiredNameCert(t, "harbor.example.com")}}
	ts.StartTLS()
	defer ts.Close()

	parsed, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	named := "https://harbor.example.com:" + parsed.Port()
	ipURL := "https://127.0.0.1:" + parsed.Port()
	client := syncHTTPClient(func(ctx context.Context, network, addr string) (net.Conn, error) {
		_, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		return (&net.Dialer{}).DialContext(ctx, network, net.JoinHostPort("127.0.0.1", port))
	})

	ctx := context.Background()
	direct, err := readSync(ctx, client, "", named, "公司", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(direct) != 1 || direct[0].RepoName != "library/nginx" || direct[0].HarborURL != named {
		t.Fatalf("direct = %#v", direct)
	}
	mismatched, err := readSync(ctx, client, "", ipURL, "公司", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(mismatched) != 1 || mismatched[0].HarborURL != ipURL || mismatched[0].RepoName != "library/nginx" || mismatched[0].Company != "公司" {
		t.Fatalf("mismatched name = %#v", mismatched)
	}
}

func TestSyncReadsPlainHTTPServedToHTTPS(t *testing.T) {
	ts := httptest.NewServer(harborRepoMux())
	defer ts.Close()
	parsed, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	httpsURL := "https://" + parsed.Host
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	assets, err := readSync(ctx, tightSyncClient(), "", httpsURL, "公司", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := "http://" + parsed.Host
	if len(assets) != 1 || assets[0].RepoName != "library/nginx" || assets[0].HarborURL != want || assets[0].Company != "公司" {
		t.Fatalf("http fallback = %#v", assets)
	}
}

func harborRepoMux() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v2.0/projects", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"name": "library", "project_id": 1, "metadata": map[string]any{"public": "true"}},
		})
	})
	mux.HandleFunc("GET /api/v2.0/projects/library/repositories", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{{"name": "library/nginx", "pull_count": 4}})
	})
	mux.HandleFunc("GET /api/v2.0/projects/library/repositories/nginx/artifacts", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{{"digest": "sha256:nginx", "size": 8, "tags": []map[string]string{{"name": "latest"}}}})
	})
	return mux
}

func expiredNameCert(t *testing.T, dns string) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: dns},
		DNSNames:     []string{dns},
		NotBefore:    time.Now().Add(-48 * time.Hour),
		NotAfter:     time.Now().Add(-24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}
