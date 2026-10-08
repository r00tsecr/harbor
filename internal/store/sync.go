package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"harbor-asset/internal/model"
)

const syncPausedSetting = "sync_paused"

// SyncJob is one Harbor origin waiting to be read or already finished.
type SyncJob struct {
	HarborURL string   `json:"harbor_url"`
	Company   string   `json:"company,omitempty"`
	Domains   []string `json:"domains,omitempty"`
	Status    string   `json:"status"`
	Detail    string   `json:"detail,omitempty"`
	Repos     int      `json:"repos"`
}

// SyncSnapshot is the queue a caller can show while work proceeds.
type SyncSnapshot struct {
	Pending int       `json:"pending"`
	Running int       `json:"running"`
	Done    int       `json:"done"`
	Failed  int       `json:"failed"`
	Stopped int       `json:"stopped"`
	Total   int       `json:"total"`
	Paused  bool      `json:"paused"`
	Current string    `json:"current,omitempty"`
	Jobs    []SyncJob `json:"jobs"`
}

// SyncLog is one finished read, with the server clock time and the error text.
type SyncLog struct {
	ID        int64  `json:"id"`
	At        string `json:"at"`
	HarborURL string `json:"harbor_url"`
	Status    string `json:"status"`
	Detail    string `json:"detail"`
	Repos     int    `json:"repos"`
}

// EnqueueSync adds one Harbor origin. An origin already waiting, running, or done is left as it is
// unless refresh is set, in which case a finished origin is queued again.
func (s *Store) EnqueueSync(harborURL, company string, domains []string, refresh bool) (bool, error) {
	base, err := model.NormalizeHarborURL(harborURL)
	if err != nil {
		return false, err
	}
	company = strings.TrimSpace(company)
	if domains == nil {
		domains = []string{}
	}
	raw, err := json.Marshal(domains)
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var status string
	err = s.db.QueryRow(`SELECT status FROM sync_jobs WHERE harbor_url = ?`, base).Scan(&status)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if err == nil {
		if status == "pending" || status == "running" {
			return false, nil
		}
		if status == "done" && !refresh {
			return false, nil
		}
	}
	_, err = s.db.Exec(`
		INSERT INTO sync_jobs (harbor_url, company, domains, status, detail, repos)
		VALUES (?, ?, ?, 'pending', '', 0)
		ON CONFLICT(harbor_url) DO UPDATE SET
			company = excluded.company,
			domains = excluded.domains,
			status = 'pending',
			detail = '',
			repos = 0
	`, base, company, string(raw))
	return err == nil, err
}

// ClaimSync marks the next pending origin as running.
func (s *Store) ClaimSync() (SyncJob, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var url string
	err := s.db.QueryRow(`SELECT harbor_url FROM sync_jobs WHERE status = 'pending' ORDER BY harbor_url LIMIT 1`).Scan(&url)
	if err != nil {
		return SyncJob{}, false
	}
	if _, err = s.db.Exec(`UPDATE sync_jobs SET status = 'running', detail = '' WHERE harbor_url = ? AND status = 'pending'`, url); err != nil {
		return SyncJob{}, false
	}
	job, err := s.syncJob(url)
	if err != nil {
		return SyncJob{}, false
	}
	return job, true
}

// FinishSync records the outcome of one running origin.
// A row that is no longer running, such as one already stopped, is left unchanged.
func (s *Store) FinishSync(harborURL, status, detail string, repos int) error {
	if status != "done" && status != "failed" && status != "stopped" {
		status = "failed"
	}
	detail = trimRunes(strings.TrimSpace(detail), 180)
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`UPDATE sync_jobs SET status = ?, detail = ?, repos = ? WHERE harbor_url = ? AND status = 'running'`, status, detail, repos, harborURL)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		s.appendSyncLogLocked(harborURL, status, detail, repos)
	}
	return nil
}

// ReleaseRunning puts one running origin back to waiting. A row that already finished is left as it is.
func (s *Store) ReleaseRunning(harborURL string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`UPDATE sync_jobs SET status = 'pending', detail = '' WHERE harbor_url = ? AND status = 'running'`, harborURL)
	return err
}

// RequeueRunning puts origins interrupted by a restart back in the queue.
func (s *Store) RequeueRunning() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`UPDATE sync_jobs SET status = 'pending', detail = '' WHERE status = 'running'`)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// StopSync marks one waiting or running origin as stopped.
func (s *Store) StopSync(harborURL string) (bool, error) {
	base, err := model.NormalizeHarborURL(harborURL)
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`UPDATE sync_jobs SET status = 'stopped', detail = '已停止', repos = 0 WHERE harbor_url = ? AND status IN ('pending', 'running')`, base)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		s.appendSyncLogLocked(base, "stopped", "已停止", 0)
	}
	return n > 0, nil
}

// RetryFailed queues every failed or stopped origin again.
func (s *Store) RetryFailed() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`UPDATE sync_jobs SET status = 'pending', detail = '', repos = 0 WHERE status IN ('failed', 'stopped')`)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// RetrySync queues one failed or stopped origin again.
func (s *Store) RetrySync(harborURL string) (bool, error) {
	base, err := model.NormalizeHarborURL(harborURL)
	if err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`UPDATE sync_jobs SET status = 'pending', detail = '', repos = 0 WHERE harbor_url = ? AND status IN ('failed', 'stopped')`, base)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// SyncSnapshot lists queue counts. Individual rows are read by ListSyncJobs.
