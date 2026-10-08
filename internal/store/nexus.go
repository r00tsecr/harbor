package store

import (
	"encoding/json"
	"strings"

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
