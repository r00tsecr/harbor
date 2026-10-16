// Package api is the HTTP entry for search, collection, import, and tag actions.
// Health and login are public. Every other route requires a bearer token and the permission for that action.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"harbor-asset/internal/auth"
	"harbor-asset/internal/csvx"
	"harbor-asset/internal/enrich"
	"harbor-asset/internal/harbor"
	"harbor-asset/internal/impex"
	"harbor-asset/internal/library"
	"harbor-asset/internal/model"
	"harbor-asset/internal/nexus"
	"harbor-asset/internal/store"
	"harbor-asset/internal/vendor"
)

// Config wires the shipped store, login, and outbound clients.
type Config struct {
	Store   *store.Store
	Auth    *auth.Manager
	Client  *http.Client
	ICPBase string
	Bases   vendor.Bases
	Images  *library.Library
	Nexus   *nexus.Files
	Resolve bool
}

type server struct {
	store       *store.Store
	auth        *auth.Manager
	client      *http.Client
	icpBase     string
	bases       vendor.Bases
	images      *library.Library
	nexus       *nexus.Files
	nexusClient *http.Client
	syncClient  *http.Client
	projMu      sync.Mutex
	projID      map[string]int
	syncMu      sync.Mutex
	syncCancel  map[string]context.CancelFunc
	stopWanted  map[string]bool
	paused      atomic.Bool
}

type assetView struct {
	ID            string    `json:"id"`
	HarborURL     string    `json:"harbor_url"`
	RepoName      string    `json:"repo_name"`
	Company       string    `json:"company"`
	Domains       []string  `json:"domains"`
	Public        bool      `json:"public"`
	PrivateDev    bool      `json:"private_dev"`
	SizeMagnitude float64   `json:"size_magnitude"`
	SizeUnit      string    `json:"size_unit"`
	PullCount     int64     `json:"pull_count"`
	Tags          []tagView `json:"tags"`
}

type tagView struct {
	Name    string `json:"name"`
	Digest  string `json:"digest,omitempty"`
	JumpURL string `json:"jump_url,omitempty"`
}

type assetRow struct {
	ID            string   `json:"id"`
	HarborURL     string   `json:"harbor_url"`
	RepoName      string   `json:"repo_name"`
	Company       string   `json:"company"`
	Domains       []string `json:"domains"`
	Public        bool     `json:"public"`
	PrivateDev    bool     `json:"private_dev"`
	SizeMagnitude float64  `json:"size_magnitude"`
	SizeUnit      string   `json:"size_unit"`
	PullCount     int64    `json:"pull_count"`
	TagCount      int      `json:"tag_count"`
	JumpURL       string   `json:"jump_url,omitempty"`
}

type assetList struct {
	Items        []assetRow `json:"items"`
	Total        int        `json:"total"`
	PublicCount  int        `json:"public_count"`
	PrivateCount int        `json:"private_count"`
	Companies    int        `json:"companies"`
	Pulls        int64      `json:"pulls"`
	Tagged       int        `json:"tagged"`
}

