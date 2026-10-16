package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"harbor-asset/internal/nexus"
)

// NexusPage is one page of Nexus projects.
type NexusPage struct {
	Items []nexus.Project
	Total int
}

// UpsertNexus inserts or updates one project. The identity is the normalized origin.
func (s *Store) UpsertNexus(p nexus.Project) (nexus.Project, error) {
	p, err := nexus.NewProject(p.Origin, p.Company, p.Domains)
	if err != nil {
		return nexus.Project{}, err
	}
	domains, err := marshalJSON(p.Domains)
	if err != nil {
		return nexus.Project{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`
		INSERT INTO nexus_projects(id, origin, company, domains) VALUES(?, ?, ?, ?)
		ON CONFLICT(origin) DO UPDATE SET
			company = excluded.company,
			domains = excluded.domains
	`, p.ID, p.Origin, p.Company, domains)
	if err != nil {
		return nexus.Project{}, err
	}
	return p, nil
}

// GetNexus returns one project by id.
func (s *Store) GetNexus(id string) (nexus.Project, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := scanNexus(s.db.QueryRow(`
		SELECT id, origin, company, domains FROM nexus_projects WHERE id = ?
	`, strings.TrimSpace(id)))
	if err != nil {
		return nexus.Project{}, false
	}
	return p, true
}

// ListNexus returns one page. Limit defaults to 20 and is capped at 50.
// q matches the origin, company, or domain.
func (s *Store) ListNexus(q string, limit, offset int) (NexusPage, error) {
	if limit < 1 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	where := ""
	args := []any{}
	if text := strings.TrimSpace(q); text != "" {
		where = `WHERE (origin LIKE ? ESCAPE '\' OR company LIKE ? ESCAPE '\' OR domains LIKE ? ESCAPE '\')`
		pat := likeArg(text)
		args = append(args, pat, pat, pat)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var page NexusPage
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM nexus_projects `+where, args...).Scan(&page.Total); err != nil {
		return NexusPage{}, err
	}
	rows, err := s.db.Query(`
		SELECT id, origin, company, domains FROM nexus_projects `+where+`
		ORDER BY origin LIMIT ? OFFSET ?`, append(append([]any{}, args...), limit, offset)...)
	if err != nil {
		return NexusPage{}, err
	}
	defer rows.Close()
	page.Items = []nexus.Project{}
	for rows.Next() {
		item, err := scanNexus(rows)
		if err != nil {
			return NexusPage{}, err
		}
		page.Items = append(page.Items, item)
	}
	if err := rows.Err(); err != nil {
		return NexusPage{}, err
	}
	return page, nil
}

// NextNexus returns origins still waiting for a repository list.
// Newer rows come first. An origin is omitted after three unsuccessful reads.
func (s *Store) NextNexus(limit int) ([]nexus.Project, error) {
	if limit < 1 {
		limit = 32
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(`
		SELECT id, origin, company, domains FROM nexus_projects
		WHERE tries < 3 ORDER BY tries, rowid DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []nexus.Project{}
	for rows.Next() {
		item, err := scanNexus(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// DropNexus removes one candidate origin.
func (s *Store) DropNexus(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM nexus_projects WHERE id = ?`, strings.TrimSpace(id))
	return err
}

// RetryNexus counts one read that can be tried again.
// The third unsuccessful read removes the origin and reports that removal.
func (s *Store) RetryNexus(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	res, err := s.db.Exec(`UPDATE nexus_projects SET tries = tries + 1 WHERE id = ? AND tries < 2`, strings.TrimSpace(id))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n > 0 {
		return false, nil
	}
	res, err = s.db.Exec(`DELETE FROM nexus_projects WHERE id = ?`, strings.TrimSpace(id))
	if err != nil {
		return false, err
	}
	n, err = res.RowsAffected()
	return n > 0, err
}

// CountNexus returns how many origins are still waiting for a repository list.
func (s *Store) CountNexus() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM nexus_projects WHERE tries < 3`).Scan(&n)
	return n, err
}

// NexusQueuePage is one page of origins still waiting for a repository list.
type NexusQueuePage struct {
	Items     []nexus.Project
	Total     int
	Pending   int
	Confirmed int
	Empty     int
	Failed    int
}

// NexusCheck is one recorded outcome of reading an origin.
type NexusCheck struct {
	ID     int64  `json:"id"`
	At     string `json:"at"`
	Origin string `json:"origin"`
	Status string `json:"status"`
	Detail string `json:"detail"`
	Repos  int    `json:"repos"`
}

// NexusCheckPage is one page of recorded outcomes.
type NexusCheckPage struct {
	Items     []NexusCheck
	Total     int
	Pending   int
	Confirmed int
	Empty     int
	Failed    int
}

// ListNexusQueue returns origins in the order the resolver reads them.
// q matches the origin, company, or domain.
func (s *Store) ListNexusQueue(q string, limit, offset int) (NexusQueuePage, error) {
	limit, offset = clampPage(limit, offset)
	where, args := nexusQueueWhere(q)
	s.mu.Lock()
	defer s.mu.Unlock()
	var page NexusQueuePage
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM nexus_projects `+where, args...).Scan(&page.Total); err != nil {
		return NexusQueuePage{}, err
	}
	rows, err := s.db.Query(`
		SELECT id, origin, company, domains, tries FROM nexus_projects `+where+`
		ORDER BY tries, rowid DESC LIMIT ? OFFSET ?`, append(append([]any{}, args...), limit, offset)...)
	if err != nil {
		return NexusQueuePage{}, err
	}
	defer rows.Close()
	page.Items = []nexus.Project{}
	for rows.Next() {
		item, err := scanNexusQueued(rows)
		if err != nil {
			return NexusQueuePage{}, err
		}
		page.Items = append(page.Items, item)
	}
	if err := rows.Err(); err != nil {
		return NexusQueuePage{}, err
	}
	if err := s.fillNexusCountsLocked(&page.Pending, &page.Confirmed, &page.Empty, &page.Failed); err != nil {
		return NexusQueuePage{}, err
	}
	return page, nil
}

// AddNexusCheck records one finished read. status is confirmed, empty, or failed.
func (s *Store) AddNexusCheck(origin, status, detail string, repos int) error {
	switch status {
	case "confirmed", "empty", "failed":
	default:
		return fmt.Errorf("确认结果无效")
	}
	if repos < 0 {
		repos = 0
	}
	origin = strings.TrimSpace(origin)
	detail = trimRunes(strings.TrimSpace(detail), 180)
	at := time.Now().Format("2006-01-02 15:04:05")
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.Exec(`INSERT INTO nexus_checks (at, origin, status, detail, repos) VALUES (?, ?, ?, ?, ?)`, at, origin, status, detail, repos); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM nexus_checks WHERE id <= (SELECT COALESCE(MAX(id), 0) - 100000 FROM nexus_checks)`)
	return err
}

// ListNexusChecks returns the newest outcomes. status limits the page to confirmed, empty, or failed.
// q matches the origin or the detail.
func (s *Store) ListNexusChecks(q, status string, limit, offset int) (NexusCheckPage, error) {
	limit, offset = clampPage(limit, offset)
	where, args := nexusCheckWhere(q, status)
	s.mu.Lock()
	defer s.mu.Unlock()
	var page NexusCheckPage
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM nexus_checks `+where, args...).Scan(&page.Total); err != nil {
		return NexusCheckPage{}, err
	}
	rows, err := s.db.Query(`
		SELECT id, at, origin, status, detail, repos FROM nexus_checks `+where+`
		ORDER BY id DESC LIMIT ? OFFSET ?`, append(append([]any{}, args...), limit, offset)...)
	if err != nil {
		return NexusCheckPage{}, err
	}
	defer rows.Close()
	page.Items = []NexusCheck{}
	for rows.Next() {
		var item NexusCheck
		if err := rows.Scan(&item.ID, &item.At, &item.Origin, &item.Status, &item.Detail, &item.Repos); err != nil {
			return NexusCheckPage{}, err
		}
		page.Items = append(page.Items, item)
	}
	if err := rows.Err(); err != nil {
		return NexusCheckPage{}, err
	}
	if err := s.fillNexusCountsLocked(&page.Pending, &page.Confirmed, &page.Empty, &page.Failed); err != nil {
		return NexusCheckPage{}, err
	}
	return page, nil
}

func clampPage(limit, offset int) (int, int) {
	if limit < 1 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

func nexusQueueWhere(q string) (string, []any) {
	parts := []string{"tries < 3"}
	args := []any{}
	if text := strings.TrimSpace(q); text != "" {
		parts = append(parts, `(origin LIKE ? ESCAPE '\' OR company LIKE ? ESCAPE '\' OR domains LIKE ? ESCAPE '\')`)
		pat := likeArg(text)
		args = append(args, pat, pat, pat)
	}
	return "WHERE " + strings.Join(parts, " AND "), args
}

func nexusCheckWhere(q, status string) (string, []any) {
	switch status {
	case "confirmed", "empty", "failed":
	default:
		status = ""
	}
	parts := []string{}
	args := []any{}
	if status != "" {
		parts = append(parts, "status = ?")
		args = append(args, status)
	}
	if text := strings.TrimSpace(q); text != "" {
		parts = append(parts, `(origin LIKE ? ESCAPE '\' OR detail LIKE ? ESCAPE '\')`)
		pat := likeArg(text)
		args = append(args, pat, pat)
	}
	if len(parts) == 0 {
		return "", args
	}
	return "WHERE " + strings.Join(parts, " AND "), args
}

// fillNexusCountsLocked reads the waiting count and the outcome counts.
// The caller holds s.mu.
func (s *Store) fillNexusCountsLocked(pending, confirmed, empty, failed *int) error {
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM nexus_projects WHERE tries < 3`).Scan(pending); err != nil {
		return err
	}
	rows, err := s.db.Query(`SELECT status, COUNT(*) FROM nexus_checks GROUP BY status`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var n int
		if err := rows.Scan(&status, &n); err != nil {
			return err
		}
		switch status {
		case "confirmed":
			*confirmed = n
		case "empty":
			*empty = n
		case "failed":
			*failed = n
		}
	}
	return rows.Err()
}

func scanNexusQueued(sc scanner) (nexus.Project, error) {
	var p nexus.Project
	var domains string
	if err := sc.Scan(&p.ID, &p.Origin, &p.Company, &domains, &p.Tries); err != nil {
		return nexus.Project{}, err
	}
	p.Domains = []string{}
	if err := json.Unmarshal([]byte(domains), &p.Domains); err != nil {
		return nexus.Project{}, err
	}
	if p.Domains == nil {
		p.Domains = []string{}
	}
	return p, nil
}

// UpsertNexusRepo inserts or updates one repository. The identity is the repository URL.
func (s *Store) UpsertNexusRepo(a nexus.Asset) (nexus.Asset, error) {
	if a.Domains == nil {
		a.Domains = []string{}
	}
	domains, err := marshalJSON(a.Domains)
	if err != nil {
		return nexus.Asset{}, err
	}
	var online any
	if a.Online != nil {
		if *a.Online {
			online = 1
		} else {
			online = 0
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.Exec(`
		INSERT INTO nexus_repos(id, url, origin, name, type, format, version_policy, online, description, reason, company, domains)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(url) DO UPDATE SET
			origin = excluded.origin,
			name = excluded.name,
			type = excluded.type,
			format = excluded.format,
			version_policy = excluded.version_policy,
			online = excluded.online,
			description = excluded.description,
			reason = excluded.reason,
			company = CASE WHEN excluded.company = '' THEN nexus_repos.company ELSE excluded.company END,
			domains = CASE WHEN excluded.domains = '[]' THEN nexus_repos.domains ELSE excluded.domains END
	`, a.ID, a.URL, a.Origin, a.Name, a.Type, a.Format, a.VersionPolicy, online, a.Description, a.Reason, a.Company, domains)
	if err != nil {
		return nexus.Asset{}, err
	}
	return a, nil
}

// GetNexusRepo returns one repository asset.
func (s *Store) GetNexusRepo(id string) (nexus.Asset, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, err := scanNexusRepo(s.db.QueryRow(`
		SELECT id, url, origin, name, type, format, version_policy, online, description, reason, company, domains
		FROM nexus_repos WHERE id = ?`, strings.TrimSpace(id)))
	if err != nil {
		return nexus.Asset{}, false
	}
	return item, true
}

// NexusQuery selects one page of repository assets.
// Q matches the repository name, type, format, version policy, URL, status, reason, or origin.
// Type, format, version policy, and status match the whole field. Online is yes or no.
type NexusQuery struct {
	Q             string
	Type          string
	Format        string
	VersionPolicy string
	Online        string
	Status        string
	Limit         int
	Offset        int
}

// NexusFacets lists the values present on stored repositories.
type NexusFacets struct {
	Type          []string `json:"type"`
	Format        []string `json:"format"`
	VersionPolicy []string `json:"version_policy"`
	Status        []string `json:"status"`
}

// ListNexusRepos returns one page of repository assets and the unfiltered facets.
func (s *Store) ListNexusRepos(q NexusQuery) (NexusRepoPage, error) {
	if q.Limit < 1 {
		q.Limit = 20
	}
	if q.Limit > 50 {
		q.Limit = 50
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	where, args := nexusWhere(q)
	s.mu.Lock()
	defer s.mu.Unlock()
	var page NexusRepoPage
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM nexus_repos`).Scan(&page.All); err != nil {
		return NexusRepoPage{}, err
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM nexus_repos `+where, args...).Scan(&page.Total); err != nil {
		return NexusRepoPage{}, err
	}
	var err error
	if page.Facets.Type, err = s.distinctColumn("type"); err != nil {
		return NexusRepoPage{}, err
	}
	if page.Facets.Format, err = s.distinctColumn("format"); err != nil {
		return NexusRepoPage{}, err
	}
	if page.Facets.VersionPolicy, err = s.distinctColumn("version_policy"); err != nil {
		return NexusRepoPage{}, err
	}
	if page.Facets.Status, err = s.distinctColumn("description"); err != nil {
		return NexusRepoPage{}, err
	}
	rows, err := s.db.Query(`
		SELECT id, url, origin, name, type, format, version_policy, online, description, reason, company, domains
		FROM nexus_repos `+where+` ORDER BY url LIMIT ? OFFSET ?`, append(append([]any{}, args...), q.Limit, q.Offset)...)
	if err != nil {
		return NexusRepoPage{}, err
	}
	defer rows.Close()
	page.Items = []nexus.Asset{}
	for rows.Next() {
		item, err := scanNexusRepo(rows)
		if err != nil {
			return NexusRepoPage{}, err
		}
		page.Items = append(page.Items, item)
	}
	if err := rows.Err(); err != nil {
		return NexusRepoPage{}, err
	}
	return page, nil
}

func nexusWhere(q NexusQuery) (string, []any) {
	var parts []string
	var args []any
	if text := strings.TrimSpace(q.Q); text != "" {
		parts = append(parts, `(name LIKE ? ESCAPE '\' OR type LIKE ? ESCAPE '\' OR format LIKE ? ESCAPE '\'
			OR version_policy LIKE ? ESCAPE '\' OR url LIKE ? ESCAPE '\' OR description LIKE ? ESCAPE '\'
			OR reason LIKE ? ESCAPE '\' OR origin LIKE ? ESCAPE '\')`)
		pat := likeArg(text)
		args = append(args, pat, pat, pat, pat, pat, pat, pat, pat)
	}
	if text := strings.TrimSpace(q.Type); text != "" {
		parts = append(parts, `type = ?`)
		args = append(args, text)
	}
	if text := strings.TrimSpace(q.Format); text != "" {
		parts = append(parts, `format = ?`)
		args = append(args, text)
	}
	if text := strings.TrimSpace(q.VersionPolicy); text != "" {
		parts = append(parts, `version_policy = ?`)
		args = append(args, text)
	}
	switch strings.TrimSpace(q.Online) {
	case "yes":
		parts = append(parts, `online = 1`)
	case "no":
		parts = append(parts, `online = 0`)
	}
	if text := strings.TrimSpace(q.Status); text != "" {
		parts = append(parts, `description = ?`)
		args = append(args, text)
	}
	if len(parts) == 0 {
		return "", nil
	}
	return "WHERE " + strings.Join(parts, " AND "), args
}

func (s *Store) distinctColumn(column string) ([]string, error) {
	rows, err := s.db.Query(`SELECT DISTINCT ` + column + ` FROM nexus_repos WHERE ` + column + ` <> '' ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	return out, rows.Err()
}

// NexusRepoPage is one page of repository assets.
// All is the repository count before filters. Facets come from the full table.
type NexusRepoPage struct {
	Items  []nexus.Asset
	Total  int
	All    int
	Facets NexusFacets
}

func scanNexusRepo(sc scanner) (nexus.Asset, error) {
	var a nexus.Asset
	var online sql.NullInt64
	var domains string
	if err := sc.Scan(&a.ID, &a.URL, &a.Origin, &a.Name, &a.Type, &a.Format, &a.VersionPolicy, &online, &a.Description, &a.Reason, &a.Company, &domains); err != nil {
		return nexus.Asset{}, err
	}
	if online.Valid {
		v := online.Int64 != 0
		a.Online = &v
	}
	a.Domains = []string{}
	if err := json.Unmarshal([]byte(domains), &a.Domains); err != nil {
		return nexus.Asset{}, err
	}
	if a.Domains == nil {
		a.Domains = []string{}
	}
	return a, nil
}

func scanNexus(sc scanner) (nexus.Project, error) {
	var p nexus.Project
	var domains string
	if err := sc.Scan(&p.ID, &p.Origin, &p.Company, &domains); err != nil {
		return nexus.Project{}, err
	}
	p.Domains = []string{}
	if err := json.Unmarshal([]byte(domains), &p.Domains); err != nil {
		return nexus.Project{}, err
	}
	if p.Domains == nil {
		p.Domains = []string{}
	}
	return p, nil
}
