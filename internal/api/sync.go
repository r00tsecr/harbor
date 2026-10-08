package api

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"harbor-asset/internal/collect"
	"harbor-asset/internal/enrich"
	"harbor-asset/internal/harbor"
	"harbor-asset/internal/model"
	"harbor-asset/internal/store"
	"harbor-asset/internal/vendor"
)

const (
	maxSyncBatch      = 20
	syncWorkers       = 16
	syncJobTimeout    = 75 * time.Second
	syncDialTimeout   = 3 * time.Second
	syncClientTimeout = 40 * time.Second
)

func tightSyncClient() *http.Client {
	return syncHTTPClient(nil)
}

// syncHTTPClient reads public Harbor APIs.
// It accepts the certificate the server presents, including an expired, privately signed, or differently named one, and then reads the Harbor API.
// dial, when set, replaces the default dialer. Tests use it to send a recorded hostname to a local server.
func syncHTTPClient(dial func(context.Context, string, string) (net.Conn, error)) *http.Client {
	dialer := &net.Dialer{Timeout: syncDialTimeout, KeepAlive: 30 * time.Second}
	dialCtx := dialer.DialContext
	proxy := http.ProxyFromEnvironment
	if dial != nil {
		dialCtx = dial
		proxy = nil
	}
	return &http.Client{
		Timeout: syncClientTimeout,
		Transport: &http.Transport{
			Proxy:                 proxy,
			DialContext:           dialCtx,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 20 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
			ForceAttemptHTTP2:     true,
			TLSClientConfig: &tls.Config{
				MinVersion:         tls.VersionTLS12,
				InsecureSkipVerify: true,
			},
		},
	}
}

func (s *server) startSync() {
	_, _ = s.store.RequeueRunning()
	if paused, err := s.store.SyncPaused(); err == nil && paused {
		s.paused.Store(true)
	}
	for i := 0; i < syncWorkers; i++ {
		go s.syncLoop()
	}
}

func (s *server) syncLoop() {
	for {
		if s.paused.Load() {
			time.Sleep(700 * time.Millisecond)
			continue
		}
		job, ok := s.store.ClaimSync()
		if !ok {
			time.Sleep(700 * time.Millisecond)
			continue
		}
		s.runSync(job)
	}
}

func (s *server) runSync(job store.SyncJob) {
	if s.paused.Load() {
		_ = s.store.ReleaseRunning(job.HarborURL)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), syncJobTimeout)
	s.trackSync(job.HarborURL, cancel)
	defer s.forgetSync(job.HarborURL)
	if s.takeSyncStop(job.HarborURL) {
		_ = s.store.FinishSync(job.HarborURL, "stopped", "已停止", 0)
		return
	}
	if s.paused.Load() {
		cancel()
		_ = s.store.ReleaseRunning(job.HarborURL)
		return
	}
	type outcome struct {
		assets []model.Asset
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		assets, err := readSync(ctx, s.syncClient, s.icpBase, job.HarborURL, job.Company, job.Domains)
		done <- outcome{assets, err}
	}()
	select {
	case res := <-done:
		if s.takeSyncStop(job.HarborURL) {
			_ = s.store.FinishSync(job.HarborURL, "stopped", "已停止", 0)
			return
		}
		if res.err != nil && (ctx.Err() == context.Canceled || (s.paused.Load() && ctx.Err() != nil)) {
			_ = s.store.ReleaseRunning(job.HarborURL)
			return
		}
		if res.err != nil {
			_ = s.store.FinishSync(job.HarborURL, "failed", res.err.Error(), 0)
			return
		}
		for _, asset := range res.assets {
			if _, err := s.store.Upsert(asset); err != nil {
				_ = s.store.FinishSync(job.HarborURL, "failed", err.Error(), 0)
				return
			}
		}
		_ = s.store.FinishSync(job.HarborURL, "done", "", len(res.assets))
	case <-ctx.Done():
		if s.takeSyncStop(job.HarborURL) {
			_ = s.store.FinishSync(job.HarborURL, "stopped", "已停止", 0)
			return
		}
		if ctx.Err() == context.Canceled || s.paused.Load() {
			_ = s.store.ReleaseRunning(job.HarborURL)
			return
		}
		_ = s.store.FinishSync(job.HarborURL, "failed", "读取超时", 0)
	}
}

func readSync(ctx context.Context, client *http.Client, icpBase, harborURL, company string, domains []string) ([]model.Asset, error) {
	assets, err := readOnce(ctx, client, icpBase, harborURL, company, domains)
	if err == nil || ctx.Err() != nil || !errors.Is(err, http.ErrSchemeMismatch) {
		return assets, err
	}
	next, ok := plainHTTPOrigin(harborURL)
	if !ok {
		return nil, err
	}
	return readOnce(ctx, client, icpBase, next, company, domains)
}

