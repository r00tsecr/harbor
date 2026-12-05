package store

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoginLockProgression(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "assets.db"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 8, 10, 0, 0, 0, time.UTC)
	ip := "203.0.113.10"
	for i := 1; i <= 3; i++ {
		lock, err := st.NoteLoginFailure(ip, now)
		if err != nil || lock.Active(now) || lock.Fails != i {
			t.Fatalf("fail %d active=%v fails=%d %v", i, lock.Active(now), lock.Fails, err)
		}
	}
	fourth, err := st.NoteLoginFailure(ip, now)
	if err != nil || !fourth.Active(now) || fourth.Banned || fourth.LockedUntil().Sub(now) != 15*time.Minute {
		t.Fatalf("fourth %+v %v", fourth, err)
	}
	held, err := st.NoteLoginFailure(ip, now.Add(time.Minute))
	if err != nil || held.Fails != 4 || held.LockedUntil().Sub(now) != 15*time.Minute {
		t.Fatalf("held %+v %v", held, err)
	}
	later := fourth.LockedUntil().Add(time.Second)
	fifth, err := st.NoteLoginFailure(ip, later)
	if err != nil || fifth.Fails != 5 || fifth.Banned || fifth.LockedUntil().Sub(later) != 30*time.Minute {
		t.Fatalf("fifth %+v %v", fifth, err)
	}
	if err := st.ClearLoginFailures(ip); err != nil {
		t.Fatal(err)
	}
	if _, active := st.ActiveLoginLock(ip, later); active {
		t.Fatal("cleared lock still active")
	}
	again := now
	var last LoginLock
	for i := 0; i < 10; i++ {
		last, err = st.NoteLoginFailure(ip, again)
		if err != nil {
			t.Fatal(err)
		}
		if last.until.After(again) {
			again = last.until.Add(time.Second)
		}
	}
	if !last.Banned || last.Fails != 10 || last.Active(again) != true {
		t.Fatalf("tenth %+v", last)
	}
	if err := st.ClearLoginFailures(ip); err != nil {
		t.Fatal(err)
	}
	if _, active := st.ActiveLoginLock(ip, again); !active {
		t.Fatal("banned ip was cleared by a successful login")
	}
	items, err := st.ListLoginLocks(again)
	if err != nil || len(items) != 1 || items[0].IP != ip || !items[0].Banned {
		t.Fatalf("list %#v %v", items, err)
	}
	if err := st.LiftIP(ip); err != nil {
		t.Fatal(err)
	}
	items, err = st.ListLoginLocks(again)
	if err != nil || len(items) != 0 {
		t.Fatalf("after lift %#v %v", items, err)
	}
	banned, err := st.BanIP("198.51.100.8", now)
	if err != nil || !banned.Banned || banned.IP != "198.51.100.8" {
		t.Fatalf("ban %+v %v", banned, err)
	}
	if _, err := st.BanIP("not-an-ip", now); err == nil {
		t.Fatal("accepted a hostname")
	}
}

func TestAuditLogHidesNothingButTrims(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "assets.db"))
	if err != nil {
		t.Fatal(err)
	}

	if err := st.AddAudit("admin", "203.0.113.10", "登录", "admin", "用户名或密码错误", false); err != nil {
		t.Fatal(err)
	}
	if err := st.AddAudit("admin", "203.0.113.10", "保存设置", "", "", true); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("测", 200)
	if err := st.AddAudit("admin", "203.0.113.10", "采集", long, "", true); err != nil {
		t.Fatal(err)
	}
	failed, total, err := st.ListAudit("密码错误", "no", 20, 0)
	if err != nil || total != 1 || len(failed) != 1 || failed[0].Action != "登录" || failed[0].OK {
		t.Fatalf("failed total=%d %#v %v", total, failed, err)
	}
	all, total, err := st.ListAudit("", "", 20, 0)
	if err != nil || total != 3 || all[0].Action != "采集" || len([]rune(all[0].Target)) != 180 {
		t.Fatalf("all total=%d %#v %v", total, all, err)
	}
}

func TestOpenScrubsLegacyLoginPasswords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`
		CREATE TABLE audit_logs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			at TEXT NOT NULL,
			username TEXT NOT NULL DEFAULT '',
			ip TEXT NOT NULL DEFAULT '',
			action TEXT NOT NULL,
			target TEXT NOT NULL DEFAULT '',
			detail TEXT NOT NULL DEFAULT '',
			ok INTEGER NOT NULL DEFAULT 0
		);
		INSERT INTO audit_logs (at, action, detail)
		VALUES ('2026-12-05 00:00:00', '登录', '尝试密码 legacy-secret-42；用户名或密码错误');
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
	items, total, err := st.ListAudit("", "", 10, 0)
	if err != nil || total != 1 || len(items) != 1 {
		t.Fatalf("audit total=%d %#v %v", total, items, err)
	}
	if strings.Contains(items[0].Detail, "legacy-secret-42") || items[0].Detail != "登录失败（旧记录已脱敏）" {
		t.Fatalf("legacy login detail was not scrubbed: %q", items[0].Detail)
	}
}
