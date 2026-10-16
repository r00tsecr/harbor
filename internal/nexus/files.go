package nexus

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ErrNotFound means the download directory has no file for that id.
var ErrNotFound = fmt.Errorf("文件不存在")

// Record is one stored anonymous download. Summary and path stay with the bytes.
type Record struct {
	ID         string  `json:"id"`
	Origin     string  `json:"origin"`
	Repository string  `json:"repository"`
	Path       string  `json:"path"`
	Summary    Summary `json:"summary"`
	Bytes      int64   `json:"bytes"`
	Filename   string  `json:"filename"`
}

// Files stores Nexus asset bytes outside the Harbor images directory.
type Files struct {
	dir string
	mu  sync.Mutex
}

// OpenFiles creates the download directory.
func OpenFiles(dir string) (*Files, error) {
	abs, err := filepath.Abs(strings.TrimSpace(dir))
	if err != nil {
		return nil, err
	}
	if abs == "" || abs == "/" || abs == "." {
		return nil, fmt.Errorf("Nexus 目录无效")
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, err
	}
	return &Files{dir: abs}, nil
}

// Dir is the absolute download directory.
func (f *Files) Dir() string {
	if f == nil {
		return ""
	}
	return f.dir
}

// FileID is the stable id of one asset on one origin.
func FileID(origin, repository, path string) string {
	sum := sha256.Sum256([]byte(origin + "\n" + repository + "\n" + path))
	return hex.EncodeToString(sum[:16])
}

// Save writes the asset bytes and a meta file that keeps Summary and path.
// The directory is removed when the write does not finish.
func (f *Files) Save(origin string, summary Summary, r io.Reader) (Record, error) {
	if f == nil {
		return Record{}, fmt.Errorf("Nexus 目录未配置")
	}
	origin, err := NormalizeOrigin(origin)
	if err != nil {
		return Record{}, err
	}
	summary.Repository = strings.Trim(strings.TrimSpace(summary.Repository), "/")
	summary.Path = strings.Trim(strings.TrimSpace(summary.Path), "/")
	if summary.Repository == "" || summary.Path == "" {
		return Record{}, fmt.Errorf("仓库或路径为空")
	}
	id := FileID(origin, summary.Repository, summary.Path)
	dir := filepath.Join(f.dir, id)
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := os.RemoveAll(dir); err != nil {
		return Record{}, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Record{}, err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(dir)
		}
	}()
	out, err := os.Create(filepath.Join(dir, "file"))
	if err != nil {
		return Record{}, err
	}
	n, copyErr := io.Copy(out, io.LimitReader(r, MaxBytes+1))
	closeErr := out.Close()
	if copyErr != nil {
		return Record{}, copyErr
	}
	if closeErr != nil {
		return Record{}, closeErr
	}
	if n > MaxBytes {
		return Record{}, fmt.Errorf("文件超过 1GB")
	}
	if summary.Size == 0 {
		summary.Size = n
	}
	rec := Record{
		ID:         id,
		Origin:     origin,
		Repository: summary.Repository,
		Path:       summary.Path,
		Summary:    summary,
		Bytes:      n,
		Filename:   fileName(summary.Path),
	}
	meta, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return Record{}, err
	}
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), append(meta, '\n'), 0o644); err != nil {
		return Record{}, err
	}
	cleanup = false
	return rec, nil
}

// Open opens a stored asset and its record.
func (f *Files) Open(id string) (*os.File, Record, error) {
	if f == nil || !validID(id) {
		return nil, Record{}, ErrNotFound
	}
	meta, err := os.ReadFile(filepath.Join(f.dir, id, "meta.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, Record{}, ErrNotFound
		}
		return nil, Record{}, err
	}
	var rec Record
	if err := json.Unmarshal(meta, &rec); err != nil {
		return nil, Record{}, err
	}
	fh, err := os.Open(filepath.Join(f.dir, id, "file"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, Record{}, ErrNotFound
		}
		return nil, Record{}, err
	}
	return fh, rec, nil
}

// Stored is one finished download in the Nexus artifact library.
type Stored struct {
	ID          string `json:"id"`
	Origin      string `json:"origin"`
	Repository  string `json:"repository"`
	Path        string `json:"path"`
	Filename    string `json:"filename"`
	Bytes       int64  `json:"bytes"`
	ContentType string `json:"content_type,omitempty"`
	Modified    string `json:"modified,omitempty"`
}

// List returns finished downloads, ordered by repository and path.
func (f *Files) List() []Stored {
	if f == nil {
		return []Stored{}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	entries, err := os.ReadDir(f.dir)
	if err != nil {
		return []Stored{}
	}
	out := []Stored{}
	for _, entry := range entries {
		if !entry.IsDir() || !validID(entry.Name()) {
			continue
		}
		rec, modified, ok := f.load(entry.Name())
		if !ok {
			continue
		}
		out = append(out, Stored{
			ID:          rec.ID,
			Origin:      rec.Origin,
			Repository:  rec.Repository,
			Path:        rec.Path,
			Filename:    rec.Filename,
			Bytes:       rec.Bytes,
			ContentType: rec.Summary.ContentType,
			Modified:    modified.UTC().Format(time.RFC3339Nano),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Repository != out[j].Repository {
			return out[i].Repository < out[j].Repository
		}
		return out[i].Path < out[j].Path
	})
	return out
}

// Delete removes one finished download.
func (f *Files) Delete(id string) error {
	if f == nil || !validID(id) {
		return ErrNotFound
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	dir := filepath.Join(f.dir, id)
	if _, err := os.Stat(filepath.Join(dir, "meta.json")); err != nil {
		return ErrNotFound
	}
	return os.RemoveAll(dir)
}

func (f *Files) load(id string) (Record, time.Time, bool) {
	meta, err := os.ReadFile(filepath.Join(f.dir, id, "meta.json"))
	if err != nil {
		return Record{}, time.Time{}, false
	}
	var rec Record
	if err := json.Unmarshal(meta, &rec); err != nil || rec.ID == "" {
		return Record{}, time.Time{}, false
	}
	info, err := os.Stat(filepath.Join(f.dir, id, "file"))
	if err != nil {
		return Record{}, time.Time{}, false
	}
	if rec.Bytes == 0 {
		rec.Bytes = info.Size()
	}
	return rec, info.ModTime(), true
}

func validID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, r := range id {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func fileName(path string) string {
	base := path
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	base = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`"\/`, r) {
			return '_'
		}
		return r
	}, base)
	if base == "" || base == "." || base == ".." {
		return "asset"
	}
	return base
}
