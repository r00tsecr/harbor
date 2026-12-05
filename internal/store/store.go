// Package store persists Harbor exposure assets and operator settings in SQLite.
package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"harbor-asset/internal/model"
	_ "modernc.org/sqlite"
)

// Store is a SQLite catalog of assets and settings.
// Search is a case-insensitive query over the saved rows.
type Store struct {
	path string
	mu   sync.Mutex
	db   *sql.DB
}

// Open opens a SQLite database at path, creating it when it does not exist.
func Open(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, os.ErrInvalid
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := rejectNonSQLite(abs); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", abs)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	s := &Store{path: abs, db: db}
	if err := s.configure(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) configure() error {
	if _, err := s.db.Exec(`PRAGMA busy_timeout = 5000`); err != nil {
		return err
	}
	if _, err := s.db.Exec(`PRAGMA journal_mode = WAL`); err != nil {
		return err
	}
	_, err := s.db.Exec(`
		CREATE TABLE IF NOT EXISTS assets (
			id TEXT PRIMARY KEY,
			harbor_url TEXT NOT NULL,
			repo_name TEXT NOT NULL,
			company TEXT NOT NULL DEFAULT '',
			domains TEXT NOT NULL DEFAULT '[]',
			is_public INTEGER NOT NULL,
			private_dev INTEGER NOT NULL,
			size_magnitude REAL NOT NULL,
			size_unit TEXT NOT NULL,
			pull_count INTEGER NOT NULL,
			tags TEXT NOT NULL DEFAULT '[]'
		);
		CREATE TABLE IF NOT EXISTS settings (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS sync_jobs (
			harbor_url TEXT PRIMARY KEY,
			company TEXT NOT NULL DEFAULT '',
			domains TEXT NOT NULL DEFAULT '[]',
			status TEXT NOT NULL,
			detail TEXT NOT NULL DEFAULT '',
			repos INTEGER NOT NULL DEFAULT 0
		);
		CREATE TABLE IF NOT EXISTS sync_logs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			at TEXT NOT NULL DEFAULT '',
			harbor_url TEXT NOT NULL,
			status TEXT NOT NULL,
			detail TEXT NOT NULL DEFAULT '',
			repos INTEGER NOT NULL DEFAULT 0
		);
		CREATE TABLE IF NOT EXISTS roles (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL COLLATE NOCASE UNIQUE,
			builtin INTEGER NOT NULL DEFAULT 0,
			permissions TEXT NOT NULL DEFAULT '[]'
		);
		CREATE TABLE IF NOT EXISTS users (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			username TEXT NOT NULL COLLATE NOCASE UNIQUE,
			password TEXT NOT NULL,
			bootstrap INTEGER NOT NULL DEFAULT 0
		);
		CREATE TABLE IF NOT EXISTS user_roles (
			user_id INTEGER NOT NULL,
			role_id INTEGER NOT NULL,
			PRIMARY KEY (user_id, role_id)
		);
		CREATE TABLE IF NOT EXISTS nexus_projects (
			id TEXT PRIMARY KEY,
			origin TEXT NOT NULL UNIQUE,
			company TEXT NOT NULL DEFAULT '',
			domains TEXT NOT NULL DEFAULT '[]'
		);
		CREATE TABLE IF NOT EXISTS nexus_repos (
			id TEXT PRIMARY KEY,
			url TEXT NOT NULL UNIQUE,
			origin TEXT NOT NULL,
			name TEXT NOT NULL,
			type TEXT NOT NULL DEFAULT '',
			format TEXT NOT NULL DEFAULT '',
			version_policy TEXT NOT NULL DEFAULT '',
			online INTEGER,
			description TEXT NOT NULL DEFAULT '',
			reason TEXT NOT NULL DEFAULT '',
			company TEXT NOT NULL DEFAULT '',
			domains TEXT NOT NULL DEFAULT '[]'
		);
		CREATE TABLE IF NOT EXISTS nexus_checks (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			at TEXT NOT NULL,
			origin TEXT NOT NULL,
			status TEXT NOT NULL,
			detail TEXT NOT NULL DEFAULT '',
			repos INTEGER NOT NULL DEFAULT 0
		);
		CREATE TABLE IF NOT EXISTS audit_logs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			at TEXT NOT NULL,
			username TEXT NOT NULL DEFAULT '',
			ip TEXT NOT NULL DEFAULT '',
			action TEXT NOT NULL,
			target TEXT NOT NULL DEFAULT '',
			detail TEXT NOT NULL DEFAULT '',
			ok INTEGER NOT NULL DEFAULT 0
		);
		CREATE TABLE IF NOT EXISTS login_locks (
			ip TEXT PRIMARY KEY,
			fails INTEGER NOT NULL DEFAULT 0,
			locked_until TEXT NOT NULL DEFAULT '',
			banned INTEGER NOT NULL DEFAULT 0,
			updated_at TEXT NOT NULL DEFAULT ''
		);
	`)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`ALTER TABLE assets ADD COLUMN project_id INTEGER NOT NULL DEFAULT 0`)
	if err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
		return err
	}
	_, err = s.db.Exec(`ALTER TABLE nexus_projects ADD COLUMN tries INTEGER NOT NULL DEFAULT 0`)
	if err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
		return err
	}
	if _, err := s.db.Exec(`
		UPDATE audit_logs
		SET detail = '登录失败（旧记录已脱敏）'
		WHERE action = '登录' AND detail LIKE '尝试密码 %'
	`); err != nil {
		return err
	}
	return s.backfillSyncLogs()
}

