// Package store persists Harbor exposure assets and searches them.
package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"harbor-asset/internal/model"
)

// Store is a durable JSON file of assets. Search is a query over that file's contents.
type Store struct {
	path string
	mu   sync.Mutex
	list []model.Asset
}

type disk struct {
	Assets []model.Asset `json:"assets"`
}

// Open loads path, or an empty catalog when the file does not exist yet.
func Open(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, os.ErrInvalid
	}
	s := &Store{path: path, list: []model.Asset{}}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return nil, err
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return s, nil
	}
	var d disk
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, err
	}
	for _, a := range d.Assets {
		a, err = model.Canonical(a)
		if err != nil {
			return nil, err
		}
		s.replace(a)
	}
	return s, nil
}

// Upsert inserts or replaces the asset with the same Harbor URL and repository name.
func (s *Store) Upsert(a model.Asset) (model.Asset, error) {
	a, err := model.Canonical(a)
	if err != nil {
		return model.Asset{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.replace(a)
	if err := s.saveLocked(); err != nil {
		return model.Asset{}, err
	}
	return clone(a), nil
}

// Get returns one asset by id.
func (s *Store) Get(id string) (model.Asset, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range s.list {
		if a.ID == id {
			return clone(a), true
		}
	}
	return model.Asset{}, false
}

// Search returns assets whose Harbor URL, repository, company, domain, or tag contains q.
// An empty query returns every saved asset. Matching is case-insensitive.
// Results are ordered by repository name, then Harbor URL.
func (s *Store) Search(q string) ([]model.Asset, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	q = strings.ToLower(strings.TrimSpace(q))
	out := make([]model.Asset, 0)
	for _, a := range s.list {
		if q == "" || matches(a, q) {
			out = append(out, clone(a))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].RepoName == out[j].RepoName {
			return out[i].HarborURL < out[j].HarborURL
		}
		return out[i].RepoName < out[j].RepoName
	})
	return out, nil
}

func (s *Store) replace(a model.Asset) {
	for i := range s.list {
		if s.list[i].ID == a.ID {
			s.list[i] = a
			return
		}
	}
	s.list = append(s.list, a)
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

func clone(a model.Asset) model.Asset {
	if a.Domains == nil {
		a.Domains = []string{}
	} else {
		a.Domains = append([]string(nil), a.Domains...)
	}
	if a.Tags == nil {
		a.Tags = []model.Tag{}
	} else {
		a.Tags = append([]model.Tag(nil), a.Tags...)
	}
	return a
}

func (s *Store) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(disk{Assets: s.list}, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
