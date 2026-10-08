package store

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFinishSyncWritesATimedLog(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "harbor.db"))
	if err != nil {
		t.Fatal(err)
	}
	ok, err := st.EnqueueSync("https://log.example", "", nil, false)
	if err != nil || !ok {
		t.Fatalf("enqueue %v %v", ok, err)
	}
	job, claimed := st.ClaimSync()
	if !claimed {
		t.Fatal("not claimed")
	}
	before := time.Now().Add(-2 * time.Second)
	if err := st.FinishSync(job.HarborURL, "failed", "连接超时", 0); err != nil {
		t.Fatal(err)
	}
	logs, _, err := st.ListSyncLogs(10, 0, "failed")
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 1 || logs[0].HarborURL != job.HarborURL || logs[0].Detail != "连接超时" || logs[0].Status != "failed" {
		t.Fatalf("logs = %#v", logs)
	}
	at, err := time.ParseInLocation("2006-01-02 15:04:05", logs[0].At, time.Local)
	if err != nil || at.Before(before) || at.After(time.Now().Add(2*time.Second)) {
		t.Fatalf("at %q %v", logs[0].At, err)
	}
	done, _, err := st.ListSyncLogs(10, 0, "done")
	if err != nil || len(done) != 0 {
		t.Fatalf("done filter = %#v %v", done, err)
	}
	all, _, err := st.ListSyncLogs(10, 0, "other")
	if err != nil || len(all) != 1 {
		t.Fatalf("unfiltered = %#v %v", all, err)
	}

	ok, err = st.EnqueueSync("https://held.example", "", nil, false)
	if err != nil || !ok {
		t.Fatalf("enqueue held %v %v", ok, err)
	}
	held, claimed := st.ClaimSync()
	if !claimed {
		t.Fatal("held not claimed")
	}
	if err := st.ReleaseRunning(held.HarborURL); err != nil {
		t.Fatal(err)
	}
	jobs, _, err := st.ListSyncJobs(20, 0, "pending")
	if err != nil {
		t.Fatal(err)
	}
	var pending bool
	for _, row := range jobs {
		if row.HarborURL == held.HarborURL && row.Status == "pending" && row.Detail == "" {
			pending = true
		}
	}
	if !pending {
		t.Fatalf("released job = %+v", jobs)
	}
	if err := st.SetSyncPaused(true); err != nil {
		t.Fatal(err)
	}
	paused, err := st.SyncPaused()
	if err != nil || !paused {
		t.Fatalf("paused %v %v", paused, err)
	}
	snap, err := st.SyncSnapshot()
	if err != nil || !snap.Paused {
		t.Fatalf("snapshot paused %+v %v", snap, err)
	}
	if err := st.SetSyncPaused(false); err != nil {
		t.Fatal(err)
	}
	paused, err = st.SyncPaused()
	if err != nil || paused {
		t.Fatalf("resume %v %v", paused, err)
	}
	logs, _, err = st.ListSyncLogs(10, 0, "")
	if err != nil || len(logs) != 1 {
		t.Fatalf("release wrote a log: %#v %v", logs, err)
	}
}

func TestSyncLogBackfillKeepsEmptyTime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "harbor.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
		CREATE TABLE sync_jobs (
			harbor_url TEXT PRIMARY KEY,
			company TEXT NOT NULL DEFAULT '',
			domains TEXT NOT NULL DEFAULT '[]',
			status TEXT NOT NULL,
			detail TEXT NOT NULL DEFAULT '',
			repos INTEGER NOT NULL DEFAULT 0
		);
		INSERT INTO sync_jobs (harbor_url, status, detail, repos) VALUES ('https://old.example', 'failed', '连接超时', 0);
	`)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	logs, _, err := st.ListSyncLogs(10, 0, "failed")
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 1 || logs[0].At != "" || logs[0].Detail != "连接超时" || logs[0].HarborURL != "https://old.example" {
		t.Fatalf("backfill = %#v", logs)
	}
	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	logs, _, err = again.ListSyncLogs(10, 0, "failed")
	if err != nil || len(logs) != 1 || logs[0].At != "" {
		t.Fatalf("second open = %#v %v", logs, err)
	}
}

func TestListSyncJobsAndLogsPage(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "harbor.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{"https://a.example", "https://b.example", "https://c.example"} {
		ok, err := st.EnqueueSync(host, "", nil, false)
		if err != nil || !ok {
			t.Fatalf("enqueue %s %v %v", host, ok, err)
		}
	}
	jobs, total, err := st.ListSyncJobs(2, 0, "pending")
	if err != nil || total != 3 || len(jobs) != 2 || jobs[0].HarborURL != "https://a.example" || jobs[1].HarborURL != "https://b.example" {
		t.Fatalf("first page total=%d jobs=%#v err=%v", total, jobs, err)
	}
	jobs, total, err = st.ListSyncJobs(2, 2, "")
	if err != nil || total != 3 || len(jobs) != 1 || jobs[0].HarborURL != "https://c.example" {
		t.Fatalf("second page total=%d jobs=%#v err=%v", total, jobs, err)
	}
	first, claimed := st.ClaimSync()
	if !claimed {
		t.Fatal("not claimed")
	}
	long := strings.Repeat("返回", 30)
	if err := st.FinishSync(first.HarborURL, "failed", long, 0); err != nil {
		t.Fatal(err)
	}
	second, claimed := st.ClaimSync()
	if !claimed {
		t.Fatal("second not claimed")
	}
	if err := st.FinishSync(second.HarborURL, "failed", "端口拒绝", 0); err != nil {
		t.Fatal(err)
	}
	logs, total, err := st.ListSyncLogs(1, 0, "failed")
	if err != nil || total != 2 || len(logs) != 1 || logs[0].Detail != "端口拒绝" {
		t.Fatalf("newest log total=%d logs=%#v err=%v", total, logs, err)
	}
	logs, total, err = st.ListSyncLogs(1, 1, "failed")
	if err != nil || total != 2 || len(logs) != 1 || logs[0].Detail != long || logs[0].HarborURL != first.HarborURL {
		t.Fatalf("older log total=%d logs=%#v err=%v", total, logs, err)
	}
}
