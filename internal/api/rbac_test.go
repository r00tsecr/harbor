package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"harbor-asset/internal/auth"
	"harbor-asset/internal/store"
)

func TestRBACGatesAccounts(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "harbor.db"))
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := auth.New("admin", "admin")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(New(Config{Store: st, Auth: mgr}))
	defer srv.Close()
	client := &http.Client{}

	adminToken := loginToken(t, client, srv.URL, "admin", "admin")
	me := call(t, client, http.MethodGet, srv.URL+"/api/me", adminToken, nil, http.StatusOK)
	if !strings.Contains(me, `"users"`) || !strings.Contains(me, auth.PermDownload) || !strings.Contains(me, "管理员") {
		t.Fatalf("me = %s", me)
	}

	call(t, client, http.MethodPost, srv.URL+"/api/settings", adminToken, []byte(`{"shodan_apikey":"rbac-test-key"}`), http.StatusOK)
	full := call(t, client, http.MethodGet, srv.URL+"/api/settings", adminToken, nil, http.StatusOK)
	if !strings.Contains(full, "rbac-test-key") || !strings.Contains(full, `"fofa_email_set"`) {
		t.Fatalf("admin settings = %s", full)
	}

	rolesBody := call(t, client, http.MethodGet, srv.URL+"/api/roles", adminToken, nil, http.StatusOK)
	var catalog struct {
		Roles []struct {
			ID      int64  `json:"id"`
			Name    string `json:"name"`
			Builtin bool   `json:"builtin"`
		} `json:"roles"`
		Permissions []struct {
			ID string `json:"id"`
		} `json:"permissions"`
	}
	if err := json.Unmarshal([]byte(rolesBody), &catalog); err != nil {
		t.Fatal(err)
	}
	if len(catalog.Permissions) != len(auth.Catalog()) {
		t.Fatalf("catalog %d", len(catalog.Permissions))
	}
	var readID int64
	for _, role := range catalog.Roles {
		if role.Name == store.RoleReadOnly && role.Builtin {
			readID = role.ID
		}
		if role.Builtin {
			call(t, client, http.MethodPatch, srv.URL+"/api/roles/"+itoa(role.ID), adminToken, []byte(`{"name":"改名","permissions":["assets"]}`), http.StatusBadRequest)
		}
	}
	if readID == 0 {
		t.Fatal("missing readonly role")
	}

	overview := call(t, client, http.MethodPost, srv.URL+"/api/roles", adminToken, []byte(`{"name":"只看总览","permissions":["overview"]}`), http.StatusOK)
	survey := call(t, client, http.MethodPost, srv.URL+"/api/roles", adminToken, []byte(`{"name":"测绘员","permissions":["survey","assets"]}`), http.StatusOK)
	overviewID := roleID(t, overview)
	surveyID := roleID(t, survey)

	call(t, client, http.MethodPost, srv.URL+"/api/users", adminToken, []byte(`{"username":"viewer","password":"short","role_ids":[`+itoa(overviewID)+`]}`), http.StatusBadRequest)
	call(t, client, http.MethodPost, srv.URL+"/api/users", adminToken, []byte(`{"username":"viewer","password":"viewer-pass","role_ids":[`+itoa(overviewID)+`]}`), http.StatusOK)
	call(t, client, http.MethodPost, srv.URL+"/api/users", adminToken, []byte(`{"username":"reader","password":"reader-pass","role_ids":[`+itoa(readID)+`]}`), http.StatusOK)
	call(t, client, http.MethodPost, srv.URL+"/api/users", adminToken, []byte(`{"username":"mapper","password":"mapper-pass","role_ids":[`+itoa(surveyID)+`]}`), http.StatusOK)

	usersBody := call(t, client, http.MethodGet, srv.URL+"/api/users", adminToken, nil, http.StatusOK)
	if strings.Contains(usersBody, "viewer-pass") || strings.Contains(usersBody, "admin") && strings.Contains(usersBody, `"password"`) {
		t.Fatalf("user list leaked a password: %s", usersBody)
	}

	viewer := loginToken(t, client, srv.URL, "viewer", "viewer-pass")
	call(t, client, http.MethodGet, srv.URL+"/api/assets?limit=8", viewer, nil, http.StatusOK)
	call(t, client, http.MethodGet, srv.URL+"/api/assets?limit=20", viewer, nil, http.StatusForbidden)
	call(t, client, http.MethodGet, srv.URL+"/api/assets?q=harbor", viewer, nil, http.StatusForbidden)
	call(t, client, http.MethodGet, srv.URL+"/api/settings", viewer, nil, http.StatusForbidden)
	call(t, client, http.MethodPost, srv.URL+"/api/survey", viewer, []byte(`{"queries":{}}`), http.StatusForbidden)

	reader := loginToken(t, client, srv.URL, "reader", "reader-pass")
	call(t, client, http.MethodGet, srv.URL+"/api/assets?limit=20", reader, nil, http.StatusOK)
	call(t, client, http.MethodGet, srv.URL+"/api/images", reader, nil, http.StatusOK)
	call(t, client, http.MethodGet, srv.URL+"/api/sync", reader, nil, http.StatusOK)
	call(t, client, http.MethodGet, srv.URL+"/api/assets/missing/download?tag=1", reader, nil, http.StatusForbidden)
	call(t, client, http.MethodGet, srv.URL+"/api/assets/missing/platforms?tag=1", reader, nil, http.StatusForbidden)
	call(t, client, http.MethodPost, srv.URL+"/api/survey", reader, []byte(`{"queries":{}}`), http.StatusForbidden)
	call(t, client, http.MethodPost, srv.URL+"/api/sync/pause", reader, []byte(`{}`), http.StatusForbidden)
	call(t, client, http.MethodPost, srv.URL+"/api/settings", reader, []byte(`{"shodan_apikey":"nope-key-xx"}`), http.StatusForbidden)
	call(t, client, http.MethodPost, srv.URL+"/api/users", reader, []byte(`{"username":"x","password":"password12","role_ids":[1]}`), http.StatusForbidden)
	call(t, client, http.MethodDelete, srv.URL+"/api/images/missing", reader, nil, http.StatusForbidden)
	call(t, client, http.MethodPost, srv.URL+"/api/collect", reader, []byte(`{"harbor_url":"http://example.test"}`), http.StatusForbidden)

	mapper := loginToken(t, client, srv.URL, "mapper", "mapper-pass")
	redacted := call(t, client, http.MethodGet, srv.URL+"/api/settings", mapper, nil, http.StatusOK)
	if strings.Contains(redacted, "rbac-test-key") || strings.Contains(redacted, `"shodan_apikey":"rbac-test-key"`) {
		t.Fatalf("survey settings leaked the key: %s", redacted)
	}
	if !strings.Contains(redacted, `"shodan_apikey_set":true`) {
		t.Fatalf("survey settings = %s", redacted)
	}

	var users struct {
		Users []struct {
			ID        int64  `json:"id"`
			Username  string `json:"username"`
			Bootstrap bool   `json:"bootstrap"`
		} `json:"users"`
	}
	if err := json.Unmarshal([]byte(usersBody), &users); err != nil {
		t.Fatal(err)
	}
	for _, item := range users.Users {
		if item.Bootstrap {
			call(t, client, http.MethodDelete, srv.URL+"/api/users/"+itoa(item.ID), adminToken, nil, http.StatusBadRequest)
		}
	}
}

func loginToken(t *testing.T, client *http.Client, base, user, pass string) string {
	t.Helper()
	body := call(t, client, http.MethodPost, base+"/api/login", "", []byte(`{"username":"`+user+`","password":"`+pass+`"}`), http.StatusOK)
	var login struct {
		Token       string   `json:"token"`
		Permissions []string `json:"permissions"`
	}
	if err := json.Unmarshal([]byte(body), &login); err != nil || login.Token == "" || len(login.Permissions) == 0 {
		t.Fatalf("login %s: %s", user, body)
	}
	return login.Token
}

func roleID(t *testing.T, body string) int64 {
	t.Helper()
	var role struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal([]byte(body), &role); err != nil || role.ID == 0 {
		t.Fatalf("role body %s", body)
	}
	return role.ID
}

func itoa(id int64) string {
	return strconvFormat(id)
}

func strconvFormat(id int64) string {
	if id == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	n := id
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