// New returns the service handler.
func New(cfg Config) http.Handler {
	ownClient := cfg.Client == nil
	if ownClient {
		cfg.Client = &http.Client{Timeout: 30 * time.Second}
	}
	syncClient := cfg.Client
	if ownClient {
		syncClient = tightSyncClient()
	}
	if cfg.Images == nil {
		lib, err := library.Open("images")
		if err != nil {
			panic(err)
		}
		cfg.Images = lib
	}
	nexusClient := cfg.Client
	if ownClient {
		nexusClient = nexusProbeClient()
	}
	s := &server{
		store:       cfg.Store,
		auth:        cfg.Auth,
		client:      cfg.Client,
		icpBase:     cfg.ICPBase,
		bases:       fillBases(cfg.Bases),
		images:      cfg.Images,
		nexus:       cfg.Nexus,
		nexusClient: nexusClient,
		syncClient:  syncClient,
		projID:      map[string]int{},
	}
	if cfg.Store != nil && cfg.Auth != nil {
		user, pass := cfg.Auth.Operator()
		if err := cfg.Store.EnsureAccess(user, pass, auth.AllPermissions(), auth.ReadOnlyPermissions()); err != nil {
			panic(err)
		}
		cfg.Auth.UseDirectory(accountDirectory{cfg.Store})
	}
	s.startSync()
	if cfg.Resolve && cfg.Store != nil {
		go s.resolveNexus()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("GET /api/audit", s.permit(auth.PermAudit)(s.auditList))
	mux.HandleFunc("GET /api/locks", s.permit(auth.PermUsers)(s.lockList))
	mux.HandleFunc("POST /api/locks", s.permit(auth.PermUsers)(s.lockBan))
	mux.HandleFunc("POST /api/locks/lift", s.permit(auth.PermUsers)(s.lockLift))
	mux.HandleFunc("GET /api/me", s.permit()(s.me))
	mux.HandleFunc("GET /api/users", s.permit(auth.PermUsers)(s.listUsers))
	mux.HandleFunc("POST /api/users", s.permit(auth.PermUsers)(s.createUser))
	mux.HandleFunc("PATCH /api/users/{id}", s.permit(auth.PermUsers)(s.updateUser))
	mux.HandleFunc("DELETE /api/users/{id}", s.permit(auth.PermUsers)(s.deleteUser))
	mux.HandleFunc("GET /api/roles", s.permit(auth.PermUsers)(s.listRoles))
	mux.HandleFunc("POST /api/roles", s.permit(auth.PermUsers)(s.createRole))
	mux.HandleFunc("PATCH /api/roles/{id}", s.permit(auth.PermUsers)(s.updateRole))
	mux.HandleFunc("DELETE /api/roles/{id}", s.permit(auth.PermUsers)(s.deleteRole))
	mux.HandleFunc("GET /api/assets", s.permit(auth.PermAssets, auth.PermOverview)(s.search))
	mux.HandleFunc("GET /api/assets/{id}", s.permit(auth.PermAssets)(s.asset))
	mux.HandleFunc("POST /api/collect", s.permit(auth.PermCollect)(s.collect))
	mux.HandleFunc("GET /api/sync", s.permit(auth.PermSync, auth.PermSyncManage)(s.syncSnapshot))
	mux.HandleFunc("POST /api/sync", s.permit(auth.PermSurvey, auth.PermCollect)(s.syncEnqueue))
	mux.HandleFunc("POST /api/sync/stop", s.permit(auth.PermSyncManage)(s.syncStop))
	mux.HandleFunc("POST /api/sync/retry", s.permit(auth.PermSyncManage)(s.syncRetry))
	mux.HandleFunc("POST /api/sync/pause", s.permit(auth.PermSyncManage)(s.syncPause))
	mux.HandleFunc("POST /api/sync/resume", s.permit(auth.PermSyncManage)(s.syncResume))
	mux.HandleFunc("GET /api/sync/jobs", s.permit(auth.PermSync, auth.PermSyncManage)(s.syncJobs))
	mux.HandleFunc("GET /api/sync/logs", s.permit(auth.PermLogs)(s.syncLogs))
	mux.HandleFunc("GET /api/import/template", s.permit(auth.PermImport)(s.template))
	mux.HandleFunc("POST /api/import/csv", s.permit(auth.PermImport)(s.importCSV))
	mux.HandleFunc("POST /api/import/search", s.permit(auth.PermImport)(s.importSearch))
	mux.HandleFunc("POST /api/import/selected", s.permit(auth.PermImport)(s.importSelected))
	mux.HandleFunc("POST /api/survey", s.permit(auth.PermSurvey)(s.survey))
	mux.HandleFunc("POST /api/shodan/search", s.permit(auth.PermShodan)(s.shodanSearch))
	mux.HandleFunc("GET /api/shodan/host", s.permit(auth.PermShodan)(s.shodanHost))
	mux.HandleFunc("POST /api/shodan/import", s.permit(auth.PermShodan)(s.shodanImport))
	mux.HandleFunc("POST /api/shodan/enqueue", s.permit(auth.PermShodan)(s.shodanEnqueue))
	mux.HandleFunc("POST /api/shodan/export", s.permit(auth.PermShodan)(s.shodanExport))
	mux.HandleFunc("POST /api/shodan/count", s.permit(auth.PermShodan)(s.shodanCount))
	mux.HandleFunc("POST /api/shodan/trends", s.permit(auth.PermShodan)(s.shodanTrends))
	mux.HandleFunc("POST /api/shodan/stream", s.permit(auth.PermShodan)(s.shodanStream))
	mux.HandleFunc("POST /api/fofa/search", s.permit(auth.PermFOFA)(s.fofaSearch))
	mux.HandleFunc("GET /api/fofa/host", s.permit(auth.PermFOFA)(s.fofaHost))
	mux.HandleFunc("POST /api/fofa/enqueue", s.permit(auth.PermFOFA)(s.fofaEnqueue))
	mux.HandleFunc("POST /api/fofa/export", s.permit(auth.PermFOFA)(s.fofaExport))
	mux.HandleFunc("POST /api/fofa/stats", s.permit(auth.PermFOFA)(s.fofaStats))
	mux.HandleFunc("GET /api/settings", s.permit(auth.PermAPIKey, auth.PermSurvey, auth.PermImport)(s.getSettings))
	mux.HandleFunc("POST /api/settings", s.permit(auth.PermAPIKey)(s.saveSettings))
	mux.HandleFunc("POST /api/settings/check", s.permit(auth.PermAPIKey)(s.checkSettings))
	mux.HandleFunc("GET /api/assets/{id}/detail", s.permit(auth.PermAssets)(s.detail))
	mux.HandleFunc("GET /api/assets/{id}/jump", s.permit(auth.PermAssets)(s.jump))
	mux.HandleFunc("GET /api/assets/{id}/platforms", s.permit(auth.PermDownload)(s.platforms))
	mux.HandleFunc("GET /api/assets/{id}/download", s.permit(auth.PermDownload)(s.download))
	mux.HandleFunc("GET /api/nexus", s.permit(auth.PermAssets)(s.nexusList))
	mux.HandleFunc("GET /api/nexus/files", s.permit(auth.PermImages)(s.nexusFileList))
	mux.HandleFunc("GET /api/nexus/files/{id}/download", s.permit(auth.PermDownload)(s.nexusFileDownload))
	mux.HandleFunc("DELETE /api/nexus/files/{id}", s.permit(auth.PermImageDelete)(s.nexusFileDelete))
	mux.HandleFunc("GET /api/nexus/queue", s.permit(auth.PermAssets)(s.nexusQueue))
	mux.HandleFunc("GET /api/nexus/checks", s.permit(auth.PermAssets)(s.nexusChecks))
	mux.HandleFunc("GET /api/nexus/{id}", s.permit(auth.PermAssets)(s.nexusProject))
	mux.HandleFunc("GET /api/nexus/{id}/browse", s.permit(auth.PermAssets)(s.nexusBrowse))
	mux.HandleFunc("GET /api/nexus/{id}/download", s.permit(auth.PermDownload)(s.nexusDownload))
	mux.HandleFunc("POST /api/nexus/survey", s.permit(auth.PermSurvey)(s.nexusSurvey))
	mux.HandleFunc("GET /api/images", s.permit(auth.PermImages)(s.imageList))
	mux.HandleFunc("GET /api/images/{id}/download", s.permit(auth.PermDownload)(s.imageDownload))
	mux.HandleFunc("DELETE /api/images/{id}", s.permit(auth.PermImageDelete)(s.imageDelete))
	return withCORS(s.observe(mux))
}

func (s *server) vendorBases() vendor.Bases {
	b := s.bases
	all, err := s.store.Settings()
	if err != nil {
		return b
	}
	if next, ok := storedBase(all[keyShodanBase]); ok {
		b.Shodan = next
	}
	if next, ok := storedBase(all[keyFOFABase]); ok {
		b.FOFA = next
	}
	if next, ok := storedBase(all[keyHunterBase]); ok {
		b.Hunter = next
	}
	return b
}

func storedBase(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	next, err := normalizeAPIBase(raw)
	if err != nil {
		return "", false
	}
	return next, true
}

func normalizeAPIBase(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("接口地址无效")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return "", fmt.Errorf("接口地址无效")
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host}).String(), nil
}

