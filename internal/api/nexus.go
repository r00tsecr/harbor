package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"harbor-asset/internal/nexus"
	"harbor-asset/internal/vendor"
)

func (s *server) nexusList(w http.ResponseWriter, r *http.Request) {
	limit, offset := pageQuery(r)
	page, err := s.store.ListNexus(r.URL.Query().Get("q"), limit, offset)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "读取失败")
		return
	}
	if page.Items == nil {
		page.Items = []nexus.Project{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": page.Items, "total": page.Total})
}

func (s *server) nexusProject(w http.ResponseWriter, r *http.Request) {
	project, ok := s.store.GetNexus(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "项目不存在")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	tree, err := (&nexus.Client{HTTP: s.client}).ReadTree(ctx, project.Origin)
	if errors.Is(err, nexus.ErrAccessDenied) {
		writeErr(w, http.StatusForbidden, "目标 Nexus 拒绝访问")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	if tree == nil {
		tree = []nexus.Node{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":      project.ID,
		"origin":  project.Origin,
		"company": project.Company,
		"domains": project.Domains,
		"tree":    tree,
	})
}

func (s *server) nexusDownload(w http.ResponseWriter, r *http.Request) {
	project, ok := s.store.GetNexus(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "项目不存在")
		return
	}
	repository := strings.Trim(strings.TrimSpace(r.URL.Query().Get("repository")), "/")
	path := strings.Trim(strings.TrimSpace(r.URL.Query().Get("path")), "/")
	if repository == "" || path == "" {
		writeErr(w, http.StatusBadRequest, "仓库或路径为空")
		return
	}
	if s.nexus == nil {
		writeErr(w, http.StatusBadGateway, "Nexus 目录未配置")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Minute)
	defer cancel()
	pc := *s.client
	if pc.Timeout <= 0 || pc.Timeout > 4*time.Minute {
		pc.Timeout = 4 * time.Minute
	}
	rec, err := (&nexus.Client{HTTP: &pc}).Download(ctx, s.nexus, project.Origin, repository, path)
	if errors.Is(err, nexus.ErrAccessDenied) {
		writeErr(w, http.StatusForbidden, "目标 Nexus 拒绝访问")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	fh, stored, err := s.nexus.Open(rec.ID)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	defer fh.Close()
	info, err := fh.Stat()
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	ct := stored.Summary.ContentType
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", stored.Filename))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", info.Size()))
	_, _ = io.Copy(w, fh)
}

type nexusPlatform struct {
	Source   string `json:"source"`
	Label    string `json:"label"`
	Query    string `json:"query"`
	Count    int    `json:"count"`
	Matched  int    `json:"matched"`
	Imported int    `json:"imported"`
}

// nexusSurvey reads Sonatype Nexus Repository Manager origins from Shodan and FOFA
// and imports each origin once into the Nexus project list.
func (s *server) nexusSurvey(w http.ResponseWriter, r *http.Request) {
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
	}
	platforms := make([]nexusPlatform, 0, len(specs))
	notices := make([]string, 0)
	groups := make([][]vendor.Hit, 0, len(specs))
	configured := 0
	for _, spec := range specs {
		query := strings.TrimSpace(body.Queries[spec.source])
		if query == "" {
			query = nexus.Query(spec.source)
		}
		creds, err := s.resolveCreds(spec.source, "", "")
		if err != nil {
			notices = append(notices, err.Error())
			platforms = append(platforms, nexusPlatform{Source: spec.source, Label: spec.label, Query: query})
			continue
		}
		configured++
		hits, matched, err := vendor.SearchSurvey(r.Context(), s.client, s.vendorBases(), spec.source, creds, query)
		if hits == nil {
			hits = []vendor.Hit{}
		}
		groups = append(groups, hits)
		platforms = append(platforms, nexusPlatform{
			Source:  spec.source,
			Label:   spec.label,
			Query:   query,
			Count:   len(hits),
			Matched: matched,
		})
		if err != nil {
			notices = append(notices, err.Error())
		}
	}
	if configured == 0 {
		writeErr(w, http.StatusBadRequest, "请先在设置中填写 Shodan 或 FOFA 凭据")
		return
	}
	items := mergeSurveyItems(groups)
	origins := make([]string, 0, len(items))
	imported := map[string]int{}
	for _, item := range items {
		if _, err := s.store.UpsertNexus(nexus.Project{
			Origin:  item.HarborURL,
			Company: item.Company,
			Domains: item.Domains,
		}); err != nil {
			writeErr(w, http.StatusBadGateway, "保存失败")
			return
		}
		origins = append(origins, item.HarborURL)
		for _, source := range item.Sources {
			imported[source]++
		}
	}
	for i := range platforms {
		platforms[i].Imported = imported[platforms[i].Source]
	}
	sort.Strings(origins)
	writeJSON(w, http.StatusOK, map[string]any{
		"platforms": platforms,
		"notices":   notices,
		"origins":   origins,
	})
}

func pageQuery(r *http.Request) (int, int) {
	limit := 20
	offset := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := atoiPositive(raw); err == nil {
			limit = n
		}
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("offset")); raw != "" {
		if n, err := atoiPositive(raw); err == nil {
			offset = n
		}
	}
	return limit, offset
}

func atoiPositive(raw string) (int, error) {
	n := 0
	for _, r := range raw {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("invalid")
		}
		n = n*10 + int(r-'0')
	}
	return n, nil
}