func plainHTTPOrigin(harborURL string) (string, bool) {
	base, err := model.NormalizeHarborURL(harborURL)
	if err != nil {
		return "", false
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", false
	}
	u.Scheme = "http"
	return u.String(), true
}

func readOnce(ctx context.Context, client *http.Client, icpBase, harborURL, company string, domains []string) ([]model.Asset, error) {
	hint := enrich.Hint{Company: company, Domains: domains}
	assets, err := collect.Collect(ctx, client, icpBase, harborURL, hint)
	if retryableTimeout(err) && ctx.Err() == nil {
		assets, err = collect.Collect(ctx, client, icpBase, harborURL, hint)
	}
	return assets, err
}

func retryableTimeout(err error) bool {
	if err == nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return false
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "connection refused") || strings.Contains(msg, "no such host") || strings.Contains(msg, "no route to host") || strings.Contains(msg, "network is unreachable") {
		return false
	}
	if strings.Contains(msg, "dial tcp") && strings.Contains(msg, "i/o timeout") {
		return true
	}
	return strings.Contains(msg, "tls handshake timeout") || strings.Contains(msg, "timeout awaiting response headers")
}

func (s *server) trackSync(harborURL string, cancel context.CancelFunc) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	if s.syncCancel == nil {
		s.syncCancel = map[string]context.CancelFunc{}
	}
	if s.stopWanted == nil {
		s.stopWanted = map[string]bool{}
	}
	s.syncCancel[harborURL] = cancel
}

func (s *server) forgetSync(harborURL string) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	delete(s.syncCancel, harborURL)
	delete(s.stopWanted, harborURL)
}

func (s *server) cancelRunningSync() {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	for _, cancel := range s.syncCancel {
		cancel()
	}
}

func (s *server) requestSyncStop(harborURL string) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	if s.stopWanted == nil {
		s.stopWanted = map[string]bool{}
	}
	s.stopWanted[harborURL] = true
	if cancel := s.syncCancel[harborURL]; cancel != nil {
		cancel()
	}
}

func (s *server) takeSyncStop(harborURL string) bool {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	stopped := s.stopWanted[harborURL]
	delete(s.stopWanted, harborURL)
	return stopped
}

func (s *server) syncSnapshot(w http.ResponseWriter, r *http.Request) {
	snap, err := s.store.SyncSnapshot()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "同步进度读取失败")
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *server) syncEnqueue(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Items   []vendor.Hit `json:"items"`
		Refresh bool         `json:"refresh"`
	}
	if err := readJSON(w, r, 1<<16, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求无效")
		return
	}
	queued, skipped, err := s.enqueueHits(body.Items, body.Refresh)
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

func (s *server) syncStop(w http.ResponseWriter, r *http.Request) {
	var body struct {
		HarborURL string `json:"harbor_url"`
	}
	if err := readJSON(w, r, 1<<16, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求无效")
		return
	}
	base, err := model.NormalizeHarborURL(body.HarborURL)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.requestSyncStop(base)
	stopped, err := s.store.StopSync(base)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if !stopped {
		writeErr(w, http.StatusBadRequest, "没有可停止的任务")
		return
	}
	snap, err := s.store.SyncSnapshot()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "同步进度读取失败")
		return
	}
	writeJSON(w, http.StatusOK, syncBody(snap, map[string]any{"stopped_job": base}))
}

func (s *server) syncPause(w http.ResponseWriter, r *http.Request) {
	if err := s.store.SetSyncPaused(true); err != nil {
		writeErr(w, http.StatusInternalServerError, "同步进度读取失败")
		return
	}
	s.paused.Store(true)
	s.cancelRunningSync()
	s.writeSyncSnap(w, nil)
}

func (s *server) syncResume(w http.ResponseWriter, r *http.Request) {
	if err := s.store.SetSyncPaused(false); err != nil {
		writeErr(w, http.StatusInternalServerError, "同步进度读取失败")
		return
	}
	s.paused.Store(false)
	s.writeSyncSnap(w, nil)
}

func (s *server) syncJobs(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	jobs, total, err := s.store.ListSyncJobs(limit, offset, r.URL.Query().Get("status"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "同步记录读取失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": jobs, "total": total})
}

func (s *server) syncLogs(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	logs, total, err := s.store.ListSyncLogs(limit, offset, r.URL.Query().Get("status"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "同步日志读取失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": logs, "total": total})
}

func (s *server) writeSyncSnap(w http.ResponseWriter, extra map[string]any) {
	snap, err := s.store.SyncSnapshot()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "同步进度读取失败")
		return
	}
	writeJSON(w, http.StatusOK, syncBody(snap, extra))
}

