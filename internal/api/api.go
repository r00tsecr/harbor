// Package api is the HTTP entry for search, collection, import, and tag actions.
// Every route except health and login requires a bearer token from Login.
package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"harbor-asset/internal/auth"
	"harbor-asset/internal/csvx"
	"harbor-asset/internal/enrich"
	"harbor-asset/internal/harbor"
	"harbor-asset/internal/impex"
	"harbor-asset/internal/model"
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
}

type server struct {
	store   *store.Store
	auth    *auth.Manager
	client  *http.Client
	icpBase string
	bases   vendor.Bases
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

// New returns the service handler.
func New(cfg Config) http.Handler {
	if cfg.Client == nil {
		cfg.Client = &http.Client{Timeout: 30 * time.Second}
	}
	s := &server{
		store:   cfg.Store,
		auth:    cfg.Auth,
		client:  cfg.Client,
		icpBase: cfg.ICPBase,
		bases:   fillBases(cfg.Bases),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("GET /api/assets", s.authed(s.search))
	mux.HandleFunc("POST /api/collect", s.authed(s.collect))
	mux.HandleFunc("GET /api/import/template", s.authed(s.template))
	mux.HandleFunc("POST /api/import/csv", s.authed(s.importCSV))
	mux.HandleFunc("POST /api/import/search", s.authed(s.importSearch))
	mux.HandleFunc("POST /api/import/selected", s.authed(s.importSelected))
	mux.HandleFunc("GET /api/assets/{id}/detail", s.authed(s.detail))
	mux.HandleFunc("GET /api/assets/{id}/jump", s.authed(s.jump))
	mux.HandleFunc("GET /api/assets/{id}/download", s.authed(s.download))
	return withCORS(mux)
}

func fillBases(b vendor.Bases) vendor.Bases {
	d := vendor.DefaultBases()
	if strings.TrimSpace(b.Shodan) == "" {
		b.Shodan = d.Shodan
	}
	if strings.TrimSpace(b.FOFA) == "" {
		b.FOFA = d.FOFA
	}
	if strings.TrimSpace(b.Hunter) == "" {
		b.Hunter = d.Hunter
	}
	return b
}

func (s *server) authed(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.auth == nil || !s.auth.Valid(bearer(r)) {
			writeErr(w, http.StatusUnauthorized, "未登录")
			return
		}
		next(w, r)
	}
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
	token, err := s.auth.Login(body.Username, body.Password)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "用户名或密码错误")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"token": token})
}

func (s *server) search(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.Search(r.URL.Query().Get("q"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "检索失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": presentAll(items)})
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
	writeJSON(w, http.StatusOK, map[string]any{"items": presentAll(items)})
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
	writeJSON(w, http.StatusOK, map[string]any{"items": presentAll(items)})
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
	hits, err := vendor.Search(r.Context(), s.client, s.bases, body.Source, vendor.Creds{
		APIKey: body.APIKey,
		Email:  body.Email,
	}, body.Query)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if hits == nil {
		hits = []vendor.Hit{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": hits})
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
	writeJSON(w, http.StatusOK, map[string]any{"items": presentAll(items)})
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
	asset, tag, ok := s.tagAsset(w, r)
	if !ok {
		return
	}
	link, err := harbor.JumpURL(asset.HarborURL, asset.RepoName, tag)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"url": link})
}

func (s *server) download(w http.ResponseWriter, r *http.Request) {
	asset, tag, ok := s.tagAsset(w, r)
	if !ok {
		return
	}
	body, err := harbor.Download(r.Context(), s.client, asset.HarborURL, asset.RepoName, tag)
	if errors.Is(err, harbor.ErrAccessDenied) {
		writeErr(w, http.StatusForbidden, "目标 Harbor 拒绝访问")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="artifact-manifest"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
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

func presentAll(items []model.Asset) []assetView {
	out := make([]assetView, 0, len(items))
	for _, item := range items {
		out = append(out, present(item))
	}
	return out
}

func present(a model.Asset) assetView {
	tags := make([]tagView, 0, len(a.Tags))
	for _, tg := range a.Tags {
		view := tagView{Name: tg.Name, Digest: tg.Digest}
		if link, err := harbor.JumpURL(a.HarborURL, a.RepoName, tg.Name); err == nil {
			view.JumpURL = link
		}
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

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
