// Package library stores packed image tars under the program images directory.
// A finished archive stays on disk. The pull workspace is removed once packing ends.
package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"harbor-asset/internal/harbor"
	"harbor-asset/internal/model"
	"harbor-asset/internal/sizefmt"
)

// ErrNotFound means the images directory has no finished archive for that id.
var ErrNotFound = errors.New("制品不存在")

// Item is one finished tar in the images directory.
type Item struct {
	ID            string  `json:"id"`
	HarborURL     string  `json:"harbor_url"`
	RepoName      string  `json:"repo_name"`
	Tag           string  `json:"tag"`
	Platform      string  `json:"platform,omitempty"`
	Filename      string  `json:"filename"`
	Bytes         int64   `json:"bytes"`
	SizeMagnitude float64 `json:"size_magnitude"`
	SizeUnit      string  `json:"size_unit"`
}

// Library is the on-disk artifact store.
type Library struct {
	dir    string
	mu     sync.Mutex
	flight map[string]*flight
}

type flight struct {
	done   chan struct{}
	item   Item
	cached bool
	err    error
}

// Open creates the images directory and drops unfinished pull workspaces.
func Open(dir string) (*Library, error) {
	abs, err := filepath.Abs(strings.TrimSpace(dir))
	if err != nil {
		return nil, err
	}
	if abs == "" || abs == "/" || abs == "." {
		return nil, fmt.Errorf("制品目录无效")
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, err
	}
	lib := &Library{dir: abs, flight: map[string]*flight{}}
	lib.sweep()
	return lib, nil
}

// Dir is the absolute images directory.
func (l *Library) Dir() string { return l.dir }

// List returns finished archives, ordered by repository, tag, then Harbor URL.
func (l *Library) List() []Item {
	entries, err := os.ReadDir(l.dir)
	if err != nil {
		return []Item{}
	}
	var out []Item
	for _, entry := range entries {
		if !entry.IsDir() || !validID(entry.Name()) {
			continue
		}
		item, ok := l.load(entry.Name())
		if ok {
			out = append(out, item)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].RepoName != out[j].RepoName {
			return out[i].RepoName < out[j].RepoName
		}
		if out[i].Tag != out[j].Tag {
			return out[i].Tag < out[j].Tag
		}
		return out[i].HarborURL < out[j].HarborURL
	})
	if out == nil {
		out = []Item{}
	}
	return out
}

// Ensure returns the stored tar for a public tag, packing it once when missing.
// The second result is true when the archive was already on disk.
// On a non-public project or a refused token, the images directory is left unchanged.
func (l *Library) Ensure(ctx context.Context, client *http.Client, harborURL, repoName, tag string, public bool, platform string) (Item, bool, error) {
	if !public {
		return Item{}, false, harbor.ErrAccessDenied
	}
	platform, err := harbor.NormalizePlatform(platform)
	if err != nil {
		return Item{}, false, err
	}
	id, base, err := identity(harborURL, repoName, tag, platform)
	if err != nil {
		return Item{}, false, err
	}
	if item, ok := l.load(id); ok {
		return item, true, nil
	}
	l.mu.Lock()
	if item, ok := l.load(id); ok {
		l.mu.Unlock()
		return item, true, nil
	}
	if existing, ok := l.flight[id]; ok {
		l.mu.Unlock()
		select {
		case <-existing.done:
			return existing.item, existing.cached, existing.err
		case <-ctx.Done():
			return Item{}, false, ctx.Err()
		}
	}
	job := &flight{done: make(chan struct{})}
	l.flight[id] = job
	l.mu.Unlock()

	item, err := l.pack(ctx, client, id, base, strings.Trim(strings.TrimSpace(repoName), "/"), strings.TrimSpace(tag), platform)
	job.item = item
	job.err = err
	close(job.done)
	l.mu.Lock()
	delete(l.flight, id)
	l.mu.Unlock()
	return item, false, err
}

// Find reports a finished archive.
func (l *Library) Find(id string) (Item, bool) {
	return l.load(id)
}

// Open opens a finished tar for reading.
func (l *Library) Open(id string) (*os.File, Item, error) {
	if !validID(id) {
		return nil, Item{}, ErrNotFound
	}
	item, ok := l.load(id)
	if !ok {
		return nil, Item{}, ErrNotFound
	}
	f, err := os.Open(l.tarPath(id))
	if err != nil {
		return nil, Item{}, ErrNotFound
	}
	return f, item, nil
}