func fillBases(b vendor.Bases) vendor.Bases {
	d := vendor.DefaultBases()
	if strings.TrimSpace(b.Shodan) == "" {
		b.Shodan = d.Shodan
	}
	if strings.TrimSpace(b.Stream) == "" {
		b.Stream = d.Stream
	}
	if strings.TrimSpace(b.Trends) == "" {
		b.Trends = d.Trends
	}
	if strings.TrimSpace(b.FOFA) == "" {
		b.FOFA = d.FOFA
	}
	if strings.TrimSpace(b.Hunter) == "" {
		b.Hunter = d.Hunter
	}
	return b
}

func (s *server) permit(perms ...string) func(http.HandlerFunc) http.HandlerFunc {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			p, ok := s.principal(r)
			if !ok {
				writeErr(w, http.StatusUnauthorized, "未登录")
				return
			}
			if len(perms) > 0 && !p.Allows(perms...) {
				writeErr(w, http.StatusForbidden, "没有权限")
				return
			}
			next(w, r)
		}
	}
}

func (s *server) principal(r *http.Request) (auth.Principal, bool) {
	if s.auth == nil {
		return auth.Principal{}, false
	}
	return s.auth.Principal(bearer(r))
}

func (s *server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := readJSON(w, r, 1<<16, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求无效")
		return
	}
	ip := clientIP(r)
	now := time.Now()
	if s.store != nil && ip != "" {
		if lock, active := s.store.ActiveLoginLock(ip, now); active {
			msg := lockMessage(lock, now)
			s.writeAuditAs(r, strings.TrimSpace(body.Username), "登录", body.Username, loginFailureDetail(msg, body.Password), false)
			writeErr(w, http.StatusTooManyRequests, msg)
			return
		}
	}
	token, err := s.auth.Login(body.Username, body.Password)
	if err != nil {
		if !errors.Is(err, auth.ErrInvalid) {
			s.writeAuditAs(r, strings.TrimSpace(body.Username), "登录", body.Username, loginFailureDetail("登录失败", body.Password), false)
			writeErr(w, http.StatusBadGateway, "登录失败")
			return
		}
		msg := "用户名或密码错误"
		code := http.StatusUnauthorized
		if s.store != nil && ip != "" {
			lock, noteErr := s.store.NoteLoginFailure(ip, now)
			if noteErr == nil && lock.Active(now) {
				msg = lockMessage(lock, now)
				code = http.StatusTooManyRequests
			}
		}
		s.writeAuditAs(r, strings.TrimSpace(body.Username), "登录", body.Username, loginFailureDetail(msg, body.Password), false)
		writeErr(w, code, msg)
		return
	}
	if s.store != nil && ip != "" {
		_ = s.store.ClearLoginFailures(ip)
	}
	p, ok := s.auth.Principal(token)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "用户名或密码错误")
		return
	}
	s.writeAuditAs(r, p.Username, "登录", p.Username, "", true)
	writeJSON(w, http.StatusOK, map[string]any{
		"token":       token,
		"username":    p.Username,
		"permissions": p.Perms,
	})
}

