package store

import (
	"net"
	"strings"
	"time"
)

const auditTimeLayout = "2006-01-02 15:04:05"

// AuditLog is one recorded account or system action.
type AuditLog struct {
	ID       int64  `json:"id"`
	At       string `json:"at"`
	Username string `json:"username"`
	IP       string `json:"ip"`
	Action   string `json:"action"`
	Target   string `json:"target"`
	Detail   string `json:"detail"`
	OK       bool   `json:"ok"`
}

// LoginLock is the failure state of one client IP.
type LoginLock struct {
	IP      string `json:"ip"`
	Fails   int    `json:"fails"`
	Until   string `json:"until"`
	Banned  bool   `json:"banned"`
	Updated string `json:"updated"`
	until   time.Time
}

// Active reports whether this IP is currently locked.
func (l LoginLock) Active(now time.Time) bool {
	return l.Banned || l.until.After(now)
}

// LockedUntil is the end of a temporary lock. It is zero when the IP is not in a timed lock.
func (l LoginLock) LockedUntil() time.Time {
	return l.until
}

// lockSpan is the lock applied after fails wrong passwords from one IP.
// Four failures lock for 15 minutes. Each further failure doubles that span.
// Ten failures lock the IP until it is lifted.
func lockSpan(fails int) (time.Duration, bool) {
	if fails >= 10 {
		return 0, true
	}
	if fails <= 3 {
		return 0, false
	}
	span := 15 * time.Minute
	for n := 4; n < fails; n++ {
		span *= 2
	}
	return span, false
}

