package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"harbor-asset/internal/vendor"
)

// maxFofaSearchPage is the last FOFA browse page a search may request.
// Each page holds 100 rows, so this keeps one session to the first 500.
const maxFofaSearchPage = 5

func (s *server) fofaSearch(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Query string `json:"query"`
		Page  int    `json:"page"`
	}
	if err := readJSON(w, r, 1<<16, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求无效")
		return
	}
	if body.Page > maxFofaSearchPage {
		writeErr(w, http.StatusBadRequest, "一次只查看前 500 条，请缩小查询")
		return
	}
	creds, err := s.resolveCreds("fofa", "", "")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	page, err := vendor.FOFASearch(r.Context(), s.client, s.vendorBases().FOFA, creds, body.Query, body.Page)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *server) fofaHost(w http.ResponseWriter, r *http.Request) {
	creds, err := s.resolveCreds("fofa", "", "")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	view, err := vendor.FOFAHost(r.Context(), s.client, s.vendorBases().FOFA, creds, r.URL.Query().Get("ip"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *server) fofaStats(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Query string `json:"query"`
	}
	if err := readJSON(w, r, 1<<16, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求无效")
		return
	}
	creds, err := s.resolveCreds("fofa", "", "")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	page, err := vendor.FOFAStats(r.Context(), s.client, s.vendorBases().FOFA, creds, body.Query)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *server) fofaExport(w http.ResponseWriter, r *http.Request) {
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
	w.Header().Set("Content-Disposition", `attachment; filename="fofa-survey.csv"`)
	_, _ = w.Write(vendor.ExportObservations(body.Items))
}

func (s *server) fofaEnqueue(w http.ResponseWriter, r *http.Request) {
	hits, err := s.checkedFOFAHits(w, r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	queued, skipped, err := s.enqueueHits(hits, false)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	snap, err := s.store.SyncSnapshot()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "同步进度读取失败")
		return
	}
	writeJSON(w, http.StatusOK, syncBody(snap, map[string]any{
		"queued":  queued,
		"skipped": skipped,
	}))
}

func (s *server) checkedFOFAHits(w http.ResponseWriter, r *http.Request) ([]vendor.Hit, error) {
	var body struct {
		Items []struct {
			IP   string `json:"ip"`
			Port int    `json:"port"`
		} `json:"items"`
	}
	if err := readJSON(w, r, 1<<16, &body); err != nil {
		return nil, errors.New("请求无效")
	}
	if len(body.Items) == 0 {
		return nil, errors.New("未选择任何记录")
	}
	if len(body.Items) > 20 {
		return nil, errors.New("一次最多导入 20 条 Harbor")
	}
	creds, err := s.resolveCreds("fofa", "", "")
	if err != nil {
		return nil, err
	}
	seen := map[string]struct{}{}
	hits := make([]vendor.Hit, 0, len(body.Items))
	for _, item := range body.Items {
		key := strings.TrimSpace(item.IP) + "\n" + strconv.Itoa(item.Port)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		hit, ok, err := vendor.FOFAHarborHit(r.Context(), s.client, s.vendorBases().FOFA, creds, item.IP, item.Port)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, errors.New("仅 Harbor 结果可以导入")
		}
		hits = append(hits, hit)
	}
	if len(hits) == 0 {
		return nil, errors.New("未选择任何记录")
	}
	return hits, nil
}