func (s *server) syncRetry(w http.ResponseWriter, r *http.Request) {
	var body struct {
		HarborURL string `json:"harbor_url"`
	}
	if err := readJSON(w, r, 1<<16, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求无效")
		return
	}
	var (
		n   int
		err error
	)
	if strings.TrimSpace(body.HarborURL) == "" {
		n, err = s.store.RetryFailed()
	} else {
		var one bool
		one, err = s.store.RetrySync(body.HarborURL)
		if err == nil && one {
			n = 1
		}
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	snap, err := s.store.SyncSnapshot()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "同步进度读取失败")
		return
	}
	writeJSON(w, http.StatusOK, syncBody(snap, map[string]any{"retried": n}))
}

func syncBody(snap store.SyncSnapshot, extra map[string]any) map[string]any {
	body := map[string]any{
		"pending": snap.Pending,
		"running": snap.Running,
		"done":    snap.Done,
		"failed":  snap.Failed,
		"stopped": snap.Stopped,
		"total":   snap.Total,
		"paused":  snap.Paused,
		"current": snap.Current,
		"jobs":    snap.Jobs,
	}
	for key, value := range extra {
		body[key] = value
	}
	return body
}

func (s *server) shodanEnqueue(w http.ResponseWriter, r *http.Request) {
	hits, err := s.checkedHarborHits(w, r)
	if err != nil {
		status := http.StatusBadRequest
		writeErr(w, status, err.Error())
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

func (s *server) enqueueHits(hits []vendor.Hit, refresh bool) (int, int, error) {
	if len(hits) == 0 {
		return 0, 0, fmt.Errorf("未选择任何记录")
	}
	if len(hits) > maxSyncBatch {
		return 0, 0, fmt.Errorf("一次最多加入 20 个 Harbor")
	}
	type ready struct {
		url     string
		company string
		domains []string
	}
	seen := map[string]struct{}{}
	batch := make([]ready, 0, len(hits))
	for _, hit := range hits {
		base, err := model.NormalizeHarborURL(hit.HarborURL)
		if err != nil {
			return 0, 0, err
		}
		if _, ok := seen[base]; ok {
			continue
		}
		seen[base] = struct{}{}
		batch = append(batch, ready{url: base, company: hit.Company, domains: hit.Domains})
	}
	if len(batch) == 0 {
		return 0, 0, fmt.Errorf("未选择任何记录")
	}
	queued, skipped := 0, 0
	for _, item := range batch {
		added, err := s.store.EnqueueSync(item.url, item.company, item.domains, refresh)
		if err != nil {
			return queued, skipped, err
		}
		if added {
			queued++
		} else {
			skipped++
		}
	}
	return queued, skipped, nil
}

func (s *server) jumpLink(ctx context.Context, asset model.Asset) string {
	project, _, err := model.SplitRepo(asset.RepoName)
	if err != nil {
		return ""
	}
	id := asset.ProjectID
	if id <= 0 {
		id = s.cachedProjectID(ctx, asset.HarborURL, project)
	}
	link, err := harbor.JumpURL(asset.HarborURL, asset.RepoName, id)
	if err != nil {
		return ""
	}
	return link
}

func (s *server) cachedProjectID(ctx context.Context, harborURL, project string) int {
	key := harborURL + "\n" + project
	s.projMu.Lock()
	if id, ok := s.projID[key]; ok {
		s.projMu.Unlock()
		return id
	}
	s.projMu.Unlock()
	lookupCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	id, err := harbor.ProjectID(lookupCtx, s.client, harborURL, project)
	if err != nil || id <= 0 {
		id = 0
	}
	s.projMu.Lock()
	s.projID[key] = id
	s.projMu.Unlock()
	return id
}

func (s *server) checkedHarborHits(w http.ResponseWriter, r *http.Request) ([]vendor.Hit, error) {
	var body struct {
		Items []struct {
			IP   string `json:"ip"`
			Port int    `json:"port"`
		} `json:"items"`
	}
	if err := readJSON(w, r, 1<<16, &body); err != nil {
		return nil, fmt.Errorf("请求无效")
	}
	if len(body.Items) == 0 {
		return nil, fmt.Errorf("未选择任何记录")
	}
	if len(body.Items) > 20 {
		return nil, fmt.Errorf("一次最多导入 20 条 Harbor")
	}
	creds, err := s.resolveCreds("shodan", "", "")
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
		view, err := vendor.ShodanHost(r.Context(), s.client, s.vendorBases().Shodan, creds.APIKey, item.IP)
		if err != nil {
			return nil, err
		}
		hit, ok := vendor.HarborHit(view, item.Port)
		if !ok {
			return nil, fmt.Errorf("仅 Harbor 结果可以导入")
		}
		hits = append(hits, hit)
	}
	if len(hits) == 0 {
		return nil, fmt.Errorf("未选择任何记录")
	}
	return hits, nil
}