// AddAudit appends one audit row and keeps the newest 100000.
func (s *Store) AddAudit(username, ip, action, target, detail string, ok bool) error {
	action = strings.TrimSpace(action)
	if action == "" {
		return nil
	}
	flag := 0
	if ok {
		flag = 1
	}
	at := time.Now().Format(auditTimeLayout)
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`
		INSERT INTO audit_logs (at, username, ip, action, target, detail, ok)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		at,
		trimRunes(strings.TrimSpace(username), 180),
		trimRunes(strings.TrimSpace(ip), 80),
		trimRunes(action, 80),
		trimRunes(strings.TrimSpace(target), 180),
		trimRunes(strings.TrimSpace(detail), 180),
		flag,
	)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`DELETE FROM audit_logs WHERE id <= (SELECT COALESCE(MAX(id), 0) - 100000 FROM audit_logs)`)
	return err
}

// ListAudit returns one page of audit rows, newest first.
// q matches the account, IP, action, target, or detail. ok is yes, no, or empty.
func (s *Store) ListAudit(q, ok string, limit, offset int) ([]AuditLog, int, error) {
	limit, offset = clampPage(limit, offset)
	where, args := auditWhere(q, ok)
	s.mu.Lock()
	defer s.mu.Unlock()
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM audit_logs `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.Query(`
		SELECT id, at, username, ip, action, target, detail, ok FROM audit_logs `+where+`
		ORDER BY id DESC LIMIT ? OFFSET ?`, append(append([]any{}, args...), limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []AuditLog{}
	for rows.Next() {
		var item AuditLog
		var flag int
		if err := rows.Scan(&item.ID, &item.At, &item.Username, &item.IP, &item.Action, &item.Target, &item.Detail, &flag); err != nil {
			return nil, 0, err
		}
		item.OK = flag != 0
		out = append(out, item)
	}
	return out, total, rows.Err()
}

func auditWhere(q, ok string) (string, []any) {
	parts := []string{}
	args := []any{}
	switch ok {
	case "yes":
		parts = append(parts, "ok != 0")
	case "no":
		parts = append(parts, "ok = 0")
	}
	if text := strings.TrimSpace(q); text != "" {
		parts = append(parts, `(username LIKE ? ESCAPE '\' OR ip LIKE ? ESCAPE '\' OR action LIKE ? ESCAPE '\' OR target LIKE ? ESCAPE '\' OR detail LIKE ? ESCAPE '\')`)
		pat := likeArg(text)
		args = append(args, pat, pat, pat, pat, pat)
	}
	if len(parts) == 0 {
		return "", args
	}
	return "WHERE " + strings.Join(parts, " AND "), args
}

// ActiveLoginLock reports a lock that still applies.
func (s *Store) ActiveLoginLock(ip string, now time.Time) (LoginLock, bool) {
	ip, err := CanonicalIP(ip)
	if err != nil {
		return LoginLock{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	lock, ok := s.loadLoginLock(ip)
	if !ok || !lock.Active(now) {
		return LoginLock{}, false
	}
	return lock, true
}

// NoteLoginFailure counts one wrong password and applies the lock for that count.
// An IP that is already locked keeps its current lock.
func (s *Store) NoteLoginFailure(ip string, now time.Time) (LoginLock, error) {
	ip, err := CanonicalIP(ip)
	if err != nil {
		return LoginLock{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	lock, _ := s.loadLoginLock(ip)
	lock.IP = ip
	if lock.Active(now) {
		return lock, nil
	}
	lock.Fails++
	span, banned := lockSpan(lock.Fails)
	lock.Banned = banned
	lock.until = time.Time{}
	if !banned && span > 0 {
		lock.until = now.Add(span)
	}
	if err := s.saveLoginLock(lock, now); err != nil {
		return LoginLock{}, err
	}
	return presentLock(lock, now), nil
}

// ClearLoginFailures removes the failure count after a successful login.
// A banned IP stays banned.
func (s *Store) ClearLoginFailures(ip string) error {
	ip, err := CanonicalIP(ip)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	lock, ok := s.loadLoginLock(ip)
	if !ok || lock.Banned {
		return nil
	}
	_, err = s.db.Exec(`DELETE FROM login_locks WHERE ip = ?`, ip)
	return err
}

// ListLoginLocks returns IPs that are banned or still inside a timed lock.
func (s *Store) ListLoginLocks(now time.Time) ([]LoginLock, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT ip, fails, locked_until, banned, updated_at FROM login_locks ORDER BY updated_at DESC, ip`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LoginLock{}
	for rows.Next() {
		lock, err := scanLoginLock(rows)
		if err != nil {
			return nil, err
		}
		if lock.Active(now) {
			out = append(out, presentLock(lock, now))
		}
	}
	return out, rows.Err()
}

// BanIP locks an address until it is lifted.
func (s *Store) BanIP(ip string, now time.Time) (LoginLock, error) {
	ip, err := CanonicalIP(ip)
	if err != nil {
		return LoginLock{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	lock, _ := s.loadLoginLock(ip)
	lock.IP = ip
	if lock.Fails < 10 {
		lock.Fails = 10
	}
	lock.Banned = true
	lock.until = time.Time{}
	if err := s.saveLoginLock(lock, now); err != nil {
		return LoginLock{}, err
	}
	return presentLock(lock, now), nil
}

// LiftIP removes a lock and its failure count.
func (s *Store) LiftIP(ip string) error {
	ip, err := CanonicalIP(ip)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`DELETE FROM login_locks WHERE ip = ?`, ip)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// CanonicalIP returns the normalized IP address.
func CanonicalIP(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	raw = strings.Trim(raw, "[]")
	ip := net.ParseIP(raw)
	if ip == nil {
		return "", ErrInvalidName
	}
	return ip.String(), nil
}

func (s *Store) loadLoginLock(ip string) (LoginLock, bool) {
	lock, err := scanLoginLock(s.db.QueryRow(`SELECT ip, fails, locked_until, banned, updated_at FROM login_locks WHERE ip = ?`, ip))
	if err != nil {
		return LoginLock{}, false
	}
	return lock, true
}

func (s *Store) saveLoginLock(lock LoginLock, now time.Time) error {
	until := ""
	if !lock.until.IsZero() {
		until = lock.until.UTC().Format(time.RFC3339Nano)
	}
	banned := 0
	if lock.Banned {
		banned = 1
	}
	updated := now.UTC().Format(time.RFC3339Nano)
	_, err := s.db.Exec(`
		INSERT INTO login_locks (ip, fails, locked_until, banned, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(ip) DO UPDATE SET
			fails = excluded.fails,
			locked_until = excluded.locked_until,
			banned = excluded.banned,
			updated_at = excluded.updated_at
	`, lock.IP, lock.Fails, until, banned, updated)
	return err
}

type loginScanner interface {
	Scan(dest ...any) error
}

func scanLoginLock(sc loginScanner) (LoginLock, error) {
	var lock LoginLock
	var until, updated string
	var banned int
	if err := sc.Scan(&lock.IP, &lock.Fails, &until, &banned, &updated); err != nil {
		return LoginLock{}, err
	}
	lock.Banned = banned != 0
	if until != "" {
		parsed, err := time.Parse(time.RFC3339Nano, until)
		if err == nil {
			lock.until = parsed
		}
	}
	if parsed, err := time.Parse(time.RFC3339Nano, updated); err == nil {
		lock.Updated = parsed.Local().Format(auditTimeLayout)
	}
	return lock, nil
}

func presentLock(lock LoginLock, now time.Time) LoginLock {
	if !lock.until.IsZero() && lock.until.After(now) {
		lock.Until = lock.until.Local().Format(auditTimeLayout)
	} else {
		lock.Until = ""
	}
	if lock.Updated == "" {
		lock.Updated = now.Local().Format(auditTimeLayout)
	}
	return lock
}