func rejectNonSQLite(path string) error {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()
	buf := make([]byte, 15)
	n, err := f.Read(buf)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if n == 0 || bytes.HasPrefix(buf[:n], []byte("SQLite format 3")) {
		return nil
	}
	return fmt.Errorf("数据文件 %s 不是 SQLite 数据库", path)
}

// Upsert inserts or replaces the asset with the same Harbor URL and repository name.
func (s *Store) Upsert(a model.Asset) (model.Asset, error) {
	a, err := model.Canonical(a)
	if err != nil {
		return model.Asset{}, err
	}
	domains, err := marshalJSON(a.Domains)
	if err != nil {
		return model.Asset{}, err
	}
	tags, err := marshalJSON(a.Tags)
	if err != nil {
		return model.Asset{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`
		INSERT INTO assets (
			id, harbor_url, repo_name, company, domains, is_public, private_dev,
			size_magnitude, size_unit, pull_count, tags, project_id
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			harbor_url = excluded.harbor_url,
			repo_name = excluded.repo_name,
			company = excluded.company,
			domains = excluded.domains,
			is_public = excluded.is_public,
			private_dev = excluded.private_dev,
			size_magnitude = excluded.size_magnitude,
			size_unit = excluded.size_unit,
			pull_count = excluded.pull_count,
			tags = excluded.tags,
			project_id = excluded.project_id
	`, a.ID, a.HarborURL, a.RepoName, a.Company, domains, boolInt(a.Public), boolInt(a.PrivateDev),
		a.SizeMagnitude, a.SizeUnit, a.PullCount, tags, a.ProjectID)
	if err != nil {
		return model.Asset{}, err
	}
	return a, nil
}

// Get returns one asset by id.
func (s *Store) Get(id string) (model.Asset, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.scanOne(s.db.QueryRow(`
		SELECT id, harbor_url, repo_name, company, domains, is_public, private_dev,
			size_magnitude, size_unit, pull_count, tags, project_id
		FROM assets WHERE id = ?
	`, id))
	if err != nil {
		return model.Asset{}, false
	}
	return a, true
}

// Search returns assets whose Harbor URL, repository, company, domain, or tag contains q.
// An empty query returns every saved asset. Matching is case-insensitive.
// Results are ordered by repository name, then Harbor URL.
func (s *Store) Search(q string) ([]model.Asset, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`
		SELECT id, harbor_url, repo_name, company, domains, is_public, private_dev,
			size_magnitude, size_unit, pull_count, tags, project_id
		FROM assets
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	q = strings.ToLower(strings.TrimSpace(q))
	out := make([]model.Asset, 0)
	for rows.Next() {
		a, err := s.scanOne(rows)
		if err != nil {
			return nil, err
		}
		if q == "" || matches(a, q) {
			out = append(out, a)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].RepoName == out[j].RepoName {
			return out[i].HarborURL < out[j].HarborURL
		}
		return out[i].RepoName < out[j].RepoName
	})
	return out, nil
}

// AssetFilter selects one page of repositories.
// Q matches the Harbor URL, repository, company, domain, or tag.
// Host matches the Harbor URL or a domain, so an address can be found by domain or IP.
type AssetFilter struct {
	Q, Host, Company, Tag string
	Public, PrivateDev    string
	Sort, Dir             string
	Limit, Offset         int
}

// AssetPage is one page of repositories plus totals for the same filter.
type AssetPage struct {
	Items      []ListedAsset
	Total      int
	Public     int
	PrivateDev int
	Companies  int
	Pulls      int64
	Tagged     int
}

// ListedAsset is a repository row. Tags stay out of the page payload.
type ListedAsset struct {
	model.Asset
	TagCount int
}

// ListAssets returns one page. Limit defaults to 20 and is capped at 50.
func (s *Store) ListAssets(f AssetFilter) (AssetPage, error) {
	if f.Limit < 1 {
		f.Limit = 20
	}
	if f.Limit > 50 {
		f.Limit = 50
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	where, args := assetWhere(f)
	s.mu.Lock()
	defer s.mu.Unlock()
	var page AssetPage
	err := s.db.QueryRow(`
		SELECT COUNT(*),
			COALESCE(SUM(CASE WHEN is_public != 0 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN private_dev != 0 THEN 1 ELSE 0 END), 0),
			COUNT(DISTINCT CASE WHEN company != '' THEN company END),
			COALESCE(SUM(pull_count), 0),
			COALESCE(SUM(CASE WHEN tags != '[]' AND tags != '' THEN 1 ELSE 0 END), 0)
		FROM assets `+where, args...).Scan(
		&page.Total, &page.Public, &page.PrivateDev, &page.Companies, &page.Pulls, &page.Tagged,
	)
	if err != nil {
		return AssetPage{}, err
	}
	rows, err := s.db.Query(`
		SELECT id, harbor_url, repo_name, company, domains, is_public, private_dev,
			size_magnitude, size_unit, pull_count, project_id,
			CASE WHEN json_valid(tags) THEN json_array_length(tags) ELSE 0 END
		FROM assets `+where+`
		ORDER BY `+assetOrder(f.Sort, f.Dir)+`
		LIMIT ? OFFSET ?`, append(append([]any{}, args...), f.Limit, f.Offset)...)
	if err != nil {
		return AssetPage{}, err
	}
	defer rows.Close()
	page.Items = []ListedAsset{}
	for rows.Next() {
		item, err := scanListed(rows)
		if err != nil {
			return AssetPage{}, err
		}
		page.Items = append(page.Items, item)
	}
	if err := rows.Err(); err != nil {
		return AssetPage{}, err
	}
	return page, nil
}

func assetWhere(f AssetFilter) (string, []any) {
	var parts []string
	var args []any
	if q := strings.TrimSpace(f.Q); q != "" {
		parts = append(parts, `(harbor_url LIKE ? ESCAPE '\' OR repo_name LIKE ? ESCAPE '\' OR company LIKE ? ESCAPE '\' OR domains LIKE ? ESCAPE '\' OR tags LIKE ? ESCAPE '\')`)
		pat := likeArg(q)
		args = append(args, pat, pat, pat, pat, pat)
	}
	if host := strings.TrimSpace(f.Host); host != "" {
		parts = append(parts, `(harbor_url LIKE ? ESCAPE '\' OR domains LIKE ? ESCAPE '\')`)
		pat := likeArg(host)
		args = append(args, pat, pat)
	}
	if company := strings.TrimSpace(f.Company); company != "" {
		parts = append(parts, `company LIKE ? ESCAPE '\'`)
		args = append(args, likeArg(company))
	}
	if tag := strings.TrimSpace(f.Tag); tag != "" {
		parts = append(parts, `tags LIKE ? ESCAPE '\'`)
		args = append(args, likeArg(tag))
	}
	switch f.Public {
	case "yes":
		parts = append(parts, `is_public != 0`)
	case "no":
		parts = append(parts, `is_public = 0`)
	}
	switch f.PrivateDev {
	case "yes":
		parts = append(parts, `private_dev != 0`)
	case "no":
		parts = append(parts, `private_dev = 0`)
	}
	if len(parts) == 0 {
		return "", args
	}
	return "WHERE " + strings.Join(parts, " AND "), args
}

func likeArg(q string) string {
	var b strings.Builder
	b.WriteByte('%')
	for _, r := range q {
		if r == '%' || r == '_' || r == '\\' {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	b.WriteByte('%')
	return b.String()
}

func assetOrder(sortKey, dir string) string {
	col := "repo_name"
	switch sortKey {
	case "harbor_url", "company", "domains", "pull_count":
		col = sortKey
	case "public":
		col = "is_public"
	case "private_dev":
		col = "private_dev"
	case "size":
		col = "CASE size_unit WHEN 'GB' THEN size_magnitude * 1024 ELSE size_magnitude END"
	}
	direction := "ASC"
	if strings.EqualFold(dir, "desc") {
		direction = "DESC"
	}
	return col + " " + direction + ", repo_name ASC, harbor_url ASC"
}

func scanListed(sc scanner) (ListedAsset, error) {
	var item ListedAsset
	var domains string
	var public, privateDev int
	if err := sc.Scan(
		&item.ID, &item.HarborURL, &item.RepoName, &item.Company, &domains, &public, &privateDev,
		&item.SizeMagnitude, &item.SizeUnit, &item.PullCount, &item.ProjectID, &item.TagCount,
	); err != nil {
		return ListedAsset{}, err
	}
	item.Public = public != 0
	item.PrivateDev = privateDev != 0
	item.Domains = []string{}
	item.Tags = []model.Tag{}
	if err := json.Unmarshal([]byte(domains), &item.Domains); err != nil {
		return ListedAsset{}, err
	}
	if item.Domains == nil {
		item.Domains = []string{}
	}
	return item, nil
}

// Settings returns every saved operator setting.
func (s *Store) Settings() (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`SELECT key, value FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, err
		}
		out[key] = value
	}
	return out, rows.Err()
}

// SetSetting inserts or replaces one setting.
func (s *Store) SetSetting(key, value string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return os.ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`
		INSERT INTO settings(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value
	`, key, value)
	return err
}

// DeleteSetting removes one setting. A missing key is not an error.
func (s *Store) DeleteSetting(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM settings WHERE key = ?`, strings.TrimSpace(key))
	return err
}

type scanner interface {
	Scan(dest ...any) error
}

func (s *Store) scanOne(sc scanner) (model.Asset, error) {
	var a model.Asset
	var domains, tags string
	var public, privateDev int
	if err := sc.Scan(
		&a.ID, &a.HarborURL, &a.RepoName, &a.Company, &domains, &public, &privateDev,
		&a.SizeMagnitude, &a.SizeUnit, &a.PullCount, &tags, &a.ProjectID,
	); err != nil {
		return model.Asset{}, err
	}
	a.Public = public != 0
	a.PrivateDev = privateDev != 0
	a.Domains = []string{}
	a.Tags = []model.Tag{}
	if err := json.Unmarshal([]byte(domains), &a.Domains); err != nil {
		return model.Asset{}, err
	}
	if err := json.Unmarshal([]byte(tags), &a.Tags); err != nil {
		return model.Asset{}, err
	}
	if a.Domains == nil {
		a.Domains = []string{}
	}
	if a.Tags == nil {
		a.Tags = []model.Tag{}
	}
	return a, nil
}

func matches(a model.Asset, q string) bool {
	fields := []string{a.HarborURL, a.RepoName, a.Company}
	fields = append(fields, a.Domains...)
	for _, t := range a.Tags {
		fields = append(fields, t.Name)
	}
	for _, f := range fields {
		if strings.Contains(strings.ToLower(f), q) {
			return true
		}
	}
	return false
}

func marshalJSON(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