func (s *server) search(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	p, _ := s.principal(r)
	if !p.Has(auth.PermAssets) {
		if overviewLimited(r, limit, offset) {
			writeErr(w, http.StatusForbidden, "没有权限")
			return
		}
		limit = 8
		offset = 0
	}
	page, err := s.store.ListAssets(store.AssetFilter{
		Q:          r.URL.Query().Get("q"),
		Host:       r.URL.Query().Get("host"),
		Company:    r.URL.Query().Get("company"),
		Tag:        r.URL.Query().Get("tag"),
		Public:     r.URL.Query().Get("public"),
		PrivateDev: r.URL.Query().Get("private_dev"),
		Sort:       r.URL.Query().Get("sort"),
		Dir:        r.URL.Query().Get("dir"),
		Limit:      limit,
		Offset:     offset,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "检索失败")
		return
	}
	items := make([]assetRow, 0, len(page.Items))
	for _, item := range page.Items {
		items = append(items, presentRow(item))
	}
	writeJSON(w, http.StatusOK, assetList{
		Items:        items,
		Total:        page.Total,
		PublicCount:  page.Public,
		PrivateCount: page.PrivateDev,
		Companies:    page.Companies,
		Pulls:        page.Pulls,
		Tagged:       page.Tagged,
	})
}

func (s *server) collect(w http.ResponseWriter, r *http.Request) {
	var body struct {
		HarborURL string `json:"harbor_url"`
	}
	if err := readJSON(w, r, 1<<16, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求无效")
		return
	}
	items, err := impex.CollectURL(r.Context(), s.store, s.client, s.icpBase, body.HarborURL, enrich.Hint{})
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": s.presentAll(r.Context(), items)})
}

