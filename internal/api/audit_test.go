package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"harbor-asset/internal/auth"
	"harbor-asset/internal/store"
)

func TestLoginLockAndAudit(t *testing.T) {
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
	secret := "wrong-secret-zz"
	ip := "203.0.113.10"

	for i := 1; i <= 3; i++ {
		code, body := postLogin(t, client, srv.URL, ip, "admin", secret)
		if code != http.StatusUnauthorized || !strings.Contains(body, "用户名或密码错误") {
			t.Fatalf("fail %d status %d", i, code)
		}
	}
	code, body := postLogin(t, client, srv.URL, ip, "admin", secret)
	if code != http.StatusTooManyRequests || !strings.Contains(body, "15 分钟") {
		t.Fatalf("fourth status %d body has minutes=%v", code, strings.Contains(body, "15 分钟"))
	}
	code, _ = postLogin(t, client, srv.URL, ip, "admin", secret)
	if code != http.StatusTooManyRequests {
		t.Fatalf("held status %d", code)
	}
	lock, active := st.ActiveLoginLock(ip, time.Now())
	if !active || lock.Fails != 4 || lock.Banned {
		t.Fatalf("lock fails=%d banned=%v active=%v", lock.Fails, lock.Banned, active)
	}
	code, _ = postLogin(t, client, srv.URL, ip, "admin", "admin")
	if code != http.StatusTooManyRequests {
		t.Fatalf("correct password during lock status %d", code)
	}

	code, body = postLogin(t, client, srv.URL, "203.0.113.11", "admin", "admin")
	if code != http.StatusOK {
		t.Fatalf("other ip status %d", code)
	}
	var login struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(body), &login); err != nil || login.Token == "" {
		t.Fatal("missing token")
	}
	token := login.Token

	rows := call(t, client, http.MethodGet, srv.URL+"/api/audit?q="+ip+"&ok=no", token, nil, http.StatusOK)
	var failed struct {
		Items []store.AuditLog `json:"items"`
	}
	if err := json.Unmarshal([]byte(rows), &failed); err != nil || len(failed.Items) == 0 {
		t.Fatal("missing failed login audit")
	}
	withSecret := 0
	for _, item := range failed.Items {
		if item.Action != "登录" || item.OK || !strings.HasPrefix(item.Detail, "尝试密码 ") {
			t.Fatal("failed login audit missing the attempted password")
		}
		if strings.Contains(item.Detail, secret) {
			withSecret++
		}
	}
	if withSecret != 5 {
		t.Fatalf("password recorded on %d failed attempts", withSecret)
	}

	call(t, client, http.MethodPost, srv.URL+"/api/locks", token, []byte(`{"ip":"198.51.100.8"}`), http.StatusOK)
	listed := call(t, client, http.MethodGet, srv.URL+"/api/locks", token, nil, http.StatusOK)
	if !strings.Contains(listed, "198.51.100.8") || !strings.Contains(listed, `"banned":true`) {
		t.Fatal("ban missing from the lock list")
	}
	code, body = postLogin(t, client, srv.URL, "198.51.100.8", "admin", "admin")
	if code != http.StatusTooManyRequests || !strings.Contains(body, "该 IP 已锁定") || strings.Contains(body, "分钟") {
		t.Fatalf("banned login status %d mentions minutes=%v", code, strings.Contains(body, "分钟"))
	}
	call(t, client, http.MethodPost, srv.URL+"/api/locks/lift", token, []byte(`{"ip":"198.51.100.8"}`), http.StatusOK)
	listed = call(t, client, http.MethodGet, srv.URL+"/api/locks", token, nil, http.StatusOK)
	if strings.Contains(listed, "198.51.100.8") {
		t.Fatal("lifted ip still listed")
	}
	code, _ = postLogin(t, client, srv.URL, "198.51.100.8", "admin", "admin")
	if code != http.StatusOK {
		t.Fatalf("login after lift status %d", code)
	}

	marker := "audit-secret-key-99"
	call(t, client, http.MethodPost, srv.URL+"/api/settings", token, []byte(`{"shodan_apikey":"`+marker+`"}`), http.StatusOK)
	saved := call(t, client, http.MethodGet, srv.URL+"/api/audit?q="+url.QueryEscape("保存设置"), token, nil, http.StatusOK)
	if !strings.Contains(saved, "保存设置") || strings.Contains(saved, marker) {
		t.Fatal("settings audit missing or contains the key")
	}
	acted := call(t, client, http.MethodGet, srv.URL+"/api/audit?limit=50", token, nil, http.StatusOK)
	if !strings.Contains(acted, "封禁 IP") || !strings.Contains(acted, "解除 IP") || strings.Contains(acted, marker) {
		t.Fatal("ban and lift audit missing, or a saved key was stored")
	}
	var all struct {
		Items []store.AuditLog `json:"items"`
	}
	if err := json.Unmarshal([]byte(acted), &all); err != nil {
		t.Fatal(err)
	}
	for _, item := range all.Items {
		if item.Action == "登录" && item.OK && strings.Contains(item.Detail, "尝试密码") {
			t.Fatal("successful login stored the password")
		}
	}

	rolesBody := call(t, client, http.MethodGet, srv.URL+"/api/roles", token, nil, http.StatusOK)
	var catalog struct {
		Roles []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"roles"`
	}
	if err := json.Unmarshal([]byte(rolesBody), &catalog); err != nil {
		t.Fatal(err)
	}
	var readID int64
	for _, role := range catalog.Roles {
		if role.Name == store.RoleReadOnly {
			readID = role.ID
		}
	}
	if readID == 0 {
		t.Fatal("missing readonly role")
	}
	call(t, client, http.MethodPost, srv.URL+"/api/users", token, []byte(`{"username":"reader","password":"reader-pass","role_ids":[`+itoa(readID)+`]}`), http.StatusOK)
	reader := loginToken(t, client, srv.URL, "reader", "reader-pass")
	call(t, client, http.MethodGet, srv.URL+"/api/audit", reader, nil, http.StatusForbidden)
	call(t, client, http.MethodGet, srv.URL+"/api/locks", reader, nil, http.StatusForbidden)
	call(t, client, http.MethodPost, srv.URL+"/api/locks", reader, []byte(`{"ip":"203.0.113.50"}`), http.StatusForbidden)
}

func TestClientIPIgnoresSpoofedForwarding(t *testing.T) {
	public := httptest.NewRequest(http.MethodGet, "/", nil)
	public.RemoteAddr = "198.51.100.10:443"
	public.Header.Set("X-Forwarded-For", "203.0.113.99")
	public.Header.Set("X-Real-IP", "203.0.113.50")
	if got := clientIP(public); got != "198.51.100.10" {
		t.Fatalf("public peer %s", got)
	}
	local := httptest.NewRequest(http.MethodGet, "/", nil)
	local.RemoteAddr = "127.0.0.1:1234"
	local.Header.Set("X-Forwarded-For", "203.0.113.10, 198.51.100.10")
	if got := clientIP(local); got != "127.0.0.1" {
		t.Fatalf("forwarded chain %s", got)
	}
	local.Header.Set("X-Forwarded-For", "203.0.113.10")
	if got := clientIP(local); got != "203.0.113.10" {
		t.Fatalf("single proxy hop %s", got)
	}
}

func postLogin(t *testing.T, client *http.Client, base, ip, user, pass string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/api/login", bytes.NewReader([]byte(`{"username":"`+user+`","password":"`+pass+`"}`)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-For", ip)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(payload)
}
