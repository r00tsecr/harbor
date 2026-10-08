package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"harbor-asset/internal/auth"
	"harbor-asset/internal/store"
	"harbor-asset/internal/vendor"
)

func TestSavedVendorBaseReplacesOfficialOrigin(t *testing.T) {
	var saw atomic.Int32
	fofa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/search/all" {
			http.NotFound(w, r)
			return
		}
		saw.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error":   false,
			"size":    1,
			"results": [][]string{{"https://mirror-harbor.example", "203.0.113.9", "mirror-harbor.example", "Harbor"}},
		})
	}))
	defer fofa.Close()
	st, err := store.Open(filepath.Join(t.TempDir(), "harbor.db"))
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := auth.New("admin", "admin")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(New(Config{
		Store: st,
		Auth:  mgr,
		Bases: vendor.Bases{FOFA: "https://fofa.info"},
	}))
	defer srv.Close()
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	loginBody := call(t, client, http.MethodPost, srv.URL+"/api/login", "", []byte(`{"username":"admin","password":"admin"}`), http.StatusOK)
	var login struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(loginBody), &login); err != nil || login.Token == "" {
		t.Fatal(loginBody)
	}
	token := login.Token
	saved := call(t, client, http.MethodPost, srv.URL+"/api/settings", token, []byte(`{"fofa_email":"mapper@example.com","fofa_apikey":"fofa-key","fofa_base":"`+fofa.URL+`/"}`), http.StatusOK)
	if !strings.Contains(saved, `"fofa_base":"`+fofa.URL+`"`) {
		t.Fatalf("saved base = %s", saved)
	}
	found := call(t, client, http.MethodPost, srv.URL+"/api/import/search", token, []byte(`{"source":"fofa","query":"app=\"Harbor\""}`), http.StatusOK)
	if saw.Load() != 1 || !strings.Contains(found, "https://mirror-harbor.example") {
		t.Fatalf("mirror search hits=%d body=%s", saw.Load(), found)
	}
	call(t, client, http.MethodPost, srv.URL+"/api/settings", token, []byte(`{"fofa_base":"ftp://fofa.info"}`), http.StatusBadRequest)
	cleared := call(t, client, http.MethodPost, srv.URL+"/api/settings", token, []byte(`{"fofa_base":""}`), http.StatusOK)
	if strings.Contains(cleared, `"fofa_base":"http`) {
		t.Fatalf("empty base stayed set: %s", cleared)
	}
}