func (s *server) template(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="harbor-import-template.csv"`)
	_, _ = w.Write(csvx.Template())
}

func (s *server) importCSV(w http.ResponseWriter, r *http.Request) {
	payload, err := readUpload(w, r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	items, err := impex.CSV(s.store, bytes.NewReader(payload))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": s.presentAll(r.Context(), items)})
}

func (s *server) importSearch(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Source string `json:"source"`
		APIKey string `json:"apikey"`
		Email  string `json:"email"`
		Query  string `json:"query"`
	}
	if err := readJSON(w, r, 1<<16, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求无效")
		return
	}
	creds, err := s.resolveCreds(body.Source, body.APIKey, body.Email)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	hits, err := vendor.Search(r.Context(), s.client, s.vendorBases(), body.Source, creds, body.Query)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if hits == nil {
		hits = []vendor.Hit{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": hits})
}

func (s *server) asset(w http.ResponseWriter, r *http.Request) {
	item, ok := s.store.Get(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "资产不存在")
		return
	}
	writeJSON(w, http.StatusOK, s.present(r.Context(), item))
}

type settingsView struct {
	ShodanAPIKey    string `json:"shodan_apikey"`
	ShodanAPIKeySet bool   `json:"shodan_apikey_set"`
	ShodanBase      string `json:"shodan_base"`
	FOFAEmail       string `json:"fofa_email"`
	FOFAEmailSet    bool   `json:"fofa_email_set"`
	FOFAAPIKey      string `json:"fofa_apikey"`
	FOFAAPIKeySet   bool   `json:"fofa_apikey_set"`
	FOFABase        string `json:"fofa_base"`
	HunterAPIKey    string `json:"hunter_apikey"`
	HunterAPIKeySet bool   `json:"hunter_apikey_set"`
	HunterBase      string `json:"hunter_base"`
}

func (s *server) getSettings(w http.ResponseWriter, r *http.Request) {
	view, err := s.settingsView()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取设置失败")
		return
	}
	if p, ok := s.principal(r); !ok || !p.Has(auth.PermAPIKey) {
		view = redactSettings(view)
	}
	writeJSON(w, http.StatusOK, view)
}

func redactSettings(v settingsView) settingsView {
	return settingsView{
		ShodanAPIKeySet: v.ShodanAPIKeySet,
		FOFAAPIKeySet:   v.FOFAAPIKeySet,
		FOFAEmailSet:    v.FOFAEmailSet,
		HunterAPIKeySet: v.HunterAPIKeySet,
	}
}

func overviewLimited(r *http.Request, limit, offset int) bool {
	q := r.URL.Query()
	for _, key := range []string{"q", "host", "company", "tag", "public", "private_dev", "sort", "dir"} {
		if strings.TrimSpace(q.Get(key)) != "" {
			return true
		}
	}
	if offset > 0 {
		return true
	}
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" && (limit < 1 || limit > 8) {
		return true
	}
	return false
}

func (s *server) saveSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ShodanAPIKey string   `json:"shodan_apikey"`
		FOFAEmail    string   `json:"fofa_email"`
		FOFAAPIKey   string   `json:"fofa_apikey"`
		HunterAPIKey string   `json:"hunter_apikey"`
		ShodanBase   *string  `json:"shodan_base"`
		FOFABase     *string  `json:"fofa_base"`
		HunterBase   *string  `json:"hunter_base"`
		Clear        []string `json:"clear"`
	}
	if err := readJSON(w, r, 1<<16, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求无效")
		return
	}
	updates := map[string]string{}
	if v := strings.TrimSpace(body.ShodanAPIKey); v != "" {
		updates[keyShodan] = v
	}
	if v := strings.TrimSpace(body.FOFAEmail); v != "" {
		updates[keyFOFAEmail] = v
	}
	if v := strings.TrimSpace(body.FOFAAPIKey); v != "" {
		updates[keyFOFA] = v
	}
	if v := strings.TrimSpace(body.HunterAPIKey); v != "" {
		updates[keyHunter] = v
	}
	if err := applyBase(updates, &body.Clear, keyShodanBase, body.ShodanBase); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := applyBase(updates, &body.Clear, keyFOFABase, body.FOFABase); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := applyBase(updates, &body.Clear, keyHunterBase, body.HunterBase); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	for _, raw := range body.Clear {
		key := strings.TrimSpace(raw)
		if _, ok := settingKeys[key]; !ok {
			writeErr(w, http.StatusBadRequest, "未知设置项")
			return
		}
		delete(updates, key)
	}
	for key, value := range updates {
		if err := s.store.SetSetting(key, value); err != nil {
			writeErr(w, http.StatusInternalServerError, "保存设置失败")
			return
		}
	}
	for _, raw := range body.Clear {
		if err := s.store.DeleteSetting(strings.TrimSpace(raw)); err != nil {
			writeErr(w, http.StatusInternalServerError, "保存设置失败")
			return
		}
	}
	s.getSettings(w, r)
}

func (s *server) settingsView() (settingsView, error) {
	all, err := s.store.Settings()
	if err != nil {
		return settingsView{}, err
	}
	shodanKey := strings.TrimSpace(all[keyShodan])
	fofaKey := strings.TrimSpace(all[keyFOFA])
	hunterKey := strings.TrimSpace(all[keyHunter])
	email := strings.TrimSpace(all[keyFOFAEmail])
	return settingsView{
		ShodanAPIKey:    shodanKey,
		ShodanAPIKeySet: shodanKey != "",
		ShodanBase:      strings.TrimSpace(all[keyShodanBase]),
		FOFAEmail:       email,
		FOFAEmailSet:    email != "",
		FOFAAPIKey:      fofaKey,
		FOFAAPIKeySet:   fofaKey != "",
		FOFABase:        strings.TrimSpace(all[keyFOFABase]),
		HunterAPIKey:    hunterKey,
		HunterAPIKeySet: hunterKey != "",
		HunterBase:      strings.TrimSpace(all[keyHunterBase]),
	}, nil
}

func applyBase(updates map[string]string, clear *[]string, key string, raw *string) error {
	if raw == nil {
		return nil
	}
	value := strings.TrimSpace(*raw)
	if value == "" {
		*clear = append(*clear, key)
		return nil
	}
	base, err := normalizeAPIBase(value)
	if err != nil {
		return err
	}
	updates[key] = base
	return nil
}

func (s *server) checkSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Source       string `json:"source"`
		ShodanAPIKey string `json:"shodan_apikey"`
		FOFAEmail    string `json:"fofa_email"`
		FOFAAPIKey   string `json:"fofa_apikey"`
		HunterAPIKey string `json:"hunter_apikey"`
	}
	if err := readJSON(w, r, 1<<16, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求无效")
		return
	}
	source := strings.ToLower(strings.TrimSpace(body.Source))
	var key, email string
	switch source {
	case "shodan":
		key = body.ShodanAPIKey
	case "fofa":
		key, email = body.FOFAAPIKey, body.FOFAEmail
	case "hunter":
		key = body.HunterAPIKey
	default:
		writeErr(w, http.StatusBadRequest, "未知数据源")
		return
	}
	creds, err := s.resolveCreds(source, key, email)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var fields []vendor.Field
	bases := s.vendorBases()
	switch source {
	case "shodan":
		fields, err = vendor.CheckShodan(r.Context(), s.client, bases.Shodan, creds.APIKey)
	case "fofa":
		fields, err = vendor.CheckFOFA(r.Context(), s.client, bases.FOFA, creds)
	case "hunter":
		fields, err = vendor.CheckHunter(r.Context(), s.client, bases.Hunter, creds.APIKey)
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"source": source, "fields": fields})
}

func (s *server) resolveCreds(source, apikey, email string) (vendor.Creds, error) {
	source = strings.ToLower(strings.TrimSpace(source))
	apikey = strings.TrimSpace(apikey)
	email = strings.TrimSpace(email)
	var keyName, emailName, label string
	switch source {
	case "shodan":
		keyName, label = keyShodan, "Shodan"
	case "fofa":
		keyName, emailName, label = keyFOFA, keyFOFAEmail, "FOFA"
	case "hunter":
		keyName, label = keyHunter, "Hunter"
	default:
		return vendor.Creds{APIKey: apikey, Email: email}, nil
	}
	if apikey == "" || (emailName != "" && email == "") {
		all, err := s.store.Settings()
		if err != nil {
			return vendor.Creds{}, fmt.Errorf("读取设置失败")
		}
		if apikey == "" {
			apikey = strings.TrimSpace(all[keyName])
		}
		if emailName != "" && email == "" {
			email = strings.TrimSpace(all[emailName])
		}
	}
	if apikey == "" || (emailName != "" && email == "") {
		return vendor.Creds{}, fmt.Errorf("%s 未配置完整凭据，请先在设置中填写", label)
	}
	return vendor.Creds{APIKey: apikey, Email: email}, nil
}

type surveyPlatform struct {
	Source  string `json:"source"`
	Label   string `json:"label"`
	Query   string `json:"query"`
	Count   int    `json:"count"`
	Matched int    `json:"matched"`
}

type surveyItem struct {
	HarborURL string   `json:"harbor_url"`
	Company   string   `json:"company,omitempty"`
	Domains   []string `json:"domains"`
	Sources   []string `json:"sources"`
}

// survey reads Harbor origins from platforms whose saved key can be used.
// Origins are merged by Harbor URL. The asset store is left unchanged.
func (s *server) survey(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Queries map[string]string `json:"queries"`
	}
	if err := readJSON(w, r, 1<<16, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求无效")
		return
	}
	if body.Queries == nil {
		body.Queries = map[string]string{}
	}
	specs := []struct {
		source string
		label  string
	}{
		{"shodan", "Shodan"},
		{"fofa", "FOFA"},
		{"hunter", "Hunter"},
	}
	platforms := make([]surveyPlatform, 0, len(specs))
	notices := make([]string, 0)
	groups := make([][]vendor.Hit, 0, len(specs))
	configured := 0
	for _, spec := range specs {
		query := strings.TrimSpace(body.Queries[spec.source])
		if query == "" {
			query = vendor.DefaultQuery(spec.source)
		}
		creds, err := s.resolveCreds(spec.source, "", "")
		if err != nil {
			if !platformUnavailable(err) {
				notices = append(notices, err.Error())
			}
			continue
		}
		configured++
		hits, matched, err := vendor.SearchSurvey(r.Context(), s.client, s.vendorBases(), spec.source, creds, query)
		if err != nil && len(hits) == 0 {
			if !platformUnavailable(err) {
				notices = append(notices, err.Error())
			}
			continue
		}
		if err != nil && !platformUnavailable(err) {
			notices = append(notices, err.Error())
		}
		if hits == nil {
			hits = []vendor.Hit{}
		}
		groups = append(groups, hits)
		platforms = append(platforms, surveyPlatform{
			Source:  spec.source,
			Label:   spec.label,
			Query:   query,
			Count:   len(hits),
			Matched: matched,
		})
	}
	if configured == 0 {
		writeErr(w, http.StatusBadRequest, "请先在设置中填写 Shodan、FOFA 或 Hunter 凭据")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"platforms": platforms,
		"items":     mergeSurveyItems(groups),
		"notices":   notices,
	})
}

func mergeSurveyItems(groups [][]vendor.Hit) []surveyItem {
	items := make([]surveyItem, 0)
	index := map[string]int{}
	for _, hits := range groups {
		for _, hit := range hits {
			if hit.HarborURL == "" {
				continue
			}
			domains := hit.Domains
			if domains == nil {
				domains = []string{}
			}
			i, ok := index[hit.HarborURL]
			if !ok {
				sources := []string{}
				if hit.Source != "" {
					sources = []string{hit.Source}
				}
				index[hit.HarborURL] = len(items)
				items = append(items, surveyItem{
					HarborURL: hit.HarborURL,
					Company:   hit.Company,
					Domains:   append([]string{}, domains...),
					Sources:   sources,
				})
				continue
			}
			if items[i].Company == "" {
				items[i].Company = hit.Company
			}
			items[i].Domains = model.DomainList(append(append([]string{}, items[i].Domains...), domains...))
			if hit.Source != "" && !containsString(items[i].Sources, hit.Source) {
				items[i].Sources = append(items[i].Sources, hit.Source)
			}
		}
	}
	if items == nil {
		items = []surveyItem{}
	}
	return items
}

func containsString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func platformUnavailable(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, part := range []string{
		"未配置",
		"apikey 被拒绝",
		"凭据",
		"invalid api key",
		"缺少 apikey",
		"需要 email",
		"unauthorized",
		"被拒绝",
	} {
		if strings.Contains(msg, part) {
			return true
		}
	}
	return false
}

// maxShodanSearchPage is the last Shodan page a search may request.
// Each page holds 100 matches, so this keeps one session to the first 500.
const maxShodanSearchPage = 5

func (s *server) shodanSearch(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Query string `json:"query"`
		Page  int    `json:"page"`
	}
	if err := readJSON(w, r, 1<<16, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求无效")
		return
	}
	if body.Page > maxShodanSearchPage {
		writeErr(w, http.StatusBadRequest, "一次只查看前 500 条，请缩小查询")
		return
	}
	creds, err := s.resolveCreds("shodan", "", "")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	page, err := vendor.ShodanSearch(r.Context(), s.client, s.vendorBases().Shodan, creds.APIKey, body.Query, body.Page)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *server) shodanHost(w http.ResponseWriter, r *http.Request) {
	creds, err := s.resolveCreds("shodan", "", "")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	view, err := vendor.ShodanHost(r.Context(), s.client, s.vendorBases().Shodan, creds.APIKey, r.URL.Query().Get("ip"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *server) shodanImport(w http.ResponseWriter, r *http.Request) {
	hits, err := s.checkedHarborHits(w, r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	saved, err := impex.Hits(r.Context(), s.store, s.client, s.icpBase, hits)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": s.presentAll(r.Context(), saved)})
}

func (s *server) shodanExport(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Items []vendor.Observation `json:"items"`
	}
	if err := readJSON(w, r, 4<<20, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求无效")
		return
	}
	if len(body.Items) == 0 {
		writeErr(w, http.StatusBadRequest, "没有可导出的记录")
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="shodan-survey.csv"`)
	_, _ = w.Write(vendor.ExportObservations(body.Items))
}