// Delete removes one finished archive and any leftover pull workspace.
func (l *Library) Delete(id string) error {
	if !validID(id) {
		return ErrNotFound
	}
	if _, ok := l.load(id); !ok {
		return ErrNotFound
	}
	if err := os.RemoveAll(l.root(id)); err != nil {
		return err
	}
	return nil
}

func (l *Library) pack(ctx context.Context, client *http.Client, id, harborURL, repoName, tag, platform string) (Item, error) {
	root := l.root(id)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return Item{}, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(root)
		}
	}()
	pullDir := filepath.Join(root, "pull")
	if err := os.MkdirAll(pullDir, 0o755); err != nil {
		return Item{}, err
	}
	partial := filepath.Join(root, "image.tar.partial")
	f, err := os.OpenFile(partial, os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0o644)
	if err != nil {
		return Item{}, err
	}
	err = harbor.SaveTar(ctx, client, harborURL, repoName, tag, true, f, pullDir, platform)
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return Item{}, err
	}
	if err := os.Rename(partial, l.tarPath(id)); err != nil {
		return Item{}, err
	}
	info, err := os.Stat(l.tarPath(id))
	if err != nil {
		return Item{}, err
	}
	mag, unit := sizefmt.Format(info.Size())
	item := Item{
		ID:            id,
		HarborURL:     harborURL,
		RepoName:      repoName,
		Tag:           tag,
		Platform:      platform,
		Filename:      platformFilename(repoName, tag, platform),
		Bytes:         info.Size(),
		SizeMagnitude: mag,
		SizeUnit:      unit,
	}
	if err := writeMeta(root, item); err != nil {
		return Item{}, err
	}
	_ = os.RemoveAll(pullDir)
	ok = true
	return item, nil
}

func (l *Library) load(id string) (Item, bool) {
	if !validID(id) {
		return Item{}, false
	}
	body, err := os.ReadFile(filepath.Join(l.root(id), "meta.json"))
	if err != nil {
		return Item{}, false
	}
	var item Item
	if json.Unmarshal(body, &item) != nil || item.ID != id || item.Filename == "" {
		return Item{}, false
	}
	info, err := os.Stat(l.tarPath(id))
	if err != nil || info.Size() <= 0 {
		return Item{}, false
	}
	item.Bytes = info.Size()
	item.SizeMagnitude, item.SizeUnit = sizefmt.Format(info.Size())
	return item, true
}

func (l *Library) sweep() {
	entries, err := os.ReadDir(l.dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() || !validID(entry.Name()) {
			continue
		}
		root := l.root(entry.Name())
		if _, ok := l.load(entry.Name()); ok {
			_ = os.RemoveAll(filepath.Join(root, "pull"))
			_ = os.Remove(filepath.Join(root, "image.tar.partial"))
			continue
		}
		_ = os.RemoveAll(root)
	}
}

func (l *Library) root(id string) string { return filepath.Join(l.dir, id) }

func (l *Library) tarPath(id string) string { return filepath.Join(l.root(id), "image.tar") }

func writeMeta(root string, item Item) error {
	body, err := json.Marshal(item)
	if err != nil {
		return err
	}
	tmp := filepath.Join(root, "meta.json.tmp")
	if err := os.WriteFile(tmp, body, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(root, "meta.json"))
}

func identity(harborURL, repoName, tag, platform string) (string, string, error) {
	base, err := model.NormalizeHarborURL(harborURL)
	if err != nil {
		return "", "", err
	}
	repoName = strings.Trim(strings.TrimSpace(repoName), "/")
	tag = strings.TrimSpace(tag)
	if repoName == "" || tag == "" {
		return "", "", fmt.Errorf("缺少仓库或标签")
	}
	key := base + "\n" + repoName + "\n" + tag
	if platform != "" {
		key += "\n" + platform
	}
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:16]), base, nil
}

func platformFilename(repo, tag, platform string) string {
	name := Filename(repo, tag)
	if platform == "" {
		return name
	}
	return strings.TrimSuffix(name, ".tar") + "_" + strings.ReplaceAll(platform, "/", "_") + ".tar"
}

func validID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f':
		default:
			return false
		}
	}
	return true
}

// Filename is the download name for a packed repository tag.
func Filename(repo, tag string) string {
	name := strings.NewReplacer("/", "_", "\\", "_", `"`, "", "\n", "", "\r", "", ":", "_").Replace(strings.TrimSpace(repo) + "_" + strings.TrimSpace(tag))
	name = strings.Trim(name, "._")
	if name == "" {
		name = "image"
	}
	return name + ".tar"
}