func (s *Store) SyncSnapshot() (SyncSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var snap SyncSnapshot
	rows, err := s.db.Query(`SELECT status, COUNT(*) FROM sync_jobs GROUP BY status`)
	if err != nil {
		return snap, err
	}
	for rows.Next() {
		var status string
		var n int
		if err := rows.Scan(&status, &n); err != nil {
			rows.Close()
			return snap, err
		}
		switch status {
		case "pending":
			snap.Pending = n
		case "running":
			snap.Running = n
		case "done":
			snap.Done = n
		case "failed":
			snap.Failed = n
		case "stopped":
			snap.Stopped = n
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return snap, err
	}
	snap.Total = snap.Pending + snap.Running + snap.Done + snap.Failed + snap.Stopped
	var paused string
	_ = s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, syncPausedSetting).Scan(&paused)
	snap.Paused = paused == "1"
	snap.Jobs = []SyncJob{}
	_ = s.db.QueryRow(`SELECT harbor_url FROM sync_jobs WHERE status = 'running' ORDER BY harbor_url LIMIT 1`).Scan(&snap.Current)
	return snap, nil
}

// ListSyncJobs returns one page of queue rows and the matching total.
// status limits the rows to pending, running, done, failed, or stopped.
func (s *Store) ListSyncJobs(limit, offset int, status string) ([]SyncJob, int, error) {
	if limit < 1 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	switch status {
	case "pending", "running", "done", "failed", "stopped":
	default:
		status = ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	where := ""
	args := []any{}
	if status != "" {
		where = ` WHERE status = ?`
		args = append(args, status)
	}
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sync_jobs`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	query := `SELECT harbor_url, company, domains, status, detail, repos FROM sync_jobs` + where + `
		ORDER BY CASE status
			WHEN 'running' THEN 0
			WHEN 'stopped' THEN 1
			WHEN 'failed' THEN 2
			WHEN 'pending' THEN 3
			ELSE 4
		END, harbor_url
		LIMIT ? OFFSET ?`
	rows, err := s.db.Query(query, append(append([]any{}, args...), limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []SyncJob{}
	for rows.Next() {
		job, err := scanSync(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, job)
	}
	return out, total, rows.Err()
}

func (s *Store) syncJob(harborURL string) (SyncJob, error) {
	row := s.db.QueryRow(`SELECT harbor_url, company, domains, status, detail, repos FROM sync_jobs WHERE harbor_url = ?`, harborURL)
	return scanSync(row)
}

func scanSync(sc scanner) (SyncJob, error) {
	var job SyncJob
	var domains string
	if err := sc.Scan(&job.HarborURL, &job.Company, &domains, &job.Status, &job.Detail, &job.Repos); err != nil {
		return SyncJob{}, err
	}
	job.Domains = []string{}
	if domains != "" {
		_ = json.Unmarshal([]byte(domains), &job.Domains)
	}
	if job.Domains == nil {
		job.Domains = []string{}
	}
	return job, nil
}

// SyncPaused reports whether the queue is held.
func (s *Store) SyncPaused() (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var value string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, syncPausedSetting).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return value == "1", err
}

// SetSyncPaused stores the pause flag. False removes it.
func (s *Store) SetSyncPaused(paused bool) error {
	if paused {
		return s.SetSetting(syncPausedSetting, "1")
	}
	return s.DeleteSetting(syncPausedSetting)
}

// ListSyncLogs returns one page of the newest log rows and the matching total.
// status limits the rows to failed, done, or stopped.
func (s *Store) ListSyncLogs(limit, offset int, status string) ([]SyncLog, int, error) {
	if limit < 1 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	switch status {
	case "failed", "done", "stopped":
	default:
		status = ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	where := ""
	args := []any{}
	if status != "" {
		where = ` WHERE status = ?`
		args = append(args, status)
	}
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sync_logs`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	query := `SELECT id, at, harbor_url, status, detail, repos FROM sync_logs` + where + ` ORDER BY id DESC LIMIT ? OFFSET ?`
	rows, err := s.db.Query(query, append(append([]any{}, args...), limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []SyncLog{}
	for rows.Next() {
		var row SyncLog
		if err := rows.Scan(&row.ID, &row.At, &row.HarborURL, &row.Status, &row.Detail, &row.Repos); err != nil {
			return nil, 0, err
		}
		out = append(out, row)
	}
	return out, total, rows.Err()
}

func (s *Store) appendSyncLogLocked(harborURL, status, detail string, repos int) {
	at := time.Now().Format("2006-01-02 15:04:05")
	_, _ = s.db.Exec(`INSERT INTO sync_logs (at, harbor_url, status, detail, repos) VALUES (?, ?, ?, ?, ?)`, at, harborURL, status, detail, repos)
	s.pruneSyncLogsLocked()
}

func (s *Store) pruneSyncLogsLocked() {
	_, _ = s.db.Exec(`DELETE FROM sync_logs WHERE id <= (SELECT COALESCE(MAX(id), 0) - 5000 FROM sync_logs)`)
}

// backfillSyncLogs copies failures that finished before the log existed.
// Those rows keep an empty time because the clock was not recorded.
func (s *Store) backfillSyncLogs() error {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sync_logs`).Scan(&n); err != nil || n > 0 {
		return err
	}
	_, err := s.db.Exec(`
		INSERT INTO sync_logs (at, harbor_url, status, detail, repos)
		SELECT '', harbor_url, status, detail, repos
		FROM sync_jobs
		WHERE status IN ('failed', 'stopped') AND detail != ''
		ORDER BY rowid
	`)
	if err != nil {
		return err
	}
	s.pruneSyncLogsLocked()
	return nil
}

func trimRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