func (s *server) shodanCount(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Query  string `json:"query"`
		Facets string `json:"facets"`
	}
	if err := readJSON(w, r, 1<<16, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求无效")
		return
	}
	creds, err := s.resolveCreds("shodan", "", "")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	page, err := vendor.ShodanCount(r.Context(), s.client, s.vendorBases().Shodan, creds.APIKey, body.Query, body.Facets)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *server) shodanTrends(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Query  string `json:"query"`
		Facets string `json:"facets"`
	}
	if err := readJSON(w, r, 1<<16, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求无效")
		return
	}
	creds, err := s.resolveCreds("shodan", "", "")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	page, err := vendor.ShodanTrends(r.Context(), s.client, s.bases.Trends, creds.APIKey, body.Query, body.Facets)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *server) shodanStream(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Kind      string `json:"kind"`
		Query     string `json:"query"`
		Ports     string `json:"ports"`
		Countries string `json:"countries"`
		Limit     int    `json:"limit"`
	}
	if err := readJSON(w, r, 1<<16, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求无效")
		return
	}
	creds, err := s.resolveCreds("shodan", "", "")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 18*time.Second)
	defer cancel()
	page, err := vendor.ShodanStream(ctx, s.client, s.bases.Stream, creds.APIKey, body.Kind, body.Query, body.Ports, body.Countries, body.Limit)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *server) importSelected(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Items []vendor.Hit `json:"items"`
	}
	if err := readJSON(w, r, 4<<20, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求无效")
		return
	}
	if len(body.Items) == 0 {
		writeErr(w, http.StatusBadRequest, "未选择任何记录")
		return
	}
	items, err := impex.Hits(r.Context(), s.store, s.client, s.icpBase, body.Items)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": s.presentAll(r.Context(), items)})
}

func (s *server) detail(w http.ResponseWriter, r *http.Request) {
	asset, tag, ok := s.tagAsset(w, r)
	if !ok {
		return
	}
	detail, err := harbor.Detail(r.Context(), s.client, asset.HarborURL, asset.RepoName, tag)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *server) jump(w http.ResponseWriter, r *http.Request) {
	asset, _, ok := s.tagAsset(w, r)
	if !ok {
		return
	}
	link := s.jumpLink(r.Context(), asset)
	if link == "" {
		writeErr(w, http.StatusBadGateway, "缺少项目编号")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"url": link})
}

func (s *server) platforms(w http.ResponseWriter, r *http.Request) {
	asset, tag, ok := s.tagAsset(w, r)
	if !ok {
		return
	}
	if !asset.Public {
		writeErr(w, http.StatusForbidden, "目标 Harbor 拒绝访问")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	list, err := harbor.Platforms(ctx, s.client, asset.HarborURL, asset.RepoName, tag)
	if errors.Is(err, harbor.ErrAccessDenied) {
		writeErr(w, http.StatusForbidden, "目标 Harbor 拒绝访问")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	if list == nil {
		list = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"platforms": list})
}

func (s *server) download(w http.ResponseWriter, r *http.Request) {
	asset, tag, ok := s.tagAsset(w, r)
	if !ok {
		return
	}
	platform, err := harbor.NormalizePlatform(r.URL.Query().Get("platform"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "架构无效")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Minute)
	defer cancel()
	pc := *s.client
	if pc.Timeout <= 0 || pc.Timeout > 4*time.Minute {
		pc.Timeout = 4 * time.Minute
	}
	item, cached, err := s.images.Ensure(ctx, &pc, asset.HarborURL, asset.RepoName, tag, asset.Public, platform)
	if errors.Is(err, harbor.ErrAccessDenied) {
		writeErr(w, http.StatusForbidden, "目标 Harbor 拒绝访问")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	s.sendImage(w, item, cached)
}

func (s *server) imageList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"items": s.images.List()})
}

func (s *server) imageDownload(w http.ResponseWriter, r *http.Request) {
	item, ok := s.images.Find(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "制品不存在")
		return
	}
	s.sendImage(w, item, true)
}

func (s *server) imageDelete(w http.ResponseWriter, r *http.Request) {
	err := s.images.Delete(r.PathValue("id"))
	if errors.Is(err, library.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "制品不存在")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *server) sendImage(w http.ResponseWriter, item library.Item, cached bool) {
	f, _, err := s.images.Open(item.ID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "制品不存在")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	state := "packed"
	if cached {
		state = "cached"
	}
	w.Header().Set("Content-Type", "application/x-tar")
	w.Header().Set("Content-Disposition", `attachment; filename="`+item.Filename+`"`)
	w.Header().Set("Content-Length", fmt.Sprintf("%d", info.Size()))
	w.Header().Set("X-Harbor-Image", state)
	_, _ = io.Copy(w, f)
}

func (s *server) tagAsset(w http.ResponseWriter, r *http.Request) (model.Asset, string, bool) {
	tag := strings.TrimSpace(r.URL.Query().Get("tag"))
	if tag == "" {
		writeErr(w, http.StatusBadRequest, "缺少标签名称")
		return model.Asset{}, "", false
	}
	asset, ok := s.store.Get(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "资产不存在")
		return model.Asset{}, "", false
	}
	for _, tg := range asset.Tags {
		if tg.Name == tag {
			return asset, tag, true
		}
	}
	writeErr(w, http.StatusNotFound, "标签不存在")
	return model.Asset{}, "", false
}

func presentRow(item store.ListedAsset) assetRow {
	domains := item.Domains
	if domains == nil {
		domains = []string{}
	}
	row := assetRow{
		ID:            item.ID,
		HarborURL:     item.HarborURL,
		RepoName:      item.RepoName,
		Company:       item.Company,
		Domains:       domains,
		Public:        item.Public,
		PrivateDev:    item.PrivateDev,
		SizeMagnitude: item.SizeMagnitude,
		SizeUnit:      item.SizeUnit,
		PullCount:     item.PullCount,
		TagCount:      item.TagCount,
	}
	if item.ProjectID > 0 {
		if link, err := harbor.JumpURL(item.HarborURL, item.RepoName, item.ProjectID); err == nil {
			row.JumpURL = link
		}
	}
	return row
}

func (s *server) presentAll(ctx context.Context, items []model.Asset) []assetView {
	out := make([]assetView, 0, len(items))
	for _, item := range items {
		out = append(out, s.present(ctx, item))
	}
	return out
}

func (s *server) present(ctx context.Context, a model.Asset) assetView {
	tags := make([]tagView, 0, len(a.Tags))
	link := s.jumpLink(ctx, a)
	for _, tg := range a.Tags {
		view := tagView{Name: tg.Name, Digest: tg.Digest, JumpURL: link}
		tags = append(tags, view)
	}
	domains := a.Domains
	if domains == nil {
		domains = []string{}
	}
	return assetView{
		ID:            a.ID,
		HarborURL:     a.HarborURL,
		RepoName:      a.RepoName,
		Company:       a.Company,
		Domains:       domains,
		Public:        a.Public,
		PrivateDev:    a.PrivateDev,
		SizeMagnitude: a.SizeMagnitude,
		SizeUnit:      a.SizeUnit,
		PullCount:     a.PullCount,
		Tags:          tags,
	}
}

func bearer(r *http.Request) string {
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(h) < 7 || !strings.EqualFold(h[:7], "bearer ") {
		return ""
	}
	return strings.TrimSpace(h[7:])
}

func readJSON(w http.ResponseWriter, r *http.Request, limit int64, dest any) error {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dest); err != nil {
		return err
	}
	return nil
}

func readUpload(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<20)
	ct := r.Header.Get("Content-Type")
	if strings.Contains(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			return nil, errors.New("CSV 上传无效")
		}
		f, _, err := r.FormFile("file")
		if err != nil {
			return nil, errors.New("CSV 上传无效")
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, 8<<20))
		if err != nil || len(bytes.TrimSpace(b)) == 0 {
			return nil, errors.New("CSV 上传无效")
		}
		return b, nil
	}
	b, err := io.ReadAll(r.Body)
	if err != nil || len(bytes.TrimSpace(b)) == 0 {
		return nil, errors.New("CSV 上传无效")
	}
	return b, nil
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

const (
	keyShodan     = "shodan_apikey"
	keyShodanBase = "shodan_base"
	keyFOFAEmail  = "fofa_email"
	keyFOFA       = "fofa_apikey"
	keyFOFABase   = "fofa_base"
	keyHunter     = "hunter_apikey"
	keyHunterBase = "hunter_base"
)

var settingKeys = map[string]struct{}{
	keyShodan:     {},
	keyShodanBase: {},
	keyFOFAEmail:  {},
	keyFOFA:       {},
	keyFOFABase:   {},
	keyHunter:     {},
	keyHunterBase: {},
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
